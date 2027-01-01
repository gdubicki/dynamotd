package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"
)

const (
	pamDir          = "/etc/pam.d"
	sshdPAMFile     = pamDir + "/sshd"
	updateMotdDir   = "/etc/update-motd.d"
	updateMotdFile  = updateMotdDir + "/50-dynamotd"
	backupDir       = "/var/lib/dynamotd/backups"
	pamLineComment  = `# added by "dynamotd install", to remove it run "dynamotd uninstall"`
	backupTimestamp = "20060102-150405"
)

// installer makes dynamotd be shown on login, and reverts that.
type installer struct {
	out    io.Writer
	dryRun bool
	// prepended to all the paths, for the tests
	root string
	now  func() time.Time
	// checks if the executable is safe to be run as root on every login
	checkExecutable func(path string) error
}

// runInstallCommand runs the "install" and "uninstall" commands.
func runInstallCommand(name string, args []string) error {
	flags := flag.NewFlagSet(name, flag.ExitOnError)
	flags.Usage = func() {
		_, _ = fmt.Fprintf(flags.Output(), "Usage: dynamotd %s [options]\n", name)
		flags.PrintDefaults()
	}
	dryRun := flags.Bool("dry-run", false, "Only show what would be changed")
	noColor := false
	if name == "install" {
		flags.BoolVar(&noColor, "no-color", false, "Show the MOTD without colors")
	}
	// exits on errors
	_ = flags.Parse(args)
	if flags.NArg() > 0 {
		return fmt.Errorf("unexpected argument: %s", flags.Arg(0))
	}

	if runtime.GOOS != "linux" {
		return fmt.Errorf("%s is supported only on Linux", name)
	}
	if !*dryRun && os.Geteuid() != 0 {
		return fmt.Errorf("%s must be run as root, f.e. with sudo - or use -dry-run to only see what it would change", name)
	}

	i := installer{out: os.Stdout, dryRun: *dryRun, now: time.Now, checkExecutable: checkExecutableIsSecure}
	if name == "uninstall" {
		return i.uninstall()
	}

	// otherwise there would be an error instead of the MOTD on every login
	if _, err := loadConfig("/etc/" + configFileName); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("fix the config first: %w", err)
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	return i.install(executable, noColor)
}

func (i installer) install(executable string, noColor bool) error {
	if err := i.checkExecutable(executable); err != nil {
		return err
	}
	command := executable + " -force-color"
	if noColor {
		command = executable + " -no-color"
	}

	alreadyShown, err := i.checkAlreadyShown(executable)
	if err != nil || alreadyShown {
		return err
	}

	pamConfig, err := os.ReadFile(i.path(sshdPAMFile))
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("there is no %s - either there is no SSH server here, or it doesn't use PAM. "+
			"You can run dynamotd from your shell's login file instead, f.e. ~/.profile", sshdPAMFile)
	}
	if err != nil {
		return err
	}

	// it's safer than changing the PAM config
	if i.runsUpdateMotdScripts(string(pamConfig)) {
		script := "#!/bin/sh\n# Shows the dynamic MOTD from https://github.com/gdubicki/dynamotd on login.\n" +
			"# Added by \"dynamotd install\", to remove it run \"dynamotd uninstall\".\nexec " + command + "\n"
		if err := i.createScript(updateMotdFile, script); err != nil {
			return err
		}
	} else {
		changed, err := addToPAMConfig(string(pamConfig), command)
		if err != nil {
			return fmt.Errorf("can't change %s: %w", sshdPAMFile, err)
		}
		if err := i.changeFile(sshdPAMFile, string(pamConfig), changed); err != nil {
			return err
		}
	}

	if !i.dryRun {
		i.printf("\nDone. Check it by logging in from another terminal, before you close this session.\nTo revert it, run: %s uninstall\n", executable)
	}
	return nil
}

// checkAlreadyShown returns an error if dynamotd is set up to be shown on login, but that can't work.
func (i installer) checkAlreadyShown(executable string) (bool, error) {
	pamFiles, err := i.pamFilesWithDynamotd()
	if err != nil {
		return false, err
	}
	scripts, err := i.scriptsWithDynamotd()
	if err != nil {
		return false, err
	}

	var paths []string
	for _, file := range slices.Concat(pamFiles, scripts) {
		for _, command := range file.commands {
			if filepath.IsAbs(command) && !i.isExecutable(command) {
				hint := fmt.Sprintf("to replace it, run: %s uninstall && %s install", executable, executable)
				if strings.HasPrefix(file.path, updateMotdDir) && file.path != updateMotdFile {
					hint = "please change it there to " + executable
				}
				return false, fmt.Errorf("%s runs %s, which doesn't exist or is not executable, %s", file.path, command, hint)
			}
		}
		paths = append(paths, file.path)
	}
	if len(paths) > 0 {
		i.printf("dynamotd is already shown on login, by %s. Nothing to do.\n", strings.Join(paths, ", "))
		return true, nil
	}

	if _, err := os.Stat(i.path(updateMotdFile)); err == nil {
		return false, fmt.Errorf("%s already exists, but it's disabled or changed to not run dynamotd. "+
			"Either enable it, f.e. with: chmod +x %s, or remove it and try again", updateMotdFile, updateMotdFile)
	}
	return false, nil
}

func (i installer) isExecutable(path string) bool {
	info, err := os.Stat(i.path(path))
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}

func (i installer) uninstall() error {
	pamFiles, err := i.pamFilesWithDynamotd()
	if err != nil {
		return err
	}
	found := len(pamFiles) > 0
	for _, file := range pamFiles {
		path := file.path
		config, err := os.ReadFile(i.path(path))
		if err != nil {
			return err
		}
		changed, err := removeFromPAMConfig(string(config))
		if err != nil {
			return fmt.Errorf("can't change %s: %w", path, err)
		}
		if err := i.changeFile(path, string(config), changed); err != nil {
			return err
		}
	}

	script, err := os.ReadFile(i.path(updateMotdFile))
	if err == nil {
		found = true
		if err := i.removeFile(updateMotdFile, script); err != nil {
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	// these may do also other things, so it's not safe to remove them
	scripts, err := i.scriptsWithDynamotd()
	if err != nil {
		return err
	}
	var custom []string
	for _, file := range scripts {
		if file.path != updateMotdFile {
			custom = append(custom, file.path)
		}
	}
	if len(custom) > 0 {
		return fmt.Errorf("dynamotd is also shown on login by %s, which was not created by \"dynamotd install\", so please change or remove it yourself",
			strings.Join(custom, ", "))
	}

	switch {
	case !found:
		i.printf("dynamotd is not shown on login. Nothing to do.\n")
	case !i.dryRun:
		i.printf("\nDone. The dynamotd binary and its config were not removed.\n")
	}
	return nil
}

func (i installer) path(path string) string {
	return filepath.Join(i.root, path)
}

func (i installer) printf(format string, args ...any) {
	_, _ = fmt.Fprintf(i.out, format, args...)
}

// runsUpdateMotdScripts checks if the scripts from /etc/update-motd.d are run on login, which is
// a feature of Debian's and Ubuntu's version of pam_motd. Some other distros also have that directory,
// but run the scripts periodically.
func (i installer) runsUpdateMotdScripts(sshdPAMConfig string) bool {
	osRelease, err := os.ReadFile(i.path("/etc/os-release"))
	if err != nil || !debianLike.Match(osRelease) {
		return false
	}
	for _, line := range strings.Split(sshdPAMConfig, "\n") {
		if pamMotdLine.MatchString(line) && !strings.Contains(line, "noupdate") {
			return true
		}
	}
	return false
}

var debianLike = regexp.MustCompile(`(?m)^(ID|ID_LIKE)=.*\b(debian|ubuntu)\b`)

var (
	pamMotdLine = regexp.MustCompile(`^\s*-?session\s.*\bpam_motd\.so\b`)
	pamExecLine = regexp.MustCompile(`^\s*-?session\s.*\bpam_exec\.so\s(.*)$`)
	// the binary may still have the name it was downloaded with, f.e. dynamotd-linux-amd64
	dynamotdCommand = regexp.MustCompile(`(?:^|[\s"'=(;&|])((?:[^\s"'=(;&|]*/)?dynamotd(?:-[A-Za-z0-9_.-]+)?)(?:$|[\s"');&|])`)
	// the other files in /etc/update-motd.d are ignored, see run-parts(8)
	runPartsName = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
)

// loginFile is a file that runs dynamotd on login, with the paths (or just the names) of the run binaries.
type loginFile struct {
	path     string
	commands []string
}

// pamDynamotdCommand returns the dynamotd binary run by the line of a PAM config, empty if it doesn't run it.
func pamDynamotdCommand(line string) string {
	if match := pamExecLine.FindStringSubmatch(line); match != nil {
		return findDynamotdCommand(match[1])
	}
	return ""
}

func findDynamotdCommand(text string) string {
	if match := dynamotdCommand.FindStringSubmatch(text); match != nil {
		return match[1]
	}
	return ""
}

// pamFilesWithDynamotd returns the PAM config files that run dynamotd, also when it was added manually.
func (i installer) pamFilesWithDynamotd() ([]loginFile, error) {
	// skip the backups, f.e. "sshd~" or "sshd.rpmnew"
	isUsed := func(entry fs.DirEntry) bool { return !strings.ContainsAny(entry.Name(), "~.") }
	return i.filesWithDynamotd(pamDir, isUsed, pamDynamotdCommand)
}

// scriptsWithDynamotd returns the enabled scripts in /etc/update-motd.d that run dynamotd, also the custom ones.
func (i installer) scriptsWithDynamotd() ([]loginFile, error) {
	isUsed := func(entry fs.DirEntry) bool {
		return runPartsName.MatchString(entry.Name()) && i.isExecutable(updateMotdDir+"/"+entry.Name())
	}
	return i.filesWithDynamotd(updateMotdDir, isUsed, func(line string) string {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			return ""
		}
		return findDynamotdCommand(line)
	})
}

func (i installer) filesWithDynamotd(dir string, isUsed func(fs.DirEntry) bool, findCommand func(line string) string) ([]loginFile, error) {
	entries, err := os.ReadDir(i.path(dir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var found []loginFile
	for _, entry := range entries {
		if entry.IsDir() || !isUsed(entry) {
			continue
		}
		file := loginFile{path: dir + "/" + entry.Name()}
		content, err := os.ReadFile(i.path(file.path))
		if err != nil {
			return nil, err
		}
		for _, line := range strings.Split(string(content), "\n") {
			if command := findCommand(line); command != "" {
				file.commands = append(file.commands, command)
			}
		}
		if len(file.commands) > 0 {
			found = append(found, file)
		}
	}
	return found, nil
}

// addToPAMConfig adds dynamotd after the static MOTD, or at the end if there is none.
func addToPAMConfig(config, command string) (string, error) {
	lines := strings.Split(strings.TrimSuffix(config, "\n"), "\n")
	position := len(lines)
	for n, line := range lines {
		if pamMotdLine.MatchString(line) {
			position = n + 1
		}
	}
	if strings.HasSuffix(lines[position-1], `\`) {
		return "", errors.New("it has a line continued in the next one where dynamotd should be added, please add it manually")
	}
	// "optional", so that it can't block the login even if it fails
	added := []string{pamLineComment, "session    optional     pam_exec.so stdout " + command}
	return strings.Join(slices.Insert(lines, position, added...), "\n") + "\n", nil
}

func removeFromPAMConfig(config string) (string, error) {
	var kept []string
	for _, line := range strings.Split(config, "\n") {
		if line == pamLineComment {
			continue
		}
		if pamDynamotdCommand(line) == "" {
			kept = append(kept, line)
			continue
		}
		if strings.HasSuffix(line, `\`) || (len(kept) > 0 && strings.HasSuffix(kept[len(kept)-1], `\`)) {
			return "", errors.New("the line with dynamotd is continued in the next one, please remove it manually")
		}
	}
	return strings.Join(kept, "\n"), nil
}

// changeFile backs the file up and replaces it atomically, keeping its owner and permissions.
func (i installer) changeFile(path, before, after string) error {
	i.printf("%s %s:\n%s", i.verb("Changing", "Would change"), path, diff(before, after))
	if i.dryRun {
		return nil
	}

	// f.e. if it's a symlink, then change the file it links to
	realPath, err := filepath.EvalSymlinks(i.path(path))
	if err != nil {
		return err
	}
	info, err := os.Stat(realPath)
	if err != nil {
		return err
	}
	if err := i.backup(path, []byte(before)); err != nil {
		return err
	}
	return writeFile(realPath, []byte(after), info)
}

func (i installer) createScript(path, content string) error {
	i.printf("%s %s:\n%s", i.verb("Creating", "Would create"), path, diff("", content))
	if i.dryRun {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(i.path(path)), 0o755); err != nil {
		return err
	}
	return writeFile(i.path(path), []byte(content), nil)
}

func (i installer) removeFile(path string, content []byte) error {
	i.printf("%s %s\n", i.verb("Removing", "Would remove"), path)
	if i.dryRun {
		return nil
	}
	// the user may have changed it
	if err := i.backup(path, content); err != nil {
		return err
	}
	return os.Remove(i.path(path))
}

// backup is not done in the same directory, as the files there are used by PAM and run on login.
func (i installer) backup(path string, content []byte) error {
	if err := os.MkdirAll(i.path(backupDir), 0o700); err != nil {
		return fmt.Errorf("can't create a backup: %w", err)
	}
	name := strings.ReplaceAll(strings.TrimPrefix(path, "/"), "/", "_") + "." + i.now().Format(backupTimestamp)
	backupPath := backupDir + "/" + name
	file, err := os.OpenFile(i.path(backupPath), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	// never overwrite the other backups, f.e. from "dynamotd uninstall && dynamotd install" in the same second
	for n := 2; errors.Is(err, fs.ErrExist); n++ {
		backupPath = fmt.Sprintf("%s/%s-%d", backupDir, name, n)
		file, err = os.OpenFile(i.path(backupPath), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	}
	if err != nil {
		return fmt.Errorf("can't create a backup: %w", err)
	}
	_, err = file.Write(content)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("can't create a backup: %w", err)
	}
	i.printf("The previous version is in %s\n", backupPath)
	return nil
}

func (i installer) verb(real, dryRun string) string {
	if i.dryRun {
		return dryRun
	}
	return real
}

// writeFile writes the file atomically, so that a login at the same time can't use a partial one.
// The owner and permissions are the same as in the given info, or root's executable if it's nil.
func writeFile(path string, content []byte, info fs.FileInfo) error {
	// the name starts with a dot to be ignored by PAM and run-parts
	file, err := os.CreateTemp(filepath.Dir(path), ".dynamotd-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(file.Name()) }()

	_, err = file.Write(content)
	mode := fs.FileMode(0o755)
	if info != nil {
		mode = info.Mode().Perm()
		if stat, ok := info.Sys().(*syscall.Stat_t); ok && err == nil {
			err = file.Chown(int(stat.Uid), int(stat.Gid))
		}
	}
	if err == nil {
		err = file.Chmod(mode)
	}
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

// diff shows the added and removed lines with a line of context around them. As we only add or remove
// whole blocks of lines, finding the longest common subsequence is not needed.
func diff(before, after string) string {
	beforeLines, afterLines := splitLines(before), splitLines(after)
	type diffLine struct {
		prefix, text string
	}
	var all []diffLine
	b, a := 0, 0
	for b < len(beforeLines) || a < len(afterLines) {
		switch {
		case b < len(beforeLines) && a < len(afterLines) && beforeLines[b] == afterLines[a]:
			all = append(all, diffLine{"  ", beforeLines[b]})
			b++
			a++
		case len(afterLines)-a > len(beforeLines)-b:
			all = append(all, diffLine{"+ ", afterLines[a]})
			a++
		default:
			all = append(all, diffLine{"- ", beforeLines[b]})
			b++
		}
	}

	isChange := func(n int) bool { return n >= 0 && n < len(all) && all[n].prefix != "  " }
	var result bytes.Buffer
	for n, line := range all {
		if isChange(n-1) || isChange(n) || isChange(n+1) {
			result.WriteString("  " + line.prefix + line.text + "\n")
		}
	}
	return result.String()
}

func splitLines(text string) []string {
	if text == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(text, "\n"), "\n")
}

var safePath = regexp.MustCompile(`^[A-Za-z0-9/_.+-]+$`)

// checkExecutableIsSecure checks that only root can replace the executable, as it will run as root.
func checkExecutableIsSecure(path string) error {
	hint := fmt.Sprintf("install it first with: sudo install -m 755 '%s' /usr/local/bin/dynamotd && sudo /usr/local/bin/dynamotd install", path)
	// it's used in a script and in the PAM config, which have different quoting rules
	if !safePath.MatchString(path) {
		return fmt.Errorf("%s has special characters in the path, %s", path, hint)
	}
	if filepath.Base(path) != "dynamotd" {
		return fmt.Errorf("%s is not named dynamotd, %s", path, hint)
	}
	for current := path; ; current = filepath.Dir(current) {
		info, err := os.Stat(current)
		if err != nil {
			return err
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			return fmt.Errorf("can't check the owner of %s", current)
		}
		if !onlyRootCanWrite(info.Mode(), stat.Uid, stat.Gid) {
			return fmt.Errorf("dynamotd will run as root on every login, but users other than root can change %s, %s", current, hint)
		}
		if current == filepath.Dir(current) {
			return nil
		}
	}
}

func onlyRootCanWrite(mode fs.FileMode, uid, gid uint32) bool {
	if uid != 0 || mode.Perm()&0o002 != 0 {
		return false
	}
	if mode.Perm()&0o020 == 0 || gid == 0 {
		return true
	}
	// Debian lets this group, which is empty by default, write to /usr/local
	group, err := user.LookupGroupId(fmt.Sprint(gid))
	return err == nil && group.Name == "staff"
}

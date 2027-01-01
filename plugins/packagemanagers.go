package plugins

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// for mocking in tests
var runPackageManager = runPackageManagerReal
var aptListsDir = "/var/lib/apt/lists"

const dpkgStatusFile = "/var/lib/dpkg/status"

var rpmDBFiles = []string{
	"/usr/lib/sysimage/rpm/rpmdb.sqlite",
	"/var/lib/rpm/rpmdb.sqlite",
	"/var/lib/rpm/Packages", // RHEL 8
}

// detectPackageManager returns nil if there is no supported one.
func detectPackageManager() *packageManager {
	if fileExists(dpkgStatusFile) && fileExists(findCommand("apt-get")) {
		return &packageManager{
			refreshHint: "apt update",
			stateFiles:  func() []string { return []string{dpkgStatusFile, aptListsDir} },
			check:       checkAptUpdates,
		}
	}
	for _, path := range rpmDBFiles {
		if fileExists(path) && fileExists(findCommand("dnf")) {
			return &packageManager{refreshHint: "dnf makecache", stateFiles: dnfStateFiles, check: checkDnfUpdates}
		}
	}
	return nil
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// runPackageManagerReal returns the output and the exit code. The error is set only if there is no exit code.
func runPackageManagerReal(ctx context.Context, name string, args ...string) (string, int, error) {
	cmd := exec.CommandContext(ctx, findCommand(name), args...)
	// PAM may run us without PATH, and we parse the output, so it must not be translated
	cmd.Env = append(os.Environ(), "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return "", 0, fmt.Errorf("%s timed out", name)
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		output := stdout.String()
		if output == "" {
			output = stderr.String()
		}
		return output, exitErr.ExitCode(), nil
	}
	return stdout.String(), 0, err
}

// checkAptUpdates counts the packages that "apt full-upgrade" would upgrade.
func checkAptUpdates(ctx context.Context) (pendingUpdates, error) {
	if lists, err := filepath.Glob(filepath.Join(aptListsDir, "*_Packages*")); err != nil || len(lists) == 0 {
		return pendingUpdates{}, errNoPackageLists
	}

	// without locking, as it's only a simulation, and the lock could break f.e. unattended-upgrades
	output, exitCode, err := runPackageManager(ctx, "apt-get", "--simulate", "-o", "Debug::NoLocking=1", "dist-upgrade")
	if err != nil {
		return pendingUpdates{}, err
	}
	if exitCode != 0 {
		return pendingUpdates{}, fmt.Errorf("apt-get failed with exit code %d", exitCode)
	}
	packages := parseAptUpgrades(output)
	if len(packages) == 0 {
		return pendingUpdates{}, nil
	}

	output, exitCode, err = runPackageManager(ctx, "apt-cache", append([]string{"policy"}, packages...)...)
	if err != nil {
		return pendingUpdates{}, err
	}
	if exitCode != 0 {
		return pendingUpdates{}, fmt.Errorf("apt-cache failed with exit code %d", exitCode)
	}
	return pendingUpdates{Total: len(packages), Security: countAptSecurityUpdates(output)}, nil
}

// parseAptUpgrades returns the names of the upgraded packages, from lines like:
// "Inst libc6 [2.41-12] (2.41-12+deb13u6 Debian-Security:13/stable-security [arm64])".
// The newly installed ones don't have the version in square brackets.
func parseAptUpgrades(output string) []string {
	var packages []string
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 3 && fields[0] == "Inst" && strings.HasPrefix(fields[2], "[") {
			packages = append(packages, fields[1])
		}
	}
	return packages
}

// countAptSecurityUpdates counts the packages with any version newer than the installed one coming from
// a security repository, in the output of "apt-cache policy". Checking just the version to be installed
// is not enough, as it may come from another repository and include an earlier security update.
func countAptSecurityUpdates(policy string) int {
	count := 0
	inNewerVersions, counted := false, false
	for _, line := range strings.Split(policy, "\n") {
		switch {
		case line != "" && line[0] != ' ':
			// the next package
			inNewerVersions, counted = false, false
		case strings.HasPrefix(line, "  Version table:"):
			inNewerVersions = true
		case strings.HasPrefix(line, " *** "):
			// the installed version, the ones below are older
			inNewerVersions = false
		case inNewerVersions && !counted && strings.HasPrefix(line, "        ") && isAptSecuritySource(line):
			count++
			counted = true
		}
	}
	return count
}

// isAptSecuritySource checks lines like:
// "        500 http://ports.ubuntu.com/ubuntu-ports noble-security/main arm64 Packages"
func isAptSecuritySource(line string) bool {
	fields := strings.Fields(line)
	// Debian 10 and older have "buster/updates/main" there, but the URL ends with "debian-security"
	return len(fields) >= 3 && (strings.Contains(fields[2], "-security") || strings.Contains(fields[1], "debian-security"))
}

func dnfStateFiles() []string {
	files := rpmDBFiles[:len(rpmDBFiles):len(rpmDBFiles)]
	// dnf and dnf5
	for _, pattern := range []string{"/var/cache/dnf/*/repodata/repomd.xml", "/var/cache/libdnf5/*/repodata/repomd.xml"} {
		if matches, err := filepath.Glob(pattern); err == nil {
			files = append(files, matches...)
		}
	}
	return files
}

// checkDnfUpdates counts the packages that "dnf upgrade" would upgrade.
func checkDnfUpdates(ctx context.Context) (pendingUpdates, error) {
	total, err := countDnfUpdates(ctx)
	if err != nil || total == 0 {
		return pendingUpdates{}, err
	}
	security, err := countDnfUpdates(ctx, "--security")
	if err != nil {
		return pendingUpdates{}, err
	}
	return pendingUpdates{Total: total, Security: security}, nil
}

func countDnfUpdates(ctx context.Context, args ...string) (int, error) {
	// -C to use only the already downloaded package lists
	output, exitCode, err := runPackageManager(ctx, "dnf", append([]string{"-q", "-C", "check-update"}, args...)...)
	switch {
	case err != nil:
		return 0, err
	case exitCode == 0:
		return 0, nil
	case exitCode == 100:
		return parseDnfUpdates(output), nil
	case strings.Contains(output, "Cache-only enabled but no cache"):
		return 0, errNoPackageLists
	default:
		return 0, fmt.Errorf("dnf failed with exit code %d", exitCode)
	}
}

// parseDnfUpdates counts lines like "glibc.aarch64    2.34-290.el9_9.3    baseos". If the name is long,
// then the rest may be in the next line, which starts with a space.
func parseDnfUpdates(output string) int {
	count := 0
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, "Obsolet") {
			// the list of the replaced packages, which are also among the updates above
			break
		}
		name, _, _ := strings.Cut(line, " ")
		// the headers, f.e. "Upgrades", don't have the architecture
		if strings.Contains(name, ".") {
			count++
		}
	}
	return count
}

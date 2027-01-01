package main

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const debianPAM = `@include common-session
session    optional     pam_motd.so  motd=/run/motd.dynamic
session    optional     pam_motd.so noupdate
session    optional     pam_mail.so standard noenv # [1]
`

const rockyPAM = `#%PAM-1.0
session    optional     pam_keyinit.so force revoke
session    optional     pam_motd.so
session    include      password-auth
`

const rockyPAMWithDynamotd = `#%PAM-1.0
session    optional     pam_keyinit.so force revoke
session    optional     pam_motd.so
# added by "dynamotd install", to remove it run "dynamotd uninstall"
session    optional     pam_exec.so stdout /usr/local/bin/dynamotd -force-color
session    include      password-auth
`

const testExecutable = "/usr/local/bin/dynamotd"

func testInstaller(t *testing.T, files map[string]string) (installer, *bytes.Buffer) {
	root := t.TempDir()
	for path, content := range files {
		path = filepath.Join(root, path)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	}
	// the executable bit matters only for these
	for _, pattern := range []string{"/usr/*/dynamotd*", "/usr/local/bin/dynamotd*", updateMotdDir + "/*"} {
		paths, err := filepath.Glob(filepath.Join(root, pattern))
		require.NoError(t, err)
		for _, path := range paths {
			require.NoError(t, os.Chmod(path, 0o755))
		}
	}
	out := &bytes.Buffer{}
	return installer{
		out:             out,
		root:            root,
		now:             func() time.Time { return time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC) },
		checkExecutable: func(string) error { return nil },
	}, out
}

// allFiles returns the contents of all the files, to check that nothing else was changed
func allFiles(t *testing.T, i installer) map[string]string {
	files := map[string]string{}
	require.NoError(t, filepath.WalkDir(i.root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		files[path[len(i.root):]] = string(data)
		return err
	}))
	return files
}

func TestInstallToPAMConfig(t *testing.T) {
	original := map[string]string{"/etc/os-release": "ID=\"rocky\"\nID_LIKE=\"rhel centos fedora\"\n", sshdPAMFile: rockyPAM, testExecutable: "x"}
	i, _ := testInstaller(t, original)
	require.NoError(t, os.Chmod(i.path(sshdPAMFile), 0o640))

	require.NoError(t, i.install(testExecutable, false))
	files := allFiles(t, i)
	assert.Equal(t, rockyPAMWithDynamotd, files[sshdPAMFile])
	assert.Equal(t, rockyPAM, files[backupDir+"/etc_pam.d_sshd.20270101-120000"])
	assert.Len(t, files, 4)
	info, err := os.Stat(i.path(sshdPAMFile))
	require.NoError(t, err)
	assert.Equal(t, fs.FileMode(0o640), info.Mode().Perm())

	// again
	require.NoError(t, i.install(testExecutable, false))
	assert.Equal(t, files, allFiles(t, i))

	require.NoError(t, i.uninstall())
	assert.Equal(t, rockyPAM, allFiles(t, i)[sshdPAMFile])
}

func TestInstallToUpdateMotd(t *testing.T) {
	original := map[string]string{"/etc/os-release": "ID=ubuntu\nID_LIKE=debian\n", sshdPAMFile: debianPAM, updateMotdDir + "/00-header": "x", testExecutable: "x"}
	i, out := testInstaller(t, original)

	require.NoError(t, i.install(testExecutable, true))
	files := allFiles(t, i)
	assert.Equal(t, debianPAM, files[sshdPAMFile])
	assert.Contains(t, files[updateMotdFile], "#!/bin/sh\n")
	assert.Contains(t, files[updateMotdFile], "\nexec /usr/local/bin/dynamotd -no-color\n")
	info, err := os.Stat(i.path(updateMotdFile))
	require.NoError(t, err)
	assert.Equal(t, fs.FileMode(0o755), info.Mode().Perm())

	out.Reset()
	require.NoError(t, i.install(testExecutable, false))
	assert.Contains(t, out.String(), "already shown on login, by /etc/update-motd.d/50-dynamotd")
	assert.Equal(t, files, allFiles(t, i))

	require.NoError(t, i.uninstall())
	after := allFiles(t, i)
	assert.NotContains(t, after, updateMotdFile)
	assert.Equal(t, files[updateMotdFile], after[backupDir+"/etc_update-motd.d_50-dynamotd.20270101-120000"])
}

func TestInstallToPAMConfigWhenUpdateMotdIsNotUsed(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"Debian without pam_motd": {"/etc/os-release": "ID=debian\n", sshdPAMFile: "#session optional pam_motd.so\nsession optional pam_motd.so noupdate\n"},
		// runs the scripts periodically, not on login
		"Amazon Linux": {"/etc/os-release": "ID=\"amzn\"\nID_LIKE=\"fedora\"\n", sshdPAMFile: rockyPAM, updateMotdDir + "/30-banner": "x"},
	} {
		t.Run(name, func(t *testing.T) {
			i, _ := testInstaller(t, files)
			require.NoError(t, i.install(testExecutable, false))
			after := allFiles(t, i)
			assert.NotContains(t, after, updateMotdFile)
			assert.Contains(t, after[sshdPAMFile], "pam_exec.so stdout /usr/local/bin/dynamotd")
		})
	}
}

func TestDryRunDoesntChangeAnything(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"install to PAM":             {"/etc/os-release": "ID=rocky\n", sshdPAMFile: rockyPAM},
		"install to update-motd.d":   {"/etc/os-release": "ID=debian\n", sshdPAMFile: debianPAM},
		"uninstall from PAM":         {sshdPAMFile: rockyPAMWithDynamotd},
		"uninstall from update-motd": {sshdPAMFile: debianPAM, updateMotdFile: "x"},
	} {
		t.Run(name, func(t *testing.T) {
			i, out := testInstaller(t, files)
			i.dryRun = true
			if _, installed := files["/etc/os-release"]; installed {
				require.NoError(t, i.install(testExecutable, false))
			} else {
				require.NoError(t, i.uninstall())
			}
			assert.Equal(t, files, allFiles(t, i))
			assert.Contains(t, out.String(), "Would ")
			assert.NotContains(t, out.String(), "Done")
		})
	}
}

func TestDryRunOutput(t *testing.T) {
	i, out := testInstaller(t, map[string]string{"/etc/os-release": "ID=rocky\n", sshdPAMFile: rockyPAM})
	i.dryRun = true
	require.NoError(t, i.install(testExecutable, false))
	assert.Equal(t, `Would change /etc/pam.d/sshd:
    session    optional     pam_motd.so
  + # added by "dynamotd install", to remove it run "dynamotd uninstall"
  + session    optional     pam_exec.so stdout /usr/local/bin/dynamotd -force-color
    session    include      password-auth
`, out.String())
}

func TestInstallDetectsAndUninstallRemovesManuallyAddedLines(t *testing.T) {
	manual := "session optional pam_exec.so stdout /usr/bin/dynamotd -force-color"
	i, out := testInstaller(t, map[string]string{
		sshdPAMFile:             rockyPAM + manual + "\n",
		pamDir + "/login":       manual, // without the newline at the end
		pamDir + "/sshd.rpmnew": manual + "\n",
		"/usr/bin/dynamotd":     "x",
		pamDir + "/su":          "#" + manual + "\nsession optional pam_exec.so /usr/bin/not-dynamotd\n",
	})
	require.NoError(t, i.install(testExecutable, false))
	assert.Contains(t, out.String(), "already shown on login, by /etc/pam.d/login, /etc/pam.d/sshd")

	before := allFiles(t, i)
	require.NoError(t, i.uninstall())
	after := allFiles(t, i)
	assert.Equal(t, rockyPAM, after[sshdPAMFile])
	assert.Equal(t, "", after[pamDir+"/login"])
	assert.Equal(t, before[pamDir+"/sshd.rpmnew"], after[pamDir+"/sshd.rpmnew"])
	assert.Equal(t, before[pamDir+"/su"], after[pamDir+"/su"])
}

func TestUninstallWhenNotInstalled(t *testing.T) {
	files := map[string]string{sshdPAMFile: rockyPAM}
	i, out := testInstaller(t, files)
	require.NoError(t, i.uninstall())
	assert.Equal(t, "dynamotd is not shown on login. Nothing to do.\n", out.String())
	assert.Equal(t, files, allFiles(t, i))
}

func TestInstallErrorsDontChangeAnything(t *testing.T) {
	continued := "session optional pam_motd.so \\\n  motd=/etc/motd\n"
	tests := []struct {
		name     string
		files    map[string]string
		checkErr error
		expected string
	}{
		{"no PAM config", map[string]string{"/etc/os-release": "ID=alpine\n"}, nil, "there is no /etc/pam.d/sshd"},
		{"continued line", map[string]string{sshdPAMFile: continued}, nil, "please add it manually"},
		{"insecure executable", map[string]string{sshdPAMFile: rockyPAM}, errors.New("insecure"), "insecure"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			i, _ := testInstaller(t, tt.files)
			i.checkExecutable = func(string) error { return tt.checkErr }
			assert.ErrorContains(t, i.install(testExecutable, false), tt.expected)
			assert.Equal(t, tt.files, allFiles(t, i))
		})
	}
}

func TestPAMConfigIsNotChangedWithoutABackup(t *testing.T) {
	files := map[string]string{sshdPAMFile: rockyPAM, "/var/lib/dynamotd": "a file instead of a directory"}
	i, _ := testInstaller(t, files)
	assert.ErrorContains(t, i.install(testExecutable, false), "can't create a backup")
	assert.Equal(t, files, allFiles(t, i))
}

func TestInstallKeepsSymlinks(t *testing.T) {
	i, _ := testInstaller(t, map[string]string{pamDir + "/sshd-real": rockyPAM})
	require.NoError(t, os.Symlink("sshd-real", i.path(sshdPAMFile)))
	require.NoError(t, i.install(testExecutable, false))

	target, err := os.Readlink(i.path(sshdPAMFile))
	require.NoError(t, err)
	assert.Equal(t, "sshd-real", target)
	assert.Equal(t, rockyPAMWithDynamotd, allFiles(t, i)[pamDir+"/sshd-real"])
}

func TestOnlyRootCanWrite(t *testing.T) {
	assert.True(t, onlyRootCanWrite(0o755, 0, 0))
	assert.True(t, onlyRootCanWrite(0o775, 0, 0))
	assert.True(t, onlyRootCanWrite(0o755, 0, 1000))
	assert.False(t, onlyRootCanWrite(0o755, 1000, 0))
	assert.False(t, onlyRootCanWrite(0o757, 0, 0))
	assert.False(t, onlyRootCanWrite(0o777|fs.ModeSticky, 0, 0))
	assert.False(t, onlyRootCanWrite(0o775, 0, 54321))
}

func TestCheckExecutableIsSecure(t *testing.T) {
	assert.ErrorContains(t, checkExecutableIsSecure("/opt/my apps/dynamotd"), "special characters")
	assert.ErrorContains(t, checkExecutableIsSecure("/usr/local/bin/dynamotd-linux-amd64"), "not named dynamotd")

	path := filepath.Join(t.TempDir(), "dynamotd")
	require.NoError(t, os.WriteFile(path, nil, 0o777))
	require.NoError(t, os.Chmod(path, 0o777))
	assert.ErrorContains(t, checkExecutableIsSecure(path), "users other than root can change "+path)
}

func TestDynamotdCommand(t *testing.T) {
	for text, expected := range map[string]string{
		"stdout /usr/local/bin/dynamotd -force-color":        "/usr/local/bin/dynamotd",
		"stdout /opt/dynamotd-linux-amd64":                   "/opt/dynamotd-linux-amd64",
		`exec "/opt/dynamotd/dynamotd" -no-color`:            "/opt/dynamotd/dynamotd",
		"info=$(dynamotd -no-color)":                         "dynamotd",
		"dynamotd;":                                          "dynamotd",
		"stdout /usr/bin/not-dynamotd":                       "",
		"stdout /opt/dynamotd/other":                         "",
		"cat /etc/dynamotd.yaml /root/.dynamotd/config.yaml": "",
	} {
		assert.Equal(t, expected, findDynamotdCommand(text), text)
	}
}

func TestCustomScriptIsDetectedButNotRemoved(t *testing.T) {
	custom := updateMotdDir + "/99-motd"
	files := map[string]string{
		"/etc/os-release": "ID=debian\n", sshdPAMFile: debianPAM, testExecutable: "x",
		custom:                      "#!/bin/sh\necho Hi\n/usr/local/bin/dynamotd -force-color\n",
		updateMotdDir + "/10-other": "#!/bin/sh\n# instead of dynamotd\nuname\n",
	}
	i, out := testInstaller(t, files)
	require.NoError(t, i.install(testExecutable, false))
	assert.Equal(t, "dynamotd is already shown on login, by /etc/update-motd.d/99-motd. Nothing to do.\n", out.String())
	assert.ErrorContains(t, i.uninstall(), "/etc/update-motd.d/99-motd, which was not created by")
	assert.Equal(t, files, allFiles(t, i))

	// a disabled one doesn't count
	require.NoError(t, os.Chmod(i.path(custom), 0o644))
	require.NoError(t, i.install(testExecutable, false))
	assert.Contains(t, allFiles(t, i), updateMotdFile)
}

func TestScriptsIgnoredByRunPartsDontCount(t *testing.T) {
	i, _ := testInstaller(t, map[string]string{
		"/etc/os-release": "ID=debian\n", sshdPAMFile: debianPAM, testExecutable: "x",
		updateMotdDir + "/50-dynamotd.dpkg-old": "#!/bin/sh\nexec /usr/bin/dynamotd\n",
	})
	require.NoError(t, i.install(testExecutable, false))
	assert.Contains(t, allFiles(t, i), updateMotdFile)
}

func TestInstallWhenTheScriptIsDisabled(t *testing.T) {
	files := map[string]string{"/etc/os-release": "ID=debian\n", sshdPAMFile: debianPAM, testExecutable: "x",
		updateMotdFile: "#!/bin/sh\nexec /usr/local/bin/dynamotd\n"}
	i, _ := testInstaller(t, files)
	require.NoError(t, os.Chmod(i.path(updateMotdFile), 0o644))
	assert.ErrorContains(t, i.install(testExecutable, false), "chmod +x /etc/update-motd.d/50-dynamotd")
	assert.Equal(t, files, allFiles(t, i))
}

func TestRenamedBinaryInPAMConfig(t *testing.T) {
	i, out := testInstaller(t, map[string]string{
		"/usr/local/bin/dynamotd-linux-amd64": "x",
		sshdPAMFile:                           rockyPAM + "session optional pam_exec.so stdout /usr/local/bin/dynamotd-linux-amd64\n",
	})
	require.NoError(t, i.install(testExecutable, false))
	assert.Contains(t, out.String(), "already shown on login, by /etc/pam.d/sshd")
	require.NoError(t, i.uninstall())
	assert.Equal(t, rockyPAM, allFiles(t, i)[sshdPAMFile])
}

func TestInstallWhenTheUsedBinaryIsMissing(t *testing.T) {
	old := "session optional pam_exec.so stdout /opt/dynamotd\n"
	files := map[string]string{"/etc/os-release": "ID=rocky\n", sshdPAMFile: rockyPAM + old, testExecutable: "x"}
	i, _ := testInstaller(t, files)
	assert.EqualError(t, i.install(testExecutable, false), "/etc/pam.d/sshd runs /opt/dynamotd, which doesn't exist or is not executable, "+
		"to replace it, run: /usr/local/bin/dynamotd uninstall && /usr/local/bin/dynamotd install")
	assert.Equal(t, files, allFiles(t, i))

	// the suggested fix works
	require.NoError(t, i.uninstall())
	require.NoError(t, i.install(testExecutable, false))
	after := allFiles(t, i)
	assert.Equal(t, rockyPAMWithDynamotd, after[sshdPAMFile])
	// also in the same second, without overwriting the first backup
	assert.Equal(t, rockyPAM+old, after[backupDir+"/etc_pam.d_sshd.20270101-120000"])
	assert.Equal(t, rockyPAM, after[backupDir+"/etc_pam.d_sshd.20270101-120000-2"])

	i, _ = testInstaller(t, map[string]string{updateMotdDir + "/99-motd": "/opt/dynamotd\n"})
	assert.ErrorContains(t, i.install(testExecutable, false), "please change it there to /usr/local/bin/dynamotd")
}

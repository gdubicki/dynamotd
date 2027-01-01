package plugins

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// from Debian 13 and Ubuntu 24.04
const aptSimulation = `Reading package lists...
Building dependency tree...
The following NEW packages will be installed:
  linux-image-6.8.0-51-generic
Inst libc6 [2.41-12] (2.41-12+deb13u6 Debian-Security:13/stable-security [arm64])
Inst linux-image-6.8.0-51-generic (6.8.0-51.52 Ubuntu:24.04/noble-security [arm64])
Inst bash [5.2.37-2+b5] (5.2.37-2+b10 Debian:13.8/stable [arm64])
Inst libgcc-s1 [14-20240412-0ubuntu1] (14.2.0-4ubuntu2~24.04.2 Ubuntu:24.04/noble-updates [arm64]) [libstdc++6:arm64 ]
Conf libc6 (2.41-12+deb13u6 Debian-Security:13/stable-security [arm64])
`

const aptPolicy = `libc6:
  Installed: 2.41-12
  Candidate: 2.41-12+deb13u6
  Version table:
     2.41-12+deb13u6 500
        500 http://deb.debian.org/debian-security trixie-security/main arm64 Packages
     2.41-12+deb13u5 500
        500 http://deb.debian.org/debian-security trixie-security/main arm64 Packages
 *** 2.41-12 100
        100 /var/lib/dpkg/status
bash:
  Installed: 5.2.37-2+b5
  Candidate: 5.2.37-2+b10
  Version table:
     5.2.37-2+b10 500
        500 http://deb.debian.org/debian trixie/main arm64 Packages
 *** 5.2.37-2+b5 500
        500 http://deb.debian.org/debian-security trixie-security/main arm64 Packages
        100 /var/lib/dpkg/status
libgcc-s1:
  Installed: 14-20240412-0ubuntu1
  Candidate: 14.2.0-4ubuntu2~24.04.2
  Version table:
     14.2.0-4ubuntu2~24.04.2 500
        500 http://ports.ubuntu.com/ubuntu-ports noble-updates/main arm64 Packages
     14.2.0-4ubuntu2~24.04.1 500
        500 http://ports.ubuntu.com/ubuntu-ports noble-security/main arm64 Packages
 *** 14-20240412-0ubuntu1 500
        500 http://ports.ubuntu.com/ubuntu-ports noble/main arm64 Packages
        100 /var/lib/dpkg/status
`

// from Rocky Linux 9, with a long name added
const dnfUpdates = `
curl-minimal.aarch64                    7.76.1-44.el9_9.1                 baseos
some-package-with-a-really-long-name-that-does-not-fit.noarch
                                        2.5.0-9.el9_9.11                  baseos
python3.12.aarch64                      3.12.1-1.el9                      appstream
Obsoleting Packages
new.noarch                              2.0-1.el9                         appstream
    old.noarch                          1.0-1.el9                         @appstream
`

// from Fedora 45
const dnf5Updates = `Upgrades
curl.aarch64          8.21.0-13.fc45    updates
dnf5.aarch64          5.4.10.0-1.fc45   updates

Obsoletes
new.noarch            2.0-1.fc45        updates
`

type commandResult struct {
	output   string
	exitCode int
}

// mockPackageManagerCommands mocks the commands, by their name and the last argument
func mockPackageManagerCommands(t *testing.T, results map[string]commandResult) {
	orig := runPackageManager
	t.Cleanup(func() { runPackageManager = orig })
	runPackageManager = func(_ context.Context, name string, args ...string) (string, int, error) {
		key := name + " " + args[len(args)-1]
		result, ok := results[key]
		require.True(t, ok, "unexpected command %s", key)
		return result.output, result.exitCode, nil
	}
}

func mockAptLists(t *testing.T, names ...string) {
	orig := aptListsDir
	t.Cleanup(func() { aptListsDir = orig })
	aptListsDir = t.TempDir()
	for _, name := range names {
		require.NoError(t, os.WriteFile(filepath.Join(aptListsDir, name), nil, 0o644))
	}
}

func TestParseAptUpgrades(t *testing.T) {
	assert.Equal(t, []string{"libc6", "bash", "libgcc-s1"}, parseAptUpgrades(aptSimulation))
}

func TestCountAptSecurityUpdates(t *testing.T) {
	// bash has only the installed version in the security repository
	assert.Equal(t, 2, countAptSecurityUpdates(aptPolicy))
	assert.Equal(t, 0, countAptSecurityUpdates(""))
}

func TestIsAptSecuritySource(t *testing.T) {
	for line, expected := range map[string]bool{
		"        500 http://archive.ubuntu.com/ubuntu noble-security/main amd64 Packages":           true,
		"        500 https://esm.ubuntu.com/infra/ubuntu noble-infra-security/main amd64 Packages":  true,
		"        500 http://security.debian.org/debian-security buster/updates/main amd64 Packages": true,
		"        500 http://security.ubuntu.com/ubuntu noble-updates/main amd64 Packages":           false,
		"        500 http://deb.debian.org/debian trixie-updates/main amd64 Packages":               false,
		"        100 /var/lib/dpkg/status":                                                          false,
	} {
		assert.Equal(t, expected, isAptSecuritySource(line), line)
	}
}

func TestCheckAptUpdates(t *testing.T) {
	mockAptLists(t, "deb.debian.org_debian_dists_trixie_InRelease", "deb.debian.org_debian_dists_trixie_main_binary-arm64_Packages.lz4")

	mockPackageManagerCommands(t, map[string]commandResult{
		"apt-get dist-upgrade": {aptSimulation, 0}, "apt-cache libgcc-s1": {aptPolicy, 0}})
	updates, err := checkAptUpdates(context.Background())
	require.NoError(t, err)
	assert.Equal(t, pendingUpdates{Total: 3, Security: 2}, updates)

	mockPackageManagerCommands(t, map[string]commandResult{"apt-get dist-upgrade": {"Reading package lists...\n", 0}})
	updates, err = checkAptUpdates(context.Background())
	require.NoError(t, err)
	assert.Equal(t, pendingUpdates{}, updates)

	mockPackageManagerCommands(t, map[string]commandResult{"apt-get dist-upgrade": {"", 100}})
	_, err = checkAptUpdates(context.Background())
	assert.EqualError(t, err, "apt-get failed with exit code 100")
}

func TestCheckAptUpdatesWithoutPackageLists(t *testing.T) {
	// as in the Debian container image
	mockAptLists(t, "deb.debian.org_debian_dists_trixie_InRelease")
	_, err := checkAptUpdates(context.Background())
	assert.ErrorIs(t, err, errNoPackageLists)
}

func TestParseDnfUpdates(t *testing.T) {
	assert.Equal(t, 3, parseDnfUpdates(dnfUpdates))
	assert.Equal(t, 2, parseDnfUpdates(dnf5Updates))
	assert.Equal(t, 0, parseDnfUpdates(""))
}

func TestCheckDnfUpdates(t *testing.T) {
	tests := []struct {
		name            string
		total, security commandResult
		expected        pendingUpdates
		expectedErr     string
	}{
		{"some security ones", commandResult{dnfUpdates, 100}, commandResult{dnf5Updates, 100}, pendingUpdates{3, 2}, ""},
		{"no security ones", commandResult{dnfUpdates, 100}, commandResult{"", 0}, pendingUpdates{3, 0}, ""},
		{"none", commandResult{"", 0}, commandResult{}, pendingUpdates{}, ""},
		{"no lists", commandResult{"Error: Cache-only enabled but no cache for 'baseos'\n", 1}, commandResult{}, pendingUpdates{}, errNoPackageLists.Error()},
		{"no lists, dnf5", commandResult{"Cache-only enabled but no cache for repository \"fedora\"\n", 1}, commandResult{}, pendingUpdates{}, errNoPackageLists.Error()},
		{"other error", commandResult{"Error: oops\n", 1}, commandResult{}, pendingUpdates{}, "dnf failed with exit code 1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockPackageManagerCommands(t, map[string]commandResult{"dnf check-update": tt.total, "dnf --security": tt.security})
			updates, err := checkDnfUpdates(context.Background())
			if tt.expectedErr != "" {
				assert.EqualError(t, err, tt.expectedErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.expected, updates)
		})
	}
}

func TestRunPackageManager(t *testing.T) {
	output, exitCode, err := runPackageManagerReal(context.Background(), "sh", "-c", "echo $LC_ALL; exit 100")
	require.NoError(t, err)
	assert.Equal(t, "C\n", output)
	assert.Equal(t, 100, exitCode)

	_, _, err = runPackageManagerReal(context.Background(), "no-such-command")
	assert.Error(t, err)
}

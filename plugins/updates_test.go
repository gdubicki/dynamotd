package plugins

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeUpdates struct {
	result     pendingUpdates
	err        error
	stateFile  string
	checkCount int
	rootDir    string
}

// mockUpdates mocks the package manager, and runs the check in this process
func mockUpdates(t *testing.T, result pendingUpdates, err error) *fakeUpdates {
	origManager, origStart, origDir, origShared, origNow := getPackageManager, startUpdatesCheck, updatesCacheDir, sharedUpdatesCacheDir, now
	t.Cleanup(func() {
		getPackageManager, startUpdatesCheck, updatesCacheDir, sharedUpdatesCacheDir, now = origManager, origStart, origDir, origShared, origNow
	})

	dir := t.TempDir()
	fake := &fakeUpdates{result: result, err: err, stateFile: filepath.Join(dir, "status"), rootDir: filepath.Join(dir, "root")}
	require.NoError(t, os.WriteFile(fake.stateFile, []byte("1"), 0o644))

	updatesCacheDir = func() (string, error) { return filepath.Join(dir, "cache"), nil }
	sharedUpdatesCacheDir = fake.rootDir
	getPackageManager = func() *packageManager {
		return &packageManager{
			refreshHint: "apt update",
			stateFiles:  func() []string { return []string{fake.stateFile} },
			check: func(context.Context) (pendingUpdates, error) {
				fake.checkCount++
				return fake.result, fake.err
			},
		}
	}
	startUpdatesCheck = func() (<-chan error, error) {
		done := make(chan error, 1)
		done <- refreshUpdates()
		return done, nil
	}
	return fake
}

func updatesText(settings updatesSettings) []string {
	return rowsText(Updates(context.Background(), settings))
}

func TestUpdates(t *testing.T) {
	tests := []struct {
		name     string
		result   pendingUpdates
		err      error
		settings updatesSettings
		expected []string
	}{
		{"none", pendingUpdates{}, nil, updatesSettings{Regular: true}, nil},
		{"only regular ones", pendingUpdates{Total: 12}, nil, updatesSettings{}, nil},
		{"only regular ones, enabled", pendingUpdates{Total: 12}, nil, updatesSettings{Regular: true}, []string{"Updates: 12 pending"}},
		{"one security", pendingUpdates{1, 1}, nil, updatesSettings{}, []string{"Updates: 1 security update pending"}},
		{"security and regular", pendingUpdates{32, 19}, nil, updatesSettings{}, []string{"Updates: 19 security updates pending (32 updates in total)"}},
		{"no lists", pendingUpdates{}, errNoPackageLists, updatesSettings{}, []string{"Updates: unknown - no package lists, run: apt update"}},
		{"failed", pendingUpdates{}, errors.New("apt-get failed with exit code 100"), updatesSettings{}, []string{"Updates: can't get: apt-get failed with exit code 100"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockUpdates(t, tt.result, tt.err)
			assert.Equal(t, tt.expected, updatesText(tt.settings))
		})
	}
}

func TestUpdatesWithoutPackageManager(t *testing.T) {
	mockUpdates(t, pendingUpdates{1, 1}, nil)
	getPackageManager = func() *packageManager { return nil }
	assert.Empty(t, updatesText(updatesSettings{}))
}

func TestUpdatesAreCheckedOnlyAfterAChange(t *testing.T) {
	fake := mockUpdates(t, pendingUpdates{5, 2}, nil)
	expected := []string{"Updates: 2 security updates pending (5 updates in total)"}
	assert.Equal(t, expected, updatesText(updatesSettings{}))
	assert.Equal(t, expected, updatesText(updatesSettings{}))
	assert.Equal(t, 1, fake.checkCount)

	// f.e. after installing the updates
	fake.result = pendingUpdates{}
	require.NoError(t, os.WriteFile(fake.stateFile, []byte("changed"), 0o644))
	assert.Empty(t, updatesText(updatesSettings{}))
	assert.Empty(t, updatesText(updatesSettings{}))
	assert.Equal(t, 2, fake.checkCount)

	now = func() time.Time { return time.Now().Add(updatesCacheTTL + time.Minute) }
	updatesText(updatesSettings{})
	assert.Equal(t, 3, fake.checkCount)
}

func TestUpdatesErrorsAreNotReused(t *testing.T) {
	fake := mockUpdates(t, pendingUpdates{}, errors.New("oops"))
	assert.Equal(t, []string{"Updates: can't get: oops"}, updatesText(updatesSettings{}))

	fake.result, fake.err = pendingUpdates{1, 1}, nil
	assert.Equal(t, []string{"Updates: 1 security update pending"}, updatesText(updatesSettings{}))
}

func TestUpdatesOtherUsersCanUseRootsResult(t *testing.T) {
	fake := mockUpdates(t, pendingUpdates{}, errNoPackageLists)
	require.NoError(t, os.Mkdir(fake.rootDir, 0o755))
	require.NoError(t, writeUpdatesCache(fake.rootDir, updatesCache{
		CheckedAt: now(), State: filesState([]string{fake.stateFile}), pendingUpdates: pendingUpdates{3, 3}}))

	assert.Equal(t, []string{"Updates: 3 security updates pending"}, updatesText(updatesSettings{}))
	assert.Equal(t, 0, fake.checkCount)

	info, err := os.Stat(filepath.Join(fake.rootDir, "updates.json"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o644), info.Mode().Perm())
}

func TestUpdatesSlowCheckDoesntBlock(t *testing.T) {
	mockUpdates(t, pendingUpdates{1, 1}, nil)
	startUpdatesCheck = func() (<-chan error, error) { return make(chan error), nil }

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	assert.Equal(t, []string{"Updates: still being checked, will be shown on the next login"}, rowsText(Updates(ctx, updatesSettings{})))
}

func TestUpdatesAreCheckedByOneProcessAtATime(t *testing.T) {
	fake := mockUpdates(t, pendingUpdates{1, 1}, nil)
	dir, err := updatesCacheDir()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(dir, 0o755))
	lock, err := os.Create(filepath.Join(dir, "updates.lock"))
	require.NoError(t, err)
	defer func() { _ = lock.Close() }()
	require.NoError(t, syscall.Flock(int(lock.Fd()), syscall.LOCK_EX))

	assert.Equal(t, updatesCheckRunningExitCode, RefreshUpdates())
	assert.Equal(t, 0, fake.checkCount)
	assert.Equal(t, []string{"Updates: still being checked, will be shown on the next login"}, updatesText(updatesSettings{}))
}

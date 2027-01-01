package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/gdubicki/dynamotd/dynamotd"
)

type updatesSettings struct {
	// whether to show the row also when none of the pending updates is a security one
	Regular bool `yaml:"regular"`
}

func init() {
	dynamotd.Register(updatesLabel, updatesSettings{}, Updates, "updates")
}

const updatesLabel = "Updates"

// RefreshUpdatesCommand is the command-line argument to run RefreshUpdates.
const RefreshUpdatesCommand = "refresh-updates"

// The result is reused until the installed packages or the package lists change, but no longer than this,
// as f.e. Ubuntu releases some updates gradually, so they can appear without any other change.
const updatesCacheTTL = 24 * time.Hour

// how long the check may take in the background
const updatesCheckTimeout = 2 * time.Minute

// errNoPackageLists means that the package manager has never downloaded the lists of the available packages
var errNoPackageLists = errors.New("no package lists")

// errUpdatesCheckRunning means that another process is already checking for the updates
var errUpdatesCheckRunning = errors.New("already being checked")

const updatesCheckRunningExitCode = 75

// packageManager checks for the pending updates using only the package lists that are already downloaded.
type packageManager struct {
	// how to download the package lists
	refreshHint string
	// files that change when the packages or the package lists change
	stateFiles func() []string
	check      func(ctx context.Context) (pendingUpdates, error)
}

type pendingUpdates struct {
	Total    int `json:"total"`
	Security int `json:"security"`
}

type updatesCache struct {
	CheckedAt time.Time `json:"checkedAt"`
	// State is the state of the files that the result depends on, from before the check
	State string `json:"state"`
	pendingUpdates
	NoLists bool   `json:"noLists,omitempty"`
	Error   string `json:"error,omitempty"`
}

// for mocking in tests
var getPackageManager = detectPackageManager
var startUpdatesCheck = startUpdatesCheckReal
var updatesCacheDir = defaultEOLCacheDir
var sharedUpdatesCacheDir = "/var/cache/dynamotd"

// Updates shows the number of the pending security updates, if there are any.
//
// As the package managers may need more time than we have here, they are run by a separate process,
// which isn't stopped when the time is out, so that at least the next login can show its result.
func Updates(ctx context.Context, settings updatesSettings) []dynamotd.Row {
	manager := getPackageManager()
	if manager == nil {
		return nil
	}

	state := filesState(manager.stateFiles())
	if cached, ok := readFreshUpdatesCache(state); ok {
		return updatesRows(cached, manager, settings)
	}

	startedAt := now()
	done, err := startUpdatesCheck()
	if err != nil {
		return []dynamotd.Row{dynamotd.ErrorRow(updatesLabel, err)}
	}
	select {
	case err = <-done:
	case <-ctx.Done():
		err = errUpdatesCheckRunning
	}
	if errors.Is(err, errUpdatesCheckRunning) {
		return []dynamotd.Row{updatesRow(dynamotd.ValueDescription("still being checked, will be shown on the next login"))}
	}
	if err != nil {
		return []dynamotd.Row{dynamotd.ErrorRow(updatesLabel, err)}
	}

	dir, err := updatesCacheDir()
	if err != nil {
		return []dynamotd.Row{dynamotd.ErrorRow(updatesLabel, err)}
	}
	cached, err := readUpdatesCache(dir)
	if err != nil || cached.CheckedAt.Before(startedAt) {
		return []dynamotd.Row{dynamotd.ErrorRow(updatesLabel, errors.New("no result of the check"))}
	}
	return updatesRows(cached, manager, settings)
}

func updatesRow(value ...dynamotd.ColorString) dynamotd.Row {
	return dynamotd.Row{Label: dynamotd.SingleColorLabel(updatesLabel), Value: dynamotd.ToColorText(value...)}
}

func updatesRows(result updatesCache, manager *packageManager, settings updatesSettings) []dynamotd.Row {
	switch {
	case result.NoLists:
		return []dynamotd.Row{updatesRow(dynamotd.ValueWarning("unknown"),
			dynamotd.ValueDescription(" - no package lists, run: "+manager.refreshHint))}
	case result.Error != "":
		return []dynamotd.Row{dynamotd.ErrorRow(updatesLabel, errors.New(result.Error))}
	case result.Security > 0:
		text := fmt.Sprintf("%d security updates", result.Security)
		if result.Security == 1 {
			text = "1 security update"
		}
		value := []dynamotd.ColorString{dynamotd.ValueWarning(text), dynamotd.ValueDescription(" pending")}
		if result.Total > result.Security {
			value = append(value, dynamotd.ValueDescription(" ("), dynamotd.ValueNeutral(fmt.Sprintf("%d", result.Total)),
				dynamotd.ValueDescription(" updates in total)"))
		}
		return []dynamotd.Row{updatesRow(value...)}
	case result.Total > 0 && settings.Regular:
		return []dynamotd.Row{updatesRow(dynamotd.ValueNeutral(fmt.Sprintf("%d", result.Total)), dynamotd.ValueDescription(" pending"))}
	default:
		return nil
	}
}

// startUpdatesCheckReal runs RefreshUpdates in a separate process, in its own session and not using our output,
// so that it neither blocks the login nor is stopped after it.
func startUpdatesCheckReal() (<-chan error, error) {
	executable, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(executable, RefreshUpdatesCommand)
	cmd.Dir = "/"
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	done := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			err = errors.New("the check failed, run: dynamotd " + RefreshUpdatesCommand)
			if exitErr.ExitCode() == updatesCheckRunningExitCode {
				err = errUpdatesCheckRunning
			}
		}
		done <- err
	}()
	return done, nil
}

// RefreshUpdates checks for the pending updates and caches the result. It returns the exit code.
func RefreshUpdates() int {
	err := refreshUpdates()
	if errors.Is(err, errUpdatesCheckRunning) {
		return updatesCheckRunningExitCode
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "dynamotd: can't check for updates: %s\n", err)
		return 1
	}
	return 0
}

func refreshUpdates() error {
	manager := getPackageManager()
	if manager == nil {
		return errors.New("no supported package manager")
	}
	// it's the least important thing to do on a server that has problems
	_ = syscall.Setpriority(syscall.PRIO_PROCESS, 0, 10)

	dir, err := updatesCacheDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(dir, "updates.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	// closing it releases the lock
	defer func() { _ = lock.Close() }()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errUpdatesCheckRunning
	}

	ctx, cancel := context.WithTimeout(context.Background(), updatesCheckTimeout)
	defer cancel()

	// if it changes during the check, then the result won't be reused
	result := updatesCache{State: filesState(manager.stateFiles())}
	result.pendingUpdates, err = manager.check(ctx)
	switch {
	case errors.Is(err, errNoPackageLists):
		result.NoLists = true
	case err != nil:
		result.Error = err.Error()
	}
	result.CheckedAt = now()
	return writeUpdatesCache(dir, result)
}

func readUpdatesCache(dir string) (updatesCache, error) {
	var cache updatesCache
	data, err := os.ReadFile(filepath.Join(dir, "updates.json"))
	if err != nil {
		return cache, err
	}
	err = json.Unmarshal(data, &cache)
	return cache, err
}

// readFreshUpdatesCache returns the cached result for the given state. Users other than root can use root's one,
// as they often can't check it themselves.
func readFreshUpdatesCache(state string) (updatesCache, bool) {
	dirs := []string{sharedUpdatesCacheDir}
	if dir, err := updatesCacheDir(); err == nil && dir != sharedUpdatesCacheDir {
		dirs = append(dirs, dir)
	}
	for _, dir := range dirs {
		cache, err := readUpdatesCache(dir)
		age := now().Sub(cache.CheckedAt)
		if err == nil && !cache.NoLists && cache.Error == "" && cache.State == state && age >= 0 && age < updatesCacheTTL {
			return cache, true
		}
	}
	return updatesCache{}, false
}

func writeUpdatesCache(dir string, cache updatesCache) error {
	data, err := json.Marshal(cache)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".updates-*.json")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(file.Name()) }()
	_, err = file.Write(data)
	if err == nil {
		err = file.Chmod(0o644)
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(file.Name(), filepath.Join(dir, "updates.json"))
}

// filesState returns a text that changes when any of the files does.
func filesState(paths []string) string {
	state := ""
	for _, path := range paths {
		if info, err := os.Stat(path); err == nil {
			state += fmt.Sprintf("%s %d %d\n", path, info.ModTime().UnixNano(), info.Size())
		}
	}
	return state
}

package plugins

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gdubicki/dynamotd/dynamotd"
	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const mebibyte = 1 << 20

func TestTopIOShownOnlyWhenWaitingForDisk(t *testing.T) {
	for name, tt := range map[string]struct {
		ioWait           float64
		samples          []ioSample
		incomplete       bool
		expected         string
		warnings, errors []string
	}{
		"not waiting": {ioWait: 9, samples: []ioSample{{pid: 1, name: "rsync", bytesPerSecond: 90 * mebibyte}}},
		"waiting": {ioWait: 10,
			samples:  []ioSample{{pid: 1, name: "rsync", bytesPerSecond: 90 * mebibyte}, {pid: 2, name: "nginx", bytesPerSecond: mebibyte}},
			expected: "rsync (1) 90 MiB/s, nginx (2) 1.0 MiB/s", warnings: []string{"rsync (1) 90 MiB/s"}},
		"waiting a lot, stuck process": {ioWait: 80,
			samples:  []ioSample{{pid: 1, name: "rsync", bytesPerSecond: 90 * mebibyte}, {pid: 3, name: "java"}},
			expected: "rsync (1) 90 MiB/s, java (3) waiting", errors: []string{"rsync (1) 90 MiB/s", "java (3) waiting"}},
		"not root": {ioWait: 80, incomplete: true,
			samples:  []ioSample{{pid: 1, name: "rsync", bytesPerSecond: 90 * mebibyte}},
			expected: "rsync (1) 90 MiB/s (without the processes of other users)"},
		"not root, no own processes": {ioWait: 80, incomplete: true,
			expected: "unknown - no access to the processes of other users"},
		"process already ended": {ioWait: 80},
	} {
		t.Run(name, func(t *testing.T) {
			// the load doesn't have to be high
			mockTopProcesses(t, 0.1, 50)
			mockCPUTimes(t, true, cpu.TimesStat{}, cpu.TimesStat{Iowait: tt.ioWait, Idle: 100 - tt.ioWait})
			sampleIO = func(context.Context, map[int32]ioReading) ([]ioSample, bool) { return tt.samples, tt.incomplete }

			rows := TopProcesses(context.Background(), defaultTopProcessesSettings)

			if tt.expected == "" {
				assert.Empty(t, rows)
				return
			}
			require.Equal(t, []string{"Top I/O"}, labels(rows))
			assert.Equal(t, tt.expected, rows[0].Value.String())
			assert.Equal(t, tt.warnings, colored(rows[0], dynamotd.ValueWarningColor))
			assert.Equal(t, tt.errors, colored(rows[0], dynamotd.ValueCriticalColor))
		})
	}
}

func TestTopProcessesWithUnknownLoad(t *testing.T) {
	mockTopProcesses(t, 0, 50)
	getLoadPerCore = func(context.Context) (float64, error) { return 0, errors.New("no load") }

	assert.Empty(t, TopProcesses(context.Background(), defaultTopProcessesSettings))
}

func TestTopIONotShownOnOtherSystems(t *testing.T) {
	mockTopProcesses(t, 0.1, 50)
	mockCPUTimes(t, false, cpu.TimesStat{}, cpu.TimesStat{Iowait: 80, Idle: 20})
	sampleIO = func(context.Context, map[int32]ioReading) ([]ioSample, bool) {
		t.Error("should not be called")
		return nil, false
	}

	assert.Equal(t, []string{"Top CPU", "Top RAM"}, labels(TopProcesses(context.Background(), alwaysShownSettings())))
}

// fakeProcess creates the files of a process in the mocked /proc. The states are of its threads, starting with the main one.
func fakeProcess(t *testing.T, pid, parent int, flags uint, bytes int, states ...string) {
	dir := filepath.Join(procPath, fmt.Sprint(pid))
	stat := func(id int, state string) []byte {
		return []byte(fmt.Sprintf("%d (my (odd) name) %s %d 1 1 0 -1 %d 0 0", id, state, parent, flags))
	}
	write := func(path string, content []byte) {
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, content, 0o600))
	}
	write(filepath.Join(dir, "stat"), stat(pid, states[0]))
	for i, state := range states {
		write(filepath.Join(dir, "task", fmt.Sprint(pid+i), "stat"), stat(pid+i, state))
	}
	write(filepath.Join(dir, "io"), []byte(fmt.Sprintf("rchar: 999999999\nwchar: 999999999\nread_bytes: %d\nwrite_bytes: %d\ncancelled_write_bytes: 5\n", bytes, bytes)))
}

func TestSampleIO(t *testing.T) {
	origPath, origName, origNow := procPath, getProcessName, now
	t.Cleanup(func() { procPath, getProcessName, now = origPath, origName, origNow })
	// not the real one, as on a slow machine creating the files below takes long enough to change the results
	currentTime := time.Date(2026, 10, 27, 22, 30, 0, 0, time.UTC)
	now = func() time.Time { return currentTime }
	procPath = t.TempDir()
	getProcessName = func(_ context.Context, pid int32) (string, error) { return fmt.Sprintf("process%d", pid), nil }
	require.NoError(t, os.MkdirAll(filepath.Join(procPath, "sys"), 0o755))

	own := os.Getpid()
	create := func(bytes int) {
		fakeProcess(t, 1000010, 1, 0, 1000, "S")
		fakeProcess(t, 1000020, 1, 0, 1000+bytes, "S")
		fakeProcess(t, 1000030, 1, 0, 1000+10*bytes, "D")
		fakeProcess(t, 1000040, 1, 0, 1000, "D")
		fakeProcess(t, 1000050, 1, 0, 1000, "S", "S", "D")
		// a kernel thread
		fakeProcess(t, 1000060, 2, 0x00200000|0x40, 0, "D")
		// dynamotd and a command it runs
		fakeProcess(t, own, 1, 0, 1000+100*bytes, "D")
		fakeProcess(t, 1000070, own, 0, 1000+100*bytes, "D")
	}
	create(0)
	before, incomplete := readIO()
	require.False(t, incomplete)
	require.Len(t, before, 8)
	currentTime = currentTime.Add(time.Second)
	create(mebibyte)
	// started in the meantime, so it's not known when it has read that
	fakeProcess(t, 1000080, 1, 0, mebibyte, "S")

	samples, incomplete := sampleIO(context.Background(), before)

	assert.False(t, incomplete)
	var names []string
	for _, sample := range samples {
		names = append(names, sample.name)
	}
	require.Equal(t, []string{"process1000030", "process1000020", "process1000040", "process1000050"}, names)
	assert.InDelta(t, 20*mebibyte, samples[0].bytesPerSecond, 1)
	assert.InDelta(t, 2*mebibyte, samples[1].bytesPerSecond, 1)
	assert.Zero(t, samples[2].bytesPerSecond)
	assert.Zero(t, samples[3].bytesPerSecond)
}

func TestInheritedBytes(t *testing.T) {
	before := map[int32]ioReading{
		1:  {bytes: 5, parent: 0},
		10: {bytes: 100, parent: 1},
		// ended
		20: {bytes: 1000, parent: 10},
		// ended, and its parent too
		30: {bytes: 3000, parent: 20},
		// still running
		40: {bytes: 7000, parent: 10},
		// ended, a loop
		50: {bytes: 1, parent: 51},
		51: {bytes: 1, parent: 50},
	}
	after := map[int32]ioReading{1: {}, 10: {}, 40: {}}

	inherited := inheritedBytes(before, after)

	assert.Equal(t, uint64(4000), inherited[10])
	assert.Zero(t, inherited[1])
	assert.Zero(t, inherited[40])
}

func TestReadIOWithoutAccess(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root has access to everything")
	}
	origPath := procPath
	t.Cleanup(func() { procPath = origPath })
	procPath = t.TempDir()
	fakeProcess(t, 10, 1, 0, 1000, "S")
	fakeProcess(t, 20, 1, 0, 1000, "S")
	require.NoError(t, os.Chmod(filepath.Join(procPath, "20", "io"), 0))

	readings, incomplete := readIO()

	assert.True(t, incomplete)
	assert.Len(t, readings, 1)
}

func TestParseProcessStatInvalid(t *testing.T) {
	for _, content := range []string{"", "1 (java", "1 (java) S 1", "1 (java) S x 1 1 0 -1 0 0", "1 (java) S 1 1 1 0 -1 x 0"} {
		_, ok := parseProcessStat(content)
		assert.False(t, ok, content)
	}
}

func TestParseProcessIOInvalid(t *testing.T) {
	for _, content := range []string{"", "rchar: 5\n", "read_bytes: x\n"} {
		_, ok := parseProcessIO(content)
		assert.False(t, ok, content)
	}
}

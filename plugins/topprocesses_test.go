package plugins

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/fatih/color"
	"github.com/gdubicki/dynamotd/dynamotd"
	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/mem"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mockTopProcesses mocks a server with 4 cores, 16 GiB of RAM and no swap
func mockTopProcesses(t *testing.T, loadPerCore, memoryUsedPercent float64) *bool {
	origLoad, origSample, origCPUs, origSwapped := getLoadPerCore, sampleProcesses, getCPUCount, getSwapped
	origMemory, origSwap, origIO := getVirtualMemory, getSwap, sampleIO
	t.Cleanup(func() {
		getLoadPerCore, sampleProcesses, getCPUCount, getSwapped = origLoad, origSample, origCPUs, origSwapped
		getVirtualMemory, getSwap, sampleIO = origMemory, origSwap, origIO
	})
	getCPUCount = func() int { return 4 }
	getSwapped = func(int32) uint64 { return 0 }
	getSwap = func(context.Context) (*mem.SwapMemoryStat, error) { return &mem.SwapMemoryStat{}, nil }
	mockFreeMemory(uint64((100 - memoryUsedPercent) / 100 * (16 << 30)))
	mockCPUTimes(t, true, cpu.TimesStat{}, cpu.TimesStat{Idle: 100})
	sampleIO = func(context.Context, map[int32]ioReading) ([]ioSample, bool) { return nil, false }

	measuredCPU := new(bool)
	getLoadPerCore = func(context.Context) (float64, error) { return loadPerCore, nil }
	sampleProcesses = func(_ context.Context, measureCPU bool) ([]processSample, error) {
		*measuredCPU = measureCPU
		return []processSample{
			{pid: 1, name: "init", cpuPercent: 0, rss: 10 << 20},
			{pid: 100, name: "java", cpuPercent: 180, rss: 4 << 30},
			{pid: 200, name: "postgres", cpuPercent: 25, rss: 6 << 30},
			{pid: 300, name: "nginx", cpuPercent: 5, rss: 50 << 20},
		}, nil
	}
	return measuredCPU
}

func alwaysShownSettings() topProcessesSettings {
	settings := defaultTopProcessesSettings
	settings.Always = true
	return settings
}

func TestTopProcessesNotShownWhenAllIsWell(t *testing.T) {
	mockTopProcesses(t, 0.5, 50)
	assert.Empty(t, TopProcesses(context.Background(), defaultTopProcessesSettings))
}

func TestTopProcessesHighLoad(t *testing.T) {
	measuredCPU := mockTopProcesses(t, 1.5, 50)
	mockCPUTimes(t, true, cpu.TimesStat{}, cpu.TimesStat{User: 90, Idle: 10})

	rows := TopProcesses(context.Background(), defaultTopProcessesSettings)

	require.Len(t, rows, 1)
	assert.True(t, *measuredCPU)
	assert.Equal(t, "Top CPU", rows[0].Label.String())
	assert.Equal(t, "java (100) 180%, postgres (200) 25%, nginx (300) 5% (of 400%)", rows[0].Value.String())
}

func TestTopProcessesNotShownWhenTheLoadIsNotCausedByCPU(t *testing.T) {
	mockTopProcesses(t, 1.5, 50)
	mockCPUTimes(t, true, cpu.TimesStat{}, cpu.TimesStat{User: 30, Iowait: 70})

	assert.Empty(t, TopProcesses(context.Background(), defaultTopProcessesSettings))
}

func TestTopProcessesCloseToOOMBelowTheMemoryThreshold(t *testing.T) {
	// 85% of RAM is used, but also all the swap, mostly by java
	mockTopProcesses(t, 0.1, 85)
	getSwap = func(context.Context) (*mem.SwapMemoryStat, error) {
		return &mem.SwapMemoryStat{Total: 32 << 30, Used: 32 << 30}, nil
	}
	getSwapped = func(pid int32) uint64 {
		if pid == 100 {
			return 31 << 30
		}
		return 0
	}

	rows := TopProcesses(context.Background(), defaultTopProcessesSettings)

	require.Equal(t, []string{"Top RAM"}, labels(rows))
	assert.Equal(t, []string{"java (100) 4 GiB"}, colored(rows[0], dynamotd.ValueWarningColor))
}

func TestTopProcessesHighMemory(t *testing.T) {
	measuredCPU := mockTopProcesses(t, 0.1, 95)

	settings := defaultTopProcessesSettings
	settings.Count = 2
	rows := TopProcesses(context.Background(), settings)

	require.Len(t, rows, 1)
	// no need to wait for measuring the CPU usage
	assert.False(t, *measuredCPU)
	assert.Equal(t, "Top RAM", rows[0].Label.String())
	assert.Equal(t, "postgres (200) 6 GiB, java (100) 4 GiB", rows[0].Value.String())
}

// colored returns the parts of the row with the given color
func colored(row dynamotd.Row, color color.Attribute) []string {
	var texts []string
	for _, part := range row.Value.Parts() {
		if part.Color == color {
			texts = append(texts, part.Text)
		}
	}
	return texts
}

func TestTopProcessesAlwaysShown(t *testing.T) {
	mockTopProcesses(t, 0.5, 50)

	rows := TopProcesses(context.Background(), alwaysShownSettings())

	require.Equal(t, []string{"Top CPU", "Top I/O", "Top RAM"}, labels(rows))
	for _, row := range rows {
		assert.Empty(t, colored(row, dynamotd.ValueWarningColor))
		assert.Empty(t, colored(row, dynamotd.ValueCriticalColor))
	}
}

func mockFreeMemory(available uint64) {
	getVirtualMemory = func(context.Context) (*mem.VirtualMemoryStat, error) {
		return &mem.VirtualMemoryStat{Total: 16 << 30, Available: available}, nil
	}
}

func TestTopCPUColors(t *testing.T) {
	// java uses 45% of the 4 cores, postgres only 6%
	for name, tt := range map[string]struct {
		load             float64
		times            cpu.TimesStat
		warnings, errors []string
	}{
		"not busy":                 {1.5, cpu.TimesStat{User: 70, System: 14, Idle: 16}, nil, nil},
		"waiting for disk":         {1.5, cpu.TimesStat{User: 50, Iowait: 50}, nil, nil},
		"busy":                     {1.5, cpu.TimesStat{User: 70, System: 15, Idle: 15}, []string{"java (100) 180%"}, nil},
		"very busy":                {1.5, cpu.TimesStat{User: 80, System: 15, Idle: 5}, nil, []string{"java (100) 180%"}},
		"busy with what was given": {1.5, cpu.TimesStat{User: 60, Steal: 40}, nil, []string{"java (100) 180%"}},
		"only a short spike":       {0.5, cpu.TimesStat{User: 100}, nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			mockTopProcesses(t, tt.load, 50)
			mockCPUTimes(t, true, cpu.TimesStat{}, tt.times)

			rows := TopProcesses(context.Background(), alwaysShownSettings())

			require.Len(t, rows, 3)
			assert.Equal(t, tt.warnings, colored(rows[0], dynamotd.ValueWarningColor))
			assert.Equal(t, tt.errors, colored(rows[0], dynamotd.ValueCriticalColor))
		})
	}
}

func TestTopRAMColors(t *testing.T) {
	const mib = 1 << 20
	for name, tt := range map[string]struct {
		free, freeSwap, javaSwapped uint64
		warnings, errors            []string
	}{
		"enough memory":       {free: 1024 * mib},
		"close to OOM":        {free: 450 * mib, warnings: []string{"postgres (200) 6 GiB", "java (100) 4 GiB"}},
		"very close to OOM":   {free: 250 * mib, warnings: []string{"java (100) 4 GiB"}, errors: []string{"postgres (200) 6 GiB"}},
		"enough swap":         {free: 250 * mib, freeSwap: 1024 * mib},
		"java mostly in swap": {free: 250 * mib, javaSwapped: 9 << 30, errors: []string{"postgres (200) 6 GiB", "java (100) 4 GiB"}},
	} {
		t.Run(name, func(t *testing.T) {
			mockTopProcesses(t, 0.1, 50)
			mockFreeMemory(tt.free)
			getSwap = func(context.Context) (*mem.SwapMemoryStat, error) {
				return &mem.SwapMemoryStat{Total: 2048 * mib, Used: 2048*mib - tt.freeSwap}, nil
			}
			getSwapped = func(pid int32) uint64 {
				if pid == 100 {
					return tt.javaSwapped
				}
				return 0
			}

			rows := TopProcesses(context.Background(), alwaysShownSettings())

			require.Len(t, rows, 3)
			assert.Equal(t, "postgres (200) 6 GiB, java (100) 4 GiB, nginx (300) 50 MiB", rows[2].Value.String())
			assert.Equal(t, tt.warnings, colored(rows[2], dynamotd.ValueWarningColor))
			assert.Equal(t, tt.errors, colored(rows[2], dynamotd.ValueCriticalColor))
		})
	}
}

func TestParseSwapped(t *testing.T) {
	assert.Equal(t, uint64(1024*1024), parseSwapped("Name:\tjava\nVmSwap:\t    1024 kB\nThreads:\t1\n"))
	// f.e. the kernel threads
	assert.Zero(t, parseSwapped("Name:\tkthreadd\n"))
}

func TestOOMPercent(t *testing.T) {
	assert.Zero(t, oomPercent(0, 0))
	assert.InDelta(t, 75, oomPercent(12<<30, 4<<30), 0.01)
}

func TestTopProcessesIdle(t *testing.T) {
	mockTopProcesses(t, 0, 10)
	sampleProcesses = func(context.Context, bool) ([]processSample, error) {
		return []processSample{{pid: 1, name: "init", cpuPercent: 0.4, rss: 10 << 20}}, nil
	}

	rows := TopProcesses(context.Background(), alwaysShownSettings())

	require.Len(t, rows, 3)
	assert.Equal(t, "all idle", rows[0].Value.String())
	assert.Equal(t, "init (1) 10 MiB", rows[2].Value.String())
}

func TestSampleProcessesWithoutOwnOnes(t *testing.T) {
	command := exec.Command("sleep", "10")
	require.NoError(t, command.Start())
	t.Cleanup(func() {
		_ = command.Process.Kill()
		_ = command.Wait()
	})

	samples, err := sampleProcesses(context.Background(), false)

	require.NoError(t, err)
	require.NotEmpty(t, samples)
	for _, sample := range samples {
		assert.NotContains(t, []int{os.Getpid(), command.Process.Pid}, int(sample.pid), sample.name)
	}
}

func TestTopProcessesSettingsValidation(t *testing.T) {
	assert.NoError(t, defaultTopProcessesSettings.Validate())
	assert.ErrorContains(t, topProcessesSettings{Count: 0}.Validate(), "count must be at least 1")
	assert.ErrorContains(t, topProcessesSettings{Count: 3, CPU: dynamotd.Thresholds{Warning: 2, Critical: 1}}.Validate(), "cpu: warning")
	assert.ErrorContains(t, topProcessesSettings{Count: 3, IO: dynamotd.Thresholds{Warning: 2, Critical: 1}}.Validate(), "io: warning")
	assert.ErrorContains(t, topProcessesSettings{Count: 3, OOM: dynamotd.Thresholds{Warning: 2, Critical: 1}}.Validate(), "oom: warning")
}

func TestCPUPercentBetween(t *testing.T) {
	start := time.Now()
	before := cpuReading{cpuTime: 10, at: start}

	assert.InDelta(t, 100, cpuPercentBetween(before, cpuReading{cpuTime: 10.36, at: start.Add(360 * time.Millisecond)}), 0.01)
	assert.InDelta(t, 200, cpuPercentBetween(before, cpuReading{cpuTime: 10.5, at: start.Add(250 * time.Millisecond)}), 0.01)
	assert.Zero(t, cpuPercentBetween(before, before))
}

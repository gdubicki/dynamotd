package plugins

import (
	"context"
	"testing"
	"time"

	"github.com/fatih/color"
	"github.com/gdubicki/dynamotd/dynamotd"
	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func mockCPUTimes(t *testing.T, linux bool, before, after cpu.TimesStat) {
	origSample, origShow := sampleCPUTimes, showIOWaitAndSteal
	t.Cleanup(func() { sampleCPUTimes, showIOWaitAndSteal = origSample, origShow })

	showIOWaitAndSteal = linux
	sampleCPUTimes = func(context.Context) (cpu.TimesStat, cpu.TimesStat, error) { return before, after, nil }
}

func TestCPUUsageLinux(t *testing.T) {
	before := cpu.TimesStat{User: 100, Nice: 10, System: 50, Irq: 1, Softirq: 1, Iowait: 20, Steal: 5, Idle: 1000}
	// +15 user, +5 system, +30 iowait, +6 steal, +44 idle = 100
	after := cpu.TimesStat{User: 110, Nice: 15, System: 53, Irq: 2, Softirq: 2, Iowait: 50, Steal: 11, Idle: 1044}
	mockCPUTimes(t, true, before, after)

	rows := CPUUsage(context.Background(), defaultCPUUsageSettings)

	require.Len(t, rows, 1)
	assert.Equal(t, "20% busy (15% user, 5% kernel), 30% waiting for disk, 6% stolen by hypervisor", rows[0].Value.String())
	parts := rows[0].Value.Parts()
	assert.Equal(t, dynamotd.ValueCriticalColor, parts[7].Color, "waiting for disk")
	assert.Equal(t, dynamotd.ValueWarningColor, parts[10].Color, "stolen by hypervisor")
}

func TestCPUUsageLinuxLowIOWaitAndSteal(t *testing.T) {
	// 4% iowait and 1% steal are below the show thresholds
	mockCPUTimes(t, true, cpu.TimesStat{}, cpu.TimesStat{User: 30, System: 10, Iowait: 4, Steal: 1, Idle: 55})

	rows := CPUUsage(context.Background(), defaultCPUUsageSettings)

	require.Len(t, rows, 1)
	assert.Equal(t, "40% busy (30% user, 10% kernel)", rows[0].Value.String())
}

func TestCPUUsageLinuxOnlyStealShown(t *testing.T) {
	mockCPUTimes(t, true, cpu.TimesStat{}, cpu.TimesStat{User: 30, System: 10, Iowait: 1, Steal: 3, Idle: 56})

	rows := CPUUsage(context.Background(), defaultCPUUsageSettings)

	require.Len(t, rows, 1)
	assert.Equal(t, "40% busy (30% user, 10% kernel), 3% stolen by hypervisor", rows[0].Value.String())
	assert.Equal(t, dynamotd.ValueOkColor, rows[0].Value.Parts()[7].Color)
}

func TestCPUUsageMacOS(t *testing.T) {
	mockCPUTimes(t, false, cpu.TimesStat{}, cpu.TimesStat{User: 30, System: 10, Idle: 60})

	rows := CPUUsage(context.Background(), defaultCPUUsageSettings)

	require.Len(t, rows, 1)
	assert.Equal(t, "40% busy (30% user, 10% kernel)", rows[0].Value.String())
}

func TestCPUUsageWithoutOwnCPUTime(t *testing.T) {
	// dynamotd used 12 of 20 user, and 3 of 10 system
	before := withoutOwnCPUTime(cpu.TimesStat{User: 100, System: 50, Idle: 1000}, cpu.TimesStat{User: 1, System: 1})
	after := withoutOwnCPUTime(cpu.TimesStat{User: 120, System: 60, Idle: 1070}, cpu.TimesStat{User: 13, System: 4})
	mockCPUTimes(t, true, before, after)

	rows := CPUUsage(context.Background(), defaultCPUUsageSettings)

	require.Len(t, rows, 1)
	assert.Equal(t, "15% busy (8% user, 7% kernel)", rows[0].Value.String())
}

func TestCPUUsageOwnCPUTimeHigherThanTotal(t *testing.T) {
	// the system's CPU times are less precise, so they may not include all of dynamotd's own one yet
	after := withoutOwnCPUTime(cpu.TimesStat{User: 2, System: 1, Idle: 97}, cpu.TimesStat{User: 2.5, System: 1.5})
	mockCPUTimes(t, true, cpu.TimesStat{}, after)

	rows := CPUUsage(context.Background(), defaultCPUUsageSettings)

	require.Len(t, rows, 1)
	assert.Equal(t, "0% busy (0% user, 0% kernel)", rows[0].Value.String())
}

func TestOwnCPUTime(t *testing.T) {
	before, err := ownCPUTime()
	require.NoError(t, err)

	for start := time.Now(); time.Since(start) < 50*time.Millisecond; {
		// keep the CPU busy
	}

	after, err := ownCPUTime()
	require.NoError(t, err)
	assert.Greater(t, after.User+after.System, before.User+before.System)
}

func TestCPUUsageBusyColor(t *testing.T) {
	origLoad := getLoadPerCore
	t.Cleanup(func() { getLoadPerCore = origLoad })

	for _, tt := range []struct {
		load     float64
		busy     float64
		expected color.Attribute
	}{
		{1, 84, dynamotd.ValueNeutralColor},
		{1, 85, dynamotd.ValueWarningColor},
		{1, 95, dynamotd.ValueCriticalColor},
		// just a short spike
		{0.5, 100, dynamotd.ValueNeutralColor},
	} {
		getLoadPerCore = func(context.Context) (float64, error) { return tt.load, nil }
		mockCPUTimes(t, true, cpu.TimesStat{}, cpu.TimesStat{User: tt.busy, Idle: 100 - tt.busy})

		rows := CPUUsage(context.Background(), defaultCPUUsageSettings)

		require.Len(t, rows, 1)
		assert.Equal(t, tt.expected, rows[0].Value.Parts()[0].Color, "%v", tt)
	}
}

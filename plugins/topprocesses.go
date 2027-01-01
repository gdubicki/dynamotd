package plugins

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Tonyfilla/go-humanize"
	"github.com/fatih/color"
	"github.com/gdubicki/dynamotd/dynamotd"
	"github.com/shirou/gopsutil/v4/load"
	"github.com/shirou/gopsutil/v4/process"
)

type topProcessesSettings struct {
	// show the top processes even if there is no problem with the CPU or memory
	Always bool `yaml:"always"`
	// the load is high when the 1 minute load average per CPU core reaches this
	Load float64 `yaml:"load"`
	// thresholds for how busy all the CPU cores together are, in %, used only when the load is high
	CPU dynamotd.Thresholds `yaml:"cpu"`
	// thresholds for the time all the CPU cores together spent waiting for the disk, in %
	IO dynamotd.Thresholds `yaml:"io"`
	// the memory usage is high when the RAM usage of the whole system reaches this, in %
	Memory float64 `yaml:"memory"`
	// thresholds for how close a process is to running out of memory, in % of the most it could use
	OOM dynamotd.Thresholds `yaml:"oom"`
	// how many processes to show
	Count int `yaml:"count"`
}

func (settings topProcessesSettings) Validate() error {
	if settings.Count < 1 {
		return fmt.Errorf("count must be at least 1")
	}
	if err := settings.CPU.Validate(); err != nil {
		return fmt.Errorf("cpu: %w", err)
	}
	if err := settings.IO.Validate(); err != nil {
		return fmt.Errorf("io: %w", err)
	}
	if err := settings.OOM.Validate(); err != nil {
		return fmt.Errorf("oom: %w", err)
	}
	return nil
}

func init() {
	dynamotd.Register(topProcessesLabel, defaultTopProcessesSettings, TopProcesses, "topprocesses")
}

var defaultTopProcessesSettings = topProcessesSettings{
	Load:   highLoadPerCore,
	CPU:    defaultCPUBusyThresholds,
	IO:     defaultIOWaitThresholds,
	Memory: 90,
	OOM:    dynamotd.Thresholds{Warning: 90, Critical: 95},
	Count:  3,
}

const topProcessesLabel = "Top processes"

// a process using at least this much of all the CPU cores, in %, is likely the cause of them being busy
const cpuCulpritShare = 25

// how long to measure the CPU usage of the processes for
const cpuSamplingTime = 250 * time.Millisecond

type processSample struct {
	pid        int32
	name       string
	cpuPercent float64
	rss        uint64
}

// cpuReading is the CPU time used by a process since its start, in seconds, and when it was read.
type cpuReading struct {
	cpuTime float64
	at      time.Time
}

// cpuPercentBetween returns the CPU usage like in top - it's the % of a single CPU core, so it can be more than 100%.
func cpuPercentBetween(before, after cpuReading) float64 {
	elapsed := after.at.Sub(before.at).Seconds()
	if elapsed <= 0 {
		return 0
	}
	return (after.cpuTime - before.cpuTime) / elapsed * 100
}

// for mocking in tests
var getLoadPerCore = func(ctx context.Context) (float64, error) {
	avg, err := load.AvgWithContext(ctx)
	if err != nil {
		return 0, err
	}
	return avg.Load1 / float64(runtime.NumCPU()), nil
}

var getCPUCount = runtime.NumCPU

// getSwapped returns how much of the process's memory is in swap
var getSwapped = func(pid int32) uint64 {
	// it's available only on Linux
	status, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		return 0
	}
	return parseSwapped(string(status))
}

// parseSwapped parses the line of /proc/<pid>/status like "VmSwap:	    1024 kB"
func parseSwapped(status string) uint64 {
	for _, line := range strings.Split(status, "\n") {
		if value, found := strings.CutPrefix(line, "VmSwap:"); found {
			kib, err := strconv.ParseUint(strings.TrimSpace(strings.TrimSuffix(value, "kB")), 10, 64)
			if err != nil {
				return 0
			}
			return kib * 1024
		}
	}
	return 0
}

// oomPercent returns how close a process is to running out of memory - how much it uses,
// in % of the most it could use if it took also all the memory and swap that is still free.
func oomPercent(used, free uint64) float64 {
	if used == 0 {
		return 0
	}
	return float64(used) / float64(used+free) * 100
}

var sampleProcesses = func(ctx context.Context, measureCPU bool) ([]processSample, error) {
	processes, err := process.ProcessesWithContext(ctx)
	if err != nil {
		return nil, err
	}

	// each reading has its own time, as on a slow CPU reading all the processes takes long enough
	// to make the CPU usage of the ones read last too high
	readCPU := func(p *process.Process) (cpuReading, bool) {
		times, err := p.TimesWithContext(ctx)
		if err != nil {
			return cpuReading{}, false
		}
		return cpuReading{cpuTime: times.User + times.System, at: time.Now()}, true
	}

	readingsBefore := map[int32]cpuReading{}
	if measureCPU {
		for _, p := range processes {
			if reading, ok := readCPU(p); ok {
				readingsBefore[p.Pid] = reading
			}
		}
		select {
		case <-time.After(cpuSamplingTime):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}

	var samples []processSample
	ownPid := int32(os.Getpid())
	for _, p := range processes {
		// skip dynamotd and the commands it runs, as they are not there normally
		if p.Pid == ownPid {
			continue
		}
		if parent, err := p.PpidWithContext(ctx); err == nil && parent == ownPid {
			continue
		}
		// the processes may have ended in the meantime, or we may not have access to them
		memoryInfo, err := p.MemoryInfoWithContext(ctx)
		if err != nil {
			continue
		}
		name, err := p.NameWithContext(ctx)
		if err != nil {
			continue
		}
		sample := processSample{pid: p.Pid, name: name, rss: memoryInfo.RSS}
		if before, ok := readingsBefore[p.Pid]; ok {
			if after, ok := readCPU(p); ok {
				sample.cpuPercent = cpuPercentBetween(before, after)
			}
		}
		samples = append(samples, sample)
	}
	return samples, nil
}

// TopProcesses shows the processes using the most CPU when all the cores are busy, and the most memory when
// its usage is high. On Linux it shows also the ones using the disks the most when much time is spent waiting
// for them. The ones that are likely the cause
// of all the CPU cores being busy, and the ones that are close to running out of memory, are shown as warnings
// or critical.
func TopProcesses(ctx context.Context, settings topProcessesSettings) []dynamotd.Row {
	loadPerCore, err := getLoadPerCore(ctx)
	highLoad := err == nil && loadPerCore >= settings.Load

	var free uint64
	highMemory := false
	memory, memoryErr := getVirtualMemory(ctx)
	if memoryErr == nil {
		free = memory.Available
		total := memory.Total
		if swap, err := getSwap(ctx); err == nil && swap.Total >= swap.Used {
			free += swap.Total - swap.Used
			total += swap.Total
		}
		// the same as in the memory row
		highMemory = float64(memory.Total-memory.Available)/float64(memory.Total)*100 >= settings.Memory ||
			// no process can be close to running out of memory if all of them together are not
			oomPercent(total-free, free) >= settings.OOM.Warning
	}

	// if the load is high, then it's not known yet if it's because of the CPU
	measureCPU, showMemory := settings.Always || highLoad, settings.Always || highMemory
	// it's not known yet if there are problems with the disks either, as they don't have to make the load high
	measureIO := showIOWaitAndSteal
	if !measureCPU && !measureIO && !showMemory {
		return nil
	}

	// measured at the same time as the usage of the processes
	type measurement struct {
		busyColor color.Attribute
		ioRow     []dynamotd.Row
	}
	measured := make(chan measurement, 1)
	go func() {
		result := measurement{busyColor: dynamotd.ValueNeutralColor}
		defer func() { measured <- result }()
		if !highLoad && !measureIO {
			return
		}
		var ioBefore map[int32]ioReading
		if measureIO {
			ioBefore, _ = readIO()
		}
		shares, err := measureCPUShares(ctx)
		if err != nil {
			return
		}
		if highLoad {
			result.busyColor = shares.busyColor(settings.CPU)
		}
		if measureIO {
			result.ioRow = topIO(ctx, settings, ioBefore, shares.ioWait)
		}
	}()

	var samples []processSample
	if measureCPU || showMemory {
		samples, err = sampleProcesses(ctx, measureCPU)
		if err != nil {
			return []dynamotd.Row{dynamotd.ErrorRow(topProcessesLabel, fmt.Errorf("error getting processes: %w", err))}
		}
	}

	var rows []dynamotd.Row
	// the load can be high also because of waiting for the disk, and then the top processes by CPU usage
	// have nothing to do with it
	current := <-measured
	if culpritColor := current.busyColor; settings.Always || culpritColor != dynamotd.ValueNeutralColor {
		usageColor := func(s processSample) color.Attribute {
			if s.cpuPercent/float64(getCPUCount()) >= cpuCulpritShare {
				return culpritColor
			}
			return dynamotd.ValueNeutralColor
		}
		// the ones shown as "0%" are not interesting
		active := slices.DeleteFunc(slices.Clone(samples), func(s processSample) bool { return s.cpuPercent < 0.5 })
		cpuRow := topProcessesRow("Top CPU", active, settings.Count, usageColor,
			func(s processSample) float64 { return s.cpuPercent },
			func(s processSample) string { return fmt.Sprintf("%.0f%%", s.cpuPercent) })
		if len(active) > 0 {
			// otherwise it's not clear how much f.e. 312% is, as the CPU usage row shows the % of all the cores
			total := dynamotd.ValueDescription(fmt.Sprintf(" (of %d%%)", getCPUCount()*100))
			cpuRow.Value = dynamotd.ToColorText(append(cpuRow.Value.Parts(), total)...)
		}
		rows = append(rows, cpuRow)
	}
	rows = append(rows, current.ioRow...)
	if showMemory {
		usageColor := func(s processSample) color.Attribute {
			if memoryErr != nil {
				return dynamotd.ValueNeutralColor
			}
			if percent := oomPercent(s.rss+getSwapped(s.pid), free); percent >= settings.OOM.Warning {
				return settings.OOM.Color(percent)
			}
			return dynamotd.ValueNeutralColor
		}
		rows = append(rows, topProcessesRow("Top RAM", samples, settings.Count, usageColor,
			func(s processSample) float64 { return float64(s.rss) },
			func(s processSample) string { return humanize.IBytesCustomCeil(s.rss, 2) }))
	}
	return rows
}

func measureCPUShares(ctx context.Context) (cpuShares, error) {
	before, after, err := sampleCPUTimes(ctx)
	if err != nil {
		return cpuShares{}, err
	}
	return cpuSharesBetween(before, after)
}

// topIO returns the row with the processes using the disks the most, if much time is spent waiting for the disks.
func topIO(ctx context.Context, settings topProcessesSettings, before map[int32]ioReading, ioWait float64) []dynamotd.Row {
	culpritColor := dynamotd.ValueNeutralColor
	if ioWait >= settings.IO.Warning {
		culpritColor = settings.IO.Color(ioWait)
	} else if !settings.Always {
		return nil
	}
	samples, incomplete := sampleIO(ctx, before)
	// it may have been only dynamotd itself, or a process that has already ended
	if len(samples) == 0 && !incomplete && !settings.Always {
		return nil
	}
	return []dynamotd.Row{topIORow(samples, incomplete, settings.Count, culpritColor)}
}

func topProcessesRow(label string, samples []processSample, count int, usageColor func(processSample) color.Attribute,
	usage func(processSample) float64, formatUsage func(processSample) string) dynamotd.Row {

	sorted := slices.Clone(samples)
	slices.SortStableFunc(sorted, func(a, b processSample) int { return cmp.Compare(usage(b), usage(a)) })

	var value []dynamotd.ColorString
	for i, sample := range sorted[:min(count, len(sorted))] {
		if i > 0 {
			value = append(value, dynamotd.ValueDescription(", "))
		}
		process, processUsage := fmt.Sprintf("%s (%d)", sample.name, sample.pid), formatUsage(sample)
		if color := usageColor(sample); color != dynamotd.ValueNeutralColor {
			value = append(value, dynamotd.ColorString{Color: color, Text: process + " " + processUsage})
		} else {
			value = append(value, dynamotd.ValueDescription(process+" "), dynamotd.ValueNeutral(processUsage))
		}
	}

	if len(value) == 0 {
		value = append(value, dynamotd.ValueDescription("all idle"))
	}

	return dynamotd.Row{
		Label: dynamotd.SingleColorLabel(label),
		Value: dynamotd.ToColorText(value...),
	}
}

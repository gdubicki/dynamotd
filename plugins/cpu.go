package plugins

import (
	"context"
	"errors"
	"fmt"
	"math"
	"runtime"
	"syscall"
	"time"

	"github.com/fatih/color"
	"github.com/gdubicki/dynamotd/dynamotd"
	"github.com/shirou/gopsutil/v4/cpu"
)

type cpuUsageSettings struct {
	// thresholds for how busy all the CPU cores together are, in %, used only when the load is high,
	// as the usage is measured too shortly to tell a short spike from a problem
	dynamotd.Thresholds `yaml:",inline"`
	// thresholds for the time spent waiting for I/O, in %
	IOWait cpuTimeThresholds `yaml:"iowait"`
	// thresholds for the time stolen by the hypervisor from this VM, in %
	Steal cpuTimeThresholds `yaml:"steal"`
}

type cpuTimeThresholds struct {
	// the value is shown only if it's at least this, as low values are normal and just make the line longer
	Show                float64 `yaml:"show"`
	dynamotd.Thresholds `yaml:",inline"`
}

func (thresholds cpuTimeThresholds) Validate() error {
	if thresholds.Show > thresholds.Warning {
		return fmt.Errorf("show threshold (%v) is higher than the warning one (%v)", thresholds.Show, thresholds.Warning)
	}
	return thresholds.Thresholds.Validate()
}

func (settings cpuUsageSettings) Validate() error {
	if err := settings.Thresholds.Validate(); err != nil {
		return err
	}
	if err := settings.IOWait.Validate(); err != nil {
		return fmt.Errorf("iowait: %w", err)
	}
	if err := settings.Steal.Validate(); err != nil {
		return fmt.Errorf("steal: %w", err)
	}
	return nil
}

func init() {
	dynamotd.Register(cpuUsageLabel, defaultCPUUsageSettings, CPUUsage, "cpu")
}

var defaultCPUUsageSettings = cpuUsageSettings{
	Thresholds: defaultCPUBusyThresholds,
	IOWait:     cpuTimeThresholds{Show: 5, Thresholds: defaultIOWaitThresholds},
	Steal:      cpuTimeThresholds{Show: 2, Thresholds: dynamotd.Thresholds{Warning: 5, Critical: 15}},
}

// dynamotd's own CPU time is counted as idle, so on a slow CPU it may never be 100%
var defaultCPUBusyThresholds = dynamotd.Thresholds{Warning: 85, Critical: 95}

var defaultIOWaitThresholds = dynamotd.Thresholds{Warning: 10, Critical: 25}

// the load is high when the 1 minute load average per CPU core reaches this
const highLoadPerCore = 0.9

const cpuUsageLabel = "CPU usage"

// iowait and steal are reported only on Linux
var showIOWaitAndSteal = runtime.GOOS == "linux"

// for mocking in tests
var sampleCPUTimes = func(ctx context.Context) (before, after cpu.TimesStat, err error) {
	// sum the per-CPU times, as on macOS the total ones are sometimes not updated for a second or more
	sample := func() (cpu.TimesStat, error) {
		perCPU, err := cpu.TimesWithContext(ctx, true)
		if err != nil {
			return cpu.TimesStat{}, err
		}
		if len(perCPU) == 0 {
			return cpu.TimesStat{}, fmt.Errorf("no CPU times")
		}
		var total cpu.TimesStat
		for _, t := range perCPU {
			total.User += t.User
			total.Nice += t.Nice
			total.System += t.System
			total.Irq += t.Irq
			total.Softirq += t.Softirq
			total.Iowait += t.Iowait
			total.Steal += t.Steal
			total.Idle += t.Idle
		}
		own, err := ownCPUTime()
		if err != nil {
			return cpu.TimesStat{}, err
		}
		return withoutOwnCPUTime(total, own), nil
	}

	if before, err = sample(); err != nil {
		return
	}
	select {
	case <-time.After(cpuSamplingTime):
	case <-ctx.Done():
		err = ctx.Err()
		return
	}
	after, err = sample()
	return
}

// ownCPUTime returns the CPU time used by dynamotd and the commands it ran, if they have already finished.
func ownCPUTime() (cpu.TimesStat, error) {
	var own cpu.TimesStat
	for _, who := range []int{syscall.RUSAGE_SELF, syscall.RUSAGE_CHILDREN} {
		var usage syscall.Rusage
		if err := syscall.Getrusage(who, &usage); err != nil {
			return cpu.TimesStat{}, fmt.Errorf("error getting own CPU time: %w", err)
		}
		own.User += time.Duration(usage.Utime.Nano()).Seconds()
		own.System += time.Duration(usage.Stime.Nano()).Seconds()
	}
	return own, nil
}

// withoutOwnCPUTime counts dynamotd's own CPU time as idle, as the other rows are generated while the CPU usage
// is measured, and on a slow CPU that could be most of what is shown.
func withoutOwnCPUTime(total, own cpu.TimesStat) cpu.TimesStat {
	total.User -= own.User
	total.System -= own.System
	total.Idle += own.User + own.System
	return total
}

// cpuShares is how the CPU time of all the cores was spent, in %
type cpuShares struct {
	user, system, ioWait, steal float64
}

func cpuSharesBetween(before, after cpu.TimesStat) (cpuShares, error) {
	// these may be slightly negative, as dynamotd's own CPU time is more precise than the system's one
	user := max((after.User+after.Nice)-(before.User+before.Nice), 0)
	system := max((after.System+after.Irq+after.Softirq)-(before.System+before.Irq+before.Softirq), 0)
	ioWait := after.Iowait - before.Iowait
	steal := after.Steal - before.Steal
	total := user + system + ioWait + steal + after.Idle - before.Idle
	if total <= 0 {
		return cpuShares{}, fmt.Errorf("no CPU time passed")
	}
	percent := func(value float64) float64 { return value / total * 100 }
	return cpuShares{percent(user), percent(system), percent(ioWait), percent(steal)}, nil
}

// busyColor returns the color for how much of the CPU time is used, out of what the hypervisor gave to this VM.
func (shares cpuShares) busyColor(thresholds dynamotd.Thresholds) color.Attribute {
	available := 100 - shares.steal
	// rounded like the shown value
	if busy := math.Round((shares.user + shares.system) / available * 100); available > 0 && busy >= thresholds.Warning {
		return thresholds.Color(busy)
	}
	return dynamotd.ValueNeutralColor
}

// CPUUsage shows how the CPU time is spent - in user space, kernel, waiting for I/O
// or stolen by the hypervisor, as the load average alone doesn't tell that.
func CPUUsage(ctx context.Context, settings cpuUsageSettings) []dynamotd.Row {
	before, after, err := sampleCPUTimes(ctx)
	if errors.Is(err, context.DeadlineExceeded) {
		return []dynamotd.Row{dynamotd.TimedOutRow(cpuUsageLabel)}
	}
	if err != nil {
		return []dynamotd.Row{dynamotd.ErrorRow(cpuUsageLabel, fmt.Errorf("error getting CPU times: %w", err))}
	}

	shares, err := cpuSharesBetween(before, after)
	if err != nil {
		return []dynamotd.Row{dynamotd.ErrorRow(cpuUsageLabel, err)}
	}
	busyColor := dynamotd.ValueNeutralColor
	if loadPerCore, err := getLoadPerCore(ctx); err == nil && loadPerCore >= highLoadPerCore {
		busyColor = shares.busyColor(settings.Thresholds)
	}

	// f.e. "25% busy (16% user, 9% kernel), 30% waiting for disk, 3% stolen by hypervisor"
	value := []dynamotd.ColorString{
		{Color: busyColor, Text: fmt.Sprintf("%.0f%%", shares.user+shares.system)},
		dynamotd.ValueDescription(" busy ("),
		dynamotd.ValueNeutral(fmt.Sprintf("%.0f%%", shares.user)),
		dynamotd.ValueDescription(" user, "),
		dynamotd.ValueNeutral(fmt.Sprintf("%.0f%%", shares.system)),
		dynamotd.ValueDescription(" kernel)"),
	}
	if showIOWaitAndSteal {
		for _, cpuTime := range []struct {
			percent     float64
			thresholds  cpuTimeThresholds
			description string
		}{
			{shares.ioWait, settings.IOWait, " waiting for disk"},
			{shares.steal, settings.Steal, " stolen by hypervisor"},
		} {
			if cpuTime.percent < cpuTime.thresholds.Show {
				continue
			}
			value = append(value,
				dynamotd.ValueDescription(", "),
				dynamotd.ColorString{Color: cpuTime.thresholds.Color(cpuTime.percent), Text: fmt.Sprintf("%.0f%%", cpuTime.percent)},
				dynamotd.ValueDescription(cpuTime.description),
			)
		}
	}

	return []dynamotd.Row{{
		Label: dynamotd.SingleColorLabel(cpuUsageLabel),
		Value: dynamotd.ToColorText(value...),
	}}
}

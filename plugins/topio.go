package plugins

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Tonyfilla/go-humanize"
	"github.com/fatih/color"
	"github.com/gdubicki/dynamotd/dynamotd"
	"github.com/shirou/gopsutil/v4/process"
)

const topIOLabel = "Top I/O"

// a process responsible for at least this much of all the disk reads and writes, in %,
// is likely the cause of the others waiting for the disk
const ioCulpritShare = 25

// for mocking in tests
var procPath = "/proc"

var getProcessName = func(ctx context.Context, pid int32) (string, error) {
	p, err := process.NewProcessWithContext(ctx, pid)
	if err != nil {
		return "", err
	}
	return p.NameWithContext(ctx)
}

// ioReading is how much a process has read from and written to the disks since its start, and when it was read.
type ioReading struct {
	bytes  uint64
	at     time.Time
	parent int32
}

type ioSample struct {
	pid  int32
	name string
	// 0 if the process is only known to be waiting for the disk
	bytesPerSecond float64
}

// readIO returns the readings of all the processes that we have access to, and if there are any that we don't.
// Only root has access to the ones of the other users.
func readIO() (readings map[int32]ioReading, incomplete bool) {
	readings = map[int32]ioReading{}
	for _, pid := range listPids() {
		content, err := os.ReadFile(procFile(pid, "io"))
		if errors.Is(err, fs.ErrPermission) {
			incomplete = true
		}
		// the process may have also ended in the meantime
		if err != nil {
			continue
		}
		bytes, ok := parseProcessIO(string(content))
		if !ok {
			continue
		}
		reading := ioReading{bytes: bytes, at: time.Now()}
		if content, err := os.ReadFile(procFile(pid, "stat")); err == nil {
			stat, _ := parseProcessStat(string(content))
			reading.parent = stat.parent
		}
		readings[pid] = reading
	}
	return readings, incomplete
}

func listPids() []int32 {
	entries, err := os.ReadDir(procPath)
	if err != nil {
		return nil
	}
	var pids []int32
	for _, entry := range entries {
		if pid, err := strconv.ParseInt(entry.Name(), 10, 32); err == nil {
			pids = append(pids, int32(pid))
		}
	}
	return pids
}

func procFile(pid int32, name string) string {
	return filepath.Join(procPath, strconv.Itoa(int(pid)), name)
}

// parseProcessIO returns the sum of what the process has read and written, from /proc/<pid>/io.
// It doesn't count what was read from the page cache.
func parseProcessIO(content string) (uint64, bool) {
	var total uint64
	found := false
	for _, line := range strings.Split(content, "\n") {
		name, value, _ := strings.Cut(line, ": ")
		if name != "read_bytes" && name != "write_bytes" {
			continue
		}
		bytes, err := strconv.ParseUint(strings.TrimSpace(value), 10, 64)
		if err != nil {
			return 0, false
		}
		total += bytes
		found = true
	}
	return total, found
}

// processStat is the part of /proc/<pid>/stat that we need
type processStat struct {
	parent int32
	// waiting means that it's in the uninterruptible sleep, usually because of the disk or a network filesystem
	waiting      bool
	kernelThread bool
}

// parseProcessStat parses /proc/<pid>/stat, which is like "2412 (java) D 1 2412 2412 0 -1 4194304 ...".
func parseProcessStat(content string) (processStat, bool) {
	// the name may contain anything, also spaces and parentheses
	end := strings.LastIndex(content, ")")
	if end < 0 {
		return processStat{}, false
	}
	fields := strings.Fields(content[end+1:])
	if len(fields) < 7 {
		return processStat{}, false
	}
	parent, err := strconv.ParseInt(fields[1], 10, 32)
	if err != nil {
		return processStat{}, false
	}
	flags, err := strconv.ParseUint(fields[6], 10, 64)
	if err != nil {
		return processStat{}, false
	}
	const kernelThreadFlag = 0x00200000
	return processStat{parent: int32(parent), waiting: fields[0] == "D", kernelThread: flags&kernelThreadFlag != 0}, true
}

// inheritedBytes returns how much of what the processes have read and written was done by their children before
// the first readings. When a process ends, then all that it has ever read and written is added to its parent,
// so without subtracting this, f.e. a shell would seem to use the disks a lot just after running a backup.
func inheritedBytes(before, after map[int32]ioReading) map[int32]uint64 {
	inherited := map[int32]uint64{}
	for pid, reading := range before {
		if _, running := after[pid]; running {
			continue
		}
		// the parent may have ended too, and then it was added to the parent's parent etc.
		// The limit is in case of a loop caused by reusing the pids while reading them.
		ancestor := reading.parent
		for range len(before) {
			_, running := after[ancestor]
			parent, known := before[ancestor]
			if running || !known {
				break
			}
			ancestor = parent.parent
		}
		inherited[ancestor] += reading.bytes
	}
	return inherited
}

// isWaiting tells if any of the threads of the process is waiting. The state of the process itself is only
// the state of its main thread, which in f.e. java does almost nothing.
func isWaiting(pid int32) bool {
	threads, _ := filepath.Glob(procFile(pid, "task/*/stat"))
	return slices.ContainsFunc(threads, func(path string) bool {
		content, err := os.ReadFile(path)
		if err != nil {
			return false
		}
		stat, ok := parseProcessStat(string(content))
		return ok && stat.waiting
	})
}

// sampleIO returns the processes that have used the disks since the given readings, the most active ones first,
// and then the ones that are waiting for them without getting any data.
var sampleIO = func(ctx context.Context, before map[int32]ioReading) (samples []ioSample, incomplete bool) {
	after, incomplete := readIO()
	inherited := inheritedBytes(before, after)
	ownPid := int32(os.Getpid())
	for _, pid := range listPids() {
		content, err := os.ReadFile(procFile(pid, "stat"))
		if err != nil {
			continue
		}
		stat, ok := parseProcessStat(string(content))
		// skip dynamotd and the commands it runs, as they are not there normally
		if !ok || pid == ownPid || stat.parent == ownPid {
			continue
		}

		sample := ioSample{pid: pid}
		readingBefore, foundBefore := before[pid]
		readingAfter, foundAfter := after[pid]
		bytesBefore := readingBefore.bytes + inherited[pid]
		if foundBefore && foundAfter && readingAfter.bytes > bytesBefore {
			sample.bytesPerSecond = float64(readingAfter.bytes-bytesBefore) / readingAfter.at.Sub(readingBefore.at).Seconds()
		} else if stat.kernelThread || !isWaiting(pid) {
			continue
		}
		if sample.name, err = getProcessName(ctx, pid); err != nil {
			continue
		}
		samples = append(samples, sample)
	}
	slices.SortStableFunc(samples, func(a, b ioSample) int { return cmp.Compare(b.bytesPerSecond, a.bytesPerSecond) })
	return samples, incomplete
}

// topIORow shows the processes using the disks the most, f.e. "rsync (30121) 84.2 MiB/s, postgres (1890) waiting".
// The ones that are likely the cause of waiting for the disk, and the ones that are stuck, are in the given color.
func topIORow(samples []ioSample, incomplete bool, count int, culpritColor color.Attribute) dynamotd.Row {
	var total float64
	for _, sample := range samples {
		total += sample.bytesPerSecond
	}

	var value []dynamotd.ColorString
	for i, sample := range samples[:min(count, len(samples))] {
		if i > 0 {
			value = append(value, dynamotd.ValueDescription(", "))
		}
		process, usage := fmt.Sprintf("%s (%d) ", sample.name, sample.pid), "waiting"
		isCulprit := true
		if sample.bytesPerSecond > 0 {
			usage = humanize.IBytesCustomCeil(uint64(sample.bytesPerSecond), 1) + "/s"
			// without the other users' processes it's not known how much of the total it is
			isCulprit = !incomplete && sample.bytesPerSecond/total*100 >= ioCulpritShare
		}
		if isCulprit && culpritColor != dynamotd.ValueNeutralColor {
			value = append(value, dynamotd.ColorString{Color: culpritColor, Text: process + usage})
		} else {
			value = append(value, dynamotd.ValueDescription(process), dynamotd.ValueNeutral(usage))
		}
	}

	switch {
	case incomplete && len(value) == 0:
		value = append(value, dynamotd.ValueDescription("unknown - no access to the processes of other users"))
	case incomplete:
		value = append(value, dynamotd.ValueDescription(" (without the processes of other users)"))
	case len(value) == 0:
		value = append(value, dynamotd.ValueDescription("all idle"))
	}
	return dynamotd.Row{Label: dynamotd.SingleColorLabel(topIOLabel), Value: dynamotd.ToColorText(value...)}
}

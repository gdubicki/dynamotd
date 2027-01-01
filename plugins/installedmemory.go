package plugins

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// the RAM that the kernel can use is smaller than the installed one, as some of it is reserved at boot, f.e. for
// the kernel itself, for kdump or for an integrated GPU. But if it's smaller than this part of it, then it's rather
// limited on purpose, f.e. by the hypervisor taking some of the RAM back from the VM (ballooning).
const minUsablePart = 0.8

// for mocking in tests
var (
	memoryBlocksPath = "/sys/devices/system/memory"
	mountInfoPath    = "/proc/self/mountinfo"
)

// installedMemory returns the size of the installed RAM, given the size of the RAM that the kernel can use,
// or the latter if the former is not known.
func installedMemory(usable uint64) uint64 {
	// in LXC containers it's the limit of the container, while the blocks are still the ones of the host
	if isMounted("/proc/meminfo") {
		return usable
	}
	installed := memoryBlocksSize()
	if installed < usable || float64(usable) < float64(installed)*minUsablePart {
		return usable
	}
	return installed
}

// memoryBlocksSize returns the size of all the blocks that Linux divides the RAM into, 0 if it's not known.
func memoryBlocksSize() uint64 {
	content, err := os.ReadFile(filepath.Join(memoryBlocksPath, "block_size_bytes"))
	if err != nil {
		return 0
	}
	// it's hexadecimal, without the "0x"
	blockSize, err := strconv.ParseUint(strings.TrimSpace(string(content)), 16, 64)
	if err != nil {
		return 0
	}
	entries, err := os.ReadDir(memoryBlocksPath)
	if err != nil {
		return 0
	}
	var blocks uint64
	for _, entry := range entries {
		number, isBlock := strings.CutPrefix(entry.Name(), "memory")
		if _, err := strconv.ParseUint(number, 10, 64); isBlock && err == nil {
			blocks++
		}
	}
	return blocks * blockSize
}

// isMounted tells if there is something mounted exactly at the given path.
func isMounted(path string) bool {
	content, err := os.ReadFile(mountInfoPath)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(strings.Split(string(content), "\n"), func(line string) bool {
		// f.e. "36 35 0:45 /proc/meminfo /proc/meminfo rw,nosuid - fuse.lxcfs lxcfs rw"
		fields := strings.Fields(line)
		return len(fields) > 4 && fields[4] == path
	})
}

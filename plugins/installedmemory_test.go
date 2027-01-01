package plugins

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/shirou/gopsutil/v4/mem"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mockMemoryBlocks mocks the RAM blocks reported by Linux, not reported at all if the size is empty
func mockMemoryBlocks(t *testing.T, blockSize string, blocks int, mountInfo string) {
	origBlocks, origMountInfo := memoryBlocksPath, mountInfoPath
	t.Cleanup(func() { memoryBlocksPath, mountInfoPath = origBlocks, origMountInfo })

	dir := t.TempDir()
	memoryBlocksPath, mountInfoPath = filepath.Join(dir, "memory"), filepath.Join(dir, "mountinfo")
	require.NoError(t, os.WriteFile(mountInfoPath, []byte(mountInfo), 0o644))
	if blockSize == "" {
		return
	}
	// not blocks
	require.NoError(t, os.MkdirAll(filepath.Join(memoryBlocksPath, "power"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(memoryBlocksPath, "auto_online_blocks"), []byte("online"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(memoryBlocksPath, "block_size_bytes"), []byte(blockSize+"\n"), 0o644))
	for i := range blocks {
		require.NoError(t, os.Mkdir(filepath.Join(memoryBlocksPath, fmt.Sprintf("memory%d", i)), 0o755))
	}
}

func TestInstalledMemory(t *testing.T) {
	const otherMounts = "22 28 0:21 / /proc rw,nosuid shared:12 - proc proc rw\n"
	const lxcfs = otherMounts + "36 22 0:45 /proc/meminfo /proc/meminfo rw,nosuid - fuse.lxcfs lxcfs rw\n"
	const usable = 24509540 * 1024

	for name, tt := range map[string]struct {
		blockSize string
		blocks    int
		mountInfo string
		expected  uint64
	}{
		"known":                   {"8000000", 192, otherMounts, 24 * gib},
		"no blocks":               {"", 0, otherMounts, usable},
		"invalid block size":      {"x", 192, otherMounts, usable},
		"less than usable":        {"8000000", 100, otherMounts, usable},
		"limited by a hypervisor": {"8000000", 512, otherMounts, usable},
		"limited by LXC":          {"8000000", 192, lxcfs, usable},
	} {
		t.Run(name, func(t *testing.T) {
			mockMemoryBlocks(t, tt.blockSize, tt.blocks, tt.mountInfo)
			assert.Equal(t, tt.expected, installedMemory(usable))
		})
	}
}

func TestMemoryShowsInstalledRAM(t *testing.T) {
	mockMemory(t, mem.VirtualMemoryStat{Total: 24509540 * 1024, Available: 17271472 * 1024}, mem.SwapMemoryStat{})
	mockMemoryBlocks(t, "8000000", 192, "")

	rows := Memory(context.Background(), defaultMemorySettings)

	require.Len(t, rows, 1)
	assert.Equal(t, "6.91 GiB of 24 GiB RAM used (30%)", rows[0].Value.String())
}

//go:build linux

package engine

import (
	"io/fs"
	"syscall"
)

// getDiskUsage returns the actual disk usage (allocated blocks * 512) for a file.
// Falls back to logical size if syscall data is unavailable.
func getDiskUsage(info fs.FileInfo) int64 {
	sys := info.Sys()
	if sys == nil {
		return info.Size()
	}
	stat, ok := sys.(*syscall.Stat_t)
	if !ok {
		return info.Size()
	}
	// Blocks is in 512-byte units
	return stat.Blocks * 512
}

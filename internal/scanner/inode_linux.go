//go:build linux

package scanner

import (
	"io/fs"
	"syscall"
)

// fileID uniquely identifies a file across hardlinks (device + inode).
type fileID struct {
	dev uint64
	ino uint64
}

// getFileID returns the unique identifier for deduplication.
// Returns (id, true) on success, or (zero, false) if unavailable.
func getFileID(info fs.FileInfo) (fileID, bool) {
	sys := info.Sys()
	if sys == nil {
		return fileID{}, false
	}
	stat, ok := sys.(*syscall.Stat_t)
	if !ok {
		return fileID{}, false
	}
	return fileID{dev: stat.Dev, ino: stat.Ino}, true
}

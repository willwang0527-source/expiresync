//go:build linux

package scanner

import (
	"io/fs"
	"syscall"
	"time"
)

// getPlatformTime extracts atime or ctime from the Linux-specific syscall.Stat_t.
func getPlatformTime(info fs.FileInfo, field TimeField) (time.Time, bool) {
	sys := info.Sys()
	if sys == nil {
		return time.Time{}, false
	}
	stat, ok := sys.(*syscall.Stat_t)
	if !ok {
		return time.Time{}, false
	}
	switch field {
	case TimeFieldAtime:
		return time.Unix(stat.Atim.Sec, stat.Atim.Nsec), true
	case TimeFieldCtime:
		return time.Unix(stat.Ctim.Sec, stat.Ctim.Nsec), true
	}
	return time.Time{}, false
}

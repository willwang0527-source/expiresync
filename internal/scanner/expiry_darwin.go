//go:build darwin

package scanner

import (
	"io/fs"
	"syscall"
	"time"
)

// getPlatformTime extracts atime or ctime from the macOS-specific syscall.Stat_t.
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
		return time.Unix(stat.Atimespec.Sec, stat.Atimespec.Nsec), true
	case TimeFieldCtime:
		return time.Unix(stat.Ctimespec.Sec, stat.Ctimespec.Nsec), true
	}
	return time.Time{}, false
}

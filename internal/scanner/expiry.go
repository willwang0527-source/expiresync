package scanner

import (
	"fmt"
	"io/fs"
	"strings"
	"time"
)

// TimeField specifies which file timestamp to use for expiry checks.
type TimeField string

const (
	TimeFieldMtime TimeField = "mtime" // last content modification (default)
	TimeFieldAtime TimeField = "atime" // last access
	TimeFieldCtime TimeField = "ctime" // last metadata/status change
)

// ParseTimeField converts a string to a TimeField, returning an error for
// unknown values.
func ParseTimeField(s string) (TimeField, error) {
	switch strings.ToLower(s) {
	case "mtime", "":
		return TimeFieldMtime, nil
	case "atime":
		return TimeFieldAtime, nil
	case "ctime":
		return TimeFieldCtime, nil
	default:
		return "", fmt.Errorf("unknown time_field %q (supported: mtime, atime, ctime)", s)
	}
}

// IsExpired reports whether a file has exceeded the expiry threshold based on
// the configured time field.
func IsExpired(info fs.FileInfo, expireDays int, field TimeField) bool {
	t := GetFileTime(info, field)
	threshold := time.Duration(expireDays) * 24 * time.Hour
	return time.Since(t) > threshold
}

// GetFileTime extracts the requested timestamp from a FileInfo.
// Falls back to mtime if the platform-specific data is unavailable.
func GetFileTime(info fs.FileInfo, field TimeField) time.Time {
	if field == TimeFieldMtime {
		return info.ModTime()
	}
	// Try platform-specific extraction for atime/ctime.
	if t, ok := getPlatformTime(info, field); ok {
		return t
	}
	// Fallback to mtime.
	return info.ModTime()
}

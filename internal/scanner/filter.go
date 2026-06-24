package scanner

import (
	"path/filepath"
)

// MatchesAny reports whether name matches any of the given glob patterns.
// Patterns follow filepath.Match semantics (e.g. "*.tmp", "tmp_*").
// Invalid patterns are silently skipped.
func MatchesAny(name string, patterns []string) bool {
	for _, pattern := range patterns {
		matched, err := filepath.Match(pattern, name)
		if err == nil && matched {
			return true
		}
	}
	return false
}

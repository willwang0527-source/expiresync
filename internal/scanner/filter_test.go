package scanner

import (
	"testing"
)

func TestMatchesAny(t *testing.T) {
	cases := []struct {
		name     string
		filename string
		patterns []string
		want     bool
	}{
		// Basic extension matching
		{name: "matches *.tmp", filename: "foo.tmp", patterns: []string{"*.tmp"}, want: true},
		{name: "no match *.tmp", filename: "foo.go", patterns: []string{"*.tmp"}, want: false},

		// Prefix pattern
		{name: "matches tmp_*", filename: "tmp_abc", patterns: []string{"tmp_*"}, want: true},
		{name: "no match tmp_*", filename: "abc_tmp", patterns: []string{"tmp_*"}, want: false},

		// Multiple patterns — first matches
		{name: "multi: first matches", filename: "file.tmp", patterns: []string{"*.tmp", "*.log"}, want: true},
		// Multiple patterns — second matches
		{name: "multi: second matches", filename: "app.log", patterns: []string{"*.tmp", "*.log"}, want: true},
		// Multiple patterns — none match
		{name: "multi: none match", filename: "main.go", patterns: []string{"*.tmp", "*.log"}, want: false},

		// Empty patterns
		{name: "empty patterns", filename: "anything", patterns: []string{}, want: false},
		{name: "nil patterns", filename: "anything", patterns: nil, want: false},

		// Exact name match
		{name: "exact: .DS_Store", filename: ".DS_Store", patterns: []string{".DS_Store"}, want: true},
		{name: "exact: no match", filename: ".gitignore", patterns: []string{".DS_Store"}, want: false},

		// Hidden files
		{name: "hidden: .hidden_*", filename: ".hidden_log", patterns: []string{".hidden_*"}, want: true},
		{name: "hidden: not hidden", filename: "visible_log", patterns: []string{".hidden_*"}, want: false},

		// Wildcard only
		{name: "wildcard *: matches everything", filename: "any_file.xyz", patterns: []string{"*"}, want: true},

		// Invalid pattern is silently skipped
		{name: "invalid pattern skipped", filename: "file.go", patterns: []string{"[invalid"}, want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := MatchesAny(tc.filename, tc.patterns)
			if got != tc.want {
				t.Errorf("MatchesAny(%q, %v) = %v, want %v",
					tc.filename, tc.patterns, got, tc.want)
			}
		})
	}
}

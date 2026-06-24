package storage

import (
	"testing"
)

func TestBuildKey(t *testing.T) {
	cases := []struct {
		name       string
		sourceRoot string
		sourcePath string
		prefix     string
		want       string
	}{
		{
			name:       "prefix mode: nested file",
			sourceRoot: "/mnt/vepfs/logs",
			sourcePath: "/mnt/vepfs/logs/2024/01/app.log",
			prefix:     "backup/logs",
			want:       "backup/logs/2024/01/app.log",
		},
		{
			name:       "prefix mode: file at root of watched dir",
			sourceRoot: "/mnt/vepfs/logs",
			sourcePath: "/mnt/vepfs/logs/app.log",
			prefix:     "backup/logs",
			want:       "backup/logs/app.log",
		},
		{
			name:       "prefix mode: trailing slash in prefix is trimmed",
			sourceRoot: "/mnt/vepfs/logs",
			sourcePath: "/mnt/vepfs/logs/app.log",
			prefix:     "backup/logs/",
			want:       "backup/logs/app.log",
		},
		{
			name:       "prefix mode: deeply nested",
			sourceRoot: "/mnt/vepfs/data",
			sourcePath: "/mnt/vepfs/data/a/b/c/file.zip",
			prefix:     "archive",
			want:       "archive/a/b/c/file.zip",
		},
		{
			name:       "no prefix: preserves original path",
			sourceRoot: "/mnt/vepfs/data",
			sourcePath: "/mnt/vepfs/data/archive/file.zip",
			prefix:     "",
			want:       "mnt/vepfs/data/archive/file.zip",
		},
		{
			name:       "no prefix: root-level file",
			sourceRoot: "/mnt/vepfs/logs",
			sourcePath: "/mnt/vepfs/logs/app.log",
			prefix:     "",
			want:       "mnt/vepfs/logs/app.log",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := BuildKey(tc.sourceRoot, tc.sourcePath, tc.prefix)
			if got != tc.want {
				t.Errorf("BuildKey(%q, %q, %q)\n  got  %q\n  want %q",
					tc.sourceRoot, tc.sourcePath, tc.prefix, got, tc.want)
			}
		})
	}
}

func TestRelativePath(t *testing.T) {
	cases := []struct {
		root    string
		absPath string
		want    string
	}{
		{"/mnt/vepfs/logs", "/mnt/vepfs/logs/a/b.log", "a/b.log"},
		{"/mnt/vepfs/logs", "/mnt/vepfs/logs/file.log", "file.log"},
		{"/mnt/vepfs/logs", "/other/path/file.log", "other/path/file.log"},
	}

	for _, tc := range cases {
		got := relativePath(tc.root, tc.absPath)
		if got != tc.want {
			t.Errorf("relativePath(%q, %q) = %q, want %q",
				tc.root, tc.absPath, got, tc.want)
		}
	}
}

func TestEnsureScheme(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"tos-cn-beijing.volces.com", "https://tos-cn-beijing.volces.com"},
		{"https://s3.amazonaws.com", "https://s3.amazonaws.com"},
		{"http://ceph-rgw.local:7480", "http://ceph-rgw.local:7480"},
		{"", ""},
	}

	for _, tc := range cases {
		got := ensureScheme(tc.input)
		if got != tc.want {
			t.Errorf("ensureScheme(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

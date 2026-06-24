package scanner

import (
	"io/fs"
	"testing"
	"time"
)

// fakeFileInfo implements fs.FileInfo for testing purposes.
type fakeFileInfo struct {
	mtime time.Time
}

func (f fakeFileInfo) Name() string      { return "test.txt" }
func (f fakeFileInfo) Size() int64       { return 0 }
func (f fakeFileInfo) Mode() fs.FileMode { return 0o644 }
func (f fakeFileInfo) ModTime() time.Time { return f.mtime }
func (f fakeFileInfo) IsDir() bool       { return false }
func (f fakeFileInfo) Sys() interface{}  { return nil } // no syscall.Stat_t → falls back to mtime

func TestIsExpired(t *testing.T) {
	now := time.Now()

	cases := []struct {
		name       string
		mtime      time.Time
		expireDays int
		want       bool
	}{
		{
			name:       "expired: mtime exactly expireDays+1 ago",
			mtime:      now.Add(-time.Duration(31) * 24 * time.Hour),
			expireDays: 30,
			want:       true,
		},
		{
			name:       "expired: very old file",
			mtime:      now.Add(-365 * 24 * time.Hour),
			expireDays: 30,
			want:       true,
		},
		{
			name:       "not expired: modified today",
			mtime:      now.Add(-1 * time.Hour),
			expireDays: 30,
			want:       false,
		},
		{
			name:       "not expired: modified yesterday",
			mtime:      now.Add(-23 * time.Hour),
			expireDays: 1,
			want:       false,
		},
		{
			name:       "boundary: just at threshold (not expired)",
			mtime:      now.Add(-30 * 24 * time.Hour).Add(time.Minute),
			expireDays: 30,
			want:       false,
		},
		{
			name:       "boundary: just past threshold (expired)",
			mtime:      now.Add(-30 * 24 * time.Hour).Add(-time.Minute),
			expireDays: 30,
			want:       true,
		},
		{
			name:       "1 day threshold: expired",
			mtime:      now.Add(-25 * time.Hour),
			expireDays: 1,
			want:       true,
		},
		{
			name:       "90 day threshold: not expired at 89 days",
			mtime:      now.Add(-89 * 24 * time.Hour),
			expireDays: 90,
			want:       false,
		},
		{
			name:       "90 day threshold: expired at 91 days",
			mtime:      now.Add(-91 * 24 * time.Hour),
			expireDays: 90,
			want:       true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			info := fakeFileInfo{mtime: tc.mtime}
			// When Sys() returns nil, all fields fall back to mtime
			got := IsExpired(info, tc.expireDays, TimeFieldMtime)
			if got != tc.want {
				t.Errorf("IsExpired(mtime=%v, days=%d, mtime) = %v, want %v",
					tc.mtime, tc.expireDays, got, tc.want)
			}
		})
	}
}

func TestParseTimeField(t *testing.T) {
	cases := []struct {
		input   string
		want    TimeField
		wantErr bool
	}{
		{"mtime", TimeFieldMtime, false},
		{"atime", TimeFieldAtime, false},
		{"ctime", TimeFieldCtime, false},
		{"MTIME", TimeFieldMtime, false},
		{"Atime", TimeFieldAtime, false},
		{"", TimeFieldMtime, false},
		{"invalid", "", true},
	}

	for _, tc := range cases {
		got, err := ParseTimeField(tc.input)
		if tc.wantErr && err == nil {
			t.Errorf("ParseTimeField(%q) expected error, got nil", tc.input)
		}
		if !tc.wantErr && err != nil {
			t.Errorf("ParseTimeField(%q) unexpected error: %v", tc.input, err)
		}
		if !tc.wantErr && got != tc.want {
			t.Errorf("ParseTimeField(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestGetFileTime_FallbackToMtime(t *testing.T) {
	mtime := time.Now().Add(-10 * 24 * time.Hour)
	info := fakeFileInfo{mtime: mtime}

	// When Sys() returns nil, all fields should fall back to mtime.
	for _, field := range []TimeField{TimeFieldMtime, TimeFieldAtime, TimeFieldCtime} {
		got := GetFileTime(info, field)
		if !got.Equal(mtime) {
			t.Errorf("GetFileTime(field=%q) = %v, want %v (mtime fallback)", field, got, mtime)
		}
	}
}

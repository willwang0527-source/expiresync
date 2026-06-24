package uploader

import (
	"os"
	"testing"
)

func TestNormalizeETag(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{`"abc123"`, "abc123"},
		{`"d41d8cd98f00b204e9800998ecf8427e"`, "d41d8cd98f00b204e9800998ecf8427e"},
		{"abc123", "abc123"},                        // no quotes — unchanged
		{`""`, ""},                                  // empty quoted string
		{`"a"`, "a"},                                // single char
		{"", ""},                                    // empty string
		{`"d41d8cd98f00b204e9800998ecf8427e-3"`, "d41d8cd98f00b204e9800998ecf8427e-3"}, // multipart ETag
	}

	for _, tc := range cases {
		got := normalizeETag(tc.input)
		if got != tc.want {
			t.Errorf("normalizeETag(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestIsPureMD5ETag(t *testing.T) {
	cases := []struct {
		input string
		want  bool
	}{
		// Valid MD5 hex strings (32 lowercase hex chars)
		{"d41d8cd98f00b204e9800998ecf8427e", true},
		{"D41D8CD98F00B204E9800998ECF8427E", true}, // uppercase also valid
		{"098f6bcd4621d373cade4e832627b4f6", true},
		{"00000000000000000000000000000000", true},

		// Wrong length
		{"d41d8cd98f00b204e9800998ecf8427", false},   // 31 chars
		{"d41d8cd98f00b204e9800998ecf8427ee", false},  // 33 chars
		{"", false},

		// Non-hex characters
		{"d41d8cd98f00b204e9800998ecf8427g", false}, // 'g' not hex
		{"zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz", false},

		// Multipart ETag (has '-N' suffix) — not a pure MD5
		{"d41d8cd98f00b204e9800998ecf8427e-3", false},
	}

	for _, tc := range cases {
		got := isPureMD5ETag(tc.input)
		if got != tc.want {
			t.Errorf("isPureMD5ETag(%q) = %v, want %v", tc.input, got, tc.want)
		}
	}
}

func TestFileMD5_KnownContent(t *testing.T) {
	// MD5 of empty string is "d41d8cd98f00b204e9800998ecf8427e"
	f, err := os.CreateTemp(t.TempDir(), "md5test-*.bin")
	if err != nil {
		t.Fatalf("create temp: %v", err)
	}
	f.Close()

	got, err := fileMD5(f.Name())
	if err != nil {
		t.Fatalf("fileMD5: %v", err)
	}
	want := "d41d8cd98f00b204e9800998ecf8427e"
	if got != want {
		t.Errorf("fileMD5(empty file) = %q, want %q", got, want)
	}
}

func TestFileMD5_WithContent(t *testing.T) {
	// MD5("hello world") = "5eb63bbbe01eeed093cb22bb8f5acdc3"
	f, err := os.CreateTemp(t.TempDir(), "md5test-*.txt")
	if err != nil {
		t.Fatalf("create temp: %v", err)
	}
	if _, err := f.WriteString("hello world"); err != nil {
		t.Fatalf("write: %v", err)
	}
	f.Close()

	got, err := fileMD5(f.Name())
	if err != nil {
		t.Fatalf("fileMD5: %v", err)
	}
	want := "5eb63bbbe01eeed093cb22bb8f5acdc3"
	if got != want {
		t.Errorf("fileMD5 = %q, want %q", got, want)
	}
}

func TestFileMD5_FileNotFound(t *testing.T) {
	_, err := fileMD5("/nonexistent/path/file.txt")
	if err == nil {
		t.Error("expected error for nonexistent file, got nil")
	}
}

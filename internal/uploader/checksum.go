package uploader

import (
	"crypto/md5" //nolint:gosec // MD5 is used only for upload integrity verification, not security
	"encoding/hex"
	"fmt"
	"io"
	"os"
)

// fileMD5 computes the hex-encoded MD5 digest of the file at path.
func fileMD5(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("checksum: open %q: %w", path, err)
	}
	defer f.Close()

	h := md5.New() //nolint:gosec
	if _, err := io.Copy(h, f); err != nil {
		return "", fmt.Errorf("checksum: read %q: %w", path, err)
	}

	return hex.EncodeToString(h.Sum(nil)), nil
}

// normalizeETag strips surrounding double-quotes that TOS wraps ETags in.
func normalizeETag(etag string) string {
	if len(etag) >= 2 && etag[0] == '"' && etag[len(etag)-1] == '"' {
		return etag[1 : len(etag)-1]
	}
	return etag
}

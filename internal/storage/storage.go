// Package storage defines the ObjectStorage interface and provides factory
// methods to create backend implementations (TOS, S3-compatible).
package storage

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"path"
	"strings"

	"github.com/expiresync/internal/config"
)

// ObjectStorage is the abstraction over object storage backends.
// Both TOS and S3-compatible stores implement this interface.
type ObjectStorage interface {
	// PutObject uploads a single object. Returns the ETag of the stored object.
	PutObject(ctx context.Context, key string, reader io.Reader, size int64) (etag string, err error)

	// MultipartUpload uploads a large file using multipart upload.
	// Returns the ETag of the completed object.
	MultipartUpload(ctx context.Context, key string, filePath string, size int64) (etag string, err error)

	// Close releases any resources held by the backend (connections, etc.).
	Close()
}

// New creates an ObjectStorage implementation based on config.StorageConfig.Type.
//
//	type "tos" → Volcengine TOS backend
//	type "s3"  → AWS S3 compatible backend (Ceph RGW, MinIO, Aliyun OSS S3 mode, etc.)
func New(cfg config.StorageConfig, logger *slog.Logger) (ObjectStorage, error) {
	switch strings.ToLower(cfg.Type) {
	case "tos":
		return newTOSBackend(cfg, logger)
	case "s3":
		return newS3Backend(cfg, logger)
	default:
		return nil, fmt.Errorf("storage: unknown type %q (supported: tos, s3)", cfg.Type)
	}
}

// BuildKey generates the object key for a given source file path.
// This is backend-agnostic path logic, shared by all implementations.
//
// Rules:
//   - sourceRoot is the watched directory path (e.g. "/mnt/vepfs/logs")
//   - sourcePath is the absolute file path    (e.g. "/mnt/vepfs/logs/2024/01/app.log")
//   - prefix is the configured key prefix     (e.g. "backup/logs")
//
// If prefix is non-empty:
//
//	key = prefix + "/" + relative_path
//
// If prefix is empty the original absolute path is used, with the leading
// slash stripped.
func BuildKey(sourceRoot, sourcePath, prefix string) string {
	rel := relativePath(sourceRoot, sourcePath)
	if prefix != "" {
		return strings.TrimRight(prefix, "/") + "/" + rel
	}
	return strings.TrimLeft(sourcePath, "/")
}

func relativePath(root, absPath string) string {
	root = path.Clean(root)
	absPath = path.Clean(absPath)
	if strings.HasPrefix(absPath, root+"/") {
		return absPath[len(root)+1:]
	}
	return strings.TrimLeft(absPath, "/")
}

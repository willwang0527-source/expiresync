package storage

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"

	"github.com/volcengine/ve-tos-golang-sdk/v2/tos"

	"github.com/expiresync/internal/config"
)

const (
	tosMultipartPartSize int64 = 32 * 1024 * 1024 // 32 MB per part
)

// tosBackend implements ObjectStorage using Volcengine TOS SDK.
type tosBackend struct {
	client *tos.ClientV2
	bucket string
	logger *slog.Logger
}

func newTOSBackend(cfg config.StorageConfig, logger *slog.Logger) (*tosBackend, error) {
	creds := tos.NewStaticCredentials(cfg.AccessKey, cfg.SecretKey)
	client, err := tos.NewClientV2(
		cfg.Endpoint,
		tos.WithRegion(cfg.Region),
		tos.WithCredentials(creds),
	)
	if err != nil {
		return nil, fmt.Errorf("storage/tos: create client: %w", err)
	}
	return &tosBackend{client: client, bucket: cfg.Bucket, logger: logger}, nil
}

func (t *tosBackend) PutObject(ctx context.Context, key string, reader io.Reader, size int64) (string, error) {
	out, err := t.client.PutObjectV2(ctx, &tos.PutObjectV2Input{
		PutObjectBasicInput: tos.PutObjectBasicInput{
			Bucket:        t.bucket,
			Key:           key,
			ContentLength: size,
		},
		Content: reader,
	})
	if err != nil {
		return "", fmt.Errorf("storage/tos: put %q: %w", key, err)
	}
	return out.ETag, nil
}

func (t *tosBackend) MultipartUpload(ctx context.Context, key string, filePath string, size int64) (string, error) {
	// 1. Initiate
	createOut, err := t.client.CreateMultipartUploadV2(ctx, &tos.CreateMultipartUploadV2Input{
		Bucket: t.bucket,
		Key:    key,
	})
	if err != nil {
		return "", fmt.Errorf("storage/tos: create multipart %q: %w", key, err)
	}
	uploadID := createOut.UploadID

	abort := func(uploadErr error) error {
		abortIn := &tos.AbortMultipartUploadInput{Bucket: t.bucket, Key: key, UploadID: uploadID}
		if _, abortErr := t.client.AbortMultipartUpload(ctx, abortIn); abortErr != nil {
			t.logger.Warn("storage/tos: abort failed", slog.String("key", key), slog.String("error", abortErr.Error()))
		}
		return uploadErr
	}

	// 2. Upload parts
	var parts []tos.UploadedPartV2
	partNumber := 1
	var offset int64

	for offset < size {
		pSize := tosMultipartPartSize
		if offset+pSize > size {
			pSize = size - offset
		}

		f, err := os.Open(filePath)
		if err != nil {
			return "", abort(fmt.Errorf("open: %w", err))
		}
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			f.Close()
			return "", abort(fmt.Errorf("seek: %w", err))
		}

		partOut, err := t.client.UploadPartV2(ctx, &tos.UploadPartV2Input{
			UploadPartBasicInput: tos.UploadPartBasicInput{
				Bucket:     t.bucket,
				Key:        key,
				UploadID:   uploadID,
				PartNumber: partNumber,
			},
			Content:       io.LimitReader(f, pSize),
			ContentLength: pSize,
		})
		f.Close()
		if err != nil {
			return "", abort(fmt.Errorf("upload part %d: %w", partNumber, err))
		}

		parts = append(parts, tos.UploadedPartV2{PartNumber: partNumber, ETag: partOut.ETag})
		offset += pSize
		partNumber++
	}

	// 3. Complete
	completeOut, err := t.client.CompleteMultipartUploadV2(ctx, &tos.CompleteMultipartUploadV2Input{
		Bucket:   t.bucket,
		Key:      key,
		UploadID: uploadID,
		Parts:    parts,
	})
	if err != nil {
		return "", abort(fmt.Errorf("complete: %w", err))
	}
	return completeOut.ETag, nil
}

func (t *tosBackend) Close() {
	t.client.Close()
}

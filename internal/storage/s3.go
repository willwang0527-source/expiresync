package storage

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"

	"github.com/expiresync/internal/config"
)

const (
	s3MultipartPartSize int64 = 32 * 1024 * 1024 // 32 MB per part
)

// s3Backend implements ObjectStorage using the AWS S3 SDK v2.
// Compatible with Ceph RGW, MinIO, Aliyun OSS (S3 mode), etc.
type s3Backend struct {
	client *s3.Client
	bucket string
	logger *slog.Logger
}

func newS3Backend(cfg config.StorageConfig, logger *slog.Logger) (*s3Backend, error) {
	creds := credentials.NewStaticCredentialsProvider(cfg.AccessKey, cfg.SecretKey, "")

	resolver := aws.EndpointResolverWithOptionsFunc(
		func(service, region string, options ...interface{}) (aws.Endpoint, error) {
			return aws.Endpoint{
				URL:               ensureScheme(cfg.Endpoint),
				SigningRegion:      cfg.Region,
				HostnameImmutable: cfg.PathStyle, // path-style requires immutable hostname
			}, nil
		},
	)

	awsCfg, err := awsconfig.LoadDefaultConfig(context.Background(),
		awsconfig.WithRegion(cfg.Region),
		awsconfig.WithCredentialsProvider(creds),
		awsconfig.WithEndpointResolverWithOptions(resolver),
	)
	if err != nil {
		return nil, fmt.Errorf("storage/s3: load config: %w", err)
	}

	client := s3.NewFromConfig(awsCfg, func(o *s3.Options) {
		o.UsePathStyle = cfg.PathStyle
	})

	return &s3Backend{client: client, bucket: cfg.Bucket, logger: logger}, nil
}

func (s *s3Backend) PutObject(ctx context.Context, key string, reader io.Reader, size int64) (string, error) {
	out, err := s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:        aws.String(s.bucket),
		Key:           aws.String(key),
		Body:          reader,
		ContentLength: aws.Int64(size),
	})
	if err != nil {
		return "", fmt.Errorf("storage/s3: put %q: %w", key, err)
	}
	etag := ""
	if out.ETag != nil {
		etag = *out.ETag
	}
	return etag, nil
}

func (s *s3Backend) MultipartUpload(ctx context.Context, key string, filePath string, size int64) (string, error) {
	// 1. Initiate
	createOut, err := s.client.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		return "", fmt.Errorf("storage/s3: create multipart %q: %w", key, err)
	}
	uploadID := *createOut.UploadId

	abort := func(uploadErr error) error {
		_, abortErr := s.client.AbortMultipartUpload(ctx, &s3.AbortMultipartUploadInput{
			Bucket:   aws.String(s.bucket),
			Key:      aws.String(key),
			UploadId: aws.String(uploadID),
		})
		if abortErr != nil {
			s.logger.Warn("storage/s3: abort failed", slog.String("key", key), slog.String("error", abortErr.Error()))
		}
		return uploadErr
	}

	// 2. Upload parts
	var completedParts []types.CompletedPart
	partNumber := int32(1)
	var offset int64
	totalParts := (size + s3MultipartPartSize - 1) / s3MultipartPartSize

	s.logger.Info("storage/s3: multipart upload starting",
		slog.String("key", key),
		slog.Int64("size_bytes", size),
		slog.String("size_human", humanSize(size)),
		slog.Int64("total_parts", totalParts),
	)

	uploadStart := time.Now()

	for offset < size {
		pSize := s3MultipartPartSize
		if offset+pSize > size {
			pSize = size - offset
		}

		f, err := os.Open(filePath)
		if err != nil {
			return "", abort(fmt.Errorf("open: %w", err))
		}

		// Use io.SectionReader which implements io.ReadSeeker.
		// AWS SDK needs to seek back to start for payload hash computation.
		sectionReader := io.NewSectionReader(f, offset, pSize)

		partStart := time.Now()
		partOut, err := s.client.UploadPart(ctx, &s3.UploadPartInput{
			Bucket:        aws.String(s.bucket),
			Key:           aws.String(key),
			UploadId:      aws.String(uploadID),
			PartNumber:    aws.Int32(partNumber),
			Body:          sectionReader,
			ContentLength: aws.Int64(pSize),
		})
		f.Close()
		if err != nil {
			return "", abort(fmt.Errorf("upload part %d: %w", partNumber, err))
		}

		partDuration := time.Since(partStart)
		speed := float64(pSize) / partDuration.Seconds() / 1024 / 1024 // MB/s
		progress := float64(offset+pSize) / float64(size) * 100

		s.logger.Info("storage/s3: part uploaded",
			slog.String("key", key),
			slog.Int("part", int(partNumber)),
			slog.Int64("total_parts", totalParts),
			slog.String("progress", fmt.Sprintf("%.1f%%", progress)),
			slog.String("speed", fmt.Sprintf("%.1f MB/s", speed)),
		)

		completedParts = append(completedParts, types.CompletedPart{
			ETag:       partOut.ETag,
			PartNumber: aws.Int32(partNumber),
		})
		offset += pSize
		partNumber++
	}

	totalDuration := time.Since(uploadStart)
	avgSpeed := float64(size) / totalDuration.Seconds() / 1024 / 1024

	s.logger.Info("storage/s3: multipart upload completing",
		slog.String("key", key),
		slog.String("total_time", totalDuration.Round(time.Second).String()),
		slog.String("avg_speed", fmt.Sprintf("%.1f MB/s", avgSpeed)),
	)

	// 3. Complete
	completeOut, err := s.client.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{
		Bucket:   aws.String(s.bucket),
		Key:      aws.String(key),
		UploadId: aws.String(uploadID),
		MultipartUpload: &types.CompletedMultipartUpload{
			Parts: completedParts,
		},
	})
	if err != nil {
		return "", abort(fmt.Errorf("complete: %w", err))
	}
	etag := ""
	if completeOut.ETag != nil {
		etag = *completeOut.ETag
	}
	return etag, nil
}

func (s *s3Backend) Close() {
	// AWS SDK v2 client does not hold persistent connections that need closing.
}

// ensureScheme prepends "https://" if the endpoint has no scheme.
func ensureScheme(endpoint string) string {
	if endpoint == "" {
		return ""
	}
	if len(endpoint) > 8 && (endpoint[:8] == "https://" || endpoint[:7] == "http://") {
		return endpoint
	}
	return "https://" + endpoint
}

// humanSize formats bytes into a human-readable string.
func humanSize(bytes int64) string {
	const (
		KB = 1024
		MB = 1024 * KB
		GB = 1024 * MB
	)
	switch {
	case bytes >= GB:
		return fmt.Sprintf("%.2f GB", float64(bytes)/float64(GB))
	case bytes >= MB:
		return fmt.Sprintf("%.1f MB", float64(bytes)/float64(MB))
	case bytes >= KB:
		return fmt.Sprintf("%.1f KB", float64(bytes)/float64(KB))
	default:
		return fmt.Sprintf("%d B", bytes)
	}
}

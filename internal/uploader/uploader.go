package uploader

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/expiresync/internal/scanner"
	"github.com/expiresync/internal/state"
	"github.com/expiresync/internal/storage"
)

const (
	maxRetries         = 3
	retryBaseWait      = time.Second
	multipartThreshold = 100 * 1024 * 1024 // 100 MB
)

// Stats holds counters updated atomically by the Uploader.
type Stats struct {
	Uploaded atomic.Int64
	Bytes    atomic.Int64
	Deleted  atomic.Int64
	Failed   atomic.Int64
	Skipped  atomic.Int64
}

// ProgressFunc is called by the uploader to report current transfer status.
type ProgressFunc func(file string, size int64, partsDone, partsTotal int, percent, speedMBps float64)

// Uploader consumes FileTask values from a channel and uploads them via the
// ObjectStorage interface.
type Uploader struct {
	store      storage.ObjectStorage
	stateDB    *state.DB
	cfg        uploaderConfig
	logger     *slog.Logger
	Stats      Stats
	OnProgress ProgressFunc
}

type uploaderConfig struct {
	concurrency int
}

// New creates a new Uploader.
func New(
	store storage.ObjectStorage,
	stateDB *state.DB,
	concurrency int,
	logger *slog.Logger,
) *Uploader {
	if concurrency <= 0 {
		concurrency = 4
	}
	return &Uploader{
		store:   store,
		stateDB: stateDB,
		cfg:     uploaderConfig{concurrency: concurrency},
		logger:  logger,
	}
}

// Run starts the upload worker pool and processes tasks from in until the
// channel is closed or ctx is cancelled. It blocks until all workers finish.
func (u *Uploader) Run(ctx context.Context, in <-chan scanner.FileTask) {
	var wg sync.WaitGroup
	wg.Add(u.cfg.concurrency)

	for i := 0; i < u.cfg.concurrency; i++ {
		go func() {
			defer wg.Done()
			for task := range in {
				if ctx.Err() != nil {
					return
				}
				u.process(ctx, task)
			}
		}()
	}

	wg.Wait()
}

// process handles a single FileTask: upload, verify, persist state, optionally delete.
func (u *Uploader) process(ctx context.Context, task scanner.FileTask) {
	log := u.logger.With(
		slog.String("file", task.SourcePath),
		slog.Int64("size", task.Info.Size()),
	)

	key := storage.BuildKey(task.DirConfig.Path, task.SourcePath, task.DirConfig.Prefix)
	log = log.With(slog.String("key", key))

	log.Info("uploader: uploading")

	// Report progress start.
	if u.OnProgress != nil {
		u.OnProgress(task.SourcePath, task.Info.Size(), 0, 0, 0, 0)
	}

	// Upload with retry.
	etag, err := u.uploadWithRetry(ctx, task, key, log)
	if err != nil {
		log.Error("uploader: upload failed", slog.String("error", err.Error()))
		u.Stats.Failed.Add(1)
		return
	}

	// Integrity verification: compare local MD5 with normalised ETag.
	// For multipart uploads ETags contain a part count suffix ("-N"),
	// so we only compare when the ETag looks like a plain MD5 hex string.
	if isPureMD5ETag(normalizeETag(etag)) {
		localMD5, md5Err := fileMD5(task.SourcePath)
		if md5Err != nil {
			log.Warn("uploader: checksum read failed, skipping verification",
				slog.String("error", md5Err.Error()),
			)
		} else if localMD5 != normalizeETag(etag) {
			log.Error("uploader: checksum mismatch, marking as failed",
				slog.String("local_md5", localMD5),
				slog.String("etag", etag),
			)
			u.Stats.Failed.Add(1)
			return
		}
	}

	u.Stats.Uploaded.Add(1)
	u.Stats.Bytes.Add(task.Info.Size())

	// Clear progress after successful upload.
	if u.OnProgress != nil {
		u.OnProgress(task.SourcePath, task.Info.Size(), 1, 1, 100, 0)
	}

	// Persist backup state.
	record := state.Record{
		SourcePath: task.SourcePath,
		TOSKey:     key,
		FileSize:   task.Info.Size(),
		Mtime:      task.Info.ModTime(),
		BackedAt:   time.Now(),
	}
	if dbErr := u.stateDB.Upsert(record); dbErr != nil {
		log.Warn("uploader: persist state failed", slog.String("error", dbErr.Error()))
	}

	log.Info("uploader: backed up",
		slog.Time("mtime", task.Info.ModTime()),
		slog.String("etag", etag),
	)

	// Delete source file if configured.
	if task.DirConfig.DeleteAfterBackup {
		if delErr := os.Remove(task.SourcePath); delErr != nil {
			log.Warn("uploader: delete source failed", slog.String("error", delErr.Error()))
		} else {
			u.Stats.Deleted.Add(1)
			if markErr := u.stateDB.MarkDeleted(task.SourcePath); markErr != nil {
				log.Warn("uploader: mark deleted failed", slog.String("error", markErr.Error()))
			}
			log.Info("uploader: deleted source file")
		}
	}
}

// uploadWithRetry attempts to upload the file up to maxRetries times using
// exponential backoff.
func (u *Uploader) uploadWithRetry(
	ctx context.Context,
	task scanner.FileTask,
	key string,
	log *slog.Logger,
) (string, error) {
	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if attempt > 0 {
			wait := retryBaseWait * (1 << (attempt - 1)) // 1s, 2s, 4s
			log.Warn("uploader: retrying upload",
				slog.Int("attempt", attempt),
				slog.Duration("wait", wait),
				slog.String("error", lastErr.Error()),
			)
			select {
			case <-time.After(wait):
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}

		etag, err := u.upload(ctx, task, key)
		if err == nil {
			return etag, nil
		}
		lastErr = err
	}
	return "", fmt.Errorf("upload failed after %d attempts: %w", maxRetries+1, lastErr)
}

// upload performs a single upload attempt, choosing between simple and
// multipart based on file size.
func (u *Uploader) upload(ctx context.Context, task scanner.FileTask, key string) (string, error) {
	if task.Info.Size() > multipartThreshold {
		return u.store.MultipartUpload(ctx, key, task.SourcePath, task.Info.Size())
	}

	f, err := os.Open(task.SourcePath)
	if err != nil {
		return "", fmt.Errorf("open %q: %w", task.SourcePath, err)
	}
	defer f.Close()

	return u.store.PutObject(ctx, key, f, task.Info.Size())
}

// isPureMD5ETag returns true when etag looks like a 32-character hex MD5
// (i.e. not a multipart ETag that contains a "-N" suffix).
func isPureMD5ETag(etag string) bool {
	if len(etag) != 32 {
		return false
	}
	for _, c := range etag {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

package engine

import (
	"log/slog"
	"time"

	"github.com/expiresync/internal/uploader"
)

// RunStats summarises the outcome of a single backup run.
type RunStats struct {
	StartTime time.Time
	EndTime   time.Time

	// Counts mirror the uploader Stats plus a scanner-level Skipped counter.
	Uploaded int64
	Bytes    int64
	Deleted  int64
	Failed   int64
	Skipped  int64 // files skipped by the incremental state check
}

// duration returns the elapsed time of the run.
func (s RunStats) duration() time.Duration {
	return s.EndTime.Sub(s.StartTime)
}

// fromUploader copies atomic counters from uploader.Stats into a RunStats.
func fromUploader(start time.Time, u *uploader.Stats) RunStats {
	return RunStats{
		StartTime: start,
		EndTime:   time.Now(),
		Uploaded:  u.Uploaded.Load(),
		Bytes:     u.Bytes.Load(),
		Deleted:   u.Deleted.Load(),
		Failed:    u.Failed.Load(),
		Skipped:   u.Skipped.Load(),
	}
}

// log emits a structured summary log line.
func (s RunStats) log(logger *slog.Logger) {
	logger.Info("engine: run completed",
		slog.Duration("duration", s.duration()),
		slog.Int64("uploaded_files", s.Uploaded),
		slog.Int64("uploaded_bytes", s.Bytes),
		slog.Int64("deleted_files", s.Deleted),
		slog.Int64("failed_files", s.Failed),
		slog.Int64("skipped_files", s.Skipped),
	)
}

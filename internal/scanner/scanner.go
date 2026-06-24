package scanner

import (
	"context"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sync"

	"github.com/expiresync/internal/config"
)

// FileTask is the unit of work produced by the Scanner and consumed by the
// Uploader. It carries everything needed to back up a single file.
type FileTask struct {
	// SourcePath is the absolute path of the file on the vePFS mount.
	SourcePath string
	// Info holds the file metadata (size, mtime, etc.).
	Info fs.FileInfo
	// DirConfig is the directory-level configuration that applies to this file.
	DirConfig config.DirectoryConfig
}

// dirJob is an internal unit of work for the scanner worker pool.
type dirJob struct {
	path      string
	depth     int
	dirConfig config.DirectoryConfig
}

// StateChecker is called for each expired file to decide whether it needs to
// be backed up. Return true to proceed, false to skip.
// Pass nil to the Scanner to skip incremental checking entirely.
type StateChecker func(sourcePath string, info fs.FileInfo) (bool, error)

// Scanner traverses one or more configured directories concurrently and sends
// expired files to the provided output channel.
type Scanner struct {
	cfg    config.ScanConfig
	logger *slog.Logger
}

// New creates a new Scanner.
func New(cfg config.ScanConfig, logger *slog.Logger) *Scanner {
	return &Scanner{cfg: cfg, logger: logger}
}

// Scan starts the concurrent directory traversal for all configured directories
// and writes FileTask values into out. It blocks until all directories have
// been fully scanned. The caller is responsible for closing out after Scan
// returns.
func (s *Scanner) Scan(
	ctx context.Context,
	dirs []config.DirectoryConfig,
	out chan<- FileTask,
	stateChecker StateChecker,
) {
	concurrency := s.cfg.ScanConcurrency
	if concurrency <= 0 {
		concurrency = 8
	}

	// dirQueue feeds directories to worker goroutines.
	// Buffer size = concurrency * 4 to keep workers busy without unbounded growth.
	dirQueue := make(chan dirJob, concurrency*4)

	// wg tracks pending jobs (both in-flight and queued).
	var wg sync.WaitGroup

	// Seed the queue with the configured root directories.
	for _, d := range dirs {
		wg.Add(1)
		dirQueue <- dirJob{path: d.Path, depth: 0, dirConfig: d}
	}

	// Start worker pool.
	var workerWg sync.WaitGroup
	workerWg.Add(concurrency)
	for i := 0; i < concurrency; i++ {
		go func() {
			defer workerWg.Done()
			for job := range dirQueue {
				s.processDir(ctx, job, dirQueue, &wg, out, stateChecker)
				wg.Done()
			}
		}()
	}

	// Close dirQueue once all jobs are drained, then wait for workers to exit.
	go func() {
		wg.Wait()
		close(dirQueue)
	}()

	workerWg.Wait()
}

// processDir reads one directory, enqueues sub-directories, and sends expired
// files to out.
func (s *Scanner) processDir(
	ctx context.Context,
	job dirJob,
	dirQueue chan<- dirJob,
	wg *sync.WaitGroup,
	out chan<- FileTask,
	stateChecker StateChecker,
) {
	if ctx.Err() != nil {
		return
	}

	entries, err := os.ReadDir(job.path)
	if err != nil {
		s.logger.Warn("scanner: read dir failed",
			slog.String("path", job.path),
			slog.String("error", err.Error()),
		)
		return
	}

	for _, entry := range entries {
		if ctx.Err() != nil {
			return
		}

		name := entry.Name()

		if entry.IsDir() {
			// Apply directory-level exclusion rules.
			if MatchesAny(name, job.dirConfig.ExcludeDirs) {
				s.logger.Debug("scanner: skipping excluded dir",
					slog.String("dir", filepath.Join(job.path, name)),
				)
				continue
			}

			// Respect max depth; 0 means unlimited.
			if job.dirConfig.MaxDepth > 0 && job.depth+1 > job.dirConfig.MaxDepth {
				continue
			}

			subPath := filepath.Join(job.path, name)
			wg.Add(1)
			dirQueue <- dirJob{
				path:      subPath,
				depth:     job.depth + 1,
				dirConfig: job.dirConfig,
			}
			continue
		}

		// Only process regular files; skip symlinks, pipes, devices, etc.
		if !entry.Type().IsRegular() {
			continue
		}

		// Apply file-level exclusion rules.
		if MatchesAny(name, job.dirConfig.ExcludeFiles) {
			continue
		}

		info, err := entry.Info()
		if err != nil {
			s.logger.Warn("scanner: stat failed",
				slog.String("file", filepath.Join(job.path, name)),
				slog.String("error", err.Error()),
			)
			continue
		}

		// Skip files that have not yet expired.
		timeField, _ := ParseTimeField(job.dirConfig.TimeField)
		if !IsExpired(info, job.dirConfig.ExpireDays, timeField) {
			continue
		}

		absPath := filepath.Join(job.path, name)

		// Incremental mode: skip files already backed up at the same mtime.
		if stateChecker != nil {
			needed, err := stateChecker(absPath, info)
			if err != nil {
				s.logger.Warn("scanner: state check failed",
					slog.String("file", absPath),
					slog.String("error", err.Error()),
				)
				// Fall through and back up the file defensively.
			} else if !needed {
				s.logger.Debug("scanner: skipping already backed-up file",
					slog.String("file", absPath),
				)
				continue
			}
		}

		s.logger.Debug("scanner: queued expired file",
			slog.String("file", absPath),
			slog.Time("mtime", info.ModTime()),
			slog.Int64("size", info.Size()),
		)

		out <- FileTask{
			SourcePath: absPath,
			Info:       info,
			DirConfig:  job.dirConfig,
		}
	}
}

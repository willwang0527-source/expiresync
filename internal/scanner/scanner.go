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
	seen   inodeSet
}

// inodeSet is a concurrent-safe set for deduplicating hard-linked files.
type inodeSet struct {
	mu sync.Mutex
	m  map[fileID]struct{}
}

func (s *inodeSet) init() {
	s.m = make(map[fileID]struct{})
}

// Add returns true if the id was newly added, false if already seen.
func (s *inodeSet) Add(id fileID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.m[id]; exists {
		return false
	}
	s.m[id] = struct{}{}
	return true
}

// New creates a new Scanner.
func New(cfg config.ScanConfig, logger *slog.Logger) *Scanner {
	sc := &Scanner{cfg: cfg, logger: logger}
	sc.seen.init()
	return sc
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

	// Use an unbounded job queue to prevent deadlock when many subdirectories
	// are discovered simultaneously by worker goroutines.
	jobs := newJobQueue()

	// Seed with configured root directories.
	for _, d := range dirs {
		jobs.Push(dirJob{path: d.Path, depth: 0, dirConfig: d})
	}

	// Start worker pool.
	var wg sync.WaitGroup
	wg.Add(concurrency)
	for i := 0; i < concurrency; i++ {
		go func() {
			defer wg.Done()
			for {
				job, ok := jobs.Pop(ctx)
				if !ok {
					return // queue closed or context cancelled
				}
				s.processDir(ctx, job, jobs, out, stateChecker)
				jobs.Done()
			}
		}()
	}

	// Wait for all jobs to complete, then signal workers to stop.
	jobs.Wait()
	jobs.Close()
	wg.Wait()
}

// processDir reads one directory, enqueues sub-directories, and sends expired
// files to out.
func (s *Scanner) processDir(
	ctx context.Context,
	job dirJob,
	jobs *jobQueue,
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
			jobs.Push(dirJob{
				path:      subPath,
				depth:     job.depth + 1,
				dirConfig: job.dirConfig,
			})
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

		// Deduplicate hard-linked files by inode.
		if id, ok := getFileID(info); ok {
			if !s.seen.Add(id) {
				s.logger.Debug("scanner: skipping hardlink duplicate",
					slog.String("file", filepath.Join(job.path, name)),
				)
				continue
			}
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
			slog.Int64("size", info.Size()),
		)

		// Send to output channel. Use select to respect ctx cancellation
		// and avoid blocking indefinitely if the consumer is gone.
		select {
		case out <- FileTask{
			SourcePath: absPath,
			Info:       info,
			DirConfig:  job.dirConfig,
		}:
		case <-ctx.Done():
			return
		}
	}
}

// ── jobQueue: unbounded, concurrency-safe work queue ──────────────────────────

type jobQueue struct {
	mu      sync.Mutex
	cond    *sync.Cond
	jobs    []dirJob
	pending int // jobs pushed but not yet Done()
	closed  bool
}

func newJobQueue() *jobQueue {
	jq := &jobQueue{}
	jq.cond = sync.NewCond(&jq.mu)
	return jq
}

// Push adds a job to the queue.
func (q *jobQueue) Push(j dirJob) {
	q.mu.Lock()
	q.jobs = append(q.jobs, j)
	q.pending++
	q.mu.Unlock()
	q.cond.Signal()
}

// Pop blocks until a job is available or the queue is closed/ctx cancelled.
// Returns (job, true) on success, or (zero, false) if done.
func (q *jobQueue) Pop(ctx context.Context) (dirJob, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()

	for len(q.jobs) == 0 && !q.closed {
		// Check context before waiting.
		if ctx.Err() != nil {
			return dirJob{}, false
		}
		// Use a goroutine to wake us on ctx cancellation.
		done := make(chan struct{})
		go func() {
			select {
			case <-ctx.Done():
				q.cond.Broadcast()
			case <-done:
			}
		}()
		q.cond.Wait()
		close(done)
	}

	if q.closed || ctx.Err() != nil {
		if len(q.jobs) == 0 {
			return dirJob{}, false
		}
	}

	if len(q.jobs) == 0 {
		return dirJob{}, false
	}

	j := q.jobs[0]
	q.jobs = q.jobs[1:]
	return j, true
}

// Done marks one job as completed.
func (q *jobQueue) Done() {
	q.mu.Lock()
	q.pending--
	if q.pending == 0 {
		q.cond.Broadcast()
	}
	q.mu.Unlock()
}

// Wait blocks until all pending jobs are done.
func (q *jobQueue) Wait() {
	q.mu.Lock()
	for q.pending > 0 {
		q.cond.Wait()
	}
	q.mu.Unlock()
}

// Close signals all waiting Pop calls to return false.
func (q *jobQueue) Close() {
	q.mu.Lock()
	q.closed = true
	q.mu.Unlock()
	q.cond.Broadcast()
}

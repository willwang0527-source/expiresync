package engine

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/expiresync/internal/config"
	"github.com/expiresync/internal/scanner"
	"github.com/expiresync/internal/state"
	"github.com/expiresync/internal/storage"
	"github.com/expiresync/internal/uploader"
)

// Engine orchestrates a single backup run: scan → queue → upload.
type Engine struct {
	cfg     *config.Config
	store   storage.ObjectStorage
	stateDB *state.DB
	logger  *slog.Logger

	// mu guards running to prevent overlapping executions.
	mu      sync.Mutex
	running bool
}

// New creates an Engine with the given dependencies.
func New(
	cfg *config.Config,
	store storage.ObjectStorage,
	stateDB *state.DB,
	logger *slog.Logger,
) *Engine {
	return &Engine{
		cfg:     cfg,
		store:   store,
		stateDB: stateDB,
		logger:  logger,
	}
}

// Run executes one complete backup cycle. If a previous run is still in
// progress it logs a warning and returns immediately (no overlap).
func (e *Engine) Run(ctx context.Context) {
	// Guard against overlapping runs (e.g. slow scan + frequent schedule).
	e.mu.Lock()
	if e.running {
		e.mu.Unlock()
		e.logger.Warn("engine: previous run still in progress, skipping this trigger")
		return
	}
	e.running = true
	e.mu.Unlock()

	defer func() {
		e.mu.Lock()
		e.running = false
		e.mu.Unlock()
	}()

	start := time.Now()
	e.logger.Info("engine: run started")

	scanCfg := e.cfg.Scan

	// Build the bounded file task queue that decouples scanner from uploader.
	queueSize := scanCfg.QueueSize
	if queueSize <= 0 {
		queueSize = 1000
	}
	fileQueue := make(chan scanner.FileTask, queueSize)

	// Prepare the uploader worker pool.
	up := uploader.New(
		e.store,
		e.stateDB,
		scanCfg.UploadConcurrency,
		e.logger,
	)

	// Build the state checker for incremental mode.
	var stateChecker scanner.StateChecker
	if scanCfg.Incremental {
		stateChecker = func(sourcePath string, info fs.FileInfo) (bool, error) {
			return e.stateDB.NeedsBackup(sourcePath, info.ModTime())
		}
	}

	// Run scanner and uploader concurrently.
	var wg sync.WaitGroup
	wg.Add(2)

	// Scanner goroutine.
	go func() {
		defer wg.Done()
		defer close(fileQueue)

		sc := scanner.New(scanCfg, e.logger)
		sc.Scan(ctx, e.cfg.Directories, fileQueue, stateChecker)
	}()

	// Uploader goroutine.
	go func() {
		defer wg.Done()
		up.Run(ctx, fileQueue)
	}()

	wg.Wait()

	stats := fromUploader(start, &up.Stats)
	stats.log(e.logger)
}

// DryRun performs a scan-only pass, listing all files that would be backed up
// without actually uploading or deleting anything.
// Results are always printed to stdout regardless of the logging.output config.
func (e *Engine) DryRun(ctx context.Context) {
	e.logger.Info("[dry-run] starting scan")

	scanCfg := e.cfg.Scan

	// Build the state checker for incremental mode.
	var stateChecker scanner.StateChecker
	if scanCfg.Incremental {
		stateChecker = func(sourcePath string, info fs.FileInfo) (bool, error) {
			return e.stateDB.NeedsBackup(sourcePath, info.ModTime())
		}
	}

	fileQueue := make(chan scanner.FileTask, scanCfg.QueueSize)

	// Track per-directory stats.
	type dirStats struct {
		count       int64
		bytes       int64
		deleteCount int64
	}
	dirMap := make(map[string]*dirStats)

	var totalFiles int64
	var totalBytes int64
	var totalDelete int64

	// Run scanner in a goroutine.
	go func() {
		sc := scanner.New(scanCfg, e.logger)
		sc.Scan(ctx, e.cfg.Directories, fileQueue, stateChecker)
		close(fileQueue)
	}()

	// Consume tasks and collect info.
	fmt.Fprintln(os.Stdout, "")
	fmt.Fprintln(os.Stdout, "[dry-run] Scanning expired files...")
	fmt.Fprintln(os.Stdout, "──────────────────────────────────────────────────────────────")

	for task := range fileQueue {
		key := storage.BuildKey(task.DirConfig.Path, task.SourcePath, task.DirConfig.Prefix)

		delMark := ""
		if task.DirConfig.DeleteAfterBackup {
			delMark = " [will delete]"
		}

		fmt.Fprintf(os.Stdout, "  %-60s %10s  mtime=%s%s\n",
			task.SourcePath,
			humanSize(task.Info.Size()),
			task.Info.ModTime().Format("2006-01-02"),
			delMark,
		)

		// Also write to log file for record keeping.
		e.logger.Info("[dry-run] file",
			slog.String("path", task.SourcePath),
			slog.String("key", key),
			slog.String("size", humanSize(task.Info.Size())),
			slog.Time("mtime", task.Info.ModTime()),
			slog.Bool("will_delete", task.DirConfig.DeleteAfterBackup),
		)

		totalFiles++
		totalBytes += task.Info.Size()

		ds, ok := dirMap[task.DirConfig.Path]
		if !ok {
			ds = &dirStats{}
			dirMap[task.DirConfig.Path] = ds
		}
		ds.count++
		ds.bytes += task.Info.Size()
		if task.DirConfig.DeleteAfterBackup {
			ds.deleteCount++
			totalDelete++
		}
	}

	// Print summary to stdout.
	fmt.Fprintln(os.Stdout, "")
	fmt.Fprintln(os.Stdout, "──────────────────────────────────────────────────────────────")
	fmt.Fprintln(os.Stdout, "[dry-run] Summary per directory:")
	for dir, ds := range dirMap {
		fmt.Fprintf(os.Stdout, "  %-50s  files: %d  size: %s  will_delete: %d\n",
			dir, ds.count, humanSize(ds.bytes), ds.deleteCount)
	}
	fmt.Fprintln(os.Stdout, "")
	fmt.Fprintln(os.Stdout, "──────────────────────────────────────────────────────────────")
	fmt.Fprintf(os.Stdout, "[dry-run] Total files:       %d\n", totalFiles)
	fmt.Fprintf(os.Stdout, "[dry-run] Total size:        %s\n", humanSize(totalBytes))
	fmt.Fprintf(os.Stdout, "[dry-run] Will delete:       %d\n", totalDelete)
	fmt.Fprintln(os.Stdout, "──────────────────────────────────────────────────────────────")
	fmt.Fprintln(os.Stdout, "")

	// Also log totals.
	e.logger.Info("[dry-run] totals",
		slog.Int64("total_files", totalFiles),
		slog.String("total_size", humanSize(totalBytes)),
		slog.Int64("will_delete", totalDelete),
	)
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

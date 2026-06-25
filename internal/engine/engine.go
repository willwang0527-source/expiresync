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

// Status represents the current engine state.
type Status string

const (
	StatusIdle    Status = "idle"
	StatusRunning Status = "running"
	StatusPaused  Status = "paused"
)

// Progress holds real-time info about the current task.
type Progress struct {
	CurrentFile string  `json:"current_file"`
	FileSize    int64   `json:"file_size"`
	PartsDone   int     `json:"parts_done"`
	PartsTotal  int     `json:"parts_total"`
	Percent     float64 `json:"percent"`
	SpeedMBps   float64 `json:"speed_mbps"`
}

// RunResult holds the outcome of a completed run.
type RunResult struct {
	StartTime time.Time `json:"start_time"`
	EndTime   time.Time `json:"end_time"`
	Duration  string    `json:"duration"`
	Uploaded  int64     `json:"uploaded_files"`
	Bytes     int64     `json:"uploaded_bytes"`
	Deleted   int64     `json:"deleted_files"`
	Failed    int64     `json:"failed_files"`
	Skipped   int64     `json:"skipped_files"`
}

// Engine orchestrates backup runs: scan → queue → upload.
type Engine struct {
	cfg     *config.Config
	store   storage.ObjectStorage
	stateDB *state.DB
	logger  *slog.Logger

	mu       sync.Mutex
	status   Status
	cancel   context.CancelFunc // cancels the current run
	paused   bool
	progress *Progress
	lastRun  *RunResult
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
		status:  StatusIdle,
	}
}

// GetStatus returns the current engine status.
func (e *Engine) GetStatus() Status {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.paused {
		return StatusPaused
	}
	return e.status
}

// GetProgress returns the current transfer progress (nil if idle).
func (e *Engine) GetProgress() *Progress {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.progress == nil {
		return nil
	}
	p := *e.progress
	return &p
}

// GetLastRun returns the result of the most recent completed run.
func (e *Engine) GetLastRun() *RunResult {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.lastRun
}

// IsPaused returns whether scheduling is paused.
func (e *Engine) IsPaused() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.paused
}

// SetPaused sets the paused state.
func (e *Engine) SetPaused(p bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.paused = p
}

// Stop cancels the currently running task (if any).
func (e *Engine) Stop() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cancel != nil {
		e.cancel()
	}
}

// SetProgress updates the current transfer progress (called by uploader).
func (e *Engine) SetProgress(p *Progress) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.progress = p
}

// GetConfig returns the current config.
func (e *Engine) GetConfig() *config.Config {
	return e.cfg
}

// GetStateDB returns the state database.
func (e *Engine) GetStateDB() *state.DB {
	return e.stateDB
}

// Run executes one complete backup cycle. If already running, returns immediately.
func (e *Engine) Run(ctx context.Context) {
	e.mu.Lock()
	if e.status == StatusRunning {
		e.mu.Unlock()
		e.logger.Warn("engine: previous run still in progress, skipping")
		return
	}
	if e.paused {
		e.mu.Unlock()
		e.logger.Info("engine: scheduling is paused, skipping trigger")
		return
	}
	e.status = StatusRunning
	runCtx, cancel := context.WithCancel(ctx)
	e.cancel = cancel
	e.mu.Unlock()

	defer func() {
		cancel()
		e.mu.Lock()
		e.status = StatusIdle
		e.cancel = nil
		e.progress = nil
		e.mu.Unlock()
	}()

	start := time.Now()
	e.logger.Info("engine: run started")

	scanCfg := e.cfg.Scan
	queueSize := scanCfg.QueueSize
	if queueSize <= 0 {
		queueSize = 1000
	}
	fileQueue := make(chan scanner.FileTask, queueSize)

	up := uploader.New(e.store, e.stateDB, scanCfg.UploadConcurrency, e.logger)

	// Wire progress reporting for the Web UI.
	up.OnProgress = func(file string, size int64, partsDone, partsTotal int, percent, speedMBps float64) {
		e.SetProgress(&Progress{
			CurrentFile: file,
			FileSize:    size,
			PartsDone:   partsDone,
			PartsTotal:  partsTotal,
			Percent:     percent,
			SpeedMBps:   speedMBps,
		})
	}

	var stateChecker scanner.StateChecker
	if scanCfg.Incremental {
		stateChecker = func(sourcePath string, info fs.FileInfo) (bool, error) {
			return e.stateDB.NeedsBackup(sourcePath, info.ModTime())
		}
	}

	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		defer close(fileQueue)
		sc := scanner.New(scanCfg, e.logger)
		sc.Scan(runCtx, e.cfg.Directories, fileQueue, stateChecker)
	}()

	go func() {
		defer wg.Done()
		up.Run(runCtx, fileQueue)
	}()

	wg.Wait()

	result := &RunResult{
		StartTime: start,
		EndTime:   time.Now(),
		Duration:  time.Since(start).Round(time.Second).String(),
		Uploaded:  up.Stats.Uploaded.Load(),
		Bytes:     up.Stats.Bytes.Load(),
		Deleted:   up.Stats.Deleted.Load(),
		Failed:    up.Stats.Failed.Load(),
		Skipped:   up.Stats.Skipped.Load(),
	}

	e.mu.Lock()
	e.lastRun = result
	e.mu.Unlock()

	e.logger.Info("engine: run completed",
		slog.String("duration", result.Duration),
		slog.Int64("uploaded_files", result.Uploaded),
		slog.Int64("uploaded_bytes", result.Bytes),
		slog.Int64("deleted_files", result.Deleted),
		slog.Int64("failed_files", result.Failed),
		slog.Int64("skipped_files", result.Skipped),
	)
}

// DryRun performs a scan-only pass and prints results to stdout (CLI mode).
func (e *Engine) DryRun(ctx context.Context) []DryRunFile {
	files := e.DryRunQuiet(ctx)

	// Print to stdout for CLI users.
	fmt.Fprintln(os.Stdout, "")
	fmt.Fprintln(os.Stdout, "[dry-run] Scanning expired files...")
	fmt.Fprintln(os.Stdout, "──────────────────────────────────────────────────────────────")
	var totalBytes int64
	var totalDelete int64
	for _, f := range files {
		delMark := ""
		if f.WillDelete {
			delMark = " [will delete]"
			totalDelete++
		}
		fmt.Fprintf(os.Stdout, "  %-60s %10s  mtime=%s%s\n",
			f.Path, f.SizeHuman, f.Mtime.Format("2006-01-02"), delMark)
		totalBytes += f.Size
	}
	fmt.Fprintln(os.Stdout, "")
	fmt.Fprintln(os.Stdout, "──────────────────────────────────────────────────────────────")
	fmt.Fprintf(os.Stdout, "[dry-run] Total files:       %d\n", len(files))
	fmt.Fprintf(os.Stdout, "[dry-run] Total size:        %s\n", humanSize(totalBytes))
	fmt.Fprintf(os.Stdout, "[dry-run] Will delete:       %d\n", totalDelete)
	fmt.Fprintln(os.Stdout, "──────────────────────────────────────────────────────────────")
	fmt.Fprintln(os.Stdout, "")

	return files
}

// DryRunQuiet performs a scan-only pass and returns results without printing
// to stdout. Used by the Web API.
func (e *Engine) DryRunQuiet(ctx context.Context) []DryRunFile {
	e.logger.Info("[dry-run] starting scan")

	scanCfg := e.cfg.Scan

	var stateChecker scanner.StateChecker
	if scanCfg.Incremental {
		stateChecker = func(sourcePath string, info fs.FileInfo) (bool, error) {
			return e.stateDB.NeedsBackup(sourcePath, info.ModTime())
		}
	}

	fileQueue := make(chan scanner.FileTask, scanCfg.QueueSize)
	var files []DryRunFile

	go func() {
		sc := scanner.New(scanCfg, e.logger)
		sc.Scan(ctx, e.cfg.Directories, fileQueue, stateChecker)
		close(fileQueue)
	}()

	for task := range fileQueue {
		key := storage.BuildKey(task.DirConfig.Path, task.SourcePath, task.DirConfig.Prefix)
		files = append(files, DryRunFile{
			Path:       task.SourcePath,
			Key:        key,
			Size:       task.Info.Size(),
			SizeHuman:  humanSize(task.Info.Size()),
			Mtime:      task.Info.ModTime(),
			WillDelete: task.DirConfig.DeleteAfterBackup,
			Directory:  task.DirConfig.Path,
		})
	}

	return files
}

// DryRunFile represents a single file in dry-run output.
type DryRunFile struct {
	Path       string    `json:"path"`
	Key        string    `json:"key"`
	Size       int64     `json:"size"`
	SizeHuman  string    `json:"size_human"`
	Mtime      time.Time `json:"mtime"`
	WillDelete bool      `json:"will_delete"`
	Directory  string    `json:"directory"`
}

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

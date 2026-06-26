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
// Shows real-time progress during scanning.
// If more than 100 files are found, saves results to a CSV file.
func (e *Engine) DryRun(ctx context.Context) []DryRunFile {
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
	var totalBytes int64

	go func() {
		sc := scanner.New(scanCfg, e.logger)
		sc.Scan(ctx, e.cfg.Directories, fileQueue, stateChecker)
		close(fileQueue)
	}()

	// Consume with real-time progress.
	fmt.Fprintf(os.Stdout, "\r[dry-run] Scanning... 0 files found | 0 B")
	var totalDisk int64
	for {
		select {
		case task, ok := <-fileQueue:
			if !ok {
				goto done
			}
			key := storage.BuildKey(task.DirConfig.Path, task.SourcePath, task.DirConfig.Prefix)
			timeField, _ := scanner.ParseTimeField(task.DirConfig.TimeField)
			fileTime := scanner.GetFileTime(task.Info, timeField)
			fieldName := string(timeField)
			if fieldName == "" {
				fieldName = "mtime"
			}
			f := DryRunFile{
				Path:       task.SourcePath,
				Key:        key,
				Size:       task.Info.Size(),
				SizeHuman:  humanSize(task.Info.Size()),
				DiskUsage:  getDiskUsage(task.Info),
				DiskHuman:  humanSize(getDiskUsage(task.Info)),
				FileTime:   fileTime,
				TimeField:  fieldName,
				WillDelete: task.DirConfig.DeleteAfterBackup,
				Directory:  task.DirConfig.Path,
			}
			files = append(files, f)
			totalBytes += f.Size
			totalDisk += f.DiskUsage
			fmt.Fprintf(os.Stdout, "\r[dry-run] Scanning... %d files found | %s        ",
				len(files), humanSize(totalBytes))
		case <-ctx.Done():
			// Ctrl+C: drain remaining and exit immediately.
			fmt.Fprintf(os.Stdout, "\r[dry-run] Interrupted.                                        \n")
			goto done
		}
	}
done:
	// Clear progress line.
	fmt.Fprintf(os.Stdout, "\r%80s\r", "")

	var totalDelete int64
	for _, f := range files {
		if f.WillDelete {
			totalDelete++
		}
	}

	const maxInlineFiles = 100

	if len(files) <= maxInlineFiles {
		// Print full list to terminal.
		fmt.Fprintln(os.Stdout, "[dry-run] Scanning expired files...")
		fmt.Fprintln(os.Stdout, "──────────────────────────────────────────────────────────────")
		for _, f := range files {
			delMark := ""
			if f.WillDelete {
				delMark = " [will delete]"
			}
			fmt.Fprintf(os.Stdout, "  %-60s %10s  %s=%s%s\n",
				f.Path, f.SizeHuman, f.TimeField, f.FileTime.Format("2006-01-02"), delMark)
		}
		fmt.Fprintln(os.Stdout, "")
	} else {
		// Save to CSV file(s), split at 100MB.
		csvBase := fmt.Sprintf("expiresync-dryrun-%s.csv", time.Now().Format("20060102-150405"))
		savedFiles, err := writeDryRunCSV(csvBase, files)
		if err != nil {
			fmt.Fprintf(os.Stderr, "[dry-run] Warning: failed to write CSV: %v\n", err)
		} else if len(savedFiles) == 1 {
			fmt.Fprintf(os.Stdout, "[dry-run] %d files found. Full list saved to: ./%s\n", len(files), savedFiles[0])
		} else {
			fmt.Fprintf(os.Stdout, "[dry-run] %d files found. Full list saved to %d files:\n", len(files), len(savedFiles))
			for _, name := range savedFiles {
				fmt.Fprintf(os.Stdout, "          ./%s\n", name)
			}
		}
		fmt.Fprintln(os.Stdout, "")
	}

	fmt.Fprintln(os.Stdout, "──────────────────────────────────────────────────────────────")
	fmt.Fprintf(os.Stdout, "[dry-run] Total files:       %d\n", len(files))
	fmt.Fprintf(os.Stdout, "[dry-run] Total size:        %s (logical)\n", humanSize(totalBytes))
	fmt.Fprintf(os.Stdout, "[dry-run] Disk usage:        %s (actual blocks)\n", humanSize(totalDisk))
	fmt.Fprintf(os.Stdout, "[dry-run] Will delete:       %d\n", totalDelete)
	fmt.Fprintln(os.Stdout, "──────────────────────────────────────────────────────────────")
	fmt.Fprintln(os.Stdout, "")

	return files
}

// writeDryRunCSV writes the dry-run results to CSV file(s), splitting at maxCSVSize.
// Returns the list of file names created.
func writeDryRunCSV(baseName string, files []DryRunFile) ([]string, error) {
	const maxCSVSize = 100 * 1024 * 1024 // 100 MB

	header := "path,key,size_bytes,size_human,disk_usage_bytes,disk_human,time_field,time_value,will_delete,directory\n"

	var (
		createdFiles []string
		partNum      = 1
		currentSize  int64
		currentFile  *os.File
	)

	openNext := func() error {
		if currentFile != nil {
			currentFile.Close()
		}
		name := baseName
		if partNum > 1 || currentSize > 0 {
			// Use part numbering: base-part001.csv, base-part002.csv
			ext := ".csv"
			base := baseName[:len(baseName)-len(ext)]
			name = fmt.Sprintf("%s-part%03d%s", base, partNum, ext)
		}
		f, err := os.Create(name)
		if err != nil {
			return err
		}
		currentFile = f
		createdFiles = append(createdFiles, name)
		currentSize = int64(len(header))
		f.WriteString(header)
		partNum++
		return nil
	}

	// Open first file.
	if err := openNext(); err != nil {
		return nil, err
	}

	for _, file := range files {
		line := fmt.Sprintf("%s,%s,%d,%s,%d,%s,%s,%s,%t,%s\n",
			file.Path, file.Key, file.Size, file.SizeHuman,
			file.DiskUsage, file.DiskHuman,
			file.TimeField, file.FileTime.Format("2006-01-02"),
			file.WillDelete, file.Directory)

		// Check if adding this line would exceed the limit.
		if currentSize+int64(len(line)) > maxCSVSize {
			if err := openNext(); err != nil {
				currentFile.Close()
				return createdFiles, err
			}
		}

		currentFile.WriteString(line)
		currentSize += int64(len(line))
	}

	if currentFile != nil {
		currentFile.Close()
	}

	// If only one file was created, rename to the original baseName (no part suffix).
	if len(createdFiles) == 1 && createdFiles[0] != baseName {
		os.Rename(createdFiles[0], baseName)
		createdFiles[0] = baseName
	}

	return createdFiles, nil
}

// DryRunQuiet performs a scan-only pass and returns results without printing
// to stdout. Used by the Web API. Respects ctx cancellation.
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

	for {
		select {
		case task, ok := <-fileQueue:
			if !ok {
				return files
			}
			key := storage.BuildKey(task.DirConfig.Path, task.SourcePath, task.DirConfig.Prefix)
			timeField, _ := scanner.ParseTimeField(task.DirConfig.TimeField)
			fileTime := scanner.GetFileTime(task.Info, timeField)
			fieldName := string(timeField)
			if fieldName == "" {
				fieldName = "mtime"
			}
			files = append(files, DryRunFile{
				Path:       task.SourcePath,
				Key:        key,
				Size:       task.Info.Size(),
				SizeHuman:  humanSize(task.Info.Size()),
				DiskUsage:  getDiskUsage(task.Info),
				DiskHuman:  humanSize(getDiskUsage(task.Info)),
				FileTime:   fileTime,
				TimeField:  fieldName,
				WillDelete: task.DirConfig.DeleteAfterBackup,
				Directory:  task.DirConfig.Path,
			})
		case <-ctx.Done():
			return files
		}
	}
}

// DryRunFile represents a single file in dry-run output.
type DryRunFile struct {
	Path       string    `json:"path"`
	Key        string    `json:"key"`
	Size       int64     `json:"size"`
	SizeHuman  string    `json:"size_human"`
	DiskUsage  int64     `json:"disk_usage"`
	DiskHuman  string    `json:"disk_human"`
	FileTime   time.Time `json:"file_time"`
	TimeField  string    `json:"time_field"`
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

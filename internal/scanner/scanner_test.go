package scanner

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/expiresync/internal/config"
)

// makeFile creates a file at path with the given content and sets its mtime.
func makeFile(t *testing.T, path string, content string, mtime time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatalf("chtimes %s: %v", path, err)
	}
}

// defaultDirConfig returns a minimal DirectoryConfig for a given root.
func defaultDirConfig(root string, expireDays int) config.DirectoryConfig {
	return config.DirectoryConfig{
		Path:       root,
		ExpireDays: expireDays,
	}
}

// runScan is a helper that runs a scan and collects all FileTask source paths.
func runScan(t *testing.T, scanCfg config.ScanConfig, dirs []config.DirectoryConfig, checker StateChecker) []string {
	t.Helper()
	sc := New(scanCfg, noopLogger())
	out := make(chan FileTask, 256)
	go func() {
		sc.Scan(context.Background(), dirs, out, checker)
		close(out)
	}()

	var paths []string
	for task := range out {
		paths = append(paths, task.SourcePath)
	}
	sort.Strings(paths)
	return paths
}

func defaultScanCfg() config.ScanConfig {
	return config.ScanConfig{
		ScanConcurrency: 4,
		QueueSize:       256,
	}
}

// ── Tests ─────────────────────────────────────────────────────────────────────

func TestScanner_ExpiredFilesAreQueued(t *testing.T) {
	root := t.TempDir()
	old := time.Now().Add(-40 * 24 * time.Hour) // 40 days ago → expired (threshold 30)
	recent := time.Now().Add(-5 * 24 * time.Hour) // 5 days ago → not expired

	makeFile(t, filepath.Join(root, "expired.log"), "data", old)
	makeFile(t, filepath.Join(root, "recent.log"), "data", recent)

	paths := runScan(t, defaultScanCfg(), []config.DirectoryConfig{
		defaultDirConfig(root, 30),
	}, nil)

	if len(paths) != 1 {
		t.Fatalf("expected 1 expired file, got %d: %v", len(paths), paths)
	}
	if filepath.Base(paths[0]) != "expired.log" {
		t.Errorf("expected expired.log, got %s", paths[0])
	}
}

func TestScanner_NoFilesWhenNoneExpired(t *testing.T) {
	root := t.TempDir()
	makeFile(t, filepath.Join(root, "fresh.log"), "data", time.Now().Add(-1*time.Hour))

	paths := runScan(t, defaultScanCfg(), []config.DirectoryConfig{
		defaultDirConfig(root, 30),
	}, nil)

	if len(paths) != 0 {
		t.Errorf("expected 0 files, got %d: %v", len(paths), paths)
	}
}

func TestScanner_RecursiveSubdirectories(t *testing.T) {
	root := t.TempDir()
	old := time.Now().Add(-60 * 24 * time.Hour)

	makeFile(t, filepath.Join(root, "a", "file1.log"), "x", old)
	makeFile(t, filepath.Join(root, "a", "b", "file2.log"), "x", old)
	makeFile(t, filepath.Join(root, "file3.log"), "x", old)

	paths := runScan(t, defaultScanCfg(), []config.DirectoryConfig{
		defaultDirConfig(root, 30),
	}, nil)

	if len(paths) != 3 {
		t.Errorf("expected 3 files, got %d: %v", len(paths), paths)
	}
}

func TestScanner_ExcludeFiles(t *testing.T) {
	root := t.TempDir()
	old := time.Now().Add(-40 * 24 * time.Hour)

	makeFile(t, filepath.Join(root, "keep.log"), "x", old)
	makeFile(t, filepath.Join(root, "skip.tmp"), "x", old)
	makeFile(t, filepath.Join(root, "skip2.tmp"), "x", old)

	paths := runScan(t, defaultScanCfg(), []config.DirectoryConfig{
		{
			Path:         root,
			ExpireDays:   30,
			ExcludeFiles: []string{"*.tmp"},
		},
	}, nil)

	if len(paths) != 1 {
		t.Fatalf("expected 1 file, got %d: %v", len(paths), paths)
	}
	if filepath.Base(paths[0]) != "keep.log" {
		t.Errorf("expected keep.log, got %s", paths[0])
	}
}

func TestScanner_ExcludeDirs(t *testing.T) {
	root := t.TempDir()
	old := time.Now().Add(-40 * 24 * time.Hour)

	makeFile(t, filepath.Join(root, "included", "file.log"), "x", old)
	makeFile(t, filepath.Join(root, "tmp_cache", "file.log"), "x", old)
	makeFile(t, filepath.Join(root, "tmp_work", "deep", "file.log"), "x", old)

	paths := runScan(t, defaultScanCfg(), []config.DirectoryConfig{
		{
			Path:        root,
			ExpireDays:  30,
			ExcludeDirs: []string{"tmp_*"},
		},
	}, nil)

	if len(paths) != 1 {
		t.Fatalf("expected 1 file, got %d: %v", len(paths), paths)
	}
	if filepath.Base(paths[0]) != "file.log" {
		t.Errorf("expected included/file.log, got %s", paths[0])
	}
}

func TestScanner_MaxDepth(t *testing.T) {
	root := t.TempDir()
	old := time.Now().Add(-40 * 24 * time.Hour)

	makeFile(t, filepath.Join(root, "depth0.log"), "x", old)          // depth 0 — included
	makeFile(t, filepath.Join(root, "a", "depth1.log"), "x", old)      // depth 1 — included
	makeFile(t, filepath.Join(root, "a", "b", "depth2.log"), "x", old) // depth 2 — excluded (max 1)

	paths := runScan(t, defaultScanCfg(), []config.DirectoryConfig{
		{
			Path:       root,
			ExpireDays: 30,
			MaxDepth:   1,
		},
	}, nil)

	if len(paths) != 2 {
		t.Errorf("expected 2 files (depth 0 and 1), got %d: %v", len(paths), paths)
	}
}

func TestScanner_MaxDepthZeroMeansUnlimited(t *testing.T) {
	root := t.TempDir()
	old := time.Now().Add(-40 * 24 * time.Hour)

	makeFile(t, filepath.Join(root, "a", "b", "c", "d", "deep.log"), "x", old)

	paths := runScan(t, defaultScanCfg(), []config.DirectoryConfig{
		{Path: root, ExpireDays: 30, MaxDepth: 0},
	}, nil)

	if len(paths) != 1 {
		t.Errorf("expected 1 file, got %d: %v", len(paths), paths)
	}
}

func TestScanner_IncrementalSkipsAlreadyBacked(t *testing.T) {
	root := t.TempDir()
	old := time.Now().Add(-40 * 24 * time.Hour)

	makeFile(t, filepath.Join(root, "new.log"), "x", old)
	makeFile(t, filepath.Join(root, "done.log"), "x", old)

	// stateChecker: "done.log" is already backed up (same mtime).
	checker := func(sourcePath string, info fs.FileInfo) (bool, error) {
		if filepath.Base(sourcePath) == "done.log" {
			return false, nil // already backed up → skip
		}
		return true, nil
	}

	paths := runScan(t, defaultScanCfg(), []config.DirectoryConfig{
		defaultDirConfig(root, 30),
	}, checker)

	if len(paths) != 1 {
		t.Fatalf("expected 1 file, got %d: %v", len(paths), paths)
	}
	if filepath.Base(paths[0]) != "new.log" {
		t.Errorf("expected new.log, got %s", paths[0])
	}
}

func TestScanner_MultipleDirs(t *testing.T) {
	root1 := t.TempDir()
	root2 := t.TempDir()
	old := time.Now().Add(-40 * 24 * time.Hour)

	makeFile(t, filepath.Join(root1, "file1.log"), "x", old)
	makeFile(t, filepath.Join(root2, "file2.log"), "x", old)

	paths := runScan(t, defaultScanCfg(), []config.DirectoryConfig{
		defaultDirConfig(root1, 30),
		defaultDirConfig(root2, 30),
	}, nil)

	if len(paths) != 2 {
		t.Errorf("expected 2 files, got %d: %v", len(paths), paths)
	}
}

func TestScanner_EmptyDirectory(t *testing.T) {
	root := t.TempDir()

	paths := runScan(t, defaultScanCfg(), []config.DirectoryConfig{
		defaultDirConfig(root, 30),
	}, nil)

	if len(paths) != 0 {
		t.Errorf("expected 0 files in empty dir, got %d", len(paths))
	}
}

func TestScanner_DirConfigPassedToTask(t *testing.T) {
	root := t.TempDir()
	old := time.Now().Add(-40 * 24 * time.Hour)
	makeFile(t, filepath.Join(root, "file.log"), "x", old)

	dirCfg := config.DirectoryConfig{
		Path:              root,
		ExpireDays:        30,
		DeleteAfterBackup: true,
		Prefix:            "my/prefix",
	}

	sc := New(defaultScanCfg(), noopLogger())
	out := make(chan FileTask, 10)
	go func() {
		sc.Scan(context.Background(), []config.DirectoryConfig{dirCfg}, out, nil)
		close(out)
	}()

	var tasks []FileTask
	for task := range out {
		tasks = append(tasks, task)
	}

	if len(tasks) != 1 {
		t.Fatalf("expected 1 task, got %d", len(tasks))
	}
	if tasks[0].DirConfig.Prefix != "my/prefix" {
		t.Errorf("DirConfig.Prefix = %q, want %q", tasks[0].DirConfig.Prefix, "my/prefix")
	}
	if !tasks[0].DirConfig.DeleteAfterBackup {
		t.Error("DirConfig.DeleteAfterBackup should be true")
	}
}

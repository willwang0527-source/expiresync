package state

import (
	"path/filepath"
	"testing"
	"time"
)

// openTestDB creates a temporary SQLite DB for testing and registers cleanup.
func openTestDB(t *testing.T) *DB {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "test-state.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestNeedsBackup_NoRecord(t *testing.T) {
	db := openTestDB(t)
	needed, err := db.NeedsBackup("/some/file.txt", time.Now())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !needed {
		t.Error("expected NeedsBackup=true for unknown file, got false")
	}
}

func TestNeedsBackup_AlreadyBackedUpSameMtime(t *testing.T) {
	db := openTestDB(t)
	mtime := time.Now().Add(-24 * time.Hour).Truncate(time.Second)

	// Insert a backup record.
	err := db.Upsert(Record{
		SourcePath: "/data/file.txt",
		TOSKey:     "backup/file.txt",
		FileSize:   1024,
		Mtime:      mtime,
		BackedAt:   time.Now(),
	})
	if err != nil {
		t.Fatalf("Upsert: %v", err)
	}

	// Same mtime → should NOT need backup.
	needed, err := db.NeedsBackup("/data/file.txt", mtime)
	if err != nil {
		t.Fatalf("NeedsBackup: %v", err)
	}
	if needed {
		t.Error("expected NeedsBackup=false for same mtime, got true")
	}
}

func TestNeedsBackup_FileModifiedAfterBackup(t *testing.T) {
	db := openTestDB(t)
	originalMtime := time.Now().Add(-48 * time.Hour).Truncate(time.Second)
	newMtime := time.Now().Add(-1 * time.Hour).Truncate(time.Second)

	err := db.Upsert(Record{
		SourcePath: "/data/file.txt",
		TOSKey:     "backup/file.txt",
		FileSize:   1024,
		Mtime:      originalMtime,
		BackedAt:   time.Now().Add(-47 * time.Hour),
	})
	if err != nil {
		t.Fatalf("Upsert: %v", err)
	}

	// New mtime is newer than recorded → should need backup.
	needed, err := db.NeedsBackup("/data/file.txt", newMtime)
	if err != nil {
		t.Fatalf("NeedsBackup: %v", err)
	}
	if !needed {
		t.Error("expected NeedsBackup=true for updated file, got false")
	}
}

func TestUpsert_UpdatesExistingRecord(t *testing.T) {
	db := openTestDB(t)
	mtime1 := time.Now().Add(-48 * time.Hour).Truncate(time.Second)
	mtime2 := time.Now().Add(-1 * time.Hour).Truncate(time.Second)

	r1 := Record{
		SourcePath: "/data/file.txt",
		TOSKey:     "v1/file.txt",
		FileSize:   100,
		Mtime:      mtime1,
		BackedAt:   time.Now().Add(-47 * time.Hour),
	}
	if err := db.Upsert(r1); err != nil {
		t.Fatalf("Upsert r1: %v", err)
	}

	r2 := Record{
		SourcePath: "/data/file.txt",
		TOSKey:     "v2/file.txt",
		FileSize:   200,
		Mtime:      mtime2,
		BackedAt:   time.Now(),
	}
	if err := db.Upsert(r2); err != nil {
		t.Fatalf("Upsert r2: %v", err)
	}

	got, err := db.Get("/data/file.txt")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got == nil {
		t.Fatal("Get returned nil")
	}
	if got.TOSKey != "v2/file.txt" {
		t.Errorf("TOSKey = %q, want %q", got.TOSKey, "v2/file.txt")
	}
	if got.FileSize != 200 {
		t.Errorf("FileSize = %d, want 200", got.FileSize)
	}
	if !got.Mtime.Equal(mtime2) {
		t.Errorf("Mtime = %v, want %v", got.Mtime, mtime2)
	}
}

func TestGet_NotFound(t *testing.T) {
	db := openTestDB(t)
	got, err := db.Get("/nonexistent/file.txt")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != nil {
		t.Errorf("expected nil for unknown path, got %+v", got)
	}
}

func TestMarkDeleted(t *testing.T) {
	db := openTestDB(t)

	err := db.Upsert(Record{
		SourcePath: "/data/file.txt",
		TOSKey:     "backup/file.txt",
		FileSize:   512,
		Mtime:      time.Now().Add(-24 * time.Hour),
		BackedAt:   time.Now(),
		Deleted:    false,
	})
	if err != nil {
		t.Fatalf("Upsert: %v", err)
	}

	if err := db.MarkDeleted("/data/file.txt"); err != nil {
		t.Fatalf("MarkDeleted: %v", err)
	}

	got, err := db.Get("/data/file.txt")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !got.Deleted {
		t.Error("expected Deleted=true after MarkDeleted, got false")
	}
}

func TestMultipleFiles(t *testing.T) {
	db := openTestDB(t)
	mtime := time.Now().Add(-24 * time.Hour).Truncate(time.Second)

	files := []string{"/data/a.txt", "/data/b.txt", "/data/c.txt"}
	for _, f := range files {
		if err := db.Upsert(Record{
			SourcePath: f,
			TOSKey:     "backup" + f,
			FileSize:   100,
			Mtime:      mtime,
			BackedAt:   time.Now(),
		}); err != nil {
			t.Fatalf("Upsert %s: %v", f, err)
		}
	}

	for _, f := range files {
		needed, err := db.NeedsBackup(f, mtime)
		if err != nil {
			t.Fatalf("NeedsBackup %s: %v", f, err)
		}
		if needed {
			t.Errorf("NeedsBackup(%s) = true, want false", f)
		}
	}
}

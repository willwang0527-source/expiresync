package state

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Record represents a single backup_records row.
type Record struct {
	ID         int64
	SourcePath string
	TOSKey     string
	FileSize   int64
	Mtime      time.Time
	BackedAt   time.Time
	Deleted    bool
}

// NeedsBackup returns true when the file at sourcePath should be backed up.
//
// Rules:
//   - No record exists → needs backup
//   - Record exists but mtime is newer than the recorded mtime → re-backup
//   - Record exists and mtime matches → skip (already backed up)
func (d *DB) NeedsBackup(sourcePath string, mtime time.Time) (bool, error) {
	var recordedMtime int64
	err := d.db.QueryRow(
		`SELECT mtime FROM backup_records WHERE source_path = ?`,
		sourcePath,
	).Scan(&recordedMtime)

	if errors.Is(err, sql.ErrNoRows) {
		return true, nil // no record, needs backup
	}
	if err != nil {
		return false, fmt.Errorf("state: query %q: %w", sourcePath, err)
	}

	// If the file has been modified since the last backup, back it up again.
	return mtime.Unix() > recordedMtime, nil
}

// Upsert inserts or replaces the backup record for the given file.
func (d *DB) Upsert(r Record) error {
	_, err := d.db.Exec(`
		INSERT INTO backup_records (source_path, tos_key, file_size, mtime, backed_at, deleted)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(source_path) DO UPDATE SET
			tos_key   = excluded.tos_key,
			file_size = excluded.file_size,
			mtime     = excluded.mtime,
			backed_at = excluded.backed_at,
			deleted   = excluded.deleted
	`,
		r.SourcePath,
		r.TOSKey,
		r.FileSize,
		r.Mtime.Unix(),
		r.BackedAt.Unix(),
		boolToInt(r.Deleted),
	)
	if err != nil {
		return fmt.Errorf("state: upsert %q: %w", r.SourcePath, err)
	}
	return nil
}

// MarkDeleted sets the deleted flag for the given source path.
func (d *DB) MarkDeleted(sourcePath string) error {
	_, err := d.db.Exec(
		`UPDATE backup_records SET deleted = 1 WHERE source_path = ?`,
		sourcePath,
	)
	if err != nil {
		return fmt.Errorf("state: mark deleted %q: %w", sourcePath, err)
	}
	return nil
}

// Get returns the record for the given source path, or (nil, nil) if not found.
func (d *DB) Get(sourcePath string) (*Record, error) {
	var r Record
	var mtime, backedAt int64
	var deleted int

	err := d.db.QueryRow(`
		SELECT id, source_path, tos_key, file_size, mtime, backed_at, deleted
		FROM backup_records WHERE source_path = ?
	`, sourcePath).Scan(
		&r.ID, &r.SourcePath, &r.TOSKey, &r.FileSize,
		&mtime, &backedAt, &deleted,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("state: get %q: %w", sourcePath, err)
	}

	r.Mtime = time.Unix(mtime, 0)
	r.BackedAt = time.Unix(backedAt, 0)
	r.Deleted = deleted != 0
	return &r, nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

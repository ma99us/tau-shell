package session

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// logReadRetention drops saved log positions nobody has read for this long.
const logReadRetention = 90 * 24 * time.Hour

// LogRead returns how far TauShell read a harness log and the value it found
// there, so a restart continues from that offset. check holds the bytes just
// before offset; the reader compares them to notice a replaced file.
func (store *Store) LogRead(ctx context.Context, key string) (offset int64, value string, check []byte, ok bool, err error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	err = store.db.QueryRowContext(ctx, `SELECT offset, value, check_bytes FROM log_reads WHERE key = ?`, key).Scan(&offset, &value, &check)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", nil, false, nil
	}
	if err != nil {
		return 0, "", nil, false, fmt.Errorf("read log position: %w", err)
	}
	return offset, value, check, true, nil
}

// SaveLogRead records a harness log read position for LogRead.
func (store *Store) SaveLogRead(ctx context.Context, key string, offset int64, value string, check []byte) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	if check == nil {
		check = []byte{}
	}
	if _, err := store.db.ExecContext(ctx, `
		INSERT INTO log_reads (key, offset, value, check_bytes, updated_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET offset = excluded.offset, value = excluded.value,
			check_bytes = excluded.check_bytes, updated_at = excluded.updated_at
	`, key, offset, value, check, time.Now().UTC().Format(time.RFC3339)); err != nil {
		return fmt.Errorf("save log position: %w", err)
	}
	return nil
}

func pruneLogReads(db *sql.DB, now time.Time) error {
	if _, err := db.Exec(`DELETE FROM log_reads WHERE updated_at < ?`, now.Add(-logReadRetention).UTC().Format(time.RFC3339)); err != nil {
		return fmt.Errorf("prune log positions: %w", err)
	}
	return nil
}

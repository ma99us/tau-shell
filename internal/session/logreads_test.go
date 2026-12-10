package session

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestLogReadsRoundTripAndPruneOnOpen(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "state.db")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, ok, err := store.LogRead(ctx, "missing"); ok || err != nil {
		t.Fatalf("missing read: ok=%v err=%v", ok, err)
	}
	if err := store.SaveLogRead(ctx, "fresh", 10, "opus", []byte("tail\n")); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveLogRead(ctx, "stale", 5, "sonnet", nil); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-logReadRetention - time.Hour).UTC().Format(time.RFC3339)
	if _, err := store.db.Exec(`UPDATE log_reads SET updated_at = ? WHERE key = 'stale'`, old); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	offset, value, check, ok, err := store.LogRead(ctx, "fresh")
	if err != nil || !ok || offset != 10 || value != "opus" || !bytes.Equal(check, []byte("tail\n")) {
		t.Fatalf("fresh = %d %q %q ok=%v err=%v", offset, value, check, ok, err)
	}
	if _, _, _, ok, _ := store.LogRead(ctx, "stale"); ok {
		t.Fatal("stale log position survived reopening")
	}
}

package session

import (
	"context"
	"path/filepath"
	"testing"
)

func TestInterruptedResumeSurvivesReopenAndRejectsStaleRecovery(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "state.db")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	starting, err := store.BeginFresh(ctx, "interrupted", ClaudeCode)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.MarkRunning(ctx, "interrupted", 123); err != nil {
		t.Fatal(err)
	}
	if updated, err := store.FailIfCurrent(ctx, starting, "stale"); err != nil || updated {
		t.Fatalf("stale recovery = %v, %v", updated, err)
	}
	if ids, err := store.TakeStartupResumeSessions(ctx); err != nil || len(ids) != 0 {
		t.Fatalf("stale recovery queued sessions: %v, %v", ids, err)
	}
	running, err := store.Runtime(ctx, "interrupted")
	if err != nil {
		t.Fatal(err)
	}
	if updated, err := store.FailIfCurrent(ctx, running, "interrupted"); err != nil || !updated {
		t.Fatalf("runtime recovery = %v, %v", updated, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := store.Runtime(ctx, "interrupted")
	if err != nil || runtime.Status != StatusFailed || runtime.HarnessSessionID != starting.HarnessSessionID {
		t.Fatalf("reopened runtime = %+v, %v", runtime, err)
	}
	ids, err := store.TakeStartupResumeSessions(ctx)
	if err != nil || len(ids) != 1 || ids[0] != "interrupted" {
		t.Fatalf("reopened resume IDs = %v, %v", ids, err)
	}
	if ids, err := store.TakeStartupResumeSessions(ctx); err != nil || len(ids) != 0 {
		t.Fatalf("consumed resume IDs = %v, %v", ids, err)
	}
}

func TestStartupResumeConsumesOnlyRecoverySettings(t *testing.T) {
	ctx := context.Background()
	store, err := OpenStore(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for key, value := range map[string]string{
		"closed_with_app":                      "closed",
		interruptedSessionPrefix + "crashed":   "crashed",
		"auto_resume_all":                      "true",
		"unrelated_resume_after_exit:preserve": "keep",
	} {
		if err := store.SetSetting(ctx, key, value); err != nil {
			t.Fatal(err)
		}
	}
	starting, err := store.BeginFresh(ctx, "starting", ClaudeCode)
	if err != nil {
		t.Fatal(err)
	}
	if updated, err := store.FailIfCurrent(ctx, starting, "abandoned start"); err != nil || !updated {
		t.Fatalf("starting recovery = %v, %v", updated, err)
	}
	ids, err := store.TakeStartupResumeSessions(ctx)
	if err != nil || len(ids) != 2 || ids[0] != "closed" || ids[1] != "crashed" {
		t.Fatalf("startup resume IDs = %v, %v", ids, err)
	}
	if ids, err := store.TakeStartupResumeSessions(ctx); err != nil || len(ids) != 0 {
		t.Fatalf("consumed resume IDs = %v, %v", ids, err)
	}
	for key, want := range map[string]string{
		"auto_resume_all":                      "true",
		"unrelated_resume_after_exit:preserve": "keep",
	} {
		if value, err := store.Setting(ctx, key); err != nil || value != want {
			t.Fatalf("preserved %s = %q, %v", key, value, err)
		}
	}
}

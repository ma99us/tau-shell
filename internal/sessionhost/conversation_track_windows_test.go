//go:build windows

package sessionhost

import (
	"context"
	"testing"
	"time"

	"github.com/ma99us/tau-shell/internal/harness"
	"github.com/ma99us/tau-shell/internal/session"
)

type fixedLatestFinder struct{ id string }

func (finder fixedLatestFinder) LatestSessionIn(string, string, time.Time, harness.ConversationScope) (string, error) {
	return finder.id, nil
}

// scopeFinder records what the tracker offers and answers with the newest
// conversation the test says is in use.
type scopeFinder struct {
	answer func(harness.ConversationScope) string
	scopes []harness.ConversationScope
}

func (finder *scopeFinder) LatestSessionIn(_ string, _ string, _ time.Time, scope harness.ConversationScope) (string, error) {
	seen := map[string]bool{}
	for id := range scope.Seen {
		seen[id] = true
	}
	scope.Seen = seen
	finder.scopes = append(finder.scopes, scope)
	return finder.answer(scope), nil
}

var _ harness.LatestSessionFinder = fixedLatestFinder{}

func TestTrackConversationsAdoptsTheHarnessNewConversationOnExit(t *testing.T) {
	ctx := context.Background()
	store, err := session.OpenStore(t.TempDir() + `\state.db`)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	manager := &Manager{store: store, emit: func(Event) {}}
	config := session.Config{ID: "target", Tool: session.ClaudeCode}
	launch, err := store.Begin(ctx, config.ID, config.Tool, false)
	if err != nil {
		t.Fatal(err)
	}
	closed := make(chan struct{})
	close(closed)

	stale := &managedSession{config: config, done: closed}
	manager.trackConversations(stale, fixedLatestFinder{id: "other-launch"}, "", time.Now(), "stale-token")
	if runtime, _ := store.Runtime(ctx, config.ID); runtime.HarnessSessionID != launch.HarnessSessionID {
		t.Fatalf("a stale launch changed the conversation to %q", runtime.HarnessSessionID)
	}

	current := &managedSession{config: config, done: closed}
	manager.trackConversations(current, fixedLatestFinder{id: "after-clear"}, "", time.Now(), launch.LaunchToken)
	if runtime, _ := store.Runtime(ctx, config.ID); runtime.HarnessSessionID != "after-clear" {
		t.Fatalf("conversation = %q, want after-clear", runtime.HarnessSessionID)
	}
}

// The tracker must offer the current conversation to the finder (not as
// taken) and remember the one it left, or the two flip every poll.
func TestTrackConversationsOffersTheCurrentConversation(t *testing.T) {
	ctx := context.Background()
	store, err := session.OpenStore(t.TempDir() + `\state.db`)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	manager := &Manager{store: store, emit: func(Event) {}}
	config := session.Config{ID: "target", Tool: session.CopilotCLI}
	launch, err := store.Begin(ctx, config.ID, config.Tool, false)
	if err != nil {
		t.Fatal(err)
	}
	finder := &scopeFinder{answer: func(scope harness.ConversationScope) string {
		if scope.Taken[scope.Current] {
			return "excluded-current"
		}
		return "resumed"
	}}
	closed := make(chan struct{})
	close(closed)
	current := &managedSession{config: config, done: closed}
	manager.trackConversations(current, finder, "", time.Now(), launch.LaunchToken)
	manager.trackConversations(current, finder, "", time.Now(), launch.LaunchToken)
	if runtime, _ := store.Runtime(ctx, config.ID); runtime.HarnessSessionID != "resumed" {
		t.Fatalf("conversation = %q, want resumed", runtime.HarnessSessionID)
	}
	last := finder.scopes[len(finder.scopes)-1]
	if last.Current != "resumed" || last.Taken["resumed"] {
		t.Fatalf("second poll scope = %+v; the current conversation must be offered, not taken", last)
	}
}

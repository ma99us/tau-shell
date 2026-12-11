package harness

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeAged(t *testing.T, path, content string, modified time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, modified, modified); err != nil {
		t.Fatal(err)
	}
}

func TestClaudeProjectFolderMatchesClaudeNaming(t *testing.T) {
	if got := claudeProjectFolder(`C:\Altura\Projects\GSD\tau-shell`); got != "C--Altura-Projects-GSD-tau-shell" {
		t.Fatalf("folder = %q", got)
	}
}

func TestLatestClaudeSessionFindsNewConversationAfterClear(t *testing.T) {
	root := t.TempDir()
	dir := `C:\work\app`
	folder := filepath.Join(root, claudeProjectFolder(dir))
	launched := time.Now().Add(-time.Hour)
	writeAged(t, filepath.Join(folder, "current.jsonl"), "{}\n", launched.Add(time.Minute))
	writeAged(t, filepath.Join(folder, "old.jsonl"), "{}\n", launched.Add(-time.Hour))
	writeAged(t, filepath.Join(folder, "cleared.jsonl"), "{}\n", launched.Add(30*time.Minute))
	writeAged(t, filepath.Join(root, "other-folder", "foreign.jsonl"), "{}\n", launched.Add(40*time.Minute))
	got, err := latestClaudeSessionIn(root, dir, launched, ConversationScope{Current: "current", Seen: map[string]bool{"current": true}})
	if err != nil || got != "cleared" {
		t.Fatalf("got %q, %v; want cleared", got, err)
	}
	after := ConversationScope{Current: "cleared", Seen: map[string]bool{"current": true, "cleared": true}}
	if got, err := latestClaudeSessionIn(root, dir, launched, after); err != nil || got != "cleared" {
		t.Fatalf("after adopting it the newest stays current, got %q, %v", got, err)
	}
}

func TestLatestClaudeSessionReportsCompetingCandidates(t *testing.T) {
	root := t.TempDir()
	dir := `C:\work\app`
	folder := filepath.Join(root, claudeProjectFolder(dir))
	launched := time.Now().Add(-time.Hour)
	writeAged(t, filepath.Join(folder, "a.jsonl"), "{}\n", launched.Add(10*time.Minute))
	writeAged(t, filepath.Join(folder, "b.jsonl"), "{}\n", launched.Add(10*time.Minute+time.Second))
	if _, err := latestClaudeSessionIn(root, dir, launched, ConversationScope{}); err != ErrAmbiguousSession {
		t.Fatalf("err = %v, want ErrAmbiguousSession", err)
	}
}

func TestLatestCopilotSessionMatchesFolderAndSkipsTaken(t *testing.T) {
	root := t.TempDir()
	dir := `C:\work\app`
	launched := time.Now().Add(-time.Hour)
	fresh := launched.Add(20 * time.Minute)
	writeAged(t, filepath.Join(root, "new-id", "workspace.yaml"), "id: new-id\ncwd: c:/work/APP\n", fresh)
	writeAged(t, filepath.Join(root, "new-id", "events.jsonl"), "{}\n", fresh)
	writeAged(t, filepath.Join(root, "elsewhere", "workspace.yaml"), "id: elsewhere\ncwd: C:\\other\n", fresh)
	writeAged(t, filepath.Join(root, "elsewhere", "events.jsonl"), "{}\n", fresh)
	writeAged(t, filepath.Join(root, "mine", "workspace.yaml"), "id: mine\ncwd: C:\\work\\app\n", fresh)
	writeAged(t, filepath.Join(root, "mine", "events.jsonl"), "{}\n", fresh)

	got, err := latestCopilotSessionIn(root, dir, launched, ConversationScope{Taken: map[string]bool{"mine": true}})
	if err != nil || got != "new-id" {
		t.Fatalf("got %q, %v; want new-id", got, err)
	}
}

func writeCopilotConversation(t *testing.T, root, id, dir string, modified time.Time) {
	t.Helper()
	writeAged(t, filepath.Join(root, id, "workspace.yaml"), "id: "+id+"\ncwd: "+dir+"\n", modified)
	writeAged(t, filepath.Join(root, id, "events.jsonl"), "{}\n", modified)
}

// Seen live: after /resume switched a session from its short-lived launch
// conversation to an older one, the ID flipped between the two every poll,
// because the current one was excluded and the one just left looked newest.
func TestLatestCopilotSessionStaysOnTheConversationInUse(t *testing.T) {
	root := t.TempDir()
	dir := `C:\work\app`
	launched := time.Now().Add(-time.Hour)
	writeCopilotConversation(t, root, "launch", dir, launched.Add(16*time.Second))
	writeCopilotConversation(t, root, "resumed", dir, launched.Add(30*time.Minute))

	scope := ConversationScope{Current: "launch", Seen: map[string]bool{"launch": true}}
	if got, err := latestCopilotSessionIn(root, dir, launched, scope); err != nil || got != "resumed" {
		t.Fatalf("switch: got %q, %v; want resumed", got, err)
	}
	scope = ConversationScope{Current: "resumed", Seen: map[string]bool{"launch": true, "resumed": true}}
	for poll := 0; poll < 3; poll++ {
		if got, err := latestCopilotSessionIn(root, dir, launched, scope); err != nil || got != "resumed" {
			t.Fatalf("poll %d: got %q, %v; want resumed", poll, got, err)
		}
	}
	// Switching back to the launch conversation makes it the newest again.
	writeCopilotConversation(t, root, "launch", dir, launched.Add(40*time.Minute))
	if got, err := latestCopilotSessionIn(root, dir, launched, scope); err != nil || got != "launch" {
		t.Fatalf("switch back: got %q, %v; want launch", got, err)
	}
}

func TestLatestSessionTieRules(t *testing.T) {
	now := time.Now()
	tied := []latestCandidate{{"old", now}, {"new", now.Add(time.Second)}}
	if got, err := newestUnique(tied, ConversationScope{Current: "old", Seen: map[string]bool{"old": true}}); err != nil || got != "new" {
		t.Fatalf("a new conversation tied with the current one: got %q, %v; want new", got, err)
	}
	if got, err := newestUnique(tied, ConversationScope{Current: "new", Seen: map[string]bool{"old": true, "new": true}}); err != nil || got != "new" {
		t.Fatalf("after adopting it: got %q, %v; want new", got, err)
	}
	if got, err := newestUnique(tied, ConversationScope{Current: "old", Seen: map[string]bool{"old": true, "new": true}}); err != nil || got != "old" {
		t.Fatalf("a tie between known conversations keeps the current one: got %q, %v", got, err)
	}
	three := append(tied, latestCandidate{"third", now.Add(2 * time.Second)})
	if _, err := newestUnique(three, ConversationScope{Current: "old", Seen: map[string]bool{"old": true}}); err != ErrAmbiguousSession {
		t.Fatalf("two unknown conversations tied: err = %v, want ErrAmbiguousSession", err)
	}
}

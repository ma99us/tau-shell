package harness

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestClaudeModelUsesLastRealModel(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "proj", "abc.jsonl"), strings.Join([]string{
		`{"attachment":{"type":"model","identity":{"modelId":"claude-opus-4"}}}`,
		`{"message":{"model":"claude-sonnet-5-5","role":"assistant"}}`,
		`{"message":{"model":"<synthetic>","role":"assistant"}}`,
		`{"message":{"role":"user","content":"<local-command-stdout>Set model to ` + "`Opus 5.5`" + ` and saved as your default</local-command-stdout>"}}`,
		`{"message":{"role":"user"}}`,
		`{"message":{"model":"claude-par`,
	}, "\n"))
	if got := claudeModelIn(root, "abc"); got != "Opus 5.5" {
		t.Fatalf("model = %q", got)
	}
	if got := claudeModelIn(root, "missing"); got != "" {
		t.Fatalf("missing transcript model = %q", got)
	}
}

func TestCopilotModelFollowsModelChanges(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "sid", "events.jsonl")
	writeFile(t, path, strings.Join([]string{
		`{"type":"session.start","data":{"selectedModel":"claude-opus-4.6"}}`,
		`{"type":"model.turn_started","data":{"model":"gpt-4o-mini"}}`,
		`{"type":"session.model_change","data":{"newModel":"claude-sonnet-5.5"}}`,
	}, "\n")+"\n")
	if got := copilotModelIn(root, "sid"); got != "claude-sonnet-5.5" {
		t.Fatalf("model = %q", got)
	}
}

func TestCopilotModelFallsBackToStartWhenTailHasNone(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "sid", "events.jsonl")
	filler := `{"type":"assistant.message","data":{"content":"` + strings.Repeat("x", 4096) + `"}}` + "\n"
	writeFile(t, path, `{"type":"session.start","data":{"selectedModel":"claude-opus-4.6"}}`+"\n"+strings.Repeat(filler, 400))
	if got := copilotModelIn(root, "sid"); got != "claude-opus-4.6" {
		t.Fatalf("model = %q", got)
	}
}

// Seen live: a /model switch 1.5 MB before the end of a 26 MB log was outside
// the old 1 MiB tail, so the session's first model was shown instead.
func TestCopilotModelFindsSwitchFarFromTheEnd(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "sid", "events.jsonl")
	filler := `{"type":"assistant.message","data":{"content":"` + strings.Repeat("x", 4096) + `"}}` + "\n"
	writeFile(t, path, strings.Join([]string{
		`{"type":"session.start","data":{"selectedModel":"claude-sonnet-5.5"}}`,
		`{"type":"session.resume","data":{"selectedModel":"gpt-6.2-sol"}}`,
		`{"type":"session.model_change","data":{"source":"model_command","newModel":"claude-opus-5.5"}}`,
	}, "\n")+"\n"+strings.Repeat(filler, 400))
	if got := copilotModelIn(root, "sid"); got != "claude-opus-5.5" {
		t.Fatalf("model = %q", got)
	}
}

func TestCopilotModelResumeAndIncrementalReads(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "sid", "events.jsonl")
	writeFile(t, path, `{"type":"session.start","data":{"selectedModel":"claude-sonnet-5.5"}}`+"\n"+
		`{"type":"session.resume","data":{"selectedModel":"gpt-6.2-sol"}}`+"\n")
	if got := copilotModelIn(root, "sid"); got != "gpt-6.2-sol" {
		t.Fatalf("resume model = %q", got)
	}
	appendLine := func(text string) {
		t.Helper()
		file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		if _, err := file.WriteString(text); err != nil {
			t.Fatal(err)
		}
	}
	// A line still being written is not read until it ends.
	appendLine(`{"type":"session.model_change","data":{"newModel":"claude-op`)
	if got := copilotModelIn(root, "sid"); got != "gpt-6.2-sol" {
		t.Fatalf("partial line model = %q", got)
	}
	appendLine(`us-5.5"}}` + "\n")
	if got := copilotModelIn(root, "sid"); got != "claude-opus-5.5" {
		t.Fatalf("appended model = %q", got)
	}
	// A shorter file is a replacement, read again from the start.
	writeFile(t, path, `{"type":"session.start","data":{"selectedModel":"claude-haiku-5.5"}}`+"\n")
	if got := copilotModelIn(root, "sid"); got != "claude-haiku-5.5" {
		t.Fatalf("replaced file model = %q", got)
	}
}

// Small windows force lines, including ones longer than a window, to straddle
// window edges in both the backward first read and the forward appended read.
func TestLastModelWindowEdgesMatchALinearScan(t *testing.T) {
	oldWindow, oldMax := modelWindow, maxModelWindow
	modelWindow, maxModelWindow = 8, 32
	t.Cleanup(func() { modelWindow, maxModelWindow = oldWindow, oldMax })
	reader := logReader{needles: needles("m="), line: func(line []byte) string {
		if text := string(line); strings.HasPrefix(text, "m=") {
			return text[2:]
		}
		return ""
	}}
	random := rand.New(rand.NewSource(1))
	path := filepath.Join(t.TempDir(), "log")
	for round := 0; round < 300; round++ {
		var lines []string
		want := ""
		for i := random.Intn(12); i > 0; i-- {
			if random.Intn(4) == 0 {
				want = fmt.Sprintf("model-%d-%d", round, i)
				lines = append(lines, "m="+want)
			} else {
				lines = append(lines, strings.Repeat("x", random.Intn(70)))
			}
		}
		head := strings.Join(lines, "\n")
		if len(lines) > 0 {
			head += "\n"
		}
		writeFile(t, path, head+"m=unterminated")
		reader.kind = fmt.Sprint("test-", round)
		if got := lastModel(path, reader); got != want {
			t.Fatalf("round %d backward: got %q, want %q\n%s", round, got, want, head)
		}
		tail := strings.Repeat("y", random.Intn(70)) + "\nm=appended\n" + strings.Repeat("z", random.Intn(70)) + "\n"
		writeFile(t, path, head+"m=unterminated"+tail)
		if got := lastModel(path, reader); got != "appended" {
			t.Fatalf("round %d forward: got %q", round, got)
		}
	}
}

type savedLogRead struct {
	offset int64
	value  string
	check  []byte
}

type fakeLogReads struct{ items map[string]savedLogRead }

func (reads *fakeLogReads) LogRead(_ context.Context, key string) (int64, string, []byte, bool, error) {
	item, ok := reads.items[key]
	return item.offset, item.value, item.check, ok, nil
}

func (reads *fakeLogReads) SaveLogRead(_ context.Context, key string, offset int64, value string, check []byte) error {
	reads.items[key] = savedLogRead{offset, value, append([]byte(nil), check...)}
	return nil
}

func forgetModelScans() {
	modelScansMu.Lock()
	modelScans = map[string]modelScan{}
	modelScansMu.Unlock()
}

// A restart continues from the saved position, so the log before it is not
// read again; a replaced file with different bytes there is read afresh.
func TestLastModelReusesSavedPositionAfterRestart(t *testing.T) {
	reads := &fakeLogReads{items: map[string]savedLogRead{}}
	SetLogReadStore(reads)
	t.Cleanup(func() { ClearLogReadStore(reads); forgetModelScans() })
	root := t.TempDir()
	path := filepath.Join(root, "sid", "events.jsonl")
	start := `{"type":"session.start","data":{"selectedModel":"claude-sonnet-5.5"}}` + "\n"
	writeFile(t, path, start)
	if got := copilotModelIn(root, "sid"); got != "claude-sonnet-5.5" {
		t.Fatalf("first read = %q", got)
	}
	key := copilotReader.kind + "\x00" + path
	saved := reads.items[key]
	if saved.offset != int64(len(start)) || saved.value != "claude-sonnet-5.5" {
		t.Fatalf("saved = %+v", saved)
	}
	// Prove the saved position is used: a value only the store knows survives.
	saved.value = "from-store"
	reads.items[key] = saved
	forgetModelScans()
	writeFile(t, path, start+`{"type":"assistant.message","data":{}}`+"\n")
	if got := copilotModelIn(root, "sid"); got != "from-store" {
		t.Fatalf("restart read = %q", got)
	}
	forgetModelScans()
	writeFile(t, path, `{"type":"session.start","data":{"selectedModel":"claude-haiku-5.5"}}`+"\n"+strings.Repeat(" ", 200)+"\n")
	if got := copilotModelIn(root, "sid"); got != "claude-haiku-5.5" {
		t.Fatalf("replaced file read = %q", got)
	}
}

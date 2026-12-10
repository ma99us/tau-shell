package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/ma99us/tau-shell/internal/harness/manifest"
	"github.com/ma99us/tau-shell/internal/session"
)

// logReader finds one kind of value in a harness log. Every line that line
// accepts must contain one of needles: chunks are searched for the needles and
// only those lines are parsed.
type logReader struct {
	kind    string
	needles [][]byte
	line    func([]byte) string
}

var (
	claudeModelReader = logReader{"claude-model", needles(`"model`, "<local-command-stdout>Set model to `"), claudeLineModel}
	copilotReader     = logReader{"copilot-model", needles(`{"type":"session.`), copilotLineModel}
	gsdModelReader    = logReader{"gsd-model", needles(`"model`), gsdLineModel}
	codexModelReader  = logReader{"codex-model", needles(`"turn_context"`), codexLineModel}
	claudeTitleReader = logReader{"claude-title", needles(`{"type":"ai-title"`), claudeLineTitle}
)

func needles(values ...string) [][]byte {
	result := make([][]byte, len(values))
	for index, value := range values {
		result[index] = []byte(value)
	}
	return result
}

// modelScan remembers how far a log was read and the last value found, so each
// poll reads only appended lines. saved is the offset last written to the
// LogReadStore.
type modelScan struct {
	offset int64
	value  string
	saved  int64
}

// modelCall lets concurrent reads of one log wait for a single read.
type modelCall struct {
	done  chan struct{}
	value string
}

var (
	modelScansMu sync.Mutex
	modelScans   = map[string]modelScan{}
	modelCalls   = map[string]*modelCall{}
)

// maxModelScans bounds the cache; one entry exists per session log and reader.
const maxModelScans = 512

// LogReadStore keeps log read positions across restarts (state.db).
type LogReadStore interface {
	LogRead(ctx context.Context, key string) (offset int64, value string, check []byte, ok bool, err error)
	SaveLogRead(ctx context.Context, key string, offset int64, value string, check []byte) error
}

var (
	logReadStoreMu sync.Mutex
	logReadStore   LogReadStore
)

// SetLogReadStore makes log readers save and reuse their positions in store.
func SetLogReadStore(store LogReadStore) {
	logReadStoreMu.Lock()
	logReadStore = store
	logReadStoreMu.Unlock()
}

// ClearLogReadStore stops using store, if it is still the current one.
func ClearLogReadStore(store LogReadStore) {
	logReadStoreMu.Lock()
	if logReadStore == store {
		logReadStore = nil
	}
	logReadStoreMu.Unlock()
}

func currentLogReadStore() LogReadStore {
	logReadStoreMu.Lock()
	defer logReadStoreMu.Unlock()
	return logReadStore
}

const (
	// logReadCheckSize bytes before a saved offset must still match for the
	// saved position to be trusted after a restart.
	logReadCheckSize = 32
	// logReadSaveEvery bounds how much a restart may re-read when only the
	// offset moved.
	logReadSaveEvery = 1 << 20
)

// CurrentModel reports the model the harness last recorded for
// harnessSessionID in its own session log, or "" when it is unknown. The log
// layouts are undocumented internals, so every failure yields "" instead of an
// error and nothing is ever guessed.
func CurrentModel(tool session.Harness, harnessSessionID string) string {
	return CurrentModelIn("", tool, harnessSessionID)
}

// CurrentModelIn reads the model under a session home (empty means the Windows
// profile). Harnesses that keep state outside the home are only read for the
// default home.
func CurrentModelIn(home string, tool session.Harness, harnessSessionID string) string {
	if harnessSessionID == "" {
		return ""
	}
	item, ok := manifest.Get(string(tool))
	if !ok {
		return ""
	}
	switch item.Model {
	case "claude-jsonl":
		root := ClaudeConfigRoot(home)
		if root == "" {
			return ""
		}
		return claudeModelIn(filepath.Join(root, "projects"), harnessSessionID)
	case "copilot-events":
		home, err := SessionHome(home)
		if err != nil {
			return ""
		}
		return copilotModelIn(filepath.Join(home, ".copilot", "session-state"), harnessSessionID)
	case "gsd-jsonl":
		if home != "" {
			return ""
		}
		return lastModel(GSDSessionPath(harnessSessionID), gsdModelReader)
	case "codex-rollout":
		if home != "" {
			return ""
		}
		path := CodexRolloutFile(harnessSessionID)
		if path == "" {
			return ""
		}
		return lastModel(path, codexModelReader)
	case "opencode-db":
		if home != "" {
			return ""
		}
		return openCodeModel(harnessSessionID)
	default:
		return ""
	}
}

func claudeModelIn(projectsRoot, harnessSessionID string) string {
	matches, err := filepath.Glob(filepath.Join(projectsRoot, "*", harnessSessionID+".jsonl"))
	if err != nil || len(matches) == 0 {
		return ""
	}
	return lastModel(matches[0], claudeModelReader)
}

func copilotModelIn(root, harnessSessionID string) string {
	return lastModel(filepath.Join(root, harnessSessionID, "events.jsonl"), copilotReader)
}

// modelWindow is the first read size; it doubles up to maxModelWindow so a cold
// read of a long log takes few reads. Tests shrink both.
var (
	modelWindow    int64 = 256 << 10
	maxModelWindow int64 = 8 << 20
)

// lastModel returns the last value reader finds in the append-only log at
// path. The first read walks backward from the end and stops at the newest
// match, so its cost depends on how far back the value was written, not on the
// log size. Later reads parse only appended complete lines. A file that shrank
// was replaced, so it is read again from the end.
func lastModel(path string, reader logReader) string {
	key := reader.kind + "\x00" + path
	modelScansMu.Lock()
	if call := modelCalls[key]; call != nil {
		modelScansMu.Unlock()
		<-call.done
		return call.value
	}
	call := &modelCall{done: make(chan struct{})}
	modelCalls[key] = call
	state, known := modelScans[key]
	modelScansMu.Unlock()
	defer func() {
		modelScansMu.Lock()
		delete(modelCalls, key)
		modelScansMu.Unlock()
		close(call.done)
	}()
	call.value = readModel(path, key, reader, state, known)
	return call.value
}

func readModel(path, key string, reader logReader, state modelScan, known bool) string {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return ""
	}
	size := info.Size()
	store := currentLogReadStore()
	if !known && store != nil {
		state, known = loadLogRead(store, key, file, size)
	}
	if known && size == state.offset {
		return state.value
	}
	previous := state.value
	if known && size > state.offset {
		state, err = scanModelForward(file, state, size, reader)
	} else {
		state, err = scanModelBackward(file, size, reader)
		state.saved = -1
	}
	if err != nil {
		return state.value
	}
	if store != nil && (state.saved < 0 || state.value != previous || state.offset-state.saved >= logReadSaveEvery) {
		if saveLogRead(store, key, file, state) {
			state.saved = state.offset
		}
	}
	modelScansMu.Lock()
	if len(modelScans) >= maxModelScans {
		modelScans = map[string]modelScan{}
	}
	modelScans[key] = state
	modelScansMu.Unlock()
	return state.value
}

// loadLogRead trusts a saved position only when the file still holds the same
// bytes just before it; otherwise the file was replaced and is read afresh.
func loadLogRead(store LogReadStore, key string, file *os.File, size int64) (modelScan, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	offset, value, check, ok, err := store.LogRead(ctx, key)
	if err != nil || !ok || offset < int64(len(check)) || offset > size {
		return modelScan{}, false
	}
	current := make([]byte, len(check))
	if _, err := file.ReadAt(current, offset-int64(len(check))); err != nil || !bytes.Equal(current, check) {
		return modelScan{}, false
	}
	return modelScan{offset: offset, value: value, saved: offset}, true
}

// saveLogRead is a speed-up only: on failure the next restart reads the log
// again, so the error is not reported.
func saveLogRead(store LogReadStore, key string, file *os.File, state modelScan) bool {
	check := make([]byte, min(state.offset, logReadCheckSize))
	if _, err := file.ReadAt(check, state.offset-int64(len(check))); err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return store.SaveLogRead(ctx, key, state.offset, state.value, check) == nil
}

// scanModelForward parses the complete lines appended after state.offset. An
// unterminated last line may still be being written; it is read next time.
func scanModelForward(file *os.File, state modelScan, size int64, reader logReader) (modelScan, error) {
	window := modelWindow
	var buf []byte
	for state.offset < size {
		n := min(size-state.offset, window)
		buf = grow(buf, n)
		if _, err := file.ReadAt(buf, state.offset); err != nil {
			return state, err
		}
		end := bytes.LastIndexByte(buf, '\n')
		if end < 0 {
			if state.offset+n == size {
				break
			}
			window *= 2 // one line is longer than the window
			continue
		}
		if found := lastLineModel(buf[:end+1], reader); found != "" {
			state.value = found
		}
		state.offset += int64(end + 1)
		window = min(window*2, maxModelWindow)
	}
	return state, nil
}

// scanModelBackward reads windows from the end of the file toward its start
// and returns at the first window holding a match. Each window starts at its
// first line boundary, and the next window ends there, so no line is split.
func scanModelBackward(file *os.File, size int64, reader logReader) (modelScan, error) {
	state := modelScan{offset: -1}
	window := modelWindow
	high := size
	var buf []byte
	for high > 0 {
		low := max(0, high-window)
		buf = grow(buf, high-low)
		if _, err := file.ReadAt(buf, low); err != nil {
			return modelScan{}, err
		}
		if state.offset < 0 {
			last := bytes.LastIndexByte(buf, '\n')
			if last < 0 && low > 0 {
				window *= 2 // the unterminated tail is longer than the window
				continue
			}
			state.offset = low + int64(last+1)
			high = state.offset
			buf = buf[:last+1]
		}
		start := 0
		if low > 0 {
			// buf ends with a newline; a line must also start inside it.
			first := bytes.IndexByte(buf[:max(len(buf)-1, 0)], '\n')
			if first < 0 {
				window *= 2 // one line is longer than the window
				continue
			}
			start = first + 1
		}
		if found := lastLineModel(buf[start:], reader); found != "" {
			state.value = found
			return state, nil
		}
		high = low + int64(start)
		window = min(window*2, maxModelWindow)
	}
	state.offset = max(state.offset, 0)
	return state, nil
}

// lastLineModel returns the last match in complete newline-terminated lines.
// Only lines holding a needle are parsed; an unterminated tail is ignored.
func lastLineModel(lines []byte, reader logReader) string {
	value, valueStart := "", -1
	for _, needle := range reader.needles {
		for from := 0; from < len(lines); {
			index := bytes.Index(lines[from:], needle)
			if index < 0 {
				break
			}
			index += from
			start := bytes.LastIndexByte(lines[:index], '\n') + 1
			length := bytes.IndexByte(lines[index:], '\n')
			if length < 0 {
				break
			}
			end := index + length
			if start > valueStart {
				if found := reader.line(bytes.TrimSpace(lines[start:end])); found != "" {
					value, valueStart = found, start
				}
			}
			from = end + 1
		}
	}
	return value
}
func grow(buf []byte, n int64) []byte {
	if int64(cap(buf)) < n {
		return make([]byte, n)
	}
	return buf[:n]
}

// claudeModelCommand picks up a /model switch, which Claude Code logs as
// "<local-command-stdout>Set model to `Opus 5.5` ..." (a display name, not a
// model ID) before any assistant reply uses the new model.
func claudeModelCommand(line []byte) string {
	const marker = "<local-command-stdout>Set model to `"
	index := bytes.Index(line, []byte(marker))
	if index < 0 {
		return ""
	}
	rest := line[index+len(marker):]
	end := bytes.IndexByte(rest, '`')
	if end <= 0 {
		return ""
	}
	return string(rest[:end])
}

func claudeLineModel(line []byte) string {
	if model := claudeModelCommand(line); model != "" {
		return model
	}
	if !bytes.Contains(line, []byte(`"model`)) {
		return ""
	}
	var entry struct {
		Message struct {
			Model string `json:"model"`
		} `json:"message"`
		Attachment struct {
			Type     string `json:"type"`
			Identity struct {
				ModelID string `json:"modelId"`
			} `json:"identity"`
		} `json:"attachment"`
	}
	if json.Unmarshal(line, &entry) != nil {
		return ""
	}
	model := entry.Message.Model
	if model == "" && entry.Attachment.Type == "model" {
		model = entry.Attachment.Identity.ModelID
	}
	if strings.HasPrefix(model, "<") {
		return ""
	}
	return model
}

func copilotLineModel(line []byte) string {
	if !bytes.HasPrefix(line, []byte(`{"type":"session.`)) {
		return ""
	}
	var entry struct {
		Type string `json:"type"`
		Data struct {
			SelectedModel string `json:"selectedModel"`
			NewModel      string `json:"newModel"`
		} `json:"data"`
	}
	if json.Unmarshal(line, &entry) != nil {
		return ""
	}
	switch entry.Type {
	case "session.start", "session.resume":
		return entry.Data.SelectedModel
	case "session.model_change":
		return entry.Data.NewModel
	}
	return ""
}

package harness

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/ma99us/tau-shell/internal/harness/manifest"
	"github.com/ma99us/tau-shell/internal/session"
)

const activityTailBytes = 128 << 10

// copilotTurnGap is how long after a turn ends before it counts as idle: a
// multi-step reply ends one turn and starts the next within moments.
const copilotTurnGap = 2 * time.Second

// copilotAgentMaxAge bounds how long a sub-agent with no recorded completion
// counts as running, so a crashed one cannot pin the session as working.
const copilotAgentMaxAge = 2 * time.Hour

// Activity values reported from a harness's own log.
const (
	ActivityWorking = "working"
	ActivityIdle    = "idle"
)

// CurrentActivity reports whether the harness is working or idle according to
// its own session log, or "" when the log gives no answer (unsupported harness,
// no conversation yet, unreadable file). It is a hint for the window, never an
// error.
func CurrentActivity(tool session.Harness, harnessSessionID string, now time.Time) string {
	return CurrentActivityIn("", tool, harnessSessionID, now)
}

// CurrentActivityIn reads activity under a session home (empty means the
// Windows profile).
func CurrentActivityIn(home string, tool session.Harness, harnessSessionID string, now time.Time) string {
	if harnessSessionID == "" {
		return ""
	}
	item, ok := manifest.Get(string(tool))
	if !ok {
		return ""
	}
	switch item.Activity {
	case "copilot-events":
		home, err := SessionHome(home)
		if err != nil {
			return ""
		}
		lines, ok := readActivityTail(filepath.Join(home, ".copilot", "session-state", harnessSessionID, "events.jsonl"))
		if !ok {
			return ""
		}
		return copilotActivityFromLines(lines, now)
	case "codex-rollout":
		if home != "" {
			return ""
		}
		path := CodexRolloutFile(harnessSessionID)
		if path == "" {
			return ""
		}
		lines, ok := readActivityTail(path)
		if !ok {
			return ""
		}
		return codexActivityFromLines(lines, now)
	case "gsd-jsonl":
		if home != "" {
			return ""
		}
		lines, ok := readActivityTail(GSDSessionPath(harnessSessionID))
		if !ok {
			return ""
		}
		return gsdActivityFromLines(lines, now)
	default:
		return ""
	}
}

func readActivityTail(path string) ([][]byte, bool) {
	file, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, false
	}
	start := info.Size() - activityTailBytes
	if start < 0 {
		start = 0
	}
	if _, err := file.Seek(start, io.SeekStart); err != nil {
		return nil, false
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return nil, false
	}
	return bytes.Split(data, []byte("\n")), true
}

// copilotActivityFromLines walks the lifecycle events: a user message, a turn
// start or a tool call means work is under way; a turn end with nothing after
// it for copilotTurnGap means the reply is finished.
//
// A sub-agent (including a background one) that has started and not yet
// completed keeps the session working even though the parent turn has ended:
// the parent's turn_end arrives right after it hands the work off.
func copilotActivityFromLines(lines [][]byte, now time.Time) string {
	state, lastEvent := "", time.Time{}
	agents := map[string]time.Time{}
	for _, line := range lines {
		line = bytes.TrimSpace(line)
		if !bytes.HasPrefix(line, []byte(`{"type":"`)) {
			continue
		}
		var entry struct {
			Type      string `json:"type"`
			Timestamp string `json:"timestamp"`
			AgentID   string `json:"agentId"`
		}
		if json.Unmarshal(line, &entry) != nil {
			continue
		}
		switch entry.Type {
		case "subagent.started":
			if stamp, err := time.Parse(time.RFC3339Nano, entry.Timestamp); err == nil && entry.AgentID != "" {
				agents[entry.AgentID] = stamp
			}
			continue
		case "subagent.completed", "subagent.failed", "subagent.cancelled":
			delete(agents, entry.AgentID)
			continue
		case "session.shutdown", "session.resume":
			clear(agents)
			continue
		}
		var next string
		switch entry.Type {
		case "user.message", "assistant.turn_start", "tool.execution_start", "tool.execution_complete":
			next = ActivityWorking
		case "assistant.turn_end":
			next = ActivityIdle
		default:
			continue
		}
		stamp, err := time.Parse(time.RFC3339Nano, entry.Timestamp)
		if err != nil {
			continue
		}
		state, lastEvent = next, stamp
	}
	for _, started := range agents {
		if now.Sub(started) < copilotAgentMaxAge {
			return ActivityWorking
		}
	}
	if state == ActivityIdle && now.Sub(lastEvent) < copilotTurnGap {
		return ActivityWorking
	}
	return state
}

func codexActivityFromLines(lines [][]byte, now time.Time) string {
	state, lastEvent := "", time.Time{}
	for _, line := range lines {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		kind, stamp, ok := codexEventKind(line)
		if !ok {
			continue
		}
		var next string
		switch kind {
		// Codex's rollout protocol historically used task_* names. Newer
		// versions also emit turn_* lifecycle events and may only surface an
		// in-progress reasoning, message, tool, or command item while it is
		// thinking. Treat those items as work until a terminal lifecycle event.
		case "task_started", "turn_started", "agent_reasoning", "agent_reasoning_delta",
			"agent_message_delta", "exec_command_begin", "exec_command_output_delta",
			"custom_tool_call", "mcp_tool_call_begin":
			next = ActivityWorking
		case "task_complete", "turn_complete", "turn_completed", "task_aborted", "turn_aborted":
			next = ActivityIdle
		default:
			continue
		}
		state, lastEvent = next, stamp
	}
	if state == ActivityIdle && now.Sub(lastEvent) < copilotTurnGap {
		return ActivityWorking
	}
	return state
}

// codexEventKind accepts the rollout event envelope used by both the older
// task lifecycle and newer turn/item streams. The files are an undocumented
// Codex implementation detail, so malformed or incomplete lines are ignored.
func codexEventKind(line []byte) (string, time.Time, bool) {
	var entry struct {
		Type      string `json:"type"`
		Timestamp string `json:"timestamp"`
		Payload   struct {
			Type string `json:"type"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &entry) != nil || entry.Type != "event_msg" || entry.Payload.Type == "" {
		return "", time.Time{}, false
	}
	stamp, err := time.Parse(time.RFC3339Nano, entry.Timestamp)
	if err != nil {
		return "", time.Time{}, false
	}
	return entry.Payload.Type, stamp, true
}

func gsdActivityFromLines(lines [][]byte, now time.Time) string {
	state, lastEvent := "", time.Time{}
	for _, line := range lines {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var entry struct {
			Type      string `json:"type"`
			Timestamp string `json:"timestamp"`
			Message   struct {
				Role       string `json:"role"`
				StopReason string `json:"stopReason"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &entry) != nil || entry.Type != "message" {
			continue
		}
		var next string
		switch entry.Message.Role {
		case "user", "tool":
			next = ActivityWorking
		case "assistant":
			if entry.Message.StopReason == "toolUse" {
				next = ActivityWorking
			} else if entry.Message.StopReason == "stop" || entry.Message.StopReason == "length" ||
				entry.Message.StopReason == "error" || entry.Message.StopReason == "aborted" {
				next = ActivityIdle
			}
		default:
			continue
		}
		if next == "" {
			continue
		}
		stamp, err := time.Parse(time.RFC3339Nano, entry.Timestamp)
		if err != nil {
			continue
		}
		state, lastEvent = next, stamp
	}
	if state == ActivityIdle && now.Sub(lastEvent) < copilotTurnGap {
		return ActivityWorking
	}
	return state
}

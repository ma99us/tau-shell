package harness

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// LatestSessionFinder is implemented by adapters that can notice a
// conversation the harness started on its own (for example after /clear or
// /new) from the harness's own state. It is best effort: an adapter without a
// reliable signal does not implement it, so only conversations TauShell
// starts are tracked for that harness.
type LatestSessionFinder interface {
	// LatestSessionIn returns the conversation in workingDir that the session
	// is now in, among those written at or after since. Returning
	// scope.Current means nothing changed. It returns "" when there is no
	// answer and ErrAmbiguousSession when several recent candidates compete.
	LatestSessionIn(home, workingDir string, since time.Time, scope ConversationScope) (string, error)
}

// ConversationScope says which conversations a finder may return.
type ConversationScope struct {
	// Taken are recorded by other TauShell sessions and are never returned.
	Taken map[string]bool
	// Seen are the conversations this launch has recorded so far.
	Seen map[string]bool
	// Current is the conversation the session records now.
	Current string
}

func (scope ConversationScope) known(id string) bool {
	return id == scope.Current || scope.Seen[id]
}

// latestTie is how close two candidates' last writes may be before neither
// can be attributed to this session (two harness instances in one folder).
const latestTie = 5 * time.Second

func (adapter cliAdapter) LatestSessionIn(home, workingDir string, since time.Time, scope ConversationScope) (string, error) {
	if adapter.DiscoversSessionID() {
		if home != "" {
			return "", nil
		}
		// Discovery orders by creation, not by last write, so it can only
		// notice a conversation this launch has not had yet. Offering earlier
		// ones again would hand back the one the session just left.
		excluded := map[string]bool{scope.Current: true}
		for id := range scope.Taken {
			excluded[id] = true
		}
		for id := range scope.Seen {
			excluded[id] = true
		}
		return adapter.DiscoverSessionID(workingDir, since, excluded)
	}
	switch adapter.manifest.ResumeCheck {
	case "claude-transcript":
		root := ClaudeConfigRoot(home)
		if root == "" {
			return "", nil
		}
		return latestClaudeSessionIn(filepath.Join(root, "projects"), workingDir, since, scope)
	case "copilot-session-state":
		resolved, err := SessionHome(home)
		if err != nil {
			return "", nil
		}
		return latestCopilotSessionIn(filepath.Join(resolved, ".copilot", "session-state"), workingDir, since, scope)
	}
	return "", nil
}

type latestCandidate struct {
	id       string
	modified time.Time
}

// newestUnique picks the most recently written candidate; the session's own
// conversations compete too, so the one it is in stays current. Candidates
// written within latestTie of the newest are a tie: a single conversation this
// launch has not had yet wins it (a new one just started), else the current
// one stays, else it is ambiguous (two harness instances in one folder).
func newestUnique(candidates []latestCandidate, scope ConversationScope) (string, error) {
	var best *latestCandidate
	for index := range candidates {
		if best == nil || candidates[index].modified.After(best.modified) {
			best = &candidates[index]
		}
	}
	if best == nil {
		return "", nil
	}
	var unseen []string
	tied, currentTied := 0, false
	for _, candidate := range candidates {
		if best.modified.Sub(candidate.modified) >= latestTie {
			continue
		}
		tied++
		switch {
		case candidate.id == scope.Current:
			currentTied = true
		case !scope.known(candidate.id):
			unseen = append(unseen, candidate.id)
		}
	}
	switch {
	case tied == 1:
		return best.id, nil
	case len(unseen) == 1:
		return unseen[0], nil
	case len(unseen) == 0 && currentTied:
		return scope.Current, nil
	}
	return "", ErrAmbiguousSession
}

var claudeNonAlnum = regexp.MustCompile(`[^A-Za-z0-9]`)

// claudeProjectFolder is the folder name Claude Code derives from a working
// directory: every character that is not a letter or digit becomes "-".
func claudeProjectFolder(workingDir string) string {
	return claudeNonAlnum.ReplaceAllString(workingDir, "-")
}

func latestClaudeSessionIn(projectsRoot, workingDir string, since time.Time, scope ConversationScope) (string, error) {
	if workingDir == "" {
		return "", nil
	}
	entries, err := os.ReadDir(filepath.Join(projectsRoot, claudeProjectFolder(workingDir)))
	if err != nil {
		return "", nil
	}
	var candidates []latestCandidate
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		id := strings.TrimSuffix(name, ".jsonl")
		if scope.Taken[id] && !scope.known(id) {
			continue
		}
		info, err := entry.Info()
		if err != nil || info.ModTime().Before(since) {
			continue
		}
		candidates = append(candidates, latestCandidate{id, info.ModTime()})
	}
	return newestUnique(candidates, scope)
}

func latestCopilotSessionIn(root, workingDir string, since time.Time, scope ConversationScope) (string, error) {
	if workingDir == "" {
		return "", nil
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", nil
	}
	var candidates []latestCandidate
	for _, entry := range entries {
		id := entry.Name()
		if !entry.IsDir() || (scope.Taken[id] && !scope.known(id)) {
			continue
		}
		info, err := os.Stat(filepath.Join(root, id, "events.jsonl"))
		if err != nil || info.ModTime().Before(since) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, id, "workspace.yaml"))
		if err != nil || len(data) > 64<<10 {
			continue
		}
		var workspace struct {
			Cwd string `yaml:"cwd"`
		}
		if yaml.Unmarshal(data, &workspace) != nil || !samePath(workspace.Cwd, workingDir) {
			continue
		}
		candidates = append(candidates, latestCandidate{id, info.ModTime()})
	}
	return newestUnique(candidates, scope)
}

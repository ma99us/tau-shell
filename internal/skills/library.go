package skills

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ma99us/tau-shell/internal/presets"

	"github.com/ma99us/tau-shell/internal/fsutil"
)

//go:embed all:bundled
var bundledFiles embed.FS

// Bundled returns the vendored snapshot embedded in the executable.
func Bundled() fs.FS {
	sub, err := fs.Sub(bundledFiles, "bundled")
	if err != nil {
		return emptyFS{}
	}
	return sub
}

type emptyFS struct{}

func (emptyFS) Open(string) (fs.File, error) { return nil, fs.ErrNotExist }

// Config is the resolved skills configuration.
type Config struct {
	Enabled      bool
	Repo         string // "" disables fetching
	Ref          string
	AutoUpdate   bool
	LocalSources []string
}

// DefaultConfig is used when config.yaml has no skills block.
func DefaultConfig() Config {
	return Config{Enabled: true, Repo: DefaultRepo, Ref: DefaultRef}
}

type state struct {
	Applied  string   `json:"applied,omitempty"`
	Disabled []string `json:"disabled,omitempty"`
}

// Library resolves skills for sessions and keeps the GitHub source current.
type Library struct {
	dir      string
	config   Config
	remote   *Remote
	bundled  fs.FS
	personal map[string][]string

	mu       sync.Mutex
	state    state
	latest   string
	etag     string
	lastErr  string
	checkedA time.Time
}

// NewLibrary opens the library stored under dir (normally ~/.tau_shell).
// personal maps a harness id to that harness's personal skill folders.
func NewLibrary(dir string, config Config, personal map[string][]string) (*Library, error) {
	library := &Library{dir: dir, config: config, bundled: Bundled(), personal: personal}
	if config.Repo != "" {
		remote, err := NewRemote(config.Repo, config.Ref)
		if err != nil {
			return nil, err
		}
		library.remote = remote
	}
	if err := library.loadState(); err != nil {
		return nil, err
	}
	return library, nil
}

func (l *Library) statePath() string { return filepath.Join(l.dir, "skills-state.json") }

func (l *Library) loadState() error {
	path := l.statePath()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read skill state %q: %w", path, err)
	}
	var decoded map[string]json.RawMessage
	if err := json.Unmarshal(data, &decoded); err != nil {
		return fmt.Errorf("decode skill state %q: %w", path, err)
	}
	if decoded == nil {
		return fmt.Errorf("decode skill state %q: expected a JSON object", path)
	}
	var loaded state
	if err := json.Unmarshal(data, &loaded); err != nil {
		return fmt.Errorf("decode skill state %q: %w", path, err)
	}
	l.state = loaded
	return nil
}

func (l *Library) saveStateLocked(next state) error {
	data, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(l.dir, 0o700); err != nil {
		return err
	}
	return fsutil.ReplaceFile(l.statePath(), data)
}

func (l *Library) snapshotDir(sha string) string {
	return filepath.Join(l.dir, "sources", l.remote.Key(), sha)
}

// bundledSHA reads the commit recorded in the bundled SOURCE file.
func (l *Library) bundledSHA() string {
	data, err := fs.ReadFile(l.bundled, "SOURCE")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), "commit:"); ok {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func (l *Library) appliedSHALocked() string {
	if l.remote != nil && l.state.Applied != "" {
		if _, err := os.Stat(l.snapshotDir(l.state.Applied)); err == nil {
			return l.state.Applied
		}
	}
	return ""
}

// sources lists skill sources by precedence, highest first.
func (l *Library) sources() []Loaded {
	var sources []Loaded
	for _, dir := range l.config.LocalSources {
		if _, err := os.Stat(dir); err != nil {
			sources = append(sources, Loaded{Kind: SourceLocal, Label: dir, Warnings: []string{fmt.Sprintf("local skill source %s is missing", dir)}})
			continue
		}
		sources = append(sources, Load(DirFS(dir), SourceLocal, dir))
	}
	l.mu.Lock()
	applied := l.appliedSHALocked()
	l.mu.Unlock()
	if applied != "" {
		cookbook := Load(DirFS(l.snapshotDir(applied)), SourceCookbook, "cookbook "+short(applied))
		sources = append(sources, cookbook)
		// The applied snapshot replaces the bundled one: merging both would
		// keep offering skills the cookbook has since renamed or retired.
		if len(cookbook.Skills) > 0 {
			return sources
		}
	}
	sources = append(sources, Load(l.bundled, SourceBundled, "bundled "+short(l.bundledSHA())))
	return sources
}

func short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

// Entry is one skill as the UI shows it for a harness.
type Entry struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Source      string `json:"source"`
	Enabled     bool   `json:"enabled"`
	// Personal means the user's own copy is used instead of TauShell's.
	Personal bool `json:"personal"`
	// Group is the explicit manifest group, else the capitalized sdlc-stage;
	// empty when the skill has neither.
	Group string `json:"group,omitempty"`
	// Requires lists metadata.requires-skills.
	Requires []string `json:"requires,omitempty"`
}

// Status describes the library for the UI.
type Status struct {
	Enabled         bool     `json:"enabled"`
	Repo            string   `json:"repo,omitempty"`
	Ref             string   `json:"ref,omitempty"`
	Source          string   `json:"source"`
	Applied         string   `json:"applied,omitempty"`
	Latest          string   `json:"latest,omitempty"`
	UpdateAvailable bool     `json:"updateAvailable"`
	Message         string   `json:"message,omitempty"`
	Warnings        []string `json:"warnings,omitempty"`
}

func (l *Library) disabledSet() map[string]bool {
	set := map[string]bool{}
	for _, name := range l.state.Disabled {
		set[name] = true
	}
	return set
}

// Status reports the active source and any pending update.
func (l *Library) Status() Status {
	sources := l.sources()
	l.mu.Lock()
	defer l.mu.Unlock()
	status := Status{Enabled: l.config.Enabled, Message: l.lastErr}
	if l.remote != nil {
		status.Repo = l.remote.Owner + "/" + l.remote.Repo
		status.Ref = l.remote.Ref
	}
	if applied := l.appliedSHALocked(); applied != "" {
		status.Source, status.Applied = SourceCookbook, short(applied)
	} else {
		status.Source, status.Applied = SourceBundled, short(l.bundledSHA())
	}
	current := l.appliedSHALocked()
	if current == "" {
		current = l.bundledSHA()
	}
	if l.latest != "" && l.latest != current {
		status.UpdateAvailable = true
		status.Latest = short(l.latest)
	}
	for _, source := range sources {
		status.Warnings = append(status.Warnings, source.Warnings...)
	}
	_, _, warnings := mergeGroups(sources, Merge(sources))
	status.Warnings = append(status.Warnings, warnings...)
	status.Warnings = append(status.Warnings, requirementWarnings(Merge(sources), l.disabledSet(), l.personalUnion())...)
	return status
}

// personalUnion lists the user's own skills across every harness.
func (l *Library) personalUnion() map[string]bool {
	var dirs []string
	for _, harnessDirs := range l.personal {
		dirs = append(dirs, harnessDirs...)
	}
	return PersonalNames(dirs)
}

// requirementWarnings names each enabled skill whose metadata.requires-skills
// lists a skill that is turned off or that no source offers. A personal copy
// counts as available. A skill that cannot find what it calls stops at run
// time, so the warning says which toggle to change before a session needs it.
func requirementWarnings(skills []Skill, disabled, personal map[string]bool) []string {
	offered := map[string]bool{}
	for _, skill := range skills {
		offered[skill.Name] = true
	}
	var warnings []string
	for _, skill := range skills {
		if disabled[skill.Name] || personal[skill.Name] {
			continue
		}
		for _, need := range skill.Requires {
			switch {
			case personal[need]:
			case !offered[need]:
				warnings = append(warnings, fmt.Sprintf("skill %q needs %q, which no skill source offers", skill.Name, need))
			case disabled[need]:
				warnings = append(warnings, fmt.Sprintf("skill %q needs %q, which is turned off", skill.Name, need))
			}
		}
	}
	return warnings
}

// List returns every skill TauShell offers for the harness, with the user's
// own personal copies marked. Entries follow the group order of the prompt
// presets menu; ungrouped skills come last, each set in merge order.
func (l *Library) List(harness string) []Entry {
	sources := l.sources()
	personal := PersonalNames(l.personal[harness])
	l.mu.Lock()
	disabled := l.disabledSet()
	l.mu.Unlock()
	merged := Merge(sources)
	order, assigned, _ := mergeGroups(sources, merged)
	rank := make(map[string]int, len(order))
	for index, group := range order {
		rank[group] = index
	}
	groupRank := func(group string) int {
		if position, ok := rank[group]; ok {
			return position
		}
		return len(order)
	}
	entries := make([]Entry, 0, len(merged))
	for _, skill := range merged {
		entries = append(entries, Entry{
			Name: skill.Name, Description: skill.Description, Source: skill.Source,
			Enabled: !disabled[skill.Name], Personal: personal[skill.Name],
			Group: assigned[skill.Name], Requires: append([]string(nil), skill.Requires...),
		})
	}
	sort.SliceStable(entries, func(a, b int) bool { return groupRank(entries[a].Group) < groupRank(entries[b].Group) })
	return entries
}

// SetEnabled turns one skill on or off for every session launched after.
func (l *Library) SetEnabled(name string, enabled bool) error {
	if !namePattern.MatchString(name) {
		return fmt.Errorf("invalid skill name %q", name)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	set := l.disabledSet()
	if enabled {
		delete(set, name)
	} else {
		set[name] = true
	}
	var disabled []string
	for item := range set {
		disabled = append(disabled, item)
	}
	sort.Strings(disabled)
	next := l.state
	next.Disabled = disabled
	if err := l.saveStateLocked(next); err != nil {
		return fmt.Errorf("save skill preferences: %w", err)
	}
	l.state = next
	return nil
}

// Available returns the skill names a session on this harness can use: the
// enabled TauShell skills plus the user's own personal skills.
func (l *Library) Available(harness string) map[string]bool {
	names := PersonalNames(l.personal[harness])
	if !l.config.Enabled {
		return names
	}
	for _, entry := range l.List(harness) {
		if entry.Enabled {
			names[entry.Name] = true
		}
	}
	return names
}

// Presets returns source presets, with higher-precedence sources replacing
// same-named presets of lower ones.
func (l *Library) Presets() []presets.Preset {
	if !l.config.Enabled {
		return nil
	}
	return mergePresets(l.sources())
}

func mergePresets(sources []Loaded) []presets.Preset {
	var merged []presets.Preset
	for _, source := range sources {
		merged = presets.Merge(source.Presets, merged)
	}
	return merged
}

// mergeGroups assigns each skill one menu group. Explicit manifest groups win,
// highest-precedence source first; a skill no group names falls back to its
// metadata.sdlc-stage, with stage groups ordered by the manifest skill lists.
func mergeGroups(sources []Loaded, skills []Skill) (order []string, assigned map[string]string, warnings []string) {
	known := map[string]bool{}
	for _, skill := range skills {
		known[skill.Name] = true
	}
	assigned, seen := map[string]string{}, map[string]bool{}
	for _, source := range sources {
		for _, group := range source.Groups {
			if !seen[group.Name] {
				order = append(order, group.Name)
				seen[group.Name] = true
			}
			for _, name := range group.Skills {
				if !known[name] {
					warnings = append(warnings, fmt.Sprintf("%s: group %q refers to unknown skill %q", source.Label, group.Name, name))
				} else if assigned[name] == "" {
					assigned[name] = group.Name
				}
			}
		}
	}
	stages := map[string]string{}
	for _, skill := range skills {
		stages[skill.Name] = stageGroup(skill.Stage)
	}
	for _, source := range sources {
		names := append([]string(nil), source.Order...)
		for _, skill := range source.Skills {
			names = append(names, skill.Name)
		}
		for _, name := range names {
			group := stages[name]
			if group == "" || assigned[name] != "" {
				continue
			}
			assigned[name] = group
			if !seen[group] {
				order = append(order, group)
				seen[group] = true
			}
		}
	}
	return order, assigned, warnings
}

// stageGroup turns a stage such as "ship" into the group name "Ship". A value
// that is not a plain lowercase word gives no group.
func stageGroup(stage string) string {
	if len(stage) > 40 || !namePattern.MatchString(stage) {
		return ""
	}
	return strings.ToUpper(stage[:1]) + stage[1:]
}

// PromptMenu reads one set of sources for both the skill metadata and presets.
// Only managed skills attached to this launch are offered as generated actions.
func (l *Library) PromptMenu(harness string, attached []string) ([]presets.Preset, []string, []presets.MenuSkill, map[string]bool) {
	available := PersonalNames(l.personal[harness])
	if !l.config.Enabled {
		return nil, nil, nil, available
	}
	sources := l.sources()
	skills := Merge(sources)
	order, assigned, _ := mergeGroups(sources, skills)
	l.mu.Lock()
	disabled := l.disabledSet()
	l.mu.Unlock()
	launched := map[string]bool{}
	for _, name := range attached {
		launched[name] = true
	}
	var entries []presets.MenuSkill
	for _, skill := range skills {
		personal := available[skill.Name]
		if !personal && (!launched[skill.Name] || disabled[skill.Name]) {
			continue
		}
		entry := presets.MenuSkill{Name: skill.Name, Group: assigned[skill.Name], Attached: !personal}
		if !personal {
			entry.Description = skill.Description
		}
		available[skill.Name] = true
		entries = append(entries, entry)
	}
	return mergePresets(sources), order, entries, available
}

// Prepare materializes the enabled skills for a harness and returns the
// plugin folder, or "" when there is nothing to load. Skills the user already
// has personally are left out so their copy wins.
func (l *Library) Prepare(harness, launchToken string) (dir string, names []string, warnings []string, err error) {
	if !l.config.Enabled {
		return "", nil, nil, nil
	}
	personal := PersonalNames(l.personal[harness])
	l.mu.Lock()
	disabled := l.disabledSet()
	l.mu.Unlock()
	var chosen []Skill
	for _, skill := range Merge(l.sources()) {
		if disabled[skill.Name] || personal[skill.Name] {
			continue
		}
		chosen = append(chosen, skill)
		names = append(names, skill.Name)
	}
	root := filepath.Join(l.dir, "plugins", harness)
	if harness == "codex" {
		if launchToken == "" {
			return "", names, warnings, errors.New("Codex skill preparation requires a launch token")
		}
		launchHash := sha256.Sum256([]byte(launchToken))
		root = filepath.Join(l.dir, "plugins", "codex-"+hex.EncodeToString(launchHash[:8]))
		dir, warnings, err = MaterializeAgentSkills(root, chosen)
	} else {
		dir, warnings, err = Materialize(root, chosen)
	}
	return dir, names, warnings, err
}

// GC removes stale plugin folders.
func (l *Library) GC() {
	entries, _ := os.ReadDir(filepath.Join(l.dir, "plugins"))
	for _, entry := range entries {
		GC(filepath.Join(l.dir, "plugins", entry.Name()), 30*24*time.Hour)
	}
}

// Check asks GitHub for the newest commit. A newer commit is only recorded
// unless auto-update is on, in which case it is applied. Failures keep the
// last applied snapshot and are reported through Status.
func (l *Library) Check(ctx context.Context) error {
	if l.remote == nil || !l.config.Enabled {
		return nil
	}
	l.mu.Lock()
	etag := l.etag
	l.mu.Unlock()
	sha, newETag, changed, err := l.remote.Latest(ctx, etag)
	l.mu.Lock()
	l.checkedA = time.Now()
	if err != nil {
		l.lastErr = "Cookbook update check failed: " + err.Error()
		l.mu.Unlock()
		return err
	}
	l.lastErr = ""
	l.etag = newETag
	if changed {
		l.latest = sha
	}
	l.mu.Unlock()
	if l.config.AutoUpdate {
		return l.Apply(ctx)
	}
	return nil
}

// Apply fetches the latest known commit and makes it the active snapshot.
func (l *Library) Apply(ctx context.Context) error {
	if l.remote == nil {
		return errors.New("skill fetching is disabled (skills.repo is empty)")
	}
	l.mu.Lock()
	sha := l.latest
	current := l.appliedSHALocked()
	if current == "" {
		current = l.bundledSHA()
	}
	l.mu.Unlock()
	if sha == "" || sha == current {
		return nil
	}
	dest := l.snapshotDir(sha)
	if _, err := os.Stat(dest); err != nil {
		if err := l.remote.Fetch(ctx, sha, dest); err != nil {
			l.mu.Lock()
			l.lastErr = "Cookbook update failed: " + err.Error()
			l.mu.Unlock()
			return err
		}
	}
	l.mu.Lock()
	next := l.state
	next.Applied = sha
	if err := l.saveStateLocked(next); err != nil {
		l.lastErr = "Cookbook update failed: " + err.Error()
		l.mu.Unlock()
		return fmt.Errorf("save applied cookbook state: %w", err)
	}
	l.state = next
	l.lastErr = ""
	l.mu.Unlock()
	return nil
}

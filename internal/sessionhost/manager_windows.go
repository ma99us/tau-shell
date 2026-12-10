package sessionhost

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ma99us/tau-shell/internal/conpty"
	"github.com/ma99us/tau-shell/internal/diagnostics"
	"github.com/ma99us/tau-shell/internal/harness"
	"github.com/ma99us/tau-shell/internal/harness/manifest"
	hostruntime "github.com/ma99us/tau-shell/internal/runtime"
	"github.com/ma99us/tau-shell/internal/session"
	"github.com/ma99us/tau-shell/internal/usage"
	"github.com/ma99us/tau-shell/internal/vault"
)

const (
	interruptWait    = 3 * time.Second
	terminateWait    = 5 * time.Second
	outputCloseGrace = 3 * time.Second
)

// gracefulExitWait is how long a harness gets to quit after its exit input.
var gracefulExitWait = 8 * time.Second

type EventKind string

const (
	EventOutput EventKind = "output"
	EventState  EventKind = "state"
)

type Event struct {
	Kind       EventKind `json:"kind"`
	SessionID  string    `json:"sessionId"`
	DataBase64 string    `json:"dataBase64,omitempty"`
	Session    Snapshot  `json:"session,omitempty"`
}

type Snapshot struct {
	ID         string          `json:"id"`
	Name       string          `json:"name"`
	Color      string          `json:"color,omitempty"`
	Notes      string          `json:"notes,omitempty"`
	Link       string          `json:"link,omitempty"`
	LinkLabel  string          `json:"linkLabel,omitempty"`
	Tags       []string        `json:"tags,omitempty"`
	AutoResume bool            `json:"autoResume"`
	Tool       session.Harness `json:"tool"`
	WorkingDir string          `json:"workingDir"`
	// Runtime is wsl for a session hosted in a WSL distro; empty means PowerShell.
	Runtime string `json:"runtime,omitempty"`
	Distro  string `json:"distro,omitempty"`
	// Worktree is the name of the git worktree TauShell created for the session.
	Worktree    string                `json:"worktree,omitempty"`
	Status      session.RuntimeStatus `json:"status"`
	LastError   string                `json:"lastError,omitempty"`
	RunningHere bool                  `json:"runningHere"`
	HasResumeID bool                  `json:"hasResumeId"`
	ResumeNote  string                `json:"resumeNote,omitempty"`
	// LaunchNote is set only on the result of a launch that fell back to a fresh conversation.
	LaunchNote string `json:"launchNote,omitempty"`
	// LastActive is when the session last started, stopped or recorded a
	// conversation, in Unix milliseconds; 0 when it never ran.
	LastActive int64 `json:"lastActive,omitempty"`
}

type managedSession struct {
	config         session.Config
	process        sessionProcess
	done           chan struct{}
	mu             sync.RWMutex
	stopMu         sync.Mutex
	status         session.RuntimeStatus
	detail         string
	forced         bool
	quitAsked      bool
	hasResumeID    bool
	resumeNote     string
	attachedSkills []string
	// cleanup stops processes a forced exit left behind (WSL only); nil otherwise.
	cleanup func() (int, error)
	// switching is set while the session is closed to move to another conversation;
	// conversation tracking must not record anything for it then.
	switching atomic.Bool
}

type sessionProcess interface {
	PID() int
	Output() *os.File
	Write([]byte) error
	Resize(int, int) error
	Interrupt() error
	Terminate() error
	CloseConsole()
	Wait(time.Duration) (bool, uint32, error)
	Close() error
}

type processFactory func(columns, rows int, executable, directory string, env []string, args ...string) (sessionProcess, error)

type Manager struct {
	wslHomes        wslHomes
	configDirectory string
	store           *session.Store
	closeStore      func() error
	emit            func(Event)
	startProcess    processFactory
	mu              sync.Mutex
	shutdownMu      sync.Mutex
	sessions        map[string]*managedSession
	starting        map[string]chan struct{}
	closed          bool
	storeClosed     bool
	ledger          *usage.Ledger
	prices          *usage.PriceStore
	usageMu         sync.Mutex
	lastIngest      map[string]time.Time
	cancelPrices    context.CancelFunc
	skills          SkillProvider
	vault           vault.Store
	colorScheme     func() string
}

// SetVault supplies the secret store sessions' `secrets:` entries resolve against.
func (manager *Manager) SetVault(store vault.Store) {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	manager.vault = store
}

// SetColorScheme supplies the resolved UI theme ("light" or "dark") new launches advertise through COLORFGBG.
func (manager *Manager) SetColorScheme(resolve func() string) {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	manager.colorScheme = resolve
}

// colorFGBG is the de facto terminal hint (foreground;background palette index) some harnesses read to pick a theme.
func colorFGBG(scheme string) string {
	switch scheme {
	case "light":
		return "0;15"
	case "dark":
		return "15;0"
	}
	return ""
}

// launchEnvironment returns the session's literal environment plus its vault
// secrets. A missing secret fails the launch, naming the secret and never a value.
func (manager *Manager) launchEnvironment(config session.Config) (map[string]string, error) {
	manager.mu.Lock()
	store := manager.vault
	resolve := manager.colorScheme
	manager.mu.Unlock()
	environment, err := config.LaunchEnvironment(store)
	if err != nil || resolve == nil {
		return environment, err
	}
	if hint := colorFGBG(resolve()); hint != "" {
		if _, set := environment["COLORFGBG"]; !set {
			if environment == nil {
				environment = map[string]string{}
			}
			environment["COLORFGBG"] = hint
		}
	}
	return environment, nil
}

// SkillProvider supplies the plugin folder holding TauShell's skills for a
// harness. It never needs to succeed for a session to launch.
type SkillProvider interface {
	Prepare(harness, launchToken string) (dir string, names, warnings []string, err error)
}

// SetSkills enables loading TauShell's skill library into new launches.
func (manager *Manager) SetSkills(provider SkillProvider) {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	manager.skills = provider
}

// skillArgs returns the skill-directory arguments for one launch, or nil when
// skills are off, unsupported, or unavailable. Problems are logged, never
// fatal. Skill-provider access is copied under manager.mu; probing and
// preparation deliberately run without the global manager lock.
func (manager *Manager) skillArgs(ctx context.Context, adapter harness.Adapter, config session.Config, target launchTarget, launchToken string) (args, names []string) {
	manager.mu.Lock()
	provider := manager.skills
	manager.mu.Unlock()
	if provider == nil || !config.SkillsEnabled() {
		return nil, nil
	}
	if !adapter.HasSkillDirectoryRoute() {
		return nil, nil
	}
	item, ok := manifest.Get(string(config.Tool))
	if !ok {
		return nil, nil
	}
	option := item.Skills.SkillDirOption()
	if !target.supportsSkillOption(ctx, config, option) {
		diagnostics.Warn("harness does not support its skill-directory option; launching without TauShell skills", errors.New("unsupported flag"), "tool", config.Tool, "option", option)
		return nil, nil
	}
	dir, names, warnings, err := provider.Prepare(string(config.Tool), launchToken)
	if err != nil {
		diagnostics.Warn("prepare TauShell skills failed; launching without them", err, "tool", config.Tool)
		return nil, nil
	}
	for _, warning := range warnings {
		diagnostics.Warn("TauShell skill warning", errors.New(warning), "tool", config.Tool)
	}
	if dir == "" {
		return nil, nil
	}
	if target.wsl != nil {
		// The harness sees the Windows skill folder through the distro's drive mounts.
		native, err := target.wsl.ToNativePath(dir)
		if err != nil {
			diagnostics.Warn("TauShell skills cannot be mapped into WSL; launching without them", err, "tool", config.Tool)
			return nil, nil
		}
		dir = native
	}
	diagnostics.Info("TauShell skills attached", "session_id", config.ID, "tool", config.Tool, "skill_dir", dir, "skills", strings.Join(names, ","))
	return harness.SkillDirectoryArgs(option, dir), names
}

// AttachedSkills reports the managed skills passed to this running harness.
func (manager *Manager) AttachedSkills(id string) []string {
	current := manager.get(id)
	if current == nil || !current.isRunning() {
		return nil
	}
	return append([]string(nil), current.attachedSkills...)
}
func New(configDirectory, databasePath string, emit func(Event)) (*Manager, error) {
	if err := os.MkdirAll(filepath.Dir(databasePath), 0o700); err != nil {
		return nil, fmt.Errorf("create TauShell data directory: %w", err)
	}
	store, err := session.OpenStore(databasePath)
	if err != nil {
		return nil, err
	}
	manager := &Manager{
		configDirectory: configDirectory,
		store:           store,
		closeStore:      store.Close,
		emit:            emit,
		startProcess: func(columns, rows int, executable, directory string, env []string, args ...string) (sessionProcess, error) {
			process, fallbackErr, err := conpty.StartPreferredEnv(conpty.ExecutableDirectory(), env, columns, rows, executable, directory, args...)
			if fallbackErr != nil {
				diagnostics.Warn("bundled ConPTY unavailable; using inbox ConPTY", fallbackErr)
			}
			if err != nil {
				return nil, err
			}
			diagnostics.Info("ConPTY backend selected", "backend", process.Backend())
			return process, nil
		},
		sessions: make(map[string]*managedSession),
		starting: make(map[string]chan struct{}),
	}
	manager.openUsage(databasePath)
	if err := session.RecoverPendingConfigDeletions(configDirectory, store); err != nil {
		if manager.ledger != nil {
			_ = manager.ledger.Close()
		}
		_ = store.Close()
		return nil, fmt.Errorf("recover pending session deletions: %w", err)
	}
	harness.SetLogReadStore(store)
	return manager, nil
}

// HarnessModel reports the model the harness last recorded for the session,
// or "" when unknown or the session has no harness conversation yet.
func (manager *Manager) HarnessModel(ctx context.Context, id string) (string, error) {
	config, err := session.FindConfig(manager.configDirectory, id)
	if err != nil {
		return "", err
	}
	runtime, err := manager.store.Runtime(ctx, id)
	if err != nil {
		return "", err
	}
	home, ok := manager.readerHome(ctx, config)
	if !ok {
		return "", nil
	}
	return harness.CurrentModelIn(home, config.Tool, runtime.HarnessSessionID), nil
}

// HarnessActivity reports "working" or "idle" from the harness's own log, or
// "" when the harness offers no such signal for the session.
func (manager *Manager) HarnessActivity(ctx context.Context, id string) (string, error) {
	config, err := session.FindConfig(manager.configDirectory, id)
	if err != nil {
		return "", err
	}
	runtime, err := manager.store.Runtime(ctx, id)
	if err != nil {
		return "", err
	}
	home, ok := manager.readerHome(ctx, config)
	if !ok {
		return "", nil
	}
	return harness.CurrentActivityIn(home, config.Tool, runtime.HarnessSessionID, time.Now()), nil
}

func (manager *Manager) List(ctx context.Context) ([]Snapshot, error) {
	configs, err := session.ListConfigs(manager.configDirectory)
	if err != nil {
		return nil, err
	}
	result := make([]Snapshot, 0, len(configs))
	lastActive := make(map[string]int64, len(configs))
	for _, config := range configs {
		runtime, err := session.RecoverRuntime(ctx, manager.store, config.ID)
		if err != nil {
			return nil, err
		}
		if !runtime.UpdatedAt.IsZero() {
			lastActive[config.ID] = runtime.UpdatedAt.UnixMilli()
		}
		snapshot := Snapshot{
			ID:          config.ID,
			Name:        config.Name,
			Color:       config.Color,
			Notes:       config.Notes,
			Link:        config.Link,
			LinkLabel:   session.LinkLabel(config.Link),
			Tags:        config.Tags,
			AutoResume:  config.AutoResume,
			Tool:        config.Tool,
			WorkingDir:  config.WorkingDir,
			Runtime:     config.Runtime,
			Distro:      config.WSL.Distro,
			Worktree:    config.WorktreeName(),
			Status:      runtime.Status,
			LastError:   runtime.LastError,
			HasResumeID: runtime.HarnessSessionID != "",
		}
		if home, ok := manager.readerHome(ctx, config); ok && snapshot.HasResumeID {
			if adapter, adapterErr := harness.For(config.Tool); adapterErr == nil {
				if resumeErr := adapter.CheckResumeIn(home, runtime.HarnessSessionID); resumeErr != nil {
					snapshot.ResumeNote = resumeErr.Error()
				}
			}
		}
		result = append(result, snapshot)
	}
	manager.mu.Lock()
	for index := range result {
		if current := manager.sessions[result[index].ID]; current != nil {
			result[index] = current.snapshot()
		}
		result[index].LastActive = lastActive[result[index].ID]
	}
	manager.mu.Unlock()
	if err := manager.applyOrder(ctx, result); err != nil {
		return nil, err
	}
	return result, nil
}

// applyOrder sorts snapshots by the saved display order; sessions without a
// saved position keep their relative order after the ordered ones.
func (manager *Manager) applyOrder(ctx context.Context, snapshots []Snapshot) error {
	order, err := manager.store.SessionOrder(ctx)
	if err != nil {
		return err
	}
	sort.SliceStable(snapshots, func(i, j int) bool {
		left, leftOK := order[snapshots[i].ID]
		right, rightOK := order[snapshots[j].ID]
		if leftOK != rightOK {
			return leftOK
		}
		return leftOK && left < right
	})
	return nil
}

// SetOrder saves the display order. Every id must be an existing session;
// sessions not listed keep their current relative order after the listed ones.
func (manager *Manager) SetOrder(ctx context.Context, ids []string) error {
	snapshots, err := manager.List(ctx)
	if err != nil {
		return err
	}
	known := make(map[string]bool, len(snapshots))
	for _, snapshot := range snapshots {
		known[snapshot.ID] = true
	}
	final := make([]string, 0, len(snapshots))
	seen := map[string]bool{}
	for _, id := range ids {
		if !known[id] {
			return fmt.Errorf("unknown session %q", id)
		}
		if !seen[id] {
			seen[id] = true
			final = append(final, id)
		}
	}
	for _, snapshot := range snapshots {
		if !seen[snapshot.ID] {
			final = append(final, snapshot.ID)
		}
	}
	return manager.store.SetSessionOrder(ctx, final)
}

// PlaceAfter saves the display order with id directly after afterID. Both
// sessions must already exist.
func (manager *Manager) PlaceAfter(ctx context.Context, id, afterID string) error {
	snapshots, err := manager.List(ctx)
	if err != nil {
		return err
	}
	ids := make([]string, 0, len(snapshots))
	found := false
	for _, snapshot := range snapshots {
		if snapshot.ID == id {
			continue
		}
		ids = append(ids, snapshot.ID)
		if snapshot.ID == afterID {
			ids = append(ids, id)
			found = true
		}
	}
	if !found {
		return fmt.Errorf("unknown session %q", afterID)
	}
	return manager.store.SetSessionOrder(ctx, ids)
}

const autoResumeAllSetting = "auto_resume_all"

// closedWithAppSetting holds the sessions that were running when TauShell
// closed, so the next launch can resume them even without an auto-resume flag.
const closedWithAppSetting = "closed_with_app"

// TakeClosedWithApp returns the sessions that were running at the last close
// and forgets them, so each close is acted on once.
func (manager *Manager) TakeClosedWithApp(ctx context.Context) ([]string, error) {
	value, err := manager.store.Setting(ctx, closedWithAppSetting)
	if err != nil || value == "" {
		return nil, err
	}
	if err := manager.store.SetSetting(ctx, closedWithAppSetting, ""); err != nil {
		return nil, err
	}
	return strings.Split(value, ","), nil
}

// PlaceLast saves the display order with id after every other session. It reads
// only the session files and the saved order, so it stays cheap enough to run
// when a session is created. Sessions without a saved position keep their
// file order after the ordered ones, ahead of id.
func (manager *Manager) PlaceLast(ctx context.Context, id string) error {
	configs, err := session.ListConfigs(manager.configDirectory)
	if err != nil {
		return err
	}
	order, err := manager.store.SessionOrder(ctx)
	if err != nil {
		return err
	}
	others := make([]string, 0, len(configs))
	for _, config := range configs {
		if config.ID != id {
			others = append(others, config.ID)
		}
	}
	sort.SliceStable(others, func(i, j int) bool {
		left, leftOK := order[others[i]]
		right, rightOK := order[others[j]]
		if leftOK != rightOK {
			return leftOK
		}
		return leftOK && left < right
	})
	return manager.store.SetSessionOrder(ctx, append(others, id))
}

// AutoResumeAll reports the global "resume every session on startup" preference.
func (manager *Manager) AutoResumeAll(ctx context.Context) (bool, error) {
	value, err := manager.store.Setting(ctx, autoResumeAllSetting)
	return value == "true", err
}

// SetAutoResumeAll saves the global startup auto-resume preference.
func (manager *Manager) SetAutoResumeAll(ctx context.Context, enabled bool) error {
	return manager.store.SetSetting(ctx, autoResumeAllSetting, strconv.FormatBool(enabled))
}

// PromptQueues returns the saved queued prompts per session.
func (manager *Manager) PromptQueues(ctx context.Context) (map[string][]string, error) {
	return manager.store.PromptQueues(ctx)
}

// SetPromptQueue saves one session's queued prompts.
func (manager *Manager) SetPromptQueue(ctx context.Context, id string, prompts []string) error {
	return manager.store.SetPromptQueue(ctx, id, prompts)
}

// UpdateDisplay persists a new name, color or auto_resume value for a session
// and applies it to the running session, if any, without touching its process.
func (manager *Manager) UpdateDisplay(id, field, value string) error {
	config, err := session.UpdateConfigField(manager.configDirectory, id, field, value)
	if err != nil {
		return err
	}
	if current := manager.get(id); current != nil {
		current.mu.Lock()
		current.config.Name = config.Name
		current.config.Color = config.Color
		current.config.Notes = config.Notes
		current.config.Link = config.Link
		current.config.Tags = config.Tags
		current.config.AutoResume = config.AutoResume
		current.mu.Unlock()
	}
	return nil
}

// UpdateTags replaces a session's tags and applies them to the running session.
func (manager *Manager) UpdateTags(id string, tags []string) error {
	config, err := session.UpdateConfigTags(manager.configDirectory, id, tags)
	if err != nil {
		return err
	}
	if current := manager.get(id); current != nil {
		current.mu.Lock()
		current.config.Tags = config.Tags
		current.mu.Unlock()
	}
	return nil
}

func (manager *Manager) Start(ctx context.Context, id string, restoring bool, columns, rows int) (Snapshot, error) {
	return manager.start(ctx, id, restoring, false, columns, rows)
}

// stopForSwitch ends a running session before it is relaunched on another
// conversation. The usual graceful-exit, interrupt, forced-termination ladder
// applies, so nothing is cut short silently.
func (manager *Manager) stopForSwitch(ctx context.Context, id string) error {
	current := manager.get(id)
	if current == nil || !current.isRunning() {
		return nil
	}
	current.switching.Store(true)
	if err := manager.stop(ctx, current); err != nil {
		current.switching.Store(false)
		return err
	}
	if current.isRunning() {
		current.switching.Store(false)
		return fmt.Errorf("session %q is still running; try again", id)
	}
	return nil
}

func (manager *Manager) StartFresh(ctx context.Context, id string, columns, rows int) (Snapshot, error) {
	if err := manager.stopForSwitch(ctx, id); err != nil {
		return Snapshot{}, err
	}
	// Capture the old conversation's unread tail before its ID is replaced.
	manager.ingestSession(ctx, id, true)
	return manager.start(ctx, id, false, true, columns, rows)
}

func (manager *Manager) start(ctx context.Context, id string, restoring, fresh bool, columns, rows int) (Snapshot, error) {
	manager.mu.Lock()
	if manager.closed {
		manager.mu.Unlock()
		return Snapshot{}, errors.New("session manager is shutting down")
	}
	if current := manager.sessions[id]; current != nil {
		if current.isRunning() {
			manager.mu.Unlock()
			return current.snapshot(), nil
		}
	}
	if _, exists := manager.starting[id]; exists {
		manager.mu.Unlock()
		return Snapshot{}, fmt.Errorf("session %q is already starting in this TauShell window", id)
	}
	startDone := make(chan struct{})
	manager.starting[id] = startDone
	manager.mu.Unlock()
	defer func() {
		manager.mu.Lock()
		delete(manager.starting, id)
		close(startDone)
		manager.mu.Unlock()
	}()

	unlockConfig, err := session.LockConfig(manager.configDirectory, id)
	if err != nil {
		return Snapshot{}, fmt.Errorf("lock session config %q: %w", id, err)
	}
	defer unlockConfig()
	config, err := session.FindConfig(manager.configDirectory, id)
	if err != nil {
		return Snapshot{}, err
	}
	adapter, err := harness.For(config.Tool)
	if err != nil {
		return Snapshot{}, err
	}
	if err := manifest.Allowed(string(config.Tool)); err != nil {
		return Snapshot{}, err
	}
	target, err := resolveLaunchTarget(ctx, config, adapter)
	if err != nil {
		return Snapshot{}, err
	}
	harnessExecutable := target.executable
	launchEnv, err := manager.launchEnvironment(config)
	if err != nil {
		return Snapshot{}, err
	}
	runtime, err := session.RecoverRuntime(ctx, manager.store, id)
	if err != nil {
		return Snapshot{}, err
	}
	if runtime.Status == session.StatusRunning || runtime.Status == session.StatusStarting {
		return Snapshot{}, fmt.Errorf("session %q is active in another TauShell process", id)
	}
	launchNote := ""
	if target.home != "" {
		manager.wslHomes.remember(config.WSL.Distro, target.home)
	}
	if restoring && runtime.HarnessSessionID != "" {
		// A PowerShell session reads the Windows profile (empty home); a WSL
		// session reads its distro home, which is running after resolveLaunchTarget.
		if resumeErr := adapter.CheckResumeIn(target.home, runtime.HarnessSessionID); resumeErr != nil {
			// Still start the session, as a new conversation, and say so.
			launchNote = "Could not resume: " + resumeErr.Error() + ". Started a new conversation instead."
			diagnostics.Warn("resume not possible, starting fresh", resumeErr, "session_id", id, "tool", config.Tool)
			restoring, fresh = false, true
		}
	}
	if fresh {
		if adapter.DiscoversSessionID() {
			runtime, err = manager.store.BeginDiscovered(ctx, id, config.Tool, false, true)
		} else {
			runtime, err = manager.store.BeginFresh(ctx, id, config.Tool)
		}
	} else if adapter.DiscoversSessionID() {
		runtime, err = manager.store.BeginDiscovered(ctx, id, config.Tool, restoring, false)
	} else {
		runtime, err = manager.store.Begin(ctx, id, config.Tool, restoring)
	}
	if err != nil {
		return Snapshot{}, err
	}
	unlockConfig()
	var existingSessionIDs map[string]bool
	discoveryNote := ""
	if adapter.DiscoversSessionID() && runtime.HarnessSessionID == "" {
		existingSessionIDs, err = adapter.ExistingSessionIDs(config.WorkingDir)
		if err != nil {
			discoveryNote = "Resume ID unknown: existing " + string(config.Tool) + " conversations could not be enumerated; use Start fresh."
			diagnostics.Warn("snapshot existing harness sessions failed", err, "session_id", id, "tool", config.Tool)
		}
	}
	launchedAt := time.Now()
	args := adapter.Argv(config.LaunchArgs, restoring, runtime.HarnessSessionID)
	skillArgs, attachedSkills := manager.skillArgs(ctx, adapter, config, target, runtime.LaunchToken)
	args = append(args, skillArgs...)
	command, err := target.runtime.Command(hostruntime.LaunchSpec{Executable: harnessExecutable, Args: args, UTF8: config.UTF8Enabled(), WorkingDir: config.WorkingDir})
	if err != nil {
		return Snapshot{}, errors.Join(err, manager.store.Finish(ctx, id, session.StatusFailed, err.Error()))
	}
	childEnv, err := target.childEnvironment(launchEnv, runtime.LaunchToken)
	if err != nil {
		return Snapshot{}, errors.Join(err, manager.store.Finish(ctx, id, session.StatusFailed, err.Error()))
	}
	if columns < 2 || rows < 2 {
		columns, rows = 80, 24
	}
	manager.mu.Lock()
	shuttingDown := manager.closed
	manager.mu.Unlock()
	if shuttingDown {
		err := errors.New("session manager is shutting down")
		return Snapshot{}, errors.Join(err, manager.store.Finish(ctx, id, session.StatusFailed, err.Error()))
	}
	process, err := manager.startProcess(columns, rows, command.Executable, target.hostDirectory, childEnv,
		command.Args...)
	if err != nil {
		finishErr := manager.store.Finish(ctx, id, session.StatusFailed, err.Error())
		return Snapshot{}, errors.Join(err, finishErr)
	}
	if err := manager.store.MarkRunning(ctx, id, process.PID()); err != nil {
		_ = process.Terminate()
		closeErr := process.Close()
		finishErr := manager.store.Finish(ctx, id, session.StatusFailed, err.Error())
		return Snapshot{}, errors.Join(fmt.Errorf("persist launched session: %w", err), closeErr, finishErr)
	}
	current := &managedSession{
		config:         config,
		process:        process,
		done:           make(chan struct{}),
		status:         session.StatusRunning,
		hasResumeID:    runtime.HarnessSessionID != "",
		resumeNote:     discoveryNote,
		attachedSkills: attachedSkills,
		cleanup:        target.cleanup(runtime.LaunchToken),
	}
	manager.mu.Lock()
	manager.sessions[id] = current
	manager.mu.Unlock()
	if adapter.DiscoversSessionID() && runtime.HarnessSessionID == "" && discoveryNote == "" {
		go manager.discoverSessionID(current, adapter, launchedAt, existingSessionIDs, runtime.LaunchToken)
	}
	manager.startConversationTracking(current, adapter, target.home, launchedAt, runtime.LaunchToken)
	manager.publish(Event{Kind: EventState, SessionID: id, Session: current.snapshot()})
	diagnostics.Info("session process started",
		"session_id", id,
		"tool", config.Tool,
		"pid", process.PID(),
		"restoring", restoring,
		"fresh", fresh,
		"columns", columns,
		"rows", rows,
	)
	go manager.supervise(current)
	snapshot := current.snapshot()
	snapshot.LaunchNote = launchNote
	return snapshot, nil
}

func (manager *Manager) Write(id string, input []byte) error {
	if len(input) > 64*1024 {
		return errors.New("terminal input exceeds the 64 KiB limit")
	}
	current := manager.get(id)
	if current == nil || !current.isRunning() {
		return fmt.Errorf("session %q is not running in this TauShell window", id)
	}
	if err := current.process.Write(input); err != nil {
		return fmt.Errorf("write terminal input for %q: %w", id, err)
	}
	return nil
}

func (manager *Manager) Resize(id string, columns, rows int) error {
	if columns < 2 || rows < 2 || columns > 32767 || rows > 32767 {
		return fmt.Errorf("invalid terminal dimensions %dx%d", columns, rows)
	}
	current := manager.get(id)
	if current == nil || !current.isRunning() {
		return fmt.Errorf("session %q is not running in this TauShell window", id)
	}
	if err := current.process.Resize(columns, rows); err != nil {
		return fmt.Errorf("resize session %q: %w", id, err)
	}
	return nil
}

// Delete removes a session's YAML and runtime state. It refuses active sessions
// and never touches the harness's own conversation data or the working directory.
func (manager *Manager) Delete(ctx context.Context, id string) error {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if manager.closed {
		return errors.New("session manager is shutting down")
	}
	if _, starting := manager.starting[id]; starting {
		return fmt.Errorf("session %q is starting; wait for launch to finish before deleting", id)
	}
	if current := manager.sessions[id]; current != nil && current.isRunning() {
		return fmt.Errorf("session %q is running; stop it before deleting", id)
	}
	if _, err := session.FindConfig(manager.configDirectory, id); err != nil {
		return err
	}
	runtime, err := session.RecoverRuntime(ctx, manager.store, id)
	if err != nil {
		return err
	}
	if runtime.Status == session.StatusRunning || runtime.Status == session.StatusStarting {
		return fmt.Errorf("session %q is active in another TauShell process", id)
	}
	manager.ingestSession(ctx, id, true)
	if manager.ledger == nil {
		return errors.New("usage history is unavailable; session deletion was not performed")
	}
	deletion, err := session.StageConfigDeletion(manager.configDirectory, id)
	if err != nil {
		return err
	}
	if err := manager.ledger.TombstoneWithStore(ctx, manager.store, id, time.Now()); err != nil {
		return errors.Join(err, deletion.Restore())
	}
	delete(manager.sessions, id)
	if err := deletion.Finalize(); err != nil {
		return fmt.Errorf("session %q was deleted but config cleanup remains pending: %w", id, err)
	}
	if err := manager.store.CompleteDeletion(ctx, id); err != nil {
		return fmt.Errorf("session %q was deleted but journal cleanup remains pending: %w", id, err)
	}
	return nil
}

func (manager *Manager) Stop(ctx context.Context, id string) error {
	current := manager.get(id)
	if current == nil || !current.isRunning() {
		return nil
	}
	return manager.stop(ctx, current)
}

func (manager *Manager) StopAll(ctx context.Context) error {
	manager.shutdownMu.Lock()
	defer manager.shutdownMu.Unlock()
	manager.mu.Lock()
	manager.closed = true
	starts := make([]chan struct{}, 0, len(manager.starting))
	for _, done := range manager.starting {
		starts = append(starts, done)
	}
	manager.mu.Unlock()
	for _, done := range starts {
		select {
		case <-done:
		case <-ctx.Done():
			manager.mu.Lock()
			manager.closed = false
			manager.mu.Unlock()
			return ctx.Err()
		}
	}
	manager.mu.Lock()
	sessions := make([]*managedSession, 0, len(manager.sessions))
	for _, current := range manager.sessions {
		if current.isRunning() {
			sessions = append(sessions, current)
		}
	}
	manager.mu.Unlock()
	if len(sessions) > 0 {
		ids := make([]string, 0, len(sessions))
		for _, current := range sessions {
			ids = append(ids, current.config.ID)
		}
		if err := manager.store.SetSetting(ctx, closedWithAppSetting, strings.Join(ids, ",")); err != nil {
			diagnostics.Error("record sessions running at close failed", err)
		}
	}

	var wait sync.WaitGroup
	errorsOut := make(chan error, len(sessions))
	for _, current := range sessions {
		wait.Add(1)
		go func(current *managedSession) {
			defer wait.Done()
			defer func() {
				if recovered := recover(); recovered != nil {
					err := fmt.Errorf("stop session worker panic: %v", recovered)
					diagnostics.Error("session shutdown worker panicked", err, "session_id", current.config.ID, "stack", string(debug.Stack()))
					errorsOut <- err
				}
			}()
			if err := manager.stop(ctx, current); err != nil {
				errorsOut <- err
			}
		}(current)
	}
	finished := make(chan struct{})
	go func() {
		wait.Wait()
		close(errorsOut)
		close(finished)
	}()
	select {
	case <-finished:
	case <-ctx.Done():
		select {
		case <-finished:
		default:
			manager.mu.Lock()
			manager.closed = false
			manager.mu.Unlock()
			return ctx.Err()
		}
	}
	var stopErr error
	for err := range errorsOut {
		stopErr = errors.Join(stopErr, err)
	}
	if stopErr != nil {
		manager.mu.Lock()
		manager.closed = false
		manager.mu.Unlock()
	}
	return stopErr
}

func (manager *Manager) Close(ctx context.Context) error {
	stopErr := manager.StopAll(ctx)
	if stopErr != nil {
		return stopErr
	}
	manager.mu.Lock()
	if manager.storeClosed {
		manager.mu.Unlock()
		return nil
	}
	manager.closed = true
	harness.ClearLogReadStore(manager.store)
	closeErr := manager.closeStore()
	if closeErr == nil {
		manager.storeClosed = true
		closeErr = manager.closeUsage()
	}
	manager.mu.Unlock()
	return closeErr
}

func (manager *Manager) stop(ctx context.Context, current *managedSession) error {
	current.stopMu.Lock()
	defer current.stopMu.Unlock()
	if !current.isRunning() {
		return nil
	}
	if current.gracefulExit(ctx) {
		return nil
	}
	if !current.isRunning() {
		return nil
	}
	if err := current.process.Interrupt(); err != nil {
		if !current.isRunning() {
			return nil
		}
		current.markForced()
		if terminateErr := current.process.Terminate(); terminateErr != nil {
			return errors.Join(fmt.Errorf("interrupt session %q: %w", current.config.ID, err),
				fmt.Errorf("force-terminate session %q: %w", current.config.ID, terminateErr))
		}
		return waitForSession(ctx, current, terminateWait)
	}
	if waitErr := waitForSession(ctx, current, interruptWait); waitErr == nil {
		return nil
	} else if ctx.Err() != nil {
		return waitErr
	}
	if !current.isRunning() {
		return nil
	}
	current.markForced()
	if err := current.process.Terminate(); err != nil {
		return fmt.Errorf("force-terminate session %q: %w", current.config.ID, err)
	}
	return waitForSession(ctx, current, terminateWait)
}

// gracefulExit asks the harness to quit by itself and reports whether the
// session ended. A false result means the caller must fall back to interrupt
// and forced termination.
func (current *managedSession) gracefulExit(ctx context.Context) bool {
	adapter, err := harness.For(current.config.Tool)
	if err != nil {
		return false
	}
	steps := adapter.GracefulExit()
	if len(steps) == 0 {
		return false
	}
	current.markQuitAsked()
	for _, step := range steps {
		if err := current.process.Write([]byte(step.Input)); err != nil {
			diagnostics.Warn("graceful exit input failed", err, "session_id", current.config.ID)
			return false
		}
		if step.Pause > 0 {
			select {
			case <-time.After(step.Pause):
			case <-current.done:
				return true
			case <-ctx.Done():
				return false
			}
		}
	}
	return waitForSession(ctx, current, gracefulExitWait) == nil
}

func waitForSession(ctx context.Context, current *managedSession, timeout time.Duration) error {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-current.done:
		return nil
	case <-timer.C:
		return fmt.Errorf("session %q did not stop within %s", current.config.ID, timeout)
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (manager *Manager) supervise(current *managedSession) {
	defer func() {
		if recovered := recover(); recovered != nil {
			panicErr := fmt.Errorf("session supervisor panicked: %v", recovered)
			diagnostics.Error("session supervisor panicked", panicErr,
				"session_id", current.config.ID,
				"stack", string(debug.Stack()),
			)
			_ = current.process.Terminate()
			current.process.CloseConsole()
			closeErr := current.process.Close()
			detail := errors.Join(panicErr, closeErr).Error()
			if finishErr := manager.store.Finish(context.Background(), current.config.ID, session.StatusFailed, detail); finishErr != nil {
				detail = errors.Join(errors.New(detail), finishErr).Error()
				diagnostics.Error("persist session supervisor panic failed", finishErr, "session_id", current.config.ID)
			}
			current.mu.Lock()
			current.status = session.StatusFailed
			current.detail = detail
			current.mu.Unlock()
			select {
			case <-current.done:
			default:
				close(current.done)
			}
			manager.publish(Event{Kind: EventState, SessionID: current.config.ID, Session: current.snapshot()})
		}
	}()
	outputDone := make(chan error, 1)
	go func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				err := fmt.Errorf("session output relay panicked: %v", recovered)
				diagnostics.Error("session output relay panicked", err,
					"session_id", current.config.ID,
					"stack", string(debug.Stack()),
				)
				outputDone <- err
			}
		}()
		_, err := io.Copy(sessionOutputWriter{manager: manager, id: current.config.ID}, current.process.Output())
		outputDone <- err
	}()

	var exitCode uint32
	var waitErr error
	outputRead := false
	exitedLate := false
	for {
		exited, code, err := current.process.Wait(100 * time.Millisecond)
		if err != nil {
			waitErr = fmt.Errorf("wait for session %q: %w", current.config.ID, err)
			break
		}
		if exited {
			exitCode = code
			break
		}
		select {
		case err := <-outputDone:
			outputRead = true
			if err == nil {
				// The console can close its output a moment before the
				// process exit is reported (seen when a harness quits by
				// itself), so allow a short window before failing.
				if exited, code, lateErr := current.process.Wait(outputCloseGrace); lateErr == nil && exited {
					exitCode, exitedLate = code, true
				} else {
					waitErr = errors.New("ConPTY output closed while PowerShell was still running")
				}
			} else if !errors.Is(err, os.ErrClosed) {
				waitErr = fmt.Errorf("read session %q output: %w", current.config.ID, err)
			}
			if waitErr != nil {
				if terminateErr := current.process.Terminate(); terminateErr != nil {
					waitErr = errors.Join(waitErr, terminateErr)
				}
			}
		default:
		}
		if waitErr != nil || exitedLate {
			break
		}
	}
	if waitErr != nil {
		if err := current.process.Terminate(); err != nil {
			waitErr = errors.Join(waitErr, fmt.Errorf("terminate failed session %q: %w", current.config.ID, err))
		}
		exited, code, err := current.process.Wait(terminateWait)
		if err != nil {
			waitErr = errors.Join(waitErr, err)
		} else if exited {
			exitCode = code
		} else {
			waitErr = errors.Join(waitErr, fmt.Errorf("session %q did not exit after termination", current.config.ID))
		}
	}
	current.process.CloseConsole()
	if !outputRead {
		if err := <-outputDone; err != nil && !errors.Is(err, os.ErrClosed) {
			waitErr = errors.Join(waitErr, fmt.Errorf("read session %q output: %w", current.config.ID, err))
		}
	}
	closeErr := current.process.Close()
	cleanupNote, cleanupErr := runCleanup(current.cleanup)
	if cleanupErr != nil {
		diagnostics.Warn("WSL cleanup failed", cleanupErr, "session_id", current.config.ID)
	}
	if exitCode != 0 && waitErr == nil && !current.wasForced() && current.wasQuitAsked() {
		// pwsh -Command reports the harness's own exit code; some harnesses
		// (OpenCode) exit non-zero after a requested quit.
		diagnostics.Warn("harness exited non-zero after requested quit", nil,
			"session_id", current.config.ID, "exit_code", exitCode)
		exitCode = 0
	}
	status, detail := outcome(exitCode, current.wasForced(), waitErr, closeErr)
	if cleanupNote != "" {
		diagnostics.Warn(cleanupNote, nil, "session_id", current.config.ID)
		detail = strings.TrimSpace(detail + " " + cleanupNote)
	}
	if err := manager.store.Finish(context.Background(), current.config.ID, status, detail); err != nil {
		status = session.StatusFailed
		detail = errors.Join(optionalError(detail), err).Error()
	}
	current.mu.Lock()
	current.status = status
	current.detail = detail
	current.mu.Unlock()
	close(current.done)
	if status == session.StatusFailed {
		diagnostics.Error("session process failed", errors.New(detail),
			"session_id", current.config.ID,
			"exit_code", exitCode,
			"forced", current.wasForced(),
		)
	} else {
		diagnostics.Info("session process exited",
			"session_id", current.config.ID,
			"status", status,
			"exit_code", exitCode,
			"forced", current.wasForced(),
		)
	}
	manager.publish(Event{Kind: EventState, SessionID: current.config.ID, Session: current.snapshot()})
}

type sessionOutputWriter struct {
	manager *Manager
	id      string
}

func (writer sessionOutputWriter) Write(data []byte) (int, error) {
	writer.manager.publish(Event{
		Kind:       EventOutput,
		SessionID:  writer.id,
		DataBase64: base64.StdEncoding.EncodeToString(data),
	})
	return len(data), nil
}

func (manager *Manager) get(id string) *managedSession {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	return manager.sessions[id]
}

func (manager *Manager) publish(event Event) {
	defer func() {
		if recovered := recover(); recovered != nil {
			diagnostics.Error("session event publication panicked", fmt.Errorf("%v", recovered),
				"session_id", event.SessionID,
				"event_kind", event.Kind,
				"stack", string(debug.Stack()),
			)
		}
	}()
	if manager.emit != nil {
		manager.emit(event)
	}
}

func (current *managedSession) snapshot() Snapshot {
	current.mu.RLock()
	defer current.mu.RUnlock()
	return Snapshot{
		ID:          current.config.ID,
		Name:        current.config.Name,
		Color:       current.config.Color,
		Notes:       current.config.Notes,
		Link:        current.config.Link,
		LinkLabel:   session.LinkLabel(current.config.Link),
		Tags:        current.config.Tags,
		AutoResume:  current.config.AutoResume,
		Tool:        current.config.Tool,
		WorkingDir:  current.config.WorkingDir,
		Runtime:     current.config.Runtime,
		Distro:      current.config.WSL.Distro,
		Worktree:    current.config.WorktreeName(),
		Status:      current.status,
		LastError:   current.detail,
		RunningHere: current.status == session.StatusRunning,
		HasResumeID: current.hasResumeID,
		ResumeNote:  current.resumeNote,
	}
}

func (current *managedSession) isRunning() bool {
	current.mu.RLock()
	defer current.mu.RUnlock()
	return current.status == session.StatusRunning || current.status == session.StatusStarting
}

func (current *managedSession) markForced() {
	current.mu.Lock()
	current.forced = true
	current.mu.Unlock()
}

func (current *managedSession) markQuitAsked() {
	current.mu.Lock()
	current.quitAsked = true
	current.mu.Unlock()
}

func (current *managedSession) wasQuitAsked() bool {
	current.mu.RLock()
	defer current.mu.RUnlock()
	return current.quitAsked
}

func (current *managedSession) wasForced() bool {
	current.mu.RLock()
	defer current.mu.RUnlock()
	return current.forced
}

func outcome(exitCode uint32, forced bool, runErr, closeErr error) (session.RuntimeStatus, string) {
	switch {
	case runErr != nil:
		return session.StatusFailed, errors.Join(runErr, closeErr).Error()
	case closeErr != nil:
		return session.StatusFailed, closeErr.Error()
	case forced:
		return session.StatusStopped, "Graceful interrupt failed or timed out; session process tree was force-terminated."
	case exitCode != 0:
		return session.StatusFailed, fmt.Sprintf("PowerShell exited with code %d", exitCode)
	default:
		return session.StatusStopped, ""
	}
}

func optionalError(detail string) error {
	if detail == "" {
		return nil
	}
	return errors.New(detail)
}

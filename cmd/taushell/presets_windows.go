//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/ma99us/tau-shell/internal/appconfig"
	"github.com/ma99us/tau-shell/internal/diagnostics"
	"github.com/ma99us/tau-shell/internal/harness/manifest"
	"github.com/ma99us/tau-shell/internal/presets"
	"github.com/ma99us/tau-shell/internal/session"
	"github.com/ma99us/tau-shell/internal/tools"
	"github.com/ma99us/tau-shell/internal/usage"
	"golang.org/x/sys/windows"
)

func (application *App) presetsPath() string {
	return filepath.Join(filepath.Dir(application.configDirectory), presets.FileName)
}

// GetPresets returns the global and session prompt presets for one session,
// filtered for its harness and with variables expanded.
func (application *App) GetPresets(sessionID string) (resolved []presets.Resolved, err error) {
	defer func() {
		if err != nil {
			diagnostics.Error("load prompt presets failed", err, "session_id", sessionID)
		}
	}()
	config, err := session.FindConfig(application.configDirectory, sessionID)
	if err != nil {
		return nil, err
	}
	global, err := presets.Load(application.presetsPath())
	if err != nil {
		return nil, err
	}
	var source []presets.Preset
	var available map[string]bool
	if application.skills != nil {
		source = append([]presets.Preset(nil), application.skills.Presets()...)
		for index := range source {
			source[index].Remote = true
		}
		available = application.skills.Available(string(config.Tool))
	}
	layered := presets.Merge(presets.Merge(source, global), config.Presets)
	return presets.Resolve(gitContext(config), layered, presets.Context{
		Tool:       string(config.Tool),
		Session:    config.Name,
		WorkingDir: config.WorkingDir,
		Skills:     available,
	}), nil
}

// GetPresetMenu is the desktop view; the phone preset endpoint retains its
// existing list and behavior.
func (application *App) GetPresetMenu(sessionID string) (menu presets.Menu, err error) {
	defer func() {
		if err != nil {
			diagnostics.Error("load prompt preset menu failed", err, "session_id", sessionID)
		}
	}()
	config, err := session.FindConfig(application.configDirectory, sessionID)
	if err != nil {
		return menu, err
	}
	global, err := presets.Load(application.presetsPath())
	if err != nil {
		return menu, err
	}
	values := presets.Context{Tool: string(config.Tool), Session: config.Name, WorkingDir: config.WorkingDir}
	var source []presets.Preset
	var order []string
	var skills []presets.MenuSkill
	if application.skills != nil {
		var attached []string
		if application.manager != nil && config.SkillsEnabled() {
			attached = application.manager.AttachedSkills(sessionID)
		}
		source, order, skills, values.Skills = application.skills.PromptMenu(values.Tool, attached)
	}
	return presets.BuildMenu(gitContext(config), source, global, config.Presets, values, order, skills), nil
}

// CommandItem is one entry of the Commands menu.
type CommandItem struct {
	Label  string `json:"label"`
	Text   string `json:"text"`
	Submit bool   `json:"submit"`
	// Custom marks entries from the session YAML.
	Custom bool `json:"custom,omitempty"`
}

// GetCommands returns the harness's built-in command shortcuts, then the
// `commands` for that harness in ~/.tau_shell/config.yaml (all sessions), then
// the session YAML's own `commands`. Both files are read on every call, so
// edits show the next time the menu opens. A later entry replaces an earlier
// one with the same label.
func (application *App) GetCommands(sessionID string) (items []CommandItem, err error) {
	defer func() {
		if err != nil {
			diagnostics.Error("load command shortcuts failed", err, "session_id", sessionID)
		}
	}()
	config, err := session.FindConfig(application.configDirectory, sessionID)
	if err != nil {
		return nil, err
	}
	settings, err := appconfig.Load(application.settingsPath())
	if err != nil {
		return nil, err
	}
	var builtin []tools.Command
	if spec, ok := tools.Lookup(tools.ID(config.Tool)); ok && spec.Widgets != nil {
		builtin = spec.Widgets.Commands
	}
	return mergeCommands(builtin, settings.Commands[string(config.Tool)], config.Commands), nil
}

// OpenCommandsFile adds the commented commands section to the app settings
// file when it has none, then opens it in the default editor.
func (application *App) OpenCommandsFile() (err error) {
	defer func() {
		if err != nil {
			diagnostics.Error("open command shortcuts file failed", err)
		}
	}()
	return application.openEditableFile(application.settingsPath(), appconfig.EnsureCommandsExample)
}

func mergeCommands(builtin []tools.Command, layers ...[]session.Command) []CommandItem {
	items := make([]CommandItem, 0, len(builtin))
	for _, command := range builtin {
		items = append(items, CommandItem{Label: command.Label, Text: command.Text, Submit: true})
	}
	for _, custom := range layers {
		for _, command := range custom {
			item := CommandItem{Label: command.Label, Text: command.Text, Submit: command.Submit == nil || *command.Submit, Custom: true}
			replaced := false
			for index := range items {
				if strings.EqualFold(items[index].Label, command.Label) {
					items[index], replaced = item, true
					break
				}
			}
			if !replaced {
				items = append(items, item)
			}
		}
	}
	return items
}

// GetGitStatus returns the session repository's branch, dirty flag and
// ahead/behind counts, or nil when the folder is not a repository.
func (application *App) GetGitStatus(sessionID string) (*GitStatusView, error) {
	config, err := session.FindConfig(application.configDirectory, sessionID)
	if err != nil {
		return nil, err
	}
	ctx := gitContext(config)
	status, ok := presets.GitStatus(ctx, config.WorkingDir)
	if !ok {
		return nil, nil
	}
	view := &GitStatusView{RepoStatus: status}
	if info, linked := cachedInspect(ctx, config.WorkingDir); linked {
		view.Worktree = &info
	}
	return view, nil
}

// ListGitChanges returns the changed files under the session's working
// directory (modified, added, deleted, renamed, untracked, conflicted), or nil
// when the folder is not a repository.
func (application *App) ListGitChanges(sessionID string) ([]presets.GitChange, error) {
	config, err := session.FindConfig(application.configDirectory, sessionID)
	if err != nil {
		return nil, err
	}
	changes, ok := presets.GitChanges(gitContext(config), config.WorkingDir)
	if !ok {
		return nil, nil
	}
	return changes, nil
}

// FetchGit refreshes the remote-tracking refs for the session repository (no
// merge, no prompts) and reports whether a fetch ran. Failures such as being
// offline are not errors: the badge simply keeps the last known counts.
func (application *App) FetchGit(sessionID string) bool {
	config, err := session.FindConfig(application.configDirectory, sessionID)
	if err != nil {
		return false
	}
	return presets.GitFetch(gitContext(config), config.WorkingDir)
}

// SyncGit commits all pending changes, rebases onto upstream and pushes. It
// returns a short summary of what happened.
func (application *App) SyncGit(sessionID string) (summary string, err error) {
	defer func() {
		if err != nil {
			diagnostics.Error("git sync failed", err, "session_id", sessionID)
		}
	}()
	config, err := session.FindConfig(application.configDirectory, sessionID)
	if err != nil {
		return "", err
	}
	return presets.GitSync(gitContext(config), config.WorkingDir)
}

// GetSessionModel returns the model the harness last recorded for the
// session, or "" when it is unknown.
func (application *App) GetSessionModel(sessionID string) (string, error) {
	return application.manager.HarnessModel(context.Background(), sessionID)
}

// GetHarnessActivity returns "working" or "idle" from the harness's own log,
// or "" when it offers no such signal.
func (application *App) GetHarnessActivity(sessionID string) (string, error) {
	return application.manager.HarnessActivity(context.Background(), sessionID)
}

// GetSessionUsage returns the session's all-time token and cost totals.
func (application *App) GetSessionUsage(sessionID string) (usage.SessionUsage, error) {
	return application.manager.SessionUsage(context.Background(), sessionID)
}

// ResetSessionUsage zeroes the session's token and cost totals; monthly totals keep the earlier usage.
func (application *App) ResetSessionUsage(sessionID string) error {
	return application.manager.ResetSessionUsage(context.Background(), sessionID)
}

// GetUsageSummary returns per-session totals plus monthly totals.
func (application *App) GetUsageSummary() (usage.Summary, error) {
	return application.manager.UsageSummary(context.Background())
}

// OpenPresetsFile creates the commented example file if it is missing and
// opens it in the default editor.
func (application *App) OpenPresetsFile() (err error) {
	defer func() {
		if err != nil {
			diagnostics.Error("open prompt presets file failed", err)
		}
	}()
	path := application.presetsPath()
	return application.openEditableFile(path, presets.EnsureExample)
}

func (application *App) openEditableFile(path string, ensure func(string) error) error {
	if err := ensure(path); err != nil {
		return fmt.Errorf("prepare %s: %w", path, err)
	}
	if application.openFile != nil {
		return application.openFile(path)
	}
	if err := shellOpen(path); err != nil {
		return fmt.Errorf("open %s: %w", path, err)
	}
	diagnostics.Info("opened editable file", "file", filepath.Base(path))
	return nil
}

// shellOpen asks the shell to open the file with its associated editor,
// without spawning a console window. Files with no association (common for
// .json) fall back to Notepad.
func shellOpen(path string) error {
	target, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	verb, _ := windows.UTF16PtrFromString("open")
	if err := windows.ShellExecute(0, verb, target, nil, nil, windows.SW_SHOWNORMAL); err == nil {
		return nil
	}
	command := exec.Command("notepad.exe", path)
	if err := command.Start(); err != nil {
		return err
	}
	go command.Wait()
	return nil
}

// toolConfigPath returns the tool's user-level config file and whether it may
// be created empty when missing.
func toolConfigPath(tool string) (path string, create bool, err error) {
	item, ok := manifest.Get(tool)
	if !ok || item.ConfigFile == nil {
		return "", false, fmt.Errorf("no config file known for tool %q", tool)
	}
	var first string
	for _, template := range item.ConfigFile.Paths {
		candidate, expandErr := manifest.ExpandPath(template, "")
		if expandErr != nil {
			return "", false, expandErr
		}
		if first == "" {
			first = candidate
		}
		if item.ConfigFile.MissingHint != "" {
			if _, statErr := os.Stat(candidate); statErr == nil {
				return candidate, false, nil
			}
		}
	}
	if item.ConfigFile.MissingHint != "" {
		return "", false, errors.New(item.ConfigFile.MissingHint)
	}
	return first, item.ConfigFile.Create, nil
}

// OpenToolConfig opens a tool's user-level config file in the default editor.
func (application *App) OpenToolConfig(toolID string) (err error) {
	defer func() {
		if err != nil {
			diagnostics.Error("open tool config failed", err, "tool", toolID)
		}
	}()
	path, create, err := toolConfigPath(toolID)
	if err != nil {
		return err
	}
	return application.openEditableFile(path, func(path string) error {
		if _, statErr := os.Stat(path); statErr == nil || !create {
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		content := []byte("{}\n")
		return os.WriteFile(path, content, 0o600)
	})
}

// gitContext makes git run inside the distro for a WSL session, whose working
// directory is a Linux path.
func gitContext(config session.Config) context.Context {
	if config.IsWSL() {
		return presets.WithWSL(context.Background(), config.WSL.Distro)
	}
	return context.Background()
}

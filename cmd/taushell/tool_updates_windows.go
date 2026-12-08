//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/ma99us/tau-shell/internal/diagnostics"
	hostruntime "github.com/ma99us/tau-shell/internal/runtime"
	"github.com/ma99us/tau-shell/internal/tools"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

const toolUpdateInterval = 24 * time.Hour

// startToolUpdateChecks re-checks daily while the app runs; the UI triggers the
// first check on startup (and on Refresh) so the two never overlap. Checks are
// read-only and window-less; nothing is installed without confirmation.
func (application *App) startToolUpdateChecks(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(toolUpdateInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				application.checkToolUpdates(ctx)
			}
		}
	}()
}

func (application *App) checkToolUpdates(ctx context.Context) {
	winget, err := exec.LookPath("winget.exe")
	if err != nil {
		winget = ""
	}
	found := map[string]tools.UpdateInfo{}
	for _, status := range tools.DetectAll(ctx, tools.DefaultEnvironment()) {
		spec, ok := tools.Lookup(status.ID)
		if !ok || !status.Installed {
			continue
		}
		if winget != "" && spec.Install.WingetID != "" {
			update, checkErr := tools.PlanWingetUpdate(ctx, winget, spec, status, tools.RunWingetHidden, tools.ClassifyInstalledPackage)
			if checkErr != nil {
				diagnostics.Warn("tool update check failed", checkErr, "tool", spec.ID)
			} else if update.Available != "" {
				found[string(spec.ID)] = update
				if update.Kind != tools.UpdateInPlace {
					diagnostics.Info("tool update needs a different installer", "tool", spec.ID, "kind", update.Kind, "from", update.From, "to", update.To)
				}
			}
		}

		if status.Managed && status.VersionOutput != "" && spec.Install.ManagedStrategy != "" {
			checkCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
			available, checkErr := tools.LatestManagedToolVersion(checkCtx, spec)
			cancel()
			if checkErr != nil {
				diagnostics.Warn("managed tool update check failed", checkErr, "tool", spec.ID)
			} else if tools.ReleaseVersionIsNewer(available, status.VersionOutput) {
				found[string(spec.ID)] = tools.UpdateInfo{Available: available, Kind: tools.UpdateInPlace}
			}
		}

		if spec.Install.NpmPackage != "" && status.VersionOutput != "" {
			if _, lookupErr := exec.LookPath("npm.cmd"); lookupErr != nil {
				continue
			}
			checkCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
			available, checkErr := tools.CheckNpmUpdate(checkCtx, spec, status.VersionOutput, func(runCtx context.Context, args []string) (string, error) {
				return tools.RunNpmOutput(runCtx, args...)
			})
			cancel()
			if checkErr != nil {
				diagnostics.Warn("npm harness update check failed", checkErr, "tool", spec.ID)
			} else if available != "" {
				found[string(spec.ID)] = tools.UpdateInfo{Available: available, Kind: tools.UpdateInPlace}
			}
		}
	}
	if latest := checkWSLUpdate(ctx); latest != "" {
		found[wslUpdateKey] = tools.UpdateInfo{Available: latest, Kind: tools.UpdateInPlace}
	}
	application.updatesMu.Lock()
	application.toolUpdates = found
	application.updatesMu.Unlock()
	diagnostics.Info("tool update check finished", "updates", len(found))
}

// wslUpdateKey is the toolUpdates entry for WSL, which is not a tools.Spec and
// is updated through InstallWSL rather than UpdateTool.
const wslUpdateKey = "wsl"

// checkWSLUpdate compares the installed WSL with Microsoft's latest stable
// release. It is read-only and returns "" when WSL is absent, current, or the check fails.
func checkWSLUpdate(ctx context.Context) string {
	checkCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	status := hostruntime.Detect(checkCtx, nil, nil)
	if !status.Installed {
		return ""
	}
	latest, err := hostruntime.LatestWSLVersion(checkCtx, nil)
	if err != nil {
		diagnostics.Warn("WSL update check failed", err)
		return ""
	}
	if hostruntime.UpdateAvailable(status.Version, latest) {
		return latest
	}
	return ""
}

// GetToolUpdates returns the newest available version per tool id and how it
// can be applied.
func (application *App) GetToolUpdates() map[string]tools.UpdateInfo {
	application.updatesMu.Lock()
	defer application.updatesMu.Unlock()
	copied := make(map[string]tools.UpdateInfo, len(application.toolUpdates))
	for id, update := range application.toolUpdates {
		copied[id] = update
	}
	return copied
}

// CheckToolUpdates re-checks now (the Refresh button) and returns the result.
func (application *App) CheckToolUpdates() map[string]tools.UpdateInfo {
	application.checkToolUpdates(context.Background())
	return application.GetToolUpdates()
}

// UpdateTool applies a known update after native confirmation: an in-place
// update through the tool's declared strategy, or a confirmed installer switch
// when the new version ships only with a different installer type.
func (application *App) UpdateTool(id string) (result tools.InstallResult, err error) {
	if !application.installMu.TryLock() {
		return tools.InstallResult{}, errors.New("another tool installation or update is already in progress")
	}
	defer application.installMu.Unlock()
	application.updatesMu.Lock()
	update := application.toolUpdates[id]
	application.updatesMu.Unlock()
	if update.Available == "" {
		return tools.InstallResult{}, fmt.Errorf("no update is known for %q", id)
	}
	defer func() {
		if err != nil {
			diagnostics.Error("tool update failed", err, "tool", id)
			return
		}
		diagnostics.Info("tool update finished", "tool", id, "kind", update.Kind, "outcome", result.Outcome, "winget_code", fmt.Sprintf("0x%08X", result.WingetCode))
		switch {
		case result.Outcome == tools.InstallSucceeded:
			application.updatesMu.Lock()
			delete(application.toolUpdates, id)
			application.updatesMu.Unlock()
		case result.WingetCode == tools.WingetUpdateTechnologyMismatch:
			application.replanToolUpdate(id)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), installTimeout)
	defer cancel()
	switch update.Kind {
	case tools.UpdateSwitch:
		return application.installer().SwitchInstaller(ctx, tools.ID(id), update)
	case tools.UpdateVendor:
		spec, _ := tools.Lookup(tools.ID(id))
		return tools.InstallResult{Outcome: tools.InstallWingetUnavailable, Message: update.Reason, VendorURL: spec.Install.VendorURL}, nil
	}
	return application.installer().Update(ctx, tools.ID(id), update.Available)
}

// replanToolUpdate re-checks one winget tool after winget reported an
// installer-type mismatch, so the Tools card offers the matching action.
func (application *App) replanToolUpdate(id string) {
	spec, ok := tools.Lookup(tools.ID(id))
	if !ok || spec.Install.WingetID == "" {
		return
	}
	winget, err := exec.LookPath("winget.exe")
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	status := tools.Detect(ctx, tools.DefaultEnvironment(), spec)
	update, err := tools.PlanWingetUpdate(ctx, winget, spec, status, tools.RunWingetHidden, tools.ClassifyInstalledPackage)
	if err != nil {
		diagnostics.Warn("tool update re-check failed", err, "tool", id)
		return
	}
	application.updatesMu.Lock()
	if update.Available == "" {
		delete(application.toolUpdates, id)
	} else {
		if application.toolUpdates == nil {
			application.toolUpdates = map[string]tools.UpdateInfo{}
		}
		application.toolUpdates[id] = update
	}
	application.updatesMu.Unlock()
}

// sessionsUsingTool names running local sessions that depend on spec:
// PowerShell sessions use pwsh, and each session runs its own harness.
func (application *App) sessionsUsingTool(ctx context.Context, spec tools.Spec) ([]string, error) {
	sessions, err := application.manager.List(ctx)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, current := range sessions {
		if !current.RunningHere || current.Runtime == "wsl" {
			continue
		}
		if spec.ID == tools.PowerShell || string(current.Tool) == string(spec.ID) {
			names = append(names, current.Name)
		}
	}
	return names, nil
}

func (application *App) confirmSwitch(spec tools.Spec, update tools.UpdateInfo, installed tools.InstalledPackage) (bool, error) {
	diagnostics.Info("tool installer switch confirmation requested", "tool", spec.ID, "available", update.Available, "from", installed.Type, "to", update.To)
	choice, err := application.messageDialog(application.ctx, switchConfirmation(spec, update, installed))
	if err != nil {
		return false, err
	}
	return strings.EqualFold(choice, "Yes"), nil
}

func switchConfirmation(spec tools.Spec, update tools.UpdateInfo, installed tools.InstalledPackage) runtime.MessageDialogOptions {
	from, to := tools.InstallerTypeLabel(installed.Type), tools.InstallerTypeLabel(update.To)
	removal := fmt.Sprintf("3. Remove the old %s copy:\n   winget %s", from, strings.Join(tools.UninstallArgs(installed.ProductCode), " "))
	if installed.ProductCode == "" {
		removal = fmt.Sprintf("3. The old %s copy cannot be identified for removal; remove it from Settings > Apps afterwards.", from)
	}
	message := fmt.Sprintf("%s %s is published only as an %s package. The installed %s is an %s install, so winget cannot update it in place.\n\n"+
		"TauShell will:\n"+
		"1. Download the %s installer with winget (hash-verified):\n   winget %s\n"+
		"2. Install it next to the current copy.\n"+
		"%s\n\n"+
		"The old copy is removed only after the new one is registered; if any step fails, the current copy stays. "+
		"Windows or the old installer may ask for administrator approval. Settings and profiles are kept by the vendor installers.",
		spec.Name, update.Available, to, installed.Version, from,
		to, strings.Join(tools.DownloadArgs(spec, update.Available, update.To, "<temp folder>"), " "),
		removal)
	return runtime.MessageDialogOptions{
		Type:          runtime.QuestionDialog,
		Title:         fmt.Sprintf("Switch %s to %s?", spec.Name, to),
		Message:       message,
		Buttons:       []string{"Yes", "No"},
		DefaultButton: "No",
		CancelButton:  "No",
	}
}

func (application *App) confirmUpdate(spec tools.Spec, available string, current tools.Status) (bool, error) {
	diagnostics.Info("tool update confirmation requested", "tool", spec.ID, "available", available)
	if spec.Install.ManagedStrategy != "" {
		message := fmt.Sprintf("Update %s to %s using TauShell's per-user managed install?\n\n"+
			"The release archive will be downloaded from its official source, verified, and activated as a new version. The current version will remain in the managed tools folder. No administrator rights or system/user PATH changes are required.",
			spec.Name, available)
		if spec.Install.ManagedStrategy == tools.ManagedNodeLTS {
			message = fmt.Sprintf("Update Node.js to LTS %s?\n\nTauShell downloads the official Node.js ZIP, verifies its signed SHA-256 manifest, and activates the new per-user managed version. Your existing npm global prefix is preserved. No administrator rights or system/user PATH changes are required.", available)
		} else if spec.Install.ManagedStrategy == tools.ManagedPortableGit {
			message = fmt.Sprintf("Update Git for Windows to %s?\n\nTauShell downloads the full x64 PortableGit archive from the official Git for Windows release, verifies its SHA-256 digest, and activates the new per-user managed version. The current version remains available. No administrator rights or system/user PATH changes are required.", available)
		}
		choice, err := application.messageDialog(application.ctx, runtime.MessageDialogOptions{
			Type: runtime.QuestionDialog, Title: "Update " + spec.Name + "?", Message: message,
			Buttons: []string{"Yes", "No"}, DefaultButton: "No", CancelButton: "No",
		})
		if err != nil {
			return false, err
		}
		return strings.EqualFold(choice, "Yes"), nil
	}
	if spec.Install.NpmPackage != "" {
		prefix := filepath.Dir(current.ExecutablePath)
		command := "npm " + strings.Join(tools.NpmUpdateArgs(spec, available, prefix), " ")
		choice, err := application.messageDialog(application.ctx, runtime.MessageDialogOptions{
			Type: runtime.QuestionDialog, Title: "Update " + spec.Name + "?",
			Message: fmt.Sprintf("Update %s to %s with npm?\n\nTauShell will run:\n%s\n\n"+
				"The package will be installed into the same global bin folder as the detected executable. npm may execute package lifecycle scripts as your user. Running %s sessions may be affected; stop them first if the update fails.",
				spec.Name, available, command, spec.Name),
			Buttons: []string{"Yes", "No"}, DefaultButton: "No", CancelButton: "No",
		})
		if err != nil {
			return false, err
		}
		return strings.EqualFold(choice, "Yes"), nil
	}
	command := "winget " + strings.Join(tools.UpgradeArgs(spec), " ")
	choice, err := application.messageDialog(application.ctx, runtime.MessageDialogOptions{
		Type:  runtime.QuestionDialog,
		Title: "Update " + spec.Name + "?",
		Message: fmt.Sprintf("Update %s to %s with winget?\n\nTauShell will run:\n%s\n\n"+
			"winget opens in a separate console window and may ask you to accept package agreements. "+
			"Running %s sessions may block the update; stop them first if it fails.",
			spec.Name, available, command, spec.Name),
		Buttons:       []string{"Yes", "No"},
		DefaultButton: "No",
		CancelButton:  "No",
	})
	if err != nil {
		return false, err
	}
	return strings.EqualFold(choice, "Yes"), nil
}

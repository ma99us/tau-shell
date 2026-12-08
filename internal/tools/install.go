package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

type InstallOutcome string

const (
	InstallSucceeded            InstallOutcome = "installed"
	InstallCancelled            InstallOutcome = "cancelled"
	InstallWingetUnavailable    InstallOutcome = "winget-unavailable"
	InstallNpmUnavailable       InstallOutcome = "npm-unavailable"
	InstallPrerequisiteRequired InstallOutcome = "prerequisite-required"
	InstallBlocked              InstallOutcome = "blocked"
	InstallFailed               InstallOutcome = "failed"
)

type InstallResult struct {
	Outcome        InstallOutcome `json:"outcome"`
	Message        string         `json:"message"`
	VendorURL      string         `json:"vendorUrl,omitempty"`
	PrerequisiteID ID             `json:"prerequisiteId,omitempty"`
	Status         *Status        `json:"status,omitempty"`
	// WingetCode is winget's result code when a winget step failed.
	WingetCode uint32 `json:"wingetCode,omitempty"`
}

// Installer runs a user-confirmed winget installation and verifies the result
// by re-detecting the tool. The installer exit code alone is never treated as
// success.
type Installer struct {
	LookPath   func(string) (string, error)
	Confirm    func(spec Spec) (bool, error)
	RunWinget  func(ctx context.Context, winget string, args []string) error
	RunNpm     func(ctx context.Context, args []string) error
	RunManaged func(ctx context.Context, spec Spec, version string) (string, error)
	// ConfirmUpdate asks the user before an upgrade; only Upgrade uses it.
	ConfirmUpdate func(spec Spec, available string, current Status) (bool, error)
	// RefreshPath picks up PATH entries added by the installer.
	RefreshPath func() error
	Detect      func(ctx context.Context, spec Spec) Status
	// The fields below are used only by SwitchInstaller.
	// InUse names running sessions that depend on the tool.
	InUse            func(ctx context.Context, spec Spec) ([]string, error)
	ConfirmSwitch    func(spec Spec, update UpdateInfo, installed InstalledPackage) (bool, error)
	QueryWinget      WingetQuery
	Classify         ClassifyFunc
	RunInstallerFile func(ctx context.Context, installerType InstallerType, path string) error
}

// WingetArgs returns the discrete winget arguments for an exact package from
// the declared source. No agreement-acceptance or silent flags are added, so
// winget shows its own prompts in the visible installer console. A declared
// preferred installer type is requested explicitly.
func WingetArgs(spec Spec) []string {
	args := []string{"install", "--id", spec.Install.WingetID, "--exact", "--source", spec.Install.Source}
	if spec.Install.InstallerType != InstallerUnknown {
		args = append(args, "--installer-type", string(spec.Install.InstallerType))
	}
	return args
}

func wingetArgsWithoutPreference(spec Spec) []string {
	spec.Install.InstallerType = InstallerUnknown
	return WingetArgs(spec)
}

// runWingetInstall installs with the preferred installer type and, when winget
// offers no installer of that type here, retries once with winget's choice.
func (installer Installer) runWingetInstall(ctx context.Context, winget string, spec Spec) error {
	err := installer.RunWinget(ctx, winget, WingetArgs(spec))
	if code, ok := WingetErrorCode(err); !ok || code != WingetNoApplicableInstaller || spec.Install.InstallerType == InstallerUnknown {
		return err
	}
	if retryErr := installer.RunWinget(ctx, winget, wingetArgsWithoutPreference(spec)); retryErr != nil {
		return fmt.Errorf("%s installer: %w; winget default installer: %v", InstallerTypeLabel(spec.Install.InstallerType), err, retryErr)
	}
	return nil
}

func wingetProgressMessage(args []string) string {
	action := "Running"
	switch {
	case len(args) > 0 && args[0] == "install":
		action = "Installing"
	case len(args) > 0 && args[0] == "upgrade":
		action = "Updating"
	}
	for index := 0; index+1 < len(args); index++ {
		if args[index] != "--id" {
			continue
		}
		packageID := args[index+1]
		for _, spec := range Specs() {
			if spec.Install.WingetID != "" && strings.EqualFold(spec.Install.WingetID, packageID) {
				return fmt.Sprintf("%s %s. Please wait...", action, spec.Name)
			}
		}
		break
	}
	return "Running WinGet. Please wait..."
}

// NpmArgs returns the discrete npm arguments for a global package install.
func NpmArgs(spec Spec) []string {
	return []string{"install", "--global", spec.Install.NpmPackage}
}

// installCommand picks the package manager for spec: winget when a package is
// declared, otherwise npm for npm-distributed harnesses.
func installCommand(spec Spec) (executable, label string, args []string) {
	if spec.Install.WingetID != "" {
		return "winget.exe", "winget", WingetArgs(spec)
	}
	if spec.Install.NpmPackage != "" {
		return "npm.cmd", "npm", NpmArgs(spec)
	}
	return "", "", nil
}

func (installer Installer) Install(ctx context.Context, id ID) (InstallResult, error) {
	spec, ok := Lookup(id)
	if !ok {
		return InstallResult{}, fmt.Errorf("unknown tool %q", id)
	}
	if spec.Install.NpmPackage != "" {
		node, _ := Lookup(NodeJS)
		if installer.Detect == nil {
			return InstallResult{}, errors.New("Node.js/npm prerequisite cannot be checked")
		}
		if !installer.Detect(ctx, node).Usable() {
			return InstallResult{
				Outcome:        InstallPrerequisiteRequired,
				Message:        fmt.Sprintf("%s needs a usable Node.js/npm installation first.", spec.Name),
				PrerequisiteID: NodeJS,
			}, nil
		}
	}
	if spec.Install.ManagedStrategy != "" {
		confirmed, err := installer.Confirm(spec)
		if err != nil {
			return InstallResult{}, fmt.Errorf("confirm %s installation: %w", spec.Name, err)
		}
		if !confirmed {
			return InstallResult{Outcome: InstallCancelled, Message: fmt.Sprintf("Installation/update of %s was cancelled.", spec.Name)}, nil
		}
		if installer.RunManaged == nil {
			return InstallResult{}, fmt.Errorf("no managed installer is configured for %s", spec.Name)
		}
		message, runErr := installer.RunManaged(ctx, spec, "")
		var refreshErr error
		if installer.RefreshPath != nil {
			refreshErr = installer.RefreshPath()
		}
		status := installer.Detect(ctx, spec)
		return verifiedInstallResult(spec, "managed installer", message, runErr, refreshErr, status), nil
	}
	executable, label, args := installCommand(spec)
	if executable == "" {
		return InstallResult{
			Outcome:   InstallWingetUnavailable,
			Message:   fmt.Sprintf("%s has no maintained winget package. Follow the official setup instructions.", spec.Name),
			VendorURL: spec.Install.VendorURL,
		}, nil
	}
	winget, err := installer.LookPath(executable)
	if err != nil {
		if label == "npm" {
			return InstallResult{Outcome: InstallNpmUnavailable, Message: "npm is not available.", VendorURL: spec.Install.VendorURL}, nil
		}
		return InstallResult{
			Outcome:   InstallWingetUnavailable,
			Message:   fmt.Sprintf("%s is not available. Install %s using the official setup instructions.", label, spec.Name),
			VendorURL: spec.Install.VendorURL,
		}, nil
	}
	confirmed, err := installer.Confirm(spec)
	if err != nil {
		return InstallResult{}, fmt.Errorf("confirm %s installation: %w", spec.Name, err)
	}
	if !confirmed {
		return InstallResult{Outcome: InstallCancelled, Message: fmt.Sprintf("Installation of %s was cancelled.", spec.Name)}, nil
	}

	var runErr error
	if label == "npm" {
		if installer.RunNpm == nil {
			return InstallResult{}, errors.New("no npm runner is configured")
		}
		runErr = installer.RunNpm(ctx, args)
	} else {
		runErr = installer.runWingetInstall(ctx, winget, spec)
	}
	if runErr != nil && label == "winget" && spec.Install.NpmFallback != "" && installer.RunNpm != nil && installer.Detect != nil &&
		!installer.Detect(ctx, spec).Usable() {
		if node, found := Lookup(NodeJS); found && installer.Detect(ctx, node).Usable() {
			fallback := []string{"install", "--global", spec.Install.NpmFallback}
			if npmErr := installer.RunNpm(ctx, fallback); npmErr == nil {
				label, runErr = "winget, then npm fallback", fmt.Errorf("winget: %w", runErr)
			} else {
				runErr = fmt.Errorf("%w; npm fallback failed: %v", runErr, npmErr)
			}
		}
	}
	var refreshErr error
	if installer.RefreshPath != nil {
		refreshErr = installer.RefreshPath()
	}
	status := installer.Detect(ctx, spec)
	return verifiedInstallResult(spec, label, "", runErr, refreshErr, status), nil
}

func verifiedInstallResult(spec Spec, label, detail string, runErr, refreshErr error, status Status) InstallResult {
	if status.Usable() {
		message := fmt.Sprintf("%s %s was detected at %s.", spec.Name, status.Version, status.ExecutablePath)
		if detail != "" {
			message += " " + detail
		}
		if runErr != nil {
			message += fmt.Sprintf(" %s reported: %v.", label, runErr)
		}
		if refreshErr != nil {
			message += fmt.Sprintf(" PATH refresh reported: %v.", refreshErr)
		}
		if len(status.Warnings) > 0 {
			message += " " + strings.Join(status.Warnings, " ")
		}
		return InstallResult{Outcome: InstallSucceeded, Message: message, Status: &status}
	}
	var problems []string
	if runErr != nil {
		problems = append(problems, fmt.Sprintf("%s failed: %v", label, runErr))
	}
	if refreshErr != nil {
		problems = append(problems, fmt.Sprintf("PATH refresh failed: %v", refreshErr))
	}
	if status.Error != "" {
		problems = append(problems, status.Error)
	}
	problems = append(problems, status.Warnings...)
	if len(problems) == 0 {
		problems = append(problems, "the tool could not be verified after installation")
	}
	return InstallResult{
		Outcome:   InstallFailed,
		Message:   fmt.Sprintf("%s could not be verified after installation: %s", spec.Name, strings.Join(problems, "; ")),
		VendorURL: spec.Install.VendorURL,
		Status:    &status,
	}
}

// MergePathEntries appends entries from additions that are not already present
// in current, preserving the existing order. Comparison is case-insensitive
// and ignores trailing separators.
func MergePathEntries(current string, additions ...string) string {
	seen := map[string]struct{}{}
	var merged []string
	add := func(entry string) {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			return
		}
		key := strings.ToLower(strings.TrimRight(entry, `\/`))
		if _, exists := seen[key]; exists {
			return
		}
		seen[key] = struct{}{}
		merged = append(merged, entry)
	}
	for _, entry := range strings.Split(current, ";") {
		add(entry)
	}
	for _, addition := range additions {
		for _, entry := range strings.Split(addition, ";") {
			add(entry)
		}
	}
	return strings.Join(merged, ";")
}

package tools

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

var installerFileExtensions = map[InstallerType][]string{
	InstallerMSIX:     {".msix", ".msixbundle", ".appx", ".appxbundle"},
	InstallerMSI:      {".msi"},
	InstallerWix:      {".msi"},
	InstallerExe:      {".exe"},
	InstallerBurn:     {".exe"},
	InstallerInno:     {".exe"},
	InstallerNullsoft: {".exe"},
}

// findDownloadedInstaller returns the single installer file winget downloaded
// for installerType; winget also writes the package manifest next to it.
func findDownloadedInstaller(directory string, installerType InstallerType) (string, error) {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return "", fmt.Errorf("read download folder: %w", err)
	}
	var matches []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		extension := strings.ToLower(filepath.Ext(entry.Name()))
		for _, allowed := range installerFileExtensions[installerType] {
			if extension == allowed {
				matches = append(matches, filepath.Join(directory, entry.Name()))
				break
			}
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return "", fmt.Errorf("winget downloaded no %s installer", InstallerTypeLabel(installerType))
	default:
		return "", fmt.Errorf("winget downloaded %d installer files; expected one", len(matches))
	}
}

// identifyInstalledCopy finds the installed copy whose technology differs from
// the switch target, using the rows winget correlates with the package.
func (installer Installer) identifyInstalledCopy(ctx context.Context, winget string, spec Spec, update UpdateInfo, executablePath string) (InstalledPackage, error) {
	output, err := installer.QueryWinget(ctx, winget, ListArgs(spec))
	if err != nil && strings.TrimSpace(output) == "" {
		return InstalledPackage{}, fmt.Errorf("winget list: %w", err)
	}
	for _, row := range parseWingetRows(output, spec.Install.WingetID, false) {
		installed := installer.Classify(row.Name, row.Version, executablePath)
		if installed.Type != InstallerUnknown && !InstallerTypesCompatible(installed.Type, update.To) {
			return installed, nil
		}
	}
	return InstalledPackage{}, errors.New("the installed copy and its installer type could not be identified")
}

func (installer Installer) wingetListsVersion(ctx context.Context, winget string, spec Spec, version string) bool {
	output, _ := installer.QueryWinget(ctx, winget, ListArgs(spec))
	for _, row := range parseWingetRows(output, spec.Install.WingetID, false) {
		if ReleaseVersionsEqual(row.Version, version) {
			return true
		}
	}
	return false
}

// SwitchInstaller replaces an installed copy with the update's different
// installer type. The new copy is downloaded by winget (hash-verified),
// installed next to the old one and confirmed before the old copy is
// removed, so a failure never leaves the user without the tool.
func (installer Installer) SwitchInstaller(ctx context.Context, id ID, update UpdateInfo) (InstallResult, error) {
	spec, ok := Lookup(id)
	if !ok || spec.Install.WingetID == "" {
		return InstallResult{}, fmt.Errorf("tool %q cannot be switched with winget", id)
	}
	if update.Kind != UpdateSwitch || update.Available == "" || !switchableInstallerType(update.To) {
		return InstallResult{}, fmt.Errorf("no installer switch is planned for %s", spec.Name)
	}
	if installer.ConfirmSwitch == nil || installer.QueryWinget == nil || installer.Classify == nil || installer.RunInstallerFile == nil || installer.Detect == nil {
		return InstallResult{}, errors.New("installer switching is not configured")
	}
	vendor := spec.Install.VendorURL
	winget, err := installer.LookPath("winget.exe")
	if err != nil {
		return InstallResult{Outcome: InstallWingetUnavailable, Message: "winget is not available.", VendorURL: vendor}, nil
	}
	if installer.InUse != nil {
		sessions, err := installer.InUse(ctx, spec)
		if err != nil {
			return InstallResult{}, fmt.Errorf("check sessions using %s: %w", spec.Name, err)
		}
		if len(sessions) > 0 {
			return InstallResult{Outcome: InstallBlocked, Message: fmt.Sprintf("Stop these sessions before switching %s: %s.", spec.Name, strings.Join(sessions, ", "))}, nil
		}
	}
	current := installer.Detect(ctx, spec)
	installed, err := installer.identifyInstalledCopy(ctx, winget, spec, update, current.ExecutablePath)
	if err != nil {
		return InstallResult{Outcome: InstallFailed, Message: fmt.Sprintf("%s was not changed: %v. Refresh and try again, or use the vendor instructions.", spec.Name, err), VendorURL: vendor}, nil
	}
	confirmed, err := installer.ConfirmSwitch(spec, update, installed)
	if err != nil {
		return InstallResult{}, fmt.Errorf("confirm %s installer switch: %w", spec.Name, err)
	}
	if !confirmed {
		return InstallResult{Outcome: InstallCancelled, Message: fmt.Sprintf("Switching %s was cancelled.", spec.Name)}, nil
	}
	unchanged := func(step string, stepErr error) InstallResult {
		return InstallResult{
			Outcome:    InstallFailed,
			Message:    fmt.Sprintf("%s %s failed: %v. The installed %s %s copy was not changed.", spec.Name, step, stepErr, spec.Name, installed.Version),
			VendorURL:  vendor,
			WingetCode: wingetCode(stepErr),
		}
	}

	directory, err := os.MkdirTemp("", "taushell-installer-")
	if err != nil {
		return unchanged("download", err), nil
	}
	defer os.RemoveAll(directory)
	if err := installer.RunWinget(ctx, winget, DownloadArgs(spec, update.Available, update.To, directory)); err != nil {
		return unchanged("download", err), nil
	}
	file, err := findDownloadedInstaller(directory, update.To)
	if err != nil {
		return unchanged("download", err), nil
	}
	if err := installer.RunInstallerFile(ctx, update.To, file); err != nil {
		return unchanged(InstallerTypeLabel(update.To)+" installation", err), nil
	}
	if !installer.wingetListsVersion(ctx, winget, spec, update.Available) {
		return unchanged(InstallerTypeLabel(update.To)+" installation", fmt.Errorf("version %s was not registered afterwards", update.Available)), nil
	}

	var removeErr error
	if installed.ProductCode == "" {
		removeErr = errors.New("its product code is unknown")
	} else {
		removeErr = installer.RunWinget(ctx, winget, UninstallArgs(installed.ProductCode))
	}
	var refreshErr error
	if installer.RefreshPath != nil {
		refreshErr = installer.RefreshPath()
	}
	status := installer.Detect(ctx, spec)
	oldCopy := fmt.Sprintf("old %s %s copy", InstallerTypeLabel(installed.Type), installed.Version)
	if status.Usable() && ReleaseVersionsEqual(status.Version, update.Available) {
		message := fmt.Sprintf("%s is now %s (%s) at %s.", spec.Name, status.Version, InstallerTypeLabel(update.To), status.ExecutablePath)
		if removeErr != nil {
			message += fmt.Sprintf(" The %s was not removed (%v); remove it from Settings > Apps.", oldCopy, removeErr)
		}
		return InstallResult{Outcome: InstallSucceeded, Message: message, Status: &status}, nil
	}
	problems := []string{fmt.Sprintf("%s %s (%s) was installed, but TauShell detects %s", spec.Name, update.Available, InstallerTypeLabel(update.To), describeDetected(status))}
	if removeErr != nil {
		problems = append(problems, fmt.Sprintf("removing the %s failed: %v", oldCopy, removeErr))
	}
	if refreshErr != nil {
		problems = append(problems, fmt.Sprintf("PATH refresh failed: %v", refreshErr))
	}
	return InstallResult{
		Outcome:    InstallFailed,
		Message:    strings.Join(problems, "; ") + ". Remove the old copy from Settings > Apps if it is still listed, then refresh.",
		VendorURL:  vendor,
		Status:     &status,
		WingetCode: wingetCode(removeErr),
	}, nil
}

func describeDetected(status Status) string {
	switch {
	case status.Usable() && status.Version != "":
		return fmt.Sprintf("version %s at %s", status.Version, status.ExecutablePath)
	case status.Error != "":
		return status.Error
	default:
		return "no usable copy"
	}
}

func wingetCode(err error) uint32 {
	code, _ := WingetErrorCode(err)
	return code
}

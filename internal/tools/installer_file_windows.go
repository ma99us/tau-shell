//go:build windows

package tools

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

const (
	msiSuccessRebootRequired = 3010
	msiUserCancelled         = 1602
)

// RunInstallerFile runs a winget-downloaded, hash-verified installer with the
// Windows component that owns its technology. MSI and EXE installers show
// their own UI (and any administrator prompt); TauShell never elevates.
func RunInstallerFile(ctx context.Context, installerType InstallerType, path string) error {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return fmt.Errorf("locate the Windows system folder: %w", err)
	}
	switch installerType {
	case InstallerMSIX:
		// The path travels in an environment variable, never in the command text.
		command := exec.CommandContext(ctx, filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe"),
			"-NoLogo", "-NoProfile", "-NonInteractive", "-Command", "Add-AppxPackage -Path $env:TAUSHELL_INSTALLER_PATH -ErrorAction Stop")
		command.Env = append(os.Environ(), "TAUSHELL_INSTALLER_PATH="+path)
		hideWindow(command)
		output, err := command.CombinedOutput()
		if err != nil {
			detail := strings.TrimSpace(string(output))
			if len(detail) > 400 {
				detail = detail[:400] + "..."
			}
			if detail != "" {
				return fmt.Errorf("Add-AppxPackage failed: %v: %s", err, detail)
			}
			return fmt.Errorf("Add-AppxPackage failed: %w", err)
		}
		return nil
	case InstallerMSI, InstallerWix:
		err := exec.CommandContext(ctx, filepath.Join(system, "msiexec.exe"), "/i", path).Run()
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			switch exitErr.ExitCode() {
			case msiSuccessRebootRequired:
				return nil
			case msiUserCancelled:
				return errors.New("the MSI installer was cancelled")
			}
			return fmt.Errorf("the MSI installer failed with exit code %d", exitErr.ExitCode())
		}
		return err
	case InstallerExe, InstallerBurn, InstallerInno, InstallerNullsoft:
		if err := exec.CommandContext(ctx, path).Run(); err != nil {
			return fmt.Errorf("the installer failed: %w", err)
		}
		return nil
	}
	return fmt.Errorf("TauShell cannot run %s installers", InstallerTypeLabel(installerType))
}

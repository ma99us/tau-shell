package tools

import (
	"errors"
	"fmt"
)

// WinGet result codes from AppInstallerErrors.h in microsoft/winget-cli.
const (
	WingetDownloadFailed                uint32 = 0x8A150008
	WingetNoApplicableInstaller         uint32 = 0x8A150010
	WingetInstallerHashMismatch         uint32 = 0x8A150011
	WingetNoApplicationsFound           uint32 = 0x8A150014
	WingetMultipleApplicationsFound     uint32 = 0x8A150016
	WingetUpdateNotApplicable           uint32 = 0x8A15002B
	WingetPackageAgreementsNotAccepted  uint32 = 0x8A150041
	WingetUpgradeVersionUnknown         uint32 = 0x8A150050
	WingetPackageAlreadyInstalled       uint32 = 0x8A150061
	WingetPackageIsPinned               uint32 = 0x8A150068
	WingetUpdateTechnologyMismatch      uint32 = 0x8A15008E
	WingetInstallPackageInUse           uint32 = 0x8A150101
	WingetInstallFileInUse              uint32 = 0x8A150103
	WingetInstallMissingDependency      uint32 = 0x8A150104
	WingetInstallNoNetwork              uint32 = 0x8A150107
	WingetInstallContactSupport         uint32 = 0x8A150108
	WingetInstallRebootRequiredToFinish uint32 = 0x8A150109
	WingetInstallCancelledByUser        uint32 = 0x8A15010C
	WingetInstallAlreadyInstalled       uint32 = 0x8A15010D
	WingetInstallDowngrade              uint32 = 0x8A15010E
	WingetInstallBlockedByPolicy        uint32 = 0x8A15010F
	WingetInstallPackageInUseByApp      uint32 = 0x8A150111
	WingetInstallSystemNotSupported     uint32 = 0x8A150113
	wingetResultFacilityMask            uint32 = 0xFFFF0000
	wingetResultFacility                uint32 = 0x8A150000
)

var wingetCodeText = map[uint32]string{
	WingetDownloadFailed:                "the installer download failed",
	WingetNoApplicableInstaller:         "no installer for this package fits this PC or the requested installer type",
	WingetInstallerHashMismatch:         "the downloaded installer did not match its published hash",
	WingetNoApplicationsFound:           "no installed package matched",
	WingetMultipleApplicationsFound:     "more than one installed package matched",
	WingetUpdateNotApplicable:           "the available update does not apply to this installation",
	WingetPackageAgreementsNotAccepted:  "the package agreements were not accepted",
	WingetUpgradeVersionUnknown:         "the installed version is unknown to winget",
	WingetPackageAlreadyInstalled:       "the package is already installed",
	WingetPackageIsPinned:               "the package is pinned in winget",
	WingetUpdateTechnologyMismatch:      "the new version is published only with a different installer type than the installed copy",
	WingetInstallPackageInUse:           "the application is in use",
	WingetInstallFileInUse:              "a file the installer needs is in use",
	WingetInstallMissingDependency:      "a required dependency is missing",
	WingetInstallNoNetwork:              "the installer needs a network connection",
	WingetInstallContactSupport:         "the installer failed; contact the vendor",
	WingetInstallRebootRequiredToFinish: "a restart is required to finish the installation",
	WingetInstallCancelledByUser:        "the installation was cancelled",
	WingetInstallAlreadyInstalled:       "another version is already installed",
	WingetInstallDowngrade:              "a newer version is already installed",
	WingetInstallBlockedByPolicy:        "the installation is blocked by policy",
	WingetInstallPackageInUseByApp:      "the application is in use by another application",
	WingetInstallSystemNotSupported:     "this system is not supported by the package",
}

// WingetError carries winget's own result code so callers can react to it
// instead of a generic "exit status 1".
type WingetError struct {
	Code uint32
}

func (err *WingetError) Error() string {
	if text := wingetCodeText[err.Code]; text != "" {
		return fmt.Sprintf("%s (winget 0x%08X)", text, err.Code)
	}
	return fmt.Sprintf("winget failed with 0x%08X; see the winget log for details", err.Code)
}

// WingetExitError converts a process exit code to an error. Codes in winget's
// facility become a WingetError; anything else stays a plain exit status.
func WingetExitError(code int) error {
	if code == 0 {
		return nil
	}
	result := uint32(code)
	if result&wingetResultFacilityMask == wingetResultFacility {
		return &WingetError{Code: result}
	}
	return fmt.Errorf("exit status %d", code)
}

// WingetErrorCode reports winget's result code when err wraps one.
func WingetErrorCode(err error) (uint32, bool) {
	var wingetErr *WingetError
	if errors.As(err, &wingetErr) {
		return wingetErr.Code, true
	}
	return 0, false
}

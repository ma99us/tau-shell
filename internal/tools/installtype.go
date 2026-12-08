package tools

import (
	"context"
	"fmt"
	"strings"
)

// InstallerType is a winget installer technology (msi, msix, exe, ...).
// The empty value means the technology is unknown.
type InstallerType string

const (
	InstallerUnknown  InstallerType = ""
	InstallerMSI      InstallerType = "msi"
	InstallerWix      InstallerType = "wix"
	InstallerMSIX     InstallerType = "msix"
	InstallerExe      InstallerType = "exe"
	InstallerBurn     InstallerType = "burn"
	InstallerInno     InstallerType = "inno"
	InstallerNullsoft InstallerType = "nullsoft"
	InstallerPortable InstallerType = "portable"
	InstallerZip      InstallerType = "zip"
)

// arpInstallerTypes register in Apps & Features and are interchangeable for a
// winget upgrade, matching winget's IsInstallerTypeCompatible.
var arpInstallerTypes = []InstallerType{InstallerMSI, InstallerWix, InstallerExe, InstallerBurn, InstallerInno, InstallerNullsoft}

// ValidInstallerType reports whether value is a winget installer type
// TauShell knows how to request.
func ValidInstallerType(value InstallerType) bool {
	switch value {
	case InstallerMSI, InstallerWix, InstallerMSIX, InstallerExe, InstallerBurn, InstallerInno, InstallerNullsoft, InstallerPortable, InstallerZip:
		return true
	}
	return false
}

func installerFamily(value InstallerType) string {
	for _, arp := range arpInstallerTypes {
		if value == arp {
			return "arp"
		}
	}
	return string(value)
}

// InstallerTypesCompatible mirrors winget: equal types and Apps & Features
// types are compatible; MSIX, portable and zip are only compatible with themselves.
func InstallerTypesCompatible(left, right InstallerType) bool {
	if left == InstallerUnknown || right == InstallerUnknown {
		return false
	}
	return installerFamily(left) == installerFamily(right)
}

// compatibleInstallerTypes lists the types winget may use to upgrade an
// installation of the given type.
func compatibleInstallerTypes(installed InstallerType) []InstallerType {
	if installerFamily(installed) == "arp" {
		return append([]InstallerType(nil), arpInstallerTypes...)
	}
	if installed == InstallerUnknown {
		return nil
	}
	return []InstallerType{installed}
}

// switchableInstallerType reports whether TauShell can run a downloaded
// installer of this type directly during an installer switch.
func switchableInstallerType(value InstallerType) bool {
	switch value {
	case InstallerMSIX, InstallerMSI, InstallerWix, InstallerExe, InstallerBurn, InstallerInno, InstallerNullsoft:
		return true
	}
	return false
}

// InstallerTypeLabel is the short user-facing name of an installer type.
func InstallerTypeLabel(value InstallerType) string {
	switch value {
	case InstallerUnknown:
		return "unknown"
	case InstallerMSI, InstallerWix:
		return "MSI"
	case InstallerMSIX:
		return "MSIX"
	case InstallerBurn, InstallerInno, InstallerNullsoft, InstallerExe:
		return "EXE"
	}
	return strings.ToUpper(string(value))
}

// InstalledPackage describes how the installed copy of a tool was installed.
// ProductCode is what `winget uninstall --product-code` accepts: an Apps &
// Features key name (an MSI product code for MSI) or an MSIX package family name.
type InstalledPackage struct {
	Name        string        `json:"name,omitempty"`
	Version     string        `json:"version,omitempty"`
	Type        InstallerType `json:"type,omitempty"`
	ProductCode string        `json:"productCode,omitempty"`
}

// UpdateKind tells the UI which action fits an available update.
type UpdateKind string

const (
	// UpdateInPlace upgrades the installed copy with its own installer type.
	UpdateInPlace UpdateKind = "update"
	// UpdateSwitch replaces the installed copy with a different installer type.
	UpdateSwitch UpdateKind = "switch"
	// UpdateVendor means TauShell cannot apply the update; use the vendor page.
	UpdateVendor UpdateKind = "vendor"
)

// UpdateInfo is one available update and how it can be applied.
type UpdateInfo struct {
	Available string        `json:"available"`
	Kind      UpdateKind    `json:"kind"`
	From      InstallerType `json:"from,omitempty"`
	To        InstallerType `json:"to,omitempty"`
	Reason    string        `json:"reason,omitempty"`
}

type wingetRow struct {
	Name      string
	Version   string
	Available string
}

// parseWingetRows reads `winget list` rows for packageID. Rows read:
// Name Id Version [Available] [Source]; names may contain spaces and winget may
// prefix the output with progress spinners separated by carriage returns.
// Source is omitted when the query names a source, so the column after
// Version is read as Available only for --upgrade-available output, where
// every row has one.
func parseWingetRows(output, packageID string, upgrades bool) []wingetRow {
	var rows []wingetRow
	for _, line := range strings.Split(output, "\n") {
		if index := strings.LastIndex(line, "\r"); index >= 0 {
			if tail := strings.TrimSpace(line[index+1:]); tail != "" {
				line = line[index+1:]
			} else {
				line = line[:index]
				if previous := strings.LastIndex(line, "\r"); previous >= 0 {
					line = line[previous+1:]
				}
			}
		}
		fields := strings.Fields(line)
		for index, field := range fields {
			if !strings.EqualFold(field, packageID) || index+1 >= len(fields) {
				continue
			}
			row := wingetRow{Name: strings.Join(fields[:index], " "), Version: fields[index+1]}
			if upgrades && index+2 < len(fields) {
				row.Available = fields[index+2]
			}
			rows = append(rows, row)
			break
		}
	}
	return rows
}

// ListArgs lists installed copies of the exact package.
func ListArgs(spec Spec) []string {
	return []string{"list", "--id", spec.Install.WingetID, "--exact", "--disable-interactivity"}
}

// ShowArgs asks winget which installer it would use for version; a requested
// installer type restricts the selection to that type.
func ShowArgs(spec Spec, version string, installerType InstallerType) []string {
	args := []string{"show", "--id", spec.Install.WingetID, "--exact", "--source", spec.Install.Source, "--version", version, "--disable-interactivity"}
	if installerType != InstallerUnknown {
		args = append(args, "--installer-type", string(installerType))
	}
	return args
}

// DownloadArgs downloads and hash-verifies one installer into directory.
func DownloadArgs(spec Spec, version string, installerType InstallerType, directory string) []string {
	return []string{"download", "--id", spec.Install.WingetID, "--exact", "--source", spec.Install.Source, "--version", version,
		"--installer-type", string(installerType), "--download-directory", directory}
}

// UninstallArgs removes exactly one installed copy by its product code.
func UninstallArgs(productCode string) []string {
	return []string{"uninstall", "--product-code", productCode, "--exact"}
}

// ParseShowInstallerType returns the installer type from `winget show`, or
// unknown when winget found no applicable installer.
func ParseShowInstallerType(output string) InstallerType {
	for _, line := range strings.Split(output, "\n") {
		key, value, found := strings.Cut(strings.TrimSpace(line), ":")
		if found && strings.EqualFold(strings.TrimSpace(key), "Installer Type") {
			return InstallerType(strings.ToLower(strings.TrimSpace(value)))
		}
	}
	return InstallerUnknown
}

// ClassifyFunc identifies the installer type of an installed copy from the
// name and version winget correlated with it and the detected executable path.
type ClassifyFunc func(name, version, executablePath string) InstalledPackage

// WingetQuery runs winget without a window and returns its combined output.
type WingetQuery func(ctx context.Context, winget string, args []string) (string, error)

// PlanWingetUpdate checks for a newer winget version and decides how it can be
// applied. Every step is read-only. When the installed technology or the
// offered installers cannot be determined, it falls back to a normal update,
// never to a destructive plan.
func PlanWingetUpdate(ctx context.Context, winget string, spec Spec, status Status, run WingetQuery, classify ClassifyFunc) (UpdateInfo, error) {
	if spec.Install.WingetID == "" {
		return UpdateInfo{}, nil
	}
	output, err := run(ctx, winget, UpgradeCheckArgs(spec))
	if err != nil && strings.TrimSpace(output) == "" {
		return UpdateInfo{}, fmt.Errorf("winget list: %w", err)
	}
	var row wingetRow
	for _, candidate := range parseWingetRows(output, spec.Install.WingetID, true) {
		if candidate.Available != "" {
			row = candidate
			break
		}
	}
	if row.Available == "" {
		return UpdateInfo{}, nil
	}
	update := UpdateInfo{Available: row.Available, Kind: UpdateInPlace}
	if classify == nil {
		return update, nil
	}
	installed := classify(row.Name, row.Version, status.ExecutablePath)
	if installed.Type == InstallerUnknown {
		return update, nil
	}
	update.From = installed.Type
	showOutput, showErr := run(ctx, winget, ShowArgs(spec, row.Available, InstallerUnknown))
	if showErr != nil {
		return update, nil
	}
	preferred := ParseShowInstallerType(showOutput)
	if preferred == InstallerUnknown {
		return update, nil
	}
	if InstallerTypesCompatible(installed.Type, preferred) {
		update.To = preferred
		return update, nil
	}
	for _, candidate := range compatibleInstallerTypes(installed.Type) {
		candidateOutput, candidateErr := run(ctx, winget, ShowArgs(spec, row.Available, candidate))
		if candidateErr != nil {
			return update, nil
		}
		if offered := ParseShowInstallerType(candidateOutput); offered != InstallerUnknown {
			update.To = offered
			return update, nil
		}
	}
	update.To = preferred
	if switchableInstallerType(preferred) {
		update.Kind = UpdateSwitch
		update.Reason = fmt.Sprintf("%s %s is published only as %s; the installed copy is %s.",
			spec.Name, row.Available, InstallerTypeLabel(preferred), InstallerTypeLabel(installed.Type))
		return update, nil
	}
	update.Kind = UpdateVendor
	update.Reason = fmt.Sprintf("%s %s is published only as a %s package, which TauShell cannot switch to; use the vendor instructions.",
		spec.Name, row.Available, InstallerTypeLabel(preferred))
	return update, nil
}

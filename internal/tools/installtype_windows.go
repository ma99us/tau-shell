//go:build windows

package tools

import (
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"
)

type arpEntry struct {
	Key              string
	DisplayName      string
	DisplayVersion   string
	WindowsInstaller bool
	UninstallString  string
}

// ClassifyInstalledPackage identifies the installer technology of an installed
// tool. It is read-only: MSIX is recognized from the WindowsApps location of
// the executable, MSI and EXE installs from the Apps & Features entry whose
// display name winget correlated with the package.
func ClassifyInstalledPackage(name, version, executablePath string) InstalledPackage {
	return classifyInstalledPackage(name, version, executablePath, readARPEntries())
}

func classifyInstalledPackage(name, version, executablePath string, entries []arpEntry) InstalledPackage {
	installed := InstalledPackage{Name: name, Version: version}
	if family, ok := msixPackageFamily(executablePath); ok {
		installed.Type = InstallerMSIX
		installed.ProductCode = family
		return installed
	}
	if name == "" {
		return installed
	}
	var match *arpEntry
	for index := range entries {
		entry := &entries[index]
		if !arpNameMatches(entry.DisplayName, name) {
			continue
		}
		if match == nil || (version != "" && ReleaseVersionsEqual(entry.DisplayVersion, version) && !ReleaseVersionsEqual(match.DisplayVersion, version)) {
			match = entry
		}
	}
	if match == nil {
		return installed
	}
	installed.ProductCode = match.Key
	if match.WindowsInstaller || strings.Contains(strings.ToLower(match.UninstallString), "msiexec") {
		installed.Type = InstallerMSI
	} else {
		installed.Type = InstallerExe
	}
	return installed
}

// arpNameMatches compares a display name with a winget table cell, which may
// be truncated with an ellipsis.
func arpNameMatches(displayName, listed string) bool {
	displayName, listed = strings.TrimSpace(displayName), strings.TrimSpace(listed)
	if displayName == "" || listed == "" {
		return false
	}
	if strings.EqualFold(displayName, listed) {
		return true
	}
	for _, ellipsis := range []string{"\u2026", "..."} {
		if prefix, found := strings.CutSuffix(listed, ellipsis); found && prefix != "" {
			return strings.HasPrefix(strings.ToLower(displayName), strings.ToLower(prefix))
		}
	}
	return false
}

// msixPackageFamily recognizes executables inside an MSIX package or its app
// execution alias. The family name is derived from the package folder
// (Name_Version_Arch_Resource_PublisherId) when the path includes it.
func msixPackageFamily(executablePath string) (string, bool) {
	if executablePath == "" {
		return "", false
	}
	parts := strings.Split(filepath.Clean(executablePath), string(filepath.Separator))
	for index, part := range parts {
		if !strings.EqualFold(part, "WindowsApps") {
			continue
		}
		if index+2 < len(parts) {
			fields := strings.Split(parts[index+1], "_")
			if len(fields) == 5 && fields[0] != "" && fields[4] != "" {
				return fields[0] + "_" + fields[4], true
			}
		}
		return "", true
	}
	return "", false
}

func readARPEntries() []arpEntry {
	const uninstallPath = `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`
	sources := []struct {
		root   registry.Key
		access uint32
	}{
		{registry.LOCAL_MACHINE, registry.WOW64_64KEY},
		{registry.LOCAL_MACHINE, registry.WOW64_32KEY},
		{registry.CURRENT_USER, 0},
	}
	var entries []arpEntry
	for _, source := range sources {
		key, err := registry.OpenKey(source.root, uninstallPath, registry.READ|source.access)
		if err != nil {
			continue
		}
		names, err := key.ReadSubKeyNames(-1)
		if err != nil {
			key.Close()
			continue
		}
		for _, name := range names {
			subKey, err := registry.OpenKey(key, name, registry.QUERY_VALUE|source.access)
			if err != nil {
				continue
			}
			entry := arpEntry{Key: name}
			entry.DisplayName, _, _ = subKey.GetStringValue("DisplayName")
			entry.DisplayVersion, _, _ = subKey.GetStringValue("DisplayVersion")
			entry.UninstallString, _, _ = subKey.GetStringValue("UninstallString")
			if value, _, err := subKey.GetIntegerValue("WindowsInstaller"); err == nil && value == 1 {
				entry.WindowsInstaller = true
			}
			subKey.Close()
			if entry.DisplayName != "" {
				entries = append(entries, entry)
			}
		}
		key.Close()
	}
	return entries
}

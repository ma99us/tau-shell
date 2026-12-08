//go:build windows

package tools

import "testing"

func TestClassifyInstalledPackage(t *testing.T) {
	entries := []arpEntry{
		{Key: "{OLD}", DisplayName: "PowerShell 7-x64", DisplayVersion: "7.5.0.0", WindowsInstaller: true},
		{Key: "{2E334F2C}", DisplayName: "PowerShell 7-x64", DisplayVersion: "7.6.10.0", WindowsInstaller: true},
		{Key: "Example Tool_is1", DisplayName: "Example Tool version 2", DisplayVersion: "2.0", UninstallString: `"C:\Program Files\Example\unins000.exe"`},
		{Key: "Msiexec Tool", DisplayName: "Msiexec Tool", UninstallString: "MsiExec.exe /X{ABC}"},
	}
	for _, test := range []struct {
		name, listed, version, path string
		want                        InstalledPackage
	}{
		{"msi by version", "PowerShell 7-x64", "7.6.10.0", `C:\Program Files\PowerShell\7\pwsh.exe`,
			InstalledPackage{Name: "PowerShell 7-x64", Version: "7.6.10.0", Type: InstallerMSI, ProductCode: "{2E334F2C}"}},
		{"exe with truncated name", "Example Tool ver…", "2.0", "",
			InstalledPackage{Name: "Example Tool ver…", Version: "2.0", Type: InstallerExe, ProductCode: "Example Tool_is1"}},
		{"msiexec uninstall string", "Msiexec Tool", "", "",
			InstalledPackage{Name: "Msiexec Tool", Type: InstallerMSI, ProductCode: "Msiexec Tool"}},
		{"msix package folder", "PowerShell", "7.7.0.0", `C:\Program Files\WindowsApps\Microsoft.PowerShell_7.7.0.0_x64__8wekyb3d8bbwe\pwsh.exe`,
			InstalledPackage{Name: "PowerShell", Version: "7.7.0.0", Type: InstallerMSIX, ProductCode: "Microsoft.PowerShell_8wekyb3d8bbwe"}},
		{"msix alias", "PowerShell", "7.7.0.0", `C:\Users\u\AppData\Local\Microsoft\WindowsApps\pwsh.exe`,
			InstalledPackage{Name: "PowerShell", Version: "7.7.0.0", Type: InstallerMSIX}},
		{"unknown", "Something Else", "1.0", "", InstalledPackage{Name: "Something Else", Version: "1.0"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := classifyInstalledPackage(test.listed, test.version, test.path, entries); got != test.want {
				t.Fatalf("got %+v want %+v", got, test.want)
			}
		})
	}
}

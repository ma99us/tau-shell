package tools

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWingetExitErrorMapsWingetCodes(t *testing.T) {
	err := WingetExitError(int(int32(-1978335090))) // 0x8A15008E as a signed exit code
	code, ok := WingetErrorCode(err)
	if !ok || code != WingetUpdateTechnologyMismatch || !strings.Contains(err.Error(), "different installer type") || !strings.Contains(err.Error(), "0x8A15008E") {
		t.Fatalf("err %v code %x ok %v", err, code, ok)
	}
	wrapped := fmt.Errorf("download: %w", WingetExitError(int(int32(-1978335216)))) // 0x8A150010
	if code, ok := WingetErrorCode(wrapped); !ok || code != WingetNoApplicableInstaller {
		t.Fatalf("wrapped code %x ok %v", code, ok)
	}
	if err := WingetExitError(1); err == nil || err.Error() != "exit status 1" {
		t.Fatalf("plain exit = %v", err)
	}
	if _, ok := WingetErrorCode(WingetExitError(1)); ok {
		t.Fatal("plain exit status reported a winget code")
	}
	if WingetExitError(0) != nil {
		t.Fatal("exit 0 is an error")
	}
	if err := WingetExitError(int(int32(-1978335000))); !strings.Contains(err.Error(), "0x8A1500E8") {
		t.Fatalf("unknown winget code = %v", err)
	}
}

func TestParseWingetRowsHandlesSpinnersAndNamesWithSpaces(t *testing.T) {
	output := "   - \r   \\ \r   | \rName             Id                  Version  Available Source\r\n" +
		"-----------------------------------------------------------------\r\n" +
		"PowerShell 7-x64 Microsoft.PowerShell 7.6.10.0 7.7.0.0   winget\r\n" +
		"PowerShell       Microsoft.PowerShell 7.7.0.0  winget\r\n"
	rows := parseWingetRows(output, "Microsoft.PowerShell", false)
	if len(rows) != 2 || rows[0] != (wingetRow{Name: "PowerShell 7-x64", Version: "7.6.10.0"}) || rows[1] != (wingetRow{Name: "PowerShell", Version: "7.7.0.0"}) {
		t.Fatalf("rows = %+v", rows)
	}
	// With --source winget the Source column is omitted.
	for _, upgrade := range []string{output, "Name Id Version Available\r\nPowerShell 7-x64 Microsoft.PowerShell 7.6.10.0 7.7.0.0\r\n1 upgrades available.\r\n"} {
		rows = parseWingetRows(upgrade, "Microsoft.PowerShell", true)
		if len(rows) == 0 || rows[0] != (wingetRow{Name: "PowerShell 7-x64", Version: "7.6.10.0", Available: "7.7.0.0"}) {
			t.Fatalf("upgrade rows = %+v", rows)
		}
	}
}

func TestParseShowInstallerType(t *testing.T) {
	output := "Found PowerShell [Microsoft.PowerShell]\nVersion: 7.7.0.0\nInstaller:\n  Installer Type: msix\n  Installer Url: https://example.invalid\n"
	if got := ParseShowInstallerType(output); got != InstallerMSIX {
		t.Fatalf("type = %q", got)
	}
	if got := ParseShowInstallerType("No applicable installer found; see logs for more details.\n"); got != InstallerUnknown {
		t.Fatalf("no installer = %q", got)
	}
}

func TestInstallerTypesCompatibleFollowsWinget(t *testing.T) {
	for _, test := range []struct {
		a, b InstallerType
		want bool
	}{
		{InstallerMSI, InstallerWix, true},
		{InstallerMSI, InstallerExe, true},
		{InstallerInno, InstallerNullsoft, true},
		{InstallerMSI, InstallerMSIX, false},
		{InstallerMSIX, InstallerMSIX, true},
		{InstallerPortable, InstallerExe, false},
	} {
		if got := InstallerTypesCompatible(test.a, test.b); got != test.want {
			t.Fatalf("%s/%s = %v", test.a, test.b, got)
		}
	}
}

// fakeWinget answers list/show queries for a planned update.
type fakeWinget struct {
	list  string
	show  map[InstallerType]string
	err   map[InstallerType]error
	calls [][]string
}

func (fake *fakeWinget) run(_ context.Context, _ string, args []string) (string, error) {
	fake.calls = append(fake.calls, args)
	if args[0] == "list" {
		return fake.list, nil
	}
	requested := InstallerUnknown
	for index, arg := range args {
		if arg == "--installer-type" {
			requested = InstallerType(args[index+1])
		}
	}
	if err := fake.err[requested]; err != nil {
		return "", err
	}
	if text, ok := fake.show[requested]; ok {
		return "Installer Type: " + text + "\n", nil
	}
	return "No applicable installer found\n", nil
}

const powerShellUpgradeList = "Name             Id                   Version  Available\n" +
	"PowerShell 7-x64 Microsoft.PowerShell 7.6.10.0 7.7.0.0\n"

func TestPlanWingetUpdate(t *testing.T) {
	spec, _ := Lookup(PowerShell)
	classifyAs := func(installerType InstallerType) ClassifyFunc {
		return func(name, version, _ string) InstalledPackage {
			return InstalledPackage{Name: name, Version: version, Type: installerType, ProductCode: "{CODE}"}
		}
	}
	for _, test := range []struct {
		name     string
		fake     fakeWinget
		classify ClassifyFunc
		want     UpdateInfo
	}{
		{"same type updates in place", fakeWinget{list: powerShellUpgradeList, show: map[InstallerType]string{"": "msi"}}, classifyAs(InstallerMSI),
			UpdateInfo{Available: "7.7.0.0", Kind: UpdateInPlace, From: InstallerMSI, To: InstallerMSI}},
		{"compatible arp types update in place", fakeWinget{list: powerShellUpgradeList, show: map[InstallerType]string{"": "wix"}}, classifyAs(InstallerExe),
			UpdateInfo{Available: "7.7.0.0", Kind: UpdateInPlace, From: InstallerExe, To: InstallerWix}},
		{"compatible installer offered on request", fakeWinget{list: powerShellUpgradeList, show: map[InstallerType]string{"": "msix", "msi": "msi"}}, classifyAs(InstallerMSI),
			UpdateInfo{Available: "7.7.0.0", Kind: UpdateInPlace, From: InstallerMSI, To: InstallerMSI}},
		{"msix only needs a switch", fakeWinget{list: powerShellUpgradeList, show: map[InstallerType]string{"": "msix"}}, classifyAs(InstallerMSI),
			UpdateInfo{Available: "7.7.0.0", Kind: UpdateSwitch, From: InstallerMSI, To: InstallerMSIX}},
		{"portable only goes to the vendor", fakeWinget{list: powerShellUpgradeList, show: map[InstallerType]string{"": "portable"}}, classifyAs(InstallerMSI),
			UpdateInfo{Available: "7.7.0.0", Kind: UpdateVendor, From: InstallerMSI, To: InstallerPortable}},
		{"unknown installed type stays in place", fakeWinget{list: powerShellUpgradeList, show: map[InstallerType]string{"": "msix"}}, classifyAs(InstallerUnknown),
			UpdateInfo{Available: "7.7.0.0", Kind: UpdateInPlace}},
		{"show failure stays in place", fakeWinget{list: powerShellUpgradeList, err: map[InstallerType]error{"": errors.New("boom")}}, classifyAs(InstallerMSI),
			UpdateInfo{Available: "7.7.0.0", Kind: UpdateInPlace, From: InstallerMSI}},
		{"no update", fakeWinget{list: "No available upgrade found.\n"}, classifyAs(InstallerMSI), UpdateInfo{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := PlanWingetUpdate(context.Background(), "winget", spec, Status{}, test.fake.run, test.classify)
			if err != nil {
				t.Fatal(err)
			}
			got.Reason = ""
			if got != test.want {
				t.Fatalf("got %+v want %+v", got, test.want)
			}
		})
	}
}

type switchHarness struct {
	installer     Installer
	wingetCalls   [][]string
	installerRuns []string
	listAfter     string
	installed     bool
	detected      Status
}

func newSwitchHarness(t *testing.T) *switchHarness {
	harness := &switchHarness{
		listAfter: "PowerShell 7-x64 Microsoft.PowerShell 7.6.10.0\nPowerShell Microsoft.PowerShell 7.7.0.0\n",
		detected:  Status{Installed: true, ExecutablePath: `C:\Users\u\AppData\Local\Microsoft\WindowsApps\pwsh.exe`, Version: "7.7.0", Support: SupportTested},
	}
	before := Status{Installed: true, ExecutablePath: `C:\Program Files\PowerShell\7\pwsh.exe`, Version: "7.6.10", Support: SupportTested}
	harness.installer = Installer{
		LookPath: func(string) (string, error) { return "winget.exe", nil },
		RunWinget: func(_ context.Context, _ string, args []string) error {
			harness.wingetCalls = append(harness.wingetCalls, args)
			if args[0] == "download" {
				directory := args[len(args)-1]
				for _, name := range []string{"PowerShell.msixbundle", "Microsoft.PowerShell.yaml"} {
					if err := os.WriteFile(filepath.Join(directory, name), []byte("x"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
			}
			return nil
		},
		RunInstallerFile: func(_ context.Context, installerType InstallerType, path string) error {
			harness.installerRuns = append(harness.installerRuns, string(installerType)+":"+filepath.Base(path))
			harness.installed = true
			return nil
		},
		QueryWinget: func(context.Context, string, []string) (string, error) {
			if harness.installed {
				return harness.listAfter, nil
			}
			return "PowerShell 7-x64 Microsoft.PowerShell 7.6.10.0\n", nil
		},
		Classify: func(name, version, _ string) InstalledPackage {
			if name == "PowerShell 7-x64" {
				return InstalledPackage{Name: name, Version: version, Type: InstallerMSI, ProductCode: "{2E334F2C}"}
			}
			return InstalledPackage{Name: name, Version: version, Type: InstallerMSIX}
		},
		ConfirmSwitch: func(Spec, UpdateInfo, InstalledPackage) (bool, error) { return true, nil },
		InUse:         func(context.Context, Spec) ([]string, error) { return nil, nil },
		Detect: func(context.Context, Spec) Status {
			if harness.installed {
				return harness.detected
			}
			return before
		},
	}
	return harness
}

var powerShellSwitch = UpdateInfo{Available: "7.7.0.0", Kind: UpdateSwitch, From: InstallerMSI, To: InstallerMSIX}

func TestSwitchInstallerInstallsNewCopyBeforeRemovingOld(t *testing.T) {
	harness := newSwitchHarness(t)
	result, err := harness.installer.SwitchInstaller(context.Background(), PowerShell, powerShellSwitch)
	if err != nil || result.Outcome != InstallSucceeded || !strings.Contains(result.Message, "7.7.0 (MSIX)") {
		t.Fatalf("result %+v err %v", result, err)
	}
	if len(harness.wingetCalls) != 2 || harness.wingetCalls[0][0] != "download" || strings.Join(harness.wingetCalls[1], " ") != "uninstall --product-code {2E334F2C} --exact" {
		t.Fatalf("winget calls = %v", harness.wingetCalls)
	}
	if len(harness.installerRuns) != 1 || harness.installerRuns[0] != "msix:PowerShell.msixbundle" {
		t.Fatalf("installer runs = %v", harness.installerRuns)
	}
}

func TestSwitchInstallerKeepsOldCopyOnFailure(t *testing.T) {
	for _, test := range []struct {
		name    string
		mutate  func(*switchHarness)
		outcome InstallOutcome
		message string
	}{
		{"running sessions block", func(h *switchHarness) {
			h.installer.InUse = func(context.Context, Spec) ([]string, error) { return []string{"api", "docs"}, nil }
		}, InstallBlocked, "api, docs"},
		{"declined", func(h *switchHarness) {
			h.installer.ConfirmSwitch = func(Spec, UpdateInfo, InstalledPackage) (bool, error) { return false, nil }
		}, InstallCancelled, "cancelled"},
		{"download fails", func(h *switchHarness) {
			h.installer.RunWinget = func(context.Context, string, []string) error { return WingetExitError(int(int32(-1978335224))) }
		}, InstallFailed, "download failed"},
		{"installer fails", func(h *switchHarness) {
			h.installer.RunInstallerFile = func(context.Context, InstallerType, string) error { return errors.New("Add-AppxPackage failed") }
		}, InstallFailed, "was not changed"},
		{"new version not registered", func(h *switchHarness) {
			h.listAfter = "PowerShell 7-x64 Microsoft.PowerShell 7.6.10.0\n"
		}, InstallFailed, "was not registered"},
	} {
		t.Run(test.name, func(t *testing.T) {
			harness := newSwitchHarness(t)
			test.mutate(harness)
			result, err := harness.installer.SwitchInstaller(context.Background(), PowerShell, powerShellSwitch)
			if err != nil || result.Outcome != test.outcome || !strings.Contains(result.Message, test.message) {
				t.Fatalf("result %+v err %v", result, err)
			}
			for _, call := range harness.wingetCalls {
				if call[0] == "uninstall" {
					t.Fatalf("old copy removed after failure: %v", harness.wingetCalls)
				}
			}
		})
	}
}

func TestSwitchInstallerReportsUninstallAndDetectionProblems(t *testing.T) {
	harness := newSwitchHarness(t)
	run := harness.installer.RunWinget
	harness.installer.RunWinget = func(ctx context.Context, winget string, args []string) error {
		if args[0] == "uninstall" {
			return WingetExitError(int(int32(-1978334975))) // 0x8A150101
		}
		return run(ctx, winget, args)
	}
	result, _ := harness.installer.SwitchInstaller(context.Background(), PowerShell, powerShellSwitch)
	if result.Outcome != InstallSucceeded || !strings.Contains(result.Message, "was not removed") || !strings.Contains(result.Message, "Settings > Apps") {
		t.Fatalf("uninstall failure result %+v", result)
	}

	harness = newSwitchHarness(t)
	harness.detected = Status{Installed: true, ExecutablePath: `C:\Program Files\PowerShell\7\pwsh.exe`, Version: "7.6.10", Support: SupportTested}
	result, _ = harness.installer.SwitchInstaller(context.Background(), PowerShell, powerShellSwitch)
	if result.Outcome != InstallFailed || !strings.Contains(result.Message, "detects version 7.6.10") || result.VendorURL == "" {
		t.Fatalf("stale detection result %+v", result)
	}
}

func TestInstallRetriesWithoutUnofferedPreferredInstallerType(t *testing.T) {
	spec := Spec{Install: InstallSource{WingetID: "Example.Tool", Source: "winget", InstallerType: InstallerMSI}}
	var calls []string
	installer := Installer{RunWinget: func(_ context.Context, _ string, args []string) error {
		calls = append(calls, strings.Join(args, " "))
		if len(calls) == 1 {
			return WingetExitError(int(int32(-1978335216))) // 0x8A150010
		}
		return nil
	}}
	if err := installer.runWingetInstall(context.Background(), "winget", spec); err != nil {
		t.Fatal(err)
	}
	want := []string{"install --id Example.Tool --exact --source winget --installer-type msi", "install --id Example.Tool --exact --source winget"}
	if strings.Join(calls, "|") != strings.Join(want, "|") {
		t.Fatalf("calls = %v", calls)
	}

	calls = nil
	installer.RunWinget = func(_ context.Context, _ string, args []string) error {
		calls = append(calls, strings.Join(args, " "))
		return WingetExitError(int(int32(-1978335224))) // download failed: no retry
	}
	if err := installer.runWingetInstall(context.Background(), "winget", spec); err == nil || len(calls) != 1 {
		t.Fatalf("err %v calls %v", err, calls)
	}
}

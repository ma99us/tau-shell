// Package tools describes TauShell's host prerequisites and supported
// harnesses, detects installed versions and adapter capabilities, and drives
// user-confirmed installation.
package tools

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ma99us/tau-shell/internal/executable"
	"github.com/ma99us/tau-shell/internal/harness/manifest"
)

type ID string

const (
	PowerShell ID = "powershell"
	NodeJS     ID = "node"
	Git        ID = "git"
	ClaudeCode ID = "claude-code"
	CopilotCLI ID = "copilot-cli"
	GSD        ID = "gsd"
	Codex      ID = "codex"
	OpenCode   ID = "opencode"
)

// Capability is a command-line option an adapter relies on. It is probed by
// looking for the option in the tool's help output.
type Capability struct {
	Name   string `json:"name"`
	Option string `json:"option"`
	// Optional capabilities only gate a UI feature; a tool without them is
	// still usable.
	Optional bool `json:"optional,omitempty"`
}

// Command is a harness slash command offered as a quick action. TauShell only
// types it into the terminal; it cannot confirm the harness applied it.
type Command struct {
	Label string `json:"label"`
	Text  string `json:"text"`
}

// Widgets declares the quality-of-life actions an adapter supports. The lists
// were checked against the harness versions in the tested range.
type Widgets struct {
	Commands []Command `json:"commands"`
	// Models are suggestions for the live "/model <id>" action; users can
	// also enter a custom model ID.
	Models []string `json:"models"`
	// ModelPicker is the command that opens the harness's own model picker, for
	// harnesses without "/model <id>". Each Models entry is then the text typed
	// into the picker's search box, and the first match is chosen.
	ModelPicker string `json:"modelPicker,omitempty"`
	// InterruptKeys are sent in order, with a short gap, to interrupt a working
	// harness. Copilot CLI needs Esc twice; a single Esc was verified not to stop it.
	InterruptKeys []string `json:"interruptKeys"`
	// CompactText is the command behind the Compact quick action.
	CompactText string `json:"compactText"`
	// ClearText is the command behind the Clear quick action; it discards the
	// current conversation context, so the UI asks for confirmation first.
	ClearText string `json:"clearText"`
	// ImagePasteInput is the key sent on Ctrl+V when the clipboard holds an
	// image and no text; the harness then reads the image itself. Empty means
	// Ctrl+V pastes text only.
	ImagePasteInput string `json:"imagePasteInput,omitempty"`
}

// InstallSource identifies a maintained winget package and the vendor's
// official setup instructions used when winget is unavailable.
type InstallSource struct {
	WingetID string `json:"wingetId,omitempty"`
	// NpmPackage is used when no winget package exists: TauShell runs a
	// confirmed `npm install --global <package>`.
	NpmPackage string `json:"npmPackage,omitempty"`
	// NpmFallback is a per-user npm install tried automatically when the winget
	// package fails (for example a locked-down or fresh PC) and Node.js is usable.
	NpmFallback     string          `json:"npmFallback,omitempty"`
	Source          string          `json:"source,omitempty"`
	ManagedStrategy ManagedStrategy `json:"managedStrategy,omitempty"`
	// InstallerType optionally prefers one winget installer technology for
	// fresh installs; winget's own choice is used when it is not offered.
	InstallerType InstallerType `json:"installerType,omitempty"`
	VendorURL     string        `json:"vendorUrl"`
}

type ManagedStrategy string

const (
	ManagedNodeLTS     ManagedStrategy = "node-lts"
	ManagedPortableGit ManagedStrategy = "portable-git"
)

type CompanionSpec struct {
	Name        string
	Executable  string
	VersionArgs []string
}

type CompanionStatus struct {
	Name           string `json:"name"`
	ExecutablePath string `json:"executablePath,omitempty"`
	Version        string `json:"version,omitempty"`
	Installed      bool   `json:"installed"`
	Error          string `json:"error,omitempty"`
}

// Spec is the metadata contract for one detectable tool. Minimum is optional;
// when empty, required capabilities decide whether the tool is usable.
// TestedFrom is inclusive and TestedBefore is exclusive.
type Spec struct {
	ID           ID
	Name         string
	Executable   string
	Required     bool
	VersionArgs  []string
	HelpArgs     []string
	Minimum      string
	TestedFrom   string
	TestedBefore string
	Capabilities []Capability
	Widgets      *Widgets
	Companions   []CompanionSpec
	Install      InstallSource
}

var specs = []Spec{
	{
		ID:           PowerShell,
		Name:         "PowerShell 7",
		Executable:   "pwsh.exe",
		Required:     true,
		VersionArgs:  []string{"--version"},
		HelpArgs:     []string{"-?"},
		Minimum:      "7.0.0",
		TestedFrom:   "7.6.0",
		TestedBefore: "7.7.0",
		Capabilities: []Capability{
			{Name: "Skip the startup banner", Option: "-NoLogo"},
			{Name: "Skip user profiles", Option: "-NoProfile"},
			{Name: "Run a bootstrap command", Option: "-Command"},
		},
		Install: InstallSource{
			WingetID:  "Microsoft.PowerShell",
			Source:    "winget",
			VendorURL: "https://learn.microsoft.com/powershell/scripting/install/installing-powershell-on-windows",
		},
	},
	{
		ID:           NodeJS,
		Name:         "Node.js / npm",
		Executable:   "node.exe",
		VersionArgs:  []string{"--version"},
		Minimum:      "22.0.0",
		TestedFrom:   "26.13.0",
		TestedBefore: "27.0.0",
		Companions: []CompanionSpec{{
			Name:        "npm",
			Executable:  "npm.cmd",
			VersionArgs: []string{"--version"},
		}},
		Install: InstallSource{ManagedStrategy: ManagedNodeLTS, VendorURL: "https://nodejs.org/en/download"},
	},
	{
		ID:           Git,
		Name:         "Git for Windows",
		Executable:   "git.exe",
		VersionArgs:  []string{"--version"},
		Minimum:      "2.25.0",
		TestedFrom:   "2.50.0",
		TestedBefore: "3.0.0",
		Install:      InstallSource{ManagedStrategy: ManagedPortableGit, VendorURL: "https://gitforwindows.org/"},
	},
}

// Specs returns the declared tools in display order: the host prerequisites,
// then every harness manifest (built-in first, then the user's).
func Specs() []Spec {
	return append(append([]Spec(nil), specs...), harnessSpecs()...)
}

func Lookup(id ID) (Spec, bool) {
	for _, spec := range Specs() {
		if spec.ID == id {
			return spec, true
		}
	}
	return Spec{}, false
}

// harnessSpecs turns harness manifests into tool specs.
func harnessSpecs() []Spec {
	var out []Spec
	for _, item := range manifest.All() {
		spec := Spec{
			ID:           ID(item.ID),
			Name:         item.Name,
			Executable:   item.Executable,
			VersionArgs:  item.Probes.VersionArgs,
			HelpArgs:     item.Probes.HelpArgs,
			Minimum:      item.Probes.Minimum,
			TestedFrom:   item.Probes.TestedFrom,
			TestedBefore: item.Probes.TestedBefore,
			Install:      InstallSource{VendorURL: item.Install.VendorURL},
		}
		for _, capability := range item.Capabilities {
			spec.Capabilities = append(spec.Capabilities, Capability{Name: capability.Name, Option: capability.Option, Optional: capability.Optional})
		}
		if item.Widgets != nil {
			widgets := &Widgets{
				Commands:      []Command{},
				Models:        append([]string{}, item.Widgets.Models...),
				ModelPicker:   item.Widgets.ModelPicker,
				InterruptKeys: append([]string{}, item.Widgets.InterruptKeys...),
				CompactText:   item.Widgets.CompactText,
				ClearText:     item.Widgets.ClearText,

				ImagePasteInput: item.Widgets.ImagePasteInput,
			}
			for _, command := range item.Widgets.Commands {
				widgets.Commands = append(widgets.Commands, Command{Label: command.Label, Text: command.Text})
			}
			spec.Widgets = widgets
		}
		switch {
		case item.Install.WingetID != "":
			spec.Install.WingetID, spec.Install.Source = item.Install.WingetID, "winget"
			spec.Install.NpmFallback = item.Install.NpmFallback
			spec.Install.InstallerType = InstallerType(item.Install.InstallerType)
		case item.Install.NpmPackage != "":
			spec.Install.NpmPackage, spec.Install.Source = item.Install.NpmPackage, "npm"
		}
		out = append(out, spec)
	}
	return out
}

type Version struct {
	Major, Minor, Patch int
}

var versionPattern = regexp.MustCompile(`(\d+)\.(\d+)\.(\d+)`)

// ParseVersion extracts the first major.minor.patch triple from tool output.
func ParseVersion(text string) (Version, bool) {
	match := versionPattern.FindStringSubmatch(text)
	if match == nil {
		return Version{}, false
	}
	var parts [3]int
	for index := range parts {
		value, err := strconv.Atoi(match[index+1])
		if err != nil {
			return Version{}, false
		}
		parts[index] = value
	}
	return Version{Major: parts[0], Minor: parts[1], Patch: parts[2]}, true
}

func mustParse(text string) Version {
	version, ok := ParseVersion(text)
	if !ok {
		panic(fmt.Sprintf("invalid declared version %q", text))
	}
	return version
}

func (version Version) Compare(other Version) int {
	for _, pair := range [][2]int{{version.Major, other.Major}, {version.Minor, other.Minor}, {version.Patch, other.Patch}} {
		if pair[0] < pair[1] {
			return -1
		}
		if pair[0] > pair[1] {
			return 1
		}
	}
	return 0
}

func (version Version) String() string {
	return fmt.Sprintf("%d.%d.%d", version.Major, version.Minor, version.Patch)
}

type Support string

const (
	SupportTested       Support = "tested"
	SupportUntested     Support = "untested"
	SupportBelowMinimum Support = "below-minimum"
	SupportUnknown      Support = "unknown"
)

// Classify reports where version falls relative to the declared minimum and
// tested range.
func (spec Spec) Classify(version Version) Support {
	if spec.Minimum != "" && version.Compare(mustParse(spec.Minimum)) < 0 {
		return SupportBelowMinimum
	}
	if spec.TestedFrom == "" || spec.TestedBefore == "" {
		return SupportUnknown
	}
	if version.Compare(mustParse(spec.TestedFrom)) >= 0 && version.Compare(mustParse(spec.TestedBefore)) < 0 {
		return SupportTested
	}
	return SupportUntested
}

func (spec Spec) TestedRange() string {
	if spec.TestedFrom == "" || spec.TestedBefore == "" {
		return ""
	}
	return fmt.Sprintf(">=%s <%s", spec.TestedFrom, spec.TestedBefore)
}

type CapabilityStatus struct {
	Capability
	Available bool `json:"available"`
}

type Status struct {
	ID             ID                 `json:"id"`
	Name           string             `json:"name"`
	Required       bool               `json:"required"`
	Installed      bool               `json:"installed"`
	Managed        bool               `json:"managed"`
	ExecutablePath string             `json:"executablePath,omitempty"`
	Version        string             `json:"version,omitempty"`
	VersionOutput  string             `json:"versionOutput,omitempty"`
	Minimum        string             `json:"minimum,omitempty"`
	TestedRange    string             `json:"testedRange"`
	Support        Support            `json:"support"`
	Capabilities   []CapabilityStatus `json:"capabilities"`
	Companions     []CompanionStatus  `json:"companions,omitempty"`
	Warnings       []string           `json:"warnings"`
	Error          string             `json:"error,omitempty"`
	Widgets        *Widgets           `json:"widgets,omitempty"`
	Install        InstallSource      `json:"install"`
}

// Usable reports whether the tool was found, meets the minimum, and exposes
// every required capability. An untested version can still be usable.
func (status Status) Usable() bool {
	if !status.Installed || status.Error != "" || status.Support == SupportBelowMinimum {
		return false
	}
	for _, capability := range status.Capabilities {
		if !capability.Available && !capability.Optional {
			return false
		}
	}
	return true
}

// Environment abstracts executable lookup and command execution for tests.
type Environment struct {
	LookPath     func(string) (string, error)
	Run          func(ctx context.Context, path string, args ...string) ([]byte, error)
	ManagedRoots []string
}

func DefaultEnvironment() Environment {
	return Environment{
		LookPath: executable.LookPath,
		Run: func(ctx context.Context, path string, args ...string) ([]byte, error) {
			command := exec.CommandContext(ctx, path, args...)
			hideWindow(command)
			return command.CombinedOutput()
		},
	}
}

const probeTimeout = 10 * time.Second
const maxVersionOutput = 200

// Detect finds the executable, reads and classifies its version, and probes
// required capabilities from its help output.
func Detect(ctx context.Context, environment Environment, spec Spec) Status {
	status := Status{
		ID:          spec.ID,
		Name:        spec.Name,
		Required:    spec.Required,
		Minimum:     spec.Minimum,
		TestedRange: spec.TestedRange(),
		Support:     SupportUnknown,
		Warnings:    []string{},
		Widgets:     spec.Widgets,
		Install:     spec.Install,
	}
	for _, capability := range spec.Capabilities {
		status.Capabilities = append(status.Capabilities, CapabilityStatus{Capability: capability})
	}
	path, err := environment.LookPath(spec.Executable)
	if err != nil {
		status.Error = fmt.Sprintf("%s was not found: %v", spec.Executable, err)
		return status
	}
	status.Installed = true
	status.ExecutablePath = path
	status.Managed = IsManagedPath(path, environment.ManagedRoots)

	output, err := runProbe(ctx, environment, path, spec.VersionArgs)
	versionOutput := strings.TrimSpace(string(output))
	if len(versionOutput) > maxVersionOutput {
		versionOutput = versionOutput[:maxVersionOutput]
	}
	status.VersionOutput = versionOutput
	if err != nil {
		status.Error = fmt.Sprintf("run %s %s: %v", filepath.Base(path), strings.Join(spec.VersionArgs, " "), err)
		return status
	}
	if version, ok := ParseVersion(versionOutput); ok {
		status.Version = version.String()
		status.Support = spec.Classify(version)
		switch status.Support {
		case SupportBelowMinimum:
			status.Warnings = append(status.Warnings, fmt.Sprintf("Version %s is below the minimum supported version %s.", status.Version, spec.Minimum))
		case SupportUntested:
			status.Warnings = append(status.Warnings, fmt.Sprintf("Version %s is outside the tested range (%s). It can still be used while required capabilities are available.", status.Version, status.TestedRange))
		}
	} else {
		status.Warnings = append(status.Warnings, "The installed version could not be determined.")
	}
	for _, companion := range spec.Companions {
		component := CompanionStatus{Name: companion.Name}
		componentPath, lookupErr := environment.LookPath(companion.Executable)
		if lookupErr != nil {
			component.Error = fmt.Sprintf("%s was not found: %v", companion.Executable, lookupErr)
			status.Installed = false
			status.Error = component.Error
			status.Companions = append(status.Companions, component)
			continue
		}
		component.ExecutablePath = componentPath
		component.Installed = true
		componentOutput, runErr := runProbe(ctx, environment, componentPath, companion.VersionArgs)
		if runErr != nil {
			component.Error = fmt.Sprintf("run %s %s: %v", filepath.Base(componentPath), strings.Join(companion.VersionArgs, " "), runErr)
			component.Installed = false
			status.Installed = false
			status.Error = component.Error
		} else if version, ok := ParseVersion(string(componentOutput)); ok {
			component.Version = version.String()
		} else {
			component.Error = fmt.Sprintf("could not determine %s version", companion.Name)
			status.Installed = false
			status.Error = component.Error
		}
		status.Companions = append(status.Companions, component)
	}

	if len(spec.Capabilities) == 0 {
		return status
	}
	help, err := runProbe(ctx, environment, path, spec.HelpArgs)
	if err != nil {
		status.Warnings = append(status.Warnings, fmt.Sprintf("Capability probe failed: run %s %s: %v", filepath.Base(path), strings.Join(spec.HelpArgs, " "), err))
		return status
	}
	for index := range status.Capabilities {
		capability := &status.Capabilities[index]
		capability.Available = HasOption(string(help), capability.Option)
		if !capability.Available && !capability.Optional {
			status.Warnings = append(status.Warnings, fmt.Sprintf("Required option %s (%s) was not found in %s help output.", capability.Option, capability.Name, spec.Name))
		}
	}
	return status
}

func runProbe(ctx context.Context, environment Environment, path string, args []string) ([]byte, error) {
	probeCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	return environment.Run(probeCtx, path, args...)
}

// HasOption reports whether help text lists option as a whole token.
func HasOption(help, option string) bool {
	pattern := regexp.MustCompile(`(?m)(^|[\s,\[(|])` + regexp.QuoteMeta(option) + `($|[\s,=<\[\])|])`)
	return pattern.MatchString(help)
}

// DetectAll detects every declared tool concurrently, preserving Specs order.
func DetectAll(ctx context.Context, environment Environment) []Status {
	all := Specs()
	statuses := make([]Status, len(all))
	var group sync.WaitGroup
	for index, spec := range all {
		group.Add(1)
		go func() {
			defer group.Done()
			statuses[index] = Detect(ctx, environment, spec)
		}()
	}
	group.Wait()
	return statuses
}

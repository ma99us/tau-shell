// Package presets loads user-authored prompt presets from a hand-edited YAML
// file and expands their variables. Presets are plain text TauShell types into
// a harness; they are not validated harness commands.
package presets

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	pathpkg "path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

const FileName = "prompts.yaml"

const exampleFile = `# TauShell prompt presets. Edit freely; TauShell never overwrites this file.
# Variables: {project} {dir} {session} {branch} {date}
version: 1
presets:
  - name: Review uncommitted changes
    description: Find bugs in the current working changes before committing.
    text: "Review the uncommitted changes in {project} on branch {branch} and list any bugs."
  - name: Explain this project
    text: "Give me a short overview of {project}: purpose, layout, and how to build and test it."
    # tools: [claude-code, copilot-cli]   # optional: limit to these harnesses
    # submit: false                       # optional: insert only, do not press Enter
`

// Preset is one saved prompt. Submit defaults to true when omitted.
type Preset struct {
	Name        string   `yaml:"name"`
	Text        string   `yaml:"text"`
	Tools       []string `yaml:"tools,omitempty"`
	Submit      *bool    `yaml:"submit,omitempty"`
	Group       string   `yaml:"group,omitempty"`
	Description string   `yaml:"description,omitempty"`
	// Skill hides the preset unless that skill is available to the session.
	Skill string `yaml:"skill,omitempty"`
	// Remote marks presets imported from the skills library, not written locally.
	Remote bool `yaml:"-"`
}

// Resolved is a preset ready to send.
type Resolved struct {
	Name   string `json:"name"`
	Text   string `json:"text"`
	Submit bool   `json:"submit"`
	Remote bool   `json:"remote,omitempty"`
	// Unknown lists variables that were left as written.
	Unknown []string `json:"unknown,omitempty"`
}

type MenuEntry struct {
	Resolved
	ID          string `json:"id"`
	Group       string `json:"group"`
	Description string `json:"description,omitempty"`
	Kind        string `json:"kind"`
	Skill       string `json:"skill,omitempty"`
}

type Menu struct {
	Entries []MenuEntry `json:"entries"`
	Groups  []string    `json:"groups"`
}

type MenuSkill struct {
	Name        string
	Group       string
	Description string
	Attached    bool
}

const myPrompts = "My prompts"
const otherPrompts = "Other"

// BuildMenu receives the original preset layers so presentation metadata never
// changes which preset wins or how its text is resolved.
func BuildMenu(ctx context.Context, source, global, session []Preset, values Context, groupOrder []string, skills []MenuSkill) Menu {
	source = append([]Preset(nil), source...)
	for i := range source {
		source[i].Remote = true
	}
	layered := Merge(Merge(source, global), session)
	byName := make(map[string]Preset, len(layered))
	for _, p := range layered {
		byName[p.Name] = p
	}
	bySkill := make(map[string]MenuSkill, len(skills))
	for _, skill := range skills {
		bySkill[skill.Name] = skill
	}
	byGroup := map[string][]MenuEntry{}
	menu := Menu{Entries: []MenuEntry{}, Groups: []string{}}
	groups := []string{myPrompts}
	seenGroups := map[string]bool{myPrompts: true, otherPrompts: true}
	addGroup := func(group string) {
		if !seenGroups[group] {
			groups = append(groups, group)
			seenGroups[group] = true
		}
	}
	for _, group := range groupOrder {
		addGroup(group)
	}
	add := func(row MenuEntry) {
		if row.Group == "" || (row.Kind != "local" && row.Group == myPrompts) {
			row.Group = otherPrompts
		}
		addGroup(row.Group)
		row.ID = row.Kind + ":" + strconv.Itoa(len(row.Group)) + ":" + row.Group + ":" + row.Name
		hint := []rune(strings.Join(strings.Fields(row.Description), " "))
		if len(hint) > 200 {
			hint = append(hint[:197], '.', '.', '.')
		}
		row.Description = string(hint)
		byGroup[row.Group] = append(byGroup[row.Group], row)
	}
	covered, usedNames := map[string]bool{}, map[string]bool{}
	for _, resolved := range Resolve(ctx, layered, values) {
		p := byName[resolved.Name]
		row := MenuEntry{Resolved: resolved, Group: myPrompts, Kind: "local", Description: p.Description, Skill: p.Skill}
		skill := bySkill[p.Skill]
		if p.Remote {
			if p.Skill != "" {
				row.Kind, row.Group = "skill", skill.Group
			} else {
				row.Kind, row.Group = "template", p.Group
			}
		}
		if strings.TrimSpace(row.Description) == "" {
			row.Description = skill.Description
		}
		add(row)
		covered[p.Skill], usedNames[strings.ToLower(strings.TrimSpace(p.Name))] = true, true
	}
	for _, skill := range skills {
		if !skill.Attached || covered[skill.Name] || usedNames[skill.Name] {
			continue
		}
		add(MenuEntry{Resolved: Resolved{Name: skill.Name, Text: "Use the " + skill.Name + " skill to ", Remote: true},
			Group: skill.Group, Kind: "skill-entry", Skill: skill.Name, Description: skill.Description})
	}
	for _, group := range append(groups, otherPrompts) {
		if rows := byGroup[group]; len(rows) != 0 {
			menu.Groups = append(menu.Groups, group)
			menu.Entries = append(menu.Entries, rows...)
		}
	}
	return menu
}

type file struct {
	Version int      `yaml:"version"`
	Presets []Preset `yaml:"presets"`
}

// Context supplies variable values.
type Context struct {
	Tool       string
	Session    string
	WorkingDir string
	// Skills is the set of skill names available to the session's harness.
	Skills map[string]bool
}

// Load reads the global presets. A missing file is an empty list; invalid
// content is an error.
func Load(path string) ([]Preset, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read prompt presets: %w", err)
	}
	var parsed file
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&parsed); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("parse %s: %w", filepath.Base(path), err)
	}
	if parsed.Version != 0 && parsed.Version != 1 {
		return nil, fmt.Errorf("%s: unsupported version %d", filepath.Base(path), parsed.Version)
	}
	if err := Validate(parsed.Presets); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return parsed.Presets, nil
}

// Validate checks preset entries; it is also used for session YAML presets.
func Validate(list []Preset) error {
	seen := map[string]bool{}
	for index, preset := range list {
		name := strings.TrimSpace(preset.Name)
		if name == "" || strings.TrimSpace(preset.Text) == "" {
			return fmt.Errorf("preset %d needs a name and text", index+1)
		}
		if seen[strings.ToLower(name)] {
			return fmt.Errorf("duplicate preset name %q", name)
		}
		seen[strings.ToLower(name)] = true
	}
	return nil
}

// Merge returns global presets followed by session presets; a session preset
// replaces a global one with the same name.
func Merge(global, session []Preset) []Preset {
	merged := make([]Preset, 0, len(global)+len(session))
	for _, preset := range global {
		replaced := false
		for _, override := range session {
			if strings.EqualFold(override.Name, preset.Name) {
				replaced = true
				break
			}
		}
		if !replaced {
			merged = append(merged, preset)
		}
	}
	return append(merged, session...)
}

var variablePattern = regexp.MustCompile(`\{([a-z]+)\}`)

// Resolve filters presets for the tool and expands variables.
func Resolve(ctx context.Context, list []Preset, values Context) []Resolved {
	var branch *string
	lookup := func(name string) (string, bool) {
		switch name {
		case "project":
			return filepath.Base(values.WorkingDir), true
		case "dir":
			return values.WorkingDir, true
		case "session":
			return values.Session, true
		case "date":
			return time.Now().Format("2006-01-02"), true
		case "branch":
			if branch == nil {
				value := GitBranch(ctx, values.WorkingDir)
				branch = &value
			}
			return *branch, true
		}
		return "", false
	}
	resolved := []Resolved{}
	for _, preset := range list {
		if len(preset.Tools) > 0 && !contains(preset.Tools, values.Tool) {
			continue
		}
		if preset.Skill != "" && !values.Skills[preset.Skill] {
			continue
		}
		item := Resolved{Name: preset.Name, Submit: preset.Submit == nil || *preset.Submit, Remote: preset.Remote}
		item.Text = variablePattern.ReplaceAllStringFunc(preset.Text, func(match string) string {
			name := match[1 : len(match)-1]
			if value, ok := lookup(name); ok {
				return value
			}
			item.Unknown = append(item.Unknown, name)
			return match
		})
		resolved = append(resolved, item)
	}
	return resolved
}

func contains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

// GitBranch returns the current branch of the repository at dir, or "" when
// dir is not a git working tree.
func GitBranch(ctx context.Context, dir string) string {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	command, err := gitCommand(ctx, dir, nil, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return ""
	}
	hideWindow(command)
	output, err := command.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(output))
}

// RepoStatus is a light git summary. Ahead and Behind are -1 when there is no
// upstream to compare with.
type RepoStatus struct {
	Branch string `json:"branch"`
	Dirty  bool   `json:"dirty"`
	Ahead  int    `json:"ahead"`
	Behind int    `json:"behind"`
}

// GitStatus summarizes the repository at dir. ok is false when dir is not a
// git working tree or git did not answer within the time limit.
func GitStatus(ctx context.Context, dir string) (status RepoStatus, ok bool) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	command, err := gitCommand(ctx, dir, nil, "--no-optional-locks", "status", "--porcelain=v2", "--branch", "--untracked-files=normal")
	if err != nil {
		return RepoStatus{}, false
	}
	hideWindow(command)
	output, err := command.Output()
	if err != nil {
		return RepoStatus{}, false
	}
	return ParseGitStatus(string(output)), true
}

// GitChange is one changed path under a repository directory. Code is a single
// VS Code style letter: M modified, A added, D deleted, R renamed or copied,
// U untracked, ! conflicted.
type GitChange struct {
	Path   string `json:"path"`
	Code   string `json:"code"`
	Staged bool   `json:"staged"`
}

// GitChanges lists the changed files at or below dir, with paths relative to
// dir. ok is false when dir is not a git working tree or git did not answer in time.
func GitChanges(ctx context.Context, dir string) (changes []GitChange, ok bool) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	run := func(args ...string) ([]byte, error) {
		command, err := gitCommand(ctx, dir, nil, append([]string{"--no-optional-locks"}, args...)...)
		if err != nil {
			return nil, err
		}
		hideWindow(command)
		return command.Output()
	}
	prefixOutput, err := run("rev-parse", "--show-prefix")
	if err != nil {
		return nil, false
	}
	output, err := run("status", "--porcelain=v1", "-z", "--untracked-files=all", "--", ".")
	if err != nil {
		return nil, false
	}
	return ParseGitChanges(string(output), strings.TrimSpace(string(prefixOutput))), true
}

// ParseGitChanges reads `git status --porcelain=v1 -z` output. prefix is the
// working directory's path inside the repository (`git rev-parse --show-prefix`)
// and is removed from every path.
func ParseGitChanges(output, prefix string) []GitChange {
	changes := []GitChange{}
	fields := strings.Split(output, "\x00")
	for index := 0; index < len(fields); index++ {
		entry := fields[index]
		if len(entry) < 4 {
			continue
		}
		x, y, path := entry[0], entry[1], entry[3:]
		if x == 'R' || x == 'C' || y == 'R' || y == 'C' {
			index++ // the original name follows as its own field
		}
		code, staged := changeCode(x, y)
		if code == "" {
			continue
		}
		changes = append(changes, GitChange{Path: strings.TrimPrefix(path, prefix), Code: code, Staged: staged})
	}
	return changes
}

func changeCode(x, y byte) (code string, staged bool) {
	switch {
	case x == '?' && y == '?':
		return "U", false
	case x == '!' && y == '!':
		return "", false
	case x == 'U' || y == 'U' || (x == 'A' && y == 'A') || (x == 'D' && y == 'D'):
		return "!", false
	}
	letter, isStaged := y, false
	if letter == ' ' {
		letter, isStaged = x, true
	}
	switch letter {
	case 'M', 'T':
		return "M", isStaged
	case 'A':
		return "A", isStaged
	case 'D':
		return "D", isStaged
	case 'R', 'C':
		return "R", isStaged
	}
	return "", false
}

// GitFetch refreshes the remote-tracking refs of dir's repository so the
// behind count is current. It is best effort: it never prompts for credentials,
// skips repositories without an upstream, and is throttled per directory so
// several tabs on one repository do not fetch repeatedly. It returns whether a
// fetch ran and succeeded.
func GitFetch(ctx context.Context, dir string) bool {
	if status, ok := GitStatus(ctx, dir); !ok || status.Ahead < 0 {
		return false
	}
	fetchMutex.Lock()
	if last, seen := lastFetch[dir]; seen && time.Since(last) < minFetchGap {
		fetchMutex.Unlock()
		return false
	}
	lastFetch[dir] = time.Now()
	fetchMutex.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	env := []string{"GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never"}
	// The Windows GIT_SSH_COMMAND says nothing about the distro's own setup.
	if _, inWSL := wslDistro(ctx); !inWSL && os.Getenv("GIT_SSH_COMMAND") == "" {
		env = append(env, "GIT_SSH_COMMAND="+batchSSHCommand(ctx, dir))
	}
	command, err := gitCommand(ctx, dir, env, "--no-optional-locks", "fetch", "--quiet", "--no-tags", "--no-recurse-submodules")
	if err != nil {
		return false
	}
	hideWindow(command)
	return command.Run() == nil
}

// batchSSHCommand returns the ssh command for a non-interactive fetch. It keeps
// the user's core.sshCommand (for example Windows OpenSSH, which reaches the
// Windows ssh-agent) because GIT_SSH_COMMAND would otherwise override it and
// plain "ssh" may resolve to Git's bundled client without the agent.
func batchSSHCommand(ctx context.Context, dir string) string {
	base := "ssh"
	if output, err := RunGit(ctx, dir, nil, "config", "--get", "core.sshCommand"); err == nil {
		if configured := strings.TrimSpace(output); configured != "" {
			base = configured
		}
	}
	return base + " -o BatchMode=yes"
}

var (
	fetchMutex  sync.Mutex
	lastFetch   = map[string]time.Time{}
	minFetchGap = 60 * time.Second
)

// GitSync makes the repository clean and shared: it stages every change that
// .gitignore does not exclude, commits it, rebases onto the upstream and
// pushes. It never prompts for credentials. A failed rebase is aborted so the
// repository is left as it was after the commit; the failing git command's
// output is returned as the error.
//
// The returned summary says what happened, for example
// "main: committed changes, pulled 2, pushed 3. Workspace clean."
func GitSync(ctx context.Context, dir string) (string, error) {
	status, ok := GitStatus(ctx, dir)
	if !ok {
		return "", errors.New("not a git repository")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	run := func(args ...string) (string, error) {
		command, err := gitCommand(ctx, dir, []string{"GIT_TERMINAL_PROMPT=0"}, args...)
		if err != nil {
			return err.Error(), err
		}
		hideWindow(command)
		output, err := command.CombinedOutput()
		message := strings.TrimSpace(string(output))
		if err != nil {
			if message == "" {
				message = err.Error()
			}
			return message, fmt.Errorf("git %s failed: %s", args[0], message)
		}
		return message, nil
	}
	if status.Branch == "detached" {
		return "", errors.New("HEAD is detached; check out a branch before syncing")
	}
	for _, name := range []string{"rebase-merge", "rebase-apply", "MERGE_HEAD", "CHERRY_PICK_HEAD"} {
		path, err := run("rev-parse", "--git-path", name)
		if err != nil {
			continue
		}
		if pathExists(ctx, dir, path) {
			return "", fmt.Errorf("a %s is in progress; finish or abort it before syncing", name)
		}
	}
	if conflicts, _ := run("diff", "--name-only", "--diff-filter=U"); conflicts != "" {
		return "", fmt.Errorf("unresolved merge conflicts must be fixed first:\n%s", conflicts)
	}
	committed := false
	if status.Dirty {
		if _, err := run("add", "--all"); err != nil {
			return "", err
		}
		if _, err := run("diff", "--cached", "--quiet"); err != nil {
			message := "Sync changes " + time.Now().Format("2006-01-02 15:04")
			if _, err := run("commit", "-m", message); err != nil {
				return "", fmt.Errorf("%w (changes remain staged)", err)
			}
			committed = true
		}
	}
	if status.Ahead < 0 {
		// A new branch (such as a worktree branch) has no upstream yet: publish it.
		remotes, _ := run("remote")
		remote, _, _ := strings.Cut(strings.TrimSpace(remotes), "\n")
		remote = strings.TrimSpace(remote)
		if remote == "" {
			return "", errors.New("changes are committed locally, but the repository has no remote to push to")
		}
		published, _ := run("rev-list", "--count", "HEAD", "--not", "--remotes")
		if _, err := run("push", "-u", remote, status.Branch); err != nil {
			return "", err
		}
		pushed, _ := strconv.Atoi(strings.TrimSpace(published))
		return syncSummary(status.Branch, committed, 0, pushed, ctx, dir) + " Published " + remote + "/" + status.Branch + ".", nil
	}
	count := func(rangeSpec string) int {
		out, err := run("rev-list", "--count", rangeSpec)
		n, convErr := strconv.Atoi(out)
		if err != nil || convErr != nil {
			return 0
		}
		return n
	}
	upstreamBefore, _ := run("rev-parse", "@{u}")
	pulled, pushed := 0, 0
	for attempt := 0; ; attempt++ {
		if _, err := run("pull", "--rebase"); err != nil {
			_, _ = run("rebase", "--abort")
			return "", fmt.Errorf("%w; the rebase was aborted and your commits are intact", err)
		}
		if upstreamBefore != "" {
			pulled = count(upstreamBefore + "..@{u}")
		}
		pushed = count("@{u}..HEAD")
		_, err := run("push")
		if err == nil {
			break
		}
		// Someone pushed between the pull and the push: pull once more.
		if attempt == 1 {
			return "", err
		}
	}
	return syncSummary(status.Branch, committed, pulled, pushed, ctx, dir), nil
}

func plural(n int, noun string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", noun)
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// syncSummary describes what a sync did and the resulting workspace state.
func syncSummary(branch string, committed bool, pulled, pushed int, ctx context.Context, dir string) string {
	var actions []string
	if committed {
		actions = append(actions, "committed local changes")
	}
	if pulled > 0 {
		actions = append(actions, "pulled "+plural(pulled, "commit"))
	}
	if pushed > 0 {
		actions = append(actions, "pushed "+plural(pushed, "commit"))
	}
	result := "already in sync, nothing to do"
	if len(actions) > 0 {
		result = strings.Join(actions, ", ")
	}
	state := "Workspace clean."
	if after, ok := GitStatus(ctx, dir); !ok {
		state = "Workspace state unknown."
	} else if after.Dirty || after.Ahead > 0 || after.Behind > 0 {
		state = "Workspace NOT clean: re-check git status."
	}
	return fmt.Sprintf("%s: %s. %s", branch, result, state)
}

// ParseGitStatus reads `git status --porcelain=v2 --branch` output.
func ParseGitStatus(output string) RepoStatus {
	status := RepoStatus{Ahead: -1, Behind: -1}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimRight(line, "\r")
		switch {
		case strings.HasPrefix(line, "# branch.head "):
			status.Branch = strings.TrimPrefix(line, "# branch.head ")
			if status.Branch == "(detached)" {
				status.Branch = "detached"
			}
		case strings.HasPrefix(line, "# branch.ab "):
			var ahead, behind int
			if _, err := fmt.Sscanf(strings.TrimPrefix(line, "# branch.ab "), "+%d -%d", &ahead, &behind); err == nil {
				status.Ahead, status.Behind = ahead, behind
			}
		case line != "" && !strings.HasPrefix(line, "#"):
			status.Dirty = true
		}
	}
	return status
}

// EnsureExample creates a commented example file only when none exists.
func EnsureExample(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	_, writeErr := file.WriteString(exampleFile)
	return errors.Join(writeErr, file.Close())
}

type wslKey struct{}

// WithWSL makes every git command run inside the named WSL distro, with dir a
// Linux path. The distro name must already be validated.
func WithWSL(ctx context.Context, distro string) context.Context {
	return context.WithValue(ctx, wslKey{}, distro)
}

func wslDistro(ctx context.Context) (string, bool) {
	distro, ok := ctx.Value(wslKey{}).(string)
	return distro, ok && distro != ""
}

// gitCommand builds `git -C dir args...`, run natively or inside the WSL distro
// carried by ctx. env entries are added to the command's environment.
func gitCommand(ctx context.Context, dir string, env []string, args ...string) (*exec.Cmd, error) {
	distro, inWSL := wslDistro(ctx)
	if !inWSL {
		command := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
		if len(env) > 0 {
			command.Env = append(os.Environ(), env...)
		}
		return command, nil
	}
	if !strings.HasPrefix(dir, "/") {
		return nil, fmt.Errorf("%q is not a Linux path", dir)
	}
	argv := []string{"-d", distro, "--exec"}
	if len(env) > 0 {
		argv = append(argv, "env")
		argv = append(argv, env...)
	}
	argv = append(argv, "git", "-C", dir)
	return exec.CommandContext(ctx, "wsl.exe", append(argv, args...)...), nil
}

// RunGit runs `git -C dir args...` natively or inside the WSL distro carried by
// ctx and returns its untrimmed stdout. A failure carries git's own message.
func RunGit(ctx context.Context, dir string, env []string, args ...string) (string, error) {
	command, err := gitCommand(ctx, dir, env, args...)
	if err != nil {
		return "", err
	}
	hideWindow(command)
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	if err := command.Run(); err != nil {
		message := strings.TrimSpace(stderr.String())
		if message == "" {
			message = err.Error()
		}
		return stdout.String(), fmt.Errorf("git %s failed: %s", args[0], message)
	}
	return stdout.String(), nil
}

// WSLDistro reports the distro git commands run in, if ctx carries one.
func WSLDistro(ctx context.Context) (string, bool) { return wslDistro(ctx) }

// HideWindow keeps a console window from flashing for a helper process.
func HideWindow(command *exec.Cmd) { hideWindow(command) }

// pathExists reports whether path (as printed by git, possibly relative to
// dir) exists on the machine git runs on.
func pathExists(ctx context.Context, dir, path string) bool {
	distro, inWSL := wslDistro(ctx)
	if !inWSL {
		if !filepath.IsAbs(path) {
			path = filepath.Join(dir, path)
		}
		_, err := os.Stat(path)
		return err == nil
	}
	if !strings.HasPrefix(path, "/") {
		path = pathpkg.Join(dir, path)
	}
	command := exec.CommandContext(ctx, "wsl.exe", "-d", distro, "--exec", "test", "-e", path)
	hideWindow(command)
	return command.Run() == nil
}

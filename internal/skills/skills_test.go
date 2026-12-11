package skills

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
)

func skillFS(files map[string]string) fstest.MapFS {
	fsys := fstest.MapFS{}
	for name, content := range files {
		fsys[name] = &fstest.MapFile{Data: []byte(content)}
	}
	return fsys
}

const goodSkill = "---\nname: alpha\ndescription: Does alpha things\n---\nBody\n"

func TestBundledSnapshotIsValid(t *testing.T) {
	loaded := Load(Bundled(), SourceBundled, "bundled")
	if len(loaded.Warnings) > 0 {
		t.Fatalf("bundled warnings: %v", loaded.Warnings)
	}
	manifest, ok, err := ParseManifest(Bundled())
	if err != nil || !ok {
		t.Fatalf("bundled manifest: ok=%v err=%v", ok, err)
	}
	if len(loaded.Skills) != len(manifest.Skills) || len(loaded.Skills) == 0 {
		t.Fatalf("loaded %d skills, manifest lists %d", len(loaded.Skills), len(manifest.Skills))
	}
}

func TestLoadSkipsInvalidSkillsWithWarning(t *testing.T) {
	loaded := Load(skillFS(map[string]string{
		"skills/alpha/SKILL.md": goodSkill,
		"skills/beta/SKILL.md":  "---\nname: other\ndescription: x\n---\n",
		"skills/gamma/SKILL.md": "no frontmatter",
		"skills/delta/readme":   "no skill file",
	}), SourceLocal, "test")
	if len(loaded.Skills) != 1 || loaded.Skills[0].Name != "alpha" {
		t.Fatalf("skills = %+v", loaded.Skills)
	}
	if len(loaded.Warnings) != 3 {
		t.Fatalf("warnings = %v", loaded.Warnings)
	}
}

func TestManifestLimitsSkillsAndGatesPresets(t *testing.T) {
	loaded := Load(skillFS(map[string]string{
		ManifestName:            "version: 1\nskills: [alpha]\npresets:\n  - {name: Run, text: go, skill: alpha}\n",
		"skills/alpha/SKILL.md": goodSkill,
		"skills/beta/SKILL.md":  "---\nname: beta\ndescription: b\n---\n",
	}), SourceLocal, "test")
	if len(loaded.Skills) != 1 || len(loaded.Presets) != 1 || loaded.Presets[0].Skill != "alpha" {
		t.Fatalf("loaded = %+v", loaded)
	}
}

func TestManifestGroupsWarnOnFutureKeysAndRejectInvalidGroups(t *testing.T) {
	load := func(manifest string) Loaded {
		return Load(skillFS(map[string]string{ManifestName: manifest, "skills/alpha/SKILL.md": goodSkill}), SourceLocal, "test")
	}
	got := load("version: 1\nfuture: {enabled: true}\ngroups:\n  Zebra: [alpha]\n  Apple: []\n")
	if len(got.Skills) != 1 || len(got.Groups) != 2 || got.Groups[0].Name != "Zebra" || len(got.Warnings) != 1 || !strings.Contains(got.Warnings[0], `"future"`) {
		t.Fatalf("manifest = %+v", got)
	}
	for _, input := range []string{
		"groups:\n  One: [alpha]\n  Two: [alpha]\n",
		"groups:\n  One: alpha\n",
		"groups:\n  One: [bad/name]\n",
		"groups:\n  One: []\n  one: []\n",
		"presets:\n  - {name: Run, text: go, unknown: 1}\n",
	} {
		if got := load(input); len(got.Warnings) != 1 || len(got.Skills) != 0 {
			t.Errorf("expected invalid source for %q: %+v", input, got)
		}
	}
}

func TestMergeGroupsPreservesSourcePrecedence(t *testing.T) {
	sources := []Loaded{
		{Label: "high", Groups: Groups{{Name: "High", Skills: []string{"alpha", "unknown"}}}},
		{Label: "low", Groups: Groups{{Name: "Low", Skills: []string{"alpha", "beta"}}}},
	}
	order, assigned, warnings := mergeGroups(sources, []Skill{{Name: "alpha"}, {Name: "beta"}})
	if !slices.Equal(order, []string{"High", "Low"}) || assigned["alpha"] != "High" || assigned["beta"] != "Low" ||
		len(warnings) != 1 || !strings.Contains(warnings[0], "unknown") {
		t.Fatalf("groups = %v, %v, %v", order, assigned, warnings)
	}
}

func TestMergeGroupsFallsBackToStageInManifestOrder(t *testing.T) {
	fsys := skillFS(map[string]string{
		"tau-shell.yaml":          "version: 1\nskills: [ship-it, plan-it, odd, plain]\ngroups:\n  Pinned: [ship-it]\n",
		"skills/ship-it/SKILL.md": "---\nname: ship-it\ndescription: s\nmetadata:\n  sdlc-stage: ship\n---\n",
		"skills/plan-it/SKILL.md": "---\nname: plan-it\ndescription: p\nmetadata:\n  sdlc-stage: plan\n---\n",
		"skills/odd/SKILL.md":     "---\nname: odd\ndescription: o\nmetadata: free text\n---\n",
		"skills/plain/SKILL.md":   "---\nname: plain\ndescription: n\nmetadata:\n  sdlc-stage: Not A Stage\n---\n",
	})
	loaded := Load(fsys, SourceCookbook, "cookbook")
	if len(loaded.Skills) != 4 || len(loaded.Warnings) != 0 {
		t.Fatalf("free-form metadata must not reject a skill: %+v", loaded)
	}
	order, assigned, _ := mergeGroups([]Loaded{loaded}, Merge([]Loaded{loaded}))
	if want := []string{"Pinned", "Plan"}; !slices.Equal(order, want) {
		t.Fatalf("order = %v, want %v", order, want)
	}
	if assigned["ship-it"] != "Pinned" || assigned["plan-it"] != "Plan" || assigned["odd"] != "" || assigned["plain"] != "" {
		t.Fatalf("assigned = %v", assigned)
	}
}

func TestRequirementWarningsNameTurnedOffAndMissingSkills(t *testing.T) {
	fsys := skillFS(map[string]string{
		"skills/caller/SKILL.md": "---\nname: caller\ndescription: c\nmetadata:\n  requires-skills: helper, absent, bad/name, helper\n---\n",
		"skills/lister/SKILL.md": "---\nname: lister\ndescription: l\nmetadata:\n  requires-skills: [helper]\n---\n",
		"skills/helper/SKILL.md": "---\nname: helper\ndescription: h\n---\n",
	})
	loaded := Load(fsys, SourceLocal, "local")
	skills := Merge([]Loaded{loaded})
	if got := skills[0].Requires; !slices.Equal(got, []string{"helper", "absent"}) {
		t.Fatalf("caller requires = %v", got)
	}
	warnings := requirementWarnings(skills, map[string]bool{"helper": true}, nil)
	want := []string{
		`skill "caller" needs "helper", which is turned off`,
		`skill "caller" needs "absent", which no skill source offers`,
		`skill "lister" needs "helper", which is turned off`,
	}
	if !slices.Equal(warnings, want) {
		t.Fatalf("warnings = %q", warnings)
	}
	if got := requirementWarnings(skills, map[string]bool{"helper": true, "caller": true}, map[string]bool{"absent": true}); !slices.Equal(got, want[2:]) {
		t.Fatalf("a turned-off caller or a personal copy must not warn: %q", got)
	}
}

func TestBundledSuiteHasNoRequirementWarnings(t *testing.T) {
	library, err := NewLibrary(t.TempDir(), Config{Enabled: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, warning := range library.Status().Warnings {
		if strings.Contains(warning, " needs ") {
			t.Fatalf("bundled suite is missing a required skill: %s", warning)
		}
	}
	if err := library.SetEnabled("github-pr-flow", false); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, warning := range library.Status().Warnings {
		found = found || warning == `skill "pr-to-main" needs "github-pr-flow", which is turned off`
	}
	if !found {
		t.Fatalf("turning off github-pr-flow must warn for pr-to-main: %q", library.Status().Warnings)
	}
}

func TestBundledSkillsGroupByStage(t *testing.T) {
	library, err := NewLibrary(t.TempDir(), Config{Enabled: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, order, entries, _ := library.PromptMenu("copilot-cli", []string{"plan-only", "jira-flow"})
	if len(order) == 0 || order[0] != "Plan" || len(entries) != 2 {
		t.Fatalf("order = %v, entries = %+v", order, entries)
	}
	for _, preset := range library.Presets() {
		if preset.Description == "" {
			t.Fatalf("bundled preset %q has no description", preset.Name)
		}
	}
}

// The Home Skills panel groups by Entry.Group in list order, so the list must
// follow the presets menu's group order with ungrouped skills last.
func TestListFollowsMenuGroupOrder(t *testing.T) {
	library, err := NewLibrary(t.TempDir(), Config{Enabled: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, order, _, _ := library.PromptMenu("copilot-cli", nil)
	rank := map[string]int{}
	for index, group := range order {
		rank[group] = index
	}
	entries := library.List("copilot-cli")
	last := -1
	for _, entry := range entries {
		position, ok := rank[entry.Group]
		if !ok {
			position = len(order)
		}
		if position < last {
			t.Fatalf("%q in %q is out of group order %v", entry.Name, entry.Group, order)
		}
		last = position
		if entry.Name == "pr-to-main" && (entry.Group != "Ship" || !slices.Contains(entry.Requires, "github-pr-flow")) {
			t.Fatalf("pr-to-main = %+v", entry)
		}
	}
	if len(entries) == 0 || entries[0].Group != order[0] {
		t.Fatalf("entries start with %+v, order %v", entries, order)
	}
}
func TestPromptMenuOnlyOffersSkillsAttachedToTheLaunch(t *testing.T) {
	library, err := NewLibrary(t.TempDir(), Config{Enabled: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, _, entries, available := library.PromptMenu("copilot-cli", []string{"jira-flow"})
	if len(entries) != 1 || !entries[0].Attached || entries[0].Group != "Jira" || !available["jira-flow"] {
		t.Fatalf("attached skill not offered: %+v, %v", entries, available)
	}
	_, _, entries, available = library.PromptMenu("opencode", nil)
	if len(entries) != 0 || len(available) != 0 {
		t.Fatalf("unattached skills offered: %+v, %v", entries, available)
	}
}

func TestMergePrecedenceAndMaterialize(t *testing.T) {
	high := Load(skillFS(map[string]string{"skills/alpha/SKILL.md": goodSkill, "skills/alpha/high.txt": "h"}), SourceLocal, "high")
	low := Load(skillFS(map[string]string{"skills/alpha/SKILL.md": goodSkill, "skills/alpha/low.txt": "l"}), SourceBundled, "low")
	merged := Merge([]Loaded{high, low})
	if len(merged) != 1 || merged[0].Source != SourceLocal {
		t.Fatalf("merged = %+v", merged)
	}
	root := t.TempDir()
	first, _, err := Materialize(root, merged)
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := Materialize(root, merged)
	if err != nil || first != second {
		t.Fatalf("not idempotent: %q %q %v", first, second, err)
	}
	for _, name := range []string{".claude-plugin/plugin.json", "plugin.json", "skills/alpha/SKILL.md", "skills/alpha/high.txt"} {
		if _, err := os.Stat(filepath.Join(first, filepath.FromSlash(name))); err != nil {
			t.Fatalf("missing %s: %v", name, err)
		}
	}
	changed, _, err := Materialize(root, Merge([]Loaded{low}))
	if err != nil || changed == first {
		t.Fatalf("different content must use a new folder: %q %v", changed, err)
	}
}

func TestLibraryPrepareSkipsPersonalAndDisabled(t *testing.T) {
	home := t.TempDir()
	personal := filepath.Join(home, "personal")
	if err := os.MkdirAll(filepath.Join(personal, "pr-to-main"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(personal, "pr-to-main", "SKILL.md"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	config := DefaultConfig()
	config.Repo = ""
	library, err := NewLibrary(filepath.Join(home, "tau"), config, map[string][]string{
		"claude-code": {personal},
		"codex":       {personal},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := library.SetEnabled("app-screenshot", false); err != nil {
		t.Fatal(err)
	}
	dir, names, _, err := library.Prepare("claude-code", "claude-launch")
	if err != nil || dir == "" {
		t.Fatalf("prepare: %q %v", dir, err)
	}
	for _, name := range names {
		if name == "pr-to-main" || name == "app-screenshot" {
			t.Fatalf("%s must be skipped, got %v", name, names)
		}
	}
	if !library.Available("claude-code")["pr-to-main"] {
		t.Fatal("personal skill must count as available")
	}
	codexDir, codexNames, _, err := library.Prepare("codex", "codex-launch")
	if err != nil || codexDir == "" {
		t.Fatalf("prepare Codex skills: %q %v", codexDir, err)
	}
	if len(codexNames) == 0 {
		t.Fatal("expected bundled Codex skills")
	}
	for _, name := range codexNames {
		if name == "pr-to-main" {
			t.Fatalf("personal Codex skill must not be shadowed: %v", codexNames)
		}
	}
	if _, err := os.Stat(filepath.Join(codexDir, ".agents", "skills", codexNames[0], "SKILL.md")); err != nil {
		t.Fatalf("missing Codex Agent Skill: %v", err)
	}
	if _, err := os.Stat(filepath.Join(codexDir, ".claude-plugin", "plugin.json")); !os.IsNotExist(err) {
		t.Fatalf("Codex skill folder must not be a Claude plugin, got %v", err)
	}
	otherCodexDir, _, _, err := library.Prepare("codex", "other-codex-launch")
	if err != nil || otherCodexDir == codexDir {
		t.Fatalf("Codex launches must get isolated skill folders: %q %q %v", codexDir, otherCodexDir, err)
	}
	reopened, _ := NewLibrary(filepath.Join(home, "tau"), config, nil)
	for _, entry := range reopened.List("claude-code") {
		if entry.Name == "app-screenshot" && entry.Enabled {
			t.Fatal("disabled state must persist")
		}
	}
}

func TestNewLibraryRejectsInvalidStateWithoutOverwritingIt(t *testing.T) {
	config := DefaultConfig()
	config.Repo = ""

	t.Run("malformed JSON", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "skills-state.json")
		original := []byte(`{"disabled":["app-screenshot"],`)
		if err := os.WriteFile(path, original, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := NewLibrary(dir, config, nil); err == nil {
			t.Fatal("malformed state must fail library initialization")
		}
		if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, original) {
			t.Fatalf("malformed state changed: %q, %v", got, err)
		}
	})

	t.Run("unreadable path", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, "skills-state.json"), 0o700); err != nil {
			t.Fatal(err)
		}
		if _, err := NewLibrary(dir, config, nil); err == nil {
			t.Fatal("a directory at the state path must not be treated as first run")
		}
	})
}

func TestSetEnabledKeepsMemoryAndPersistedStateWhenSaveFails(t *testing.T) {
	config := DefaultConfig()
	config.Repo = ""
	dir := filepath.Join(t.TempDir(), "tau")
	library, err := NewLibrary(dir, config, nil)
	if err != nil {
		t.Fatal(err)
	}
	blocker := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(blocker, []byte("block"), 0o600); err != nil {
		t.Fatal(err)
	}
	library.dir = filepath.Join(blocker, "tau")
	if err := library.SetEnabled("app-screenshot", false); err == nil {
		t.Fatal("expected preference persistence to fail")
	}
	assertSkillEnabled(t, library, "app-screenshot", true)
	library.dir = dir
	if err := library.SetEnabled("app-screenshot", false); err != nil {
		t.Fatalf("retry preference persistence: %v", err)
	}

	reopened, err := NewLibrary(dir, config, nil)
	if err != nil {
		t.Fatal(err)
	}
	assertSkillEnabled(t, reopened, "app-screenshot", false)
}

func TestConcurrentSetEnabledPersistsBothChanges(t *testing.T) {
	config := DefaultConfig()
	config.Repo = ""
	dir := filepath.Join(t.TempDir(), "tau")
	library, err := NewLibrary(dir, config, nil)
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	errorsFound := make(chan error, 2)
	var group sync.WaitGroup
	for _, name := range []string{"app-screenshot", "repository-cleanup"} {
		group.Add(1)
		go func(name string) {
			defer group.Done()
			<-start
			errorsFound <- library.SetEnabled(name, false)
		}(name)
	}
	close(start)
	group.Wait()
	close(errorsFound)
	for err := range errorsFound {
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"app-screenshot", "repository-cleanup"} {
		assertSkillEnabled(t, library, name, false)
	}
	reopened, err := NewLibrary(dir, config, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"app-screenshot", "repository-cleanup"} {
		assertSkillEnabled(t, reopened, name, false)
	}
}

func TestParseRepoAndRef(t *testing.T) {
	if _, _, err := ParseRepo("https://github.com/mgerdov-igt/ai-cookbook"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"http://github.com/a/b", "https://evil.com/a/b", "https://github.com/a", "https://github.com/a/b/c", "git@github.com:a/b"} {
		if _, _, err := ParseRepo(bad); err == nil {
			t.Fatalf("%q must be rejected", bad)
		}
	}
	if ValidRef("../x") || ValidRef("a b") || !ValidRef("feature/x-1") {
		t.Fatal("ref validation wrong")
	}
}

func tarball(t *testing.T, entries []tar.Header, bodies []string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	gz := gzip.NewWriter(&buffer)
	archive := tar.NewWriter(gz)
	for index, header := range entries {
		if header.Typeflag == tar.TypeReg {
			header.Size = int64(len(bodies[index]))
		}
		if err := archive.WriteHeader(&header); err != nil {
			t.Fatal(err)
		}
		if header.Typeflag != tar.TypeReg {
			continue
		}
		if _, err := archive.Write([]byte(bodies[index])); err != nil {
			t.Fatal(err)
		}
	}
	archive.Close()
	gz.Close()
	return buffer.Bytes()
}

func fakeGitHub(t *testing.T, sha string, archive []byte) (*Remote, *int) {
	t.Helper()
	calls := new(int)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*calls++
		switch {
		case strings.HasPrefix(r.URL.Path, "/repos/o/r/commits/"):
			if r.Header.Get("If-None-Match") == `"e1"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", `"e1"`)
			_, _ = w.Write([]byte(sha))
		case strings.HasPrefix(r.URL.Path, "/o/r/tar.gz/"):
			_, _ = w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return &Remote{Owner: "o", Repo: "r", Ref: "main", API: server.URL, Codeload: server.URL, Client: server.Client()}, calls
}

const testSHA = "0123456789abcdef0123456789abcdef01234567"

func TestRemoteLatestUsesETag(t *testing.T) {
	remote, _ := fakeGitHub(t, testSHA, nil)
	sha, etag, changed, err := remote.Latest(context.Background(), "")
	if err != nil || !changed || sha != testSHA || etag != `"e1"` {
		t.Fatalf("first: %q %q %v %v", sha, etag, changed, err)
	}
	_, _, changed, err = remote.Latest(context.Background(), etag)
	if err != nil || changed {
		t.Fatalf("second must be not modified: %v %v", changed, err)
	}
}

func TestRemoteFetchExtractsOnlyWantedFiles(t *testing.T) {
	archive := tarball(t, []tar.Header{
		{Name: "r-sha/tau-shell.yaml", Typeflag: tar.TypeReg},
		{Name: "r-sha/skills/alpha/SKILL.md", Typeflag: tar.TypeReg},
		{Name: "r-sha/docs/big.md", Typeflag: tar.TypeReg},
	}, []string{"version: 1\n", goodSkill, "ignored"})
	remote, _ := fakeGitHub(t, testSHA, archive)
	dest := filepath.Join(t.TempDir(), "o-r", testSHA)
	if err := remote.Fetch(context.Background(), testSHA, dest); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dest, "skills", "alpha", "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dest, "docs")); err == nil {
		t.Fatal("files outside skills/ must not be extracted")
	}
}

func TestRemoteFetchRejectsUnsafeArchives(t *testing.T) {
	cases := map[string][]tar.Header{
		"symlink":   {{Name: "r-sha/skills/a/link", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"}},
		"backslash": {{Name: `r-sha/skills/..\evil`, Typeflag: tar.TypeReg}},
		"too large": {{Name: "r-sha/skills/a/big", Typeflag: tar.TypeReg}},
	}
	for name, headers := range cases {
		body := "x"
		if name == "too large" {
			body = strings.Repeat("x", maxSkillFileBytes+1)
		}
		remote, _ := fakeGitHub(t, testSHA, tarball(t, headers, []string{body}))
		dest := filepath.Join(t.TempDir(), "o-r", testSHA)
		if err := remote.Fetch(context.Background(), testSHA, dest); err == nil {
			t.Fatalf("%s archive must be rejected", name)
		}
		if _, err := os.Stat(dest); err == nil {
			t.Fatalf("%s: partial extract left behind", name)
		}
	}
}

func TestLibraryCheckApplyAndFallback(t *testing.T) {
	archive := tarball(t, []tar.Header{
		{Name: "r-sha/tau-shell.yaml", Typeflag: tar.TypeReg},
		{Name: "r-sha/skills/alpha/SKILL.md", Typeflag: tar.TypeReg},
	}, []string{"version: 1\nskills: [alpha]\n", goodSkill})
	remote, _ := fakeGitHub(t, testSHA, archive)
	library, err := NewLibrary(t.TempDir(), DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	library.remote = remote
	if err := library.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if status := library.Status(); !status.UpdateAvailable || status.Source != SourceBundled {
		t.Fatalf("before apply: %+v", status)
	}
	if err := library.Apply(context.Background()); err != nil {
		t.Fatal(err)
	}
	status := library.Status()
	if status.UpdateAvailable || status.Source != SourceCookbook || status.Applied != short(testSHA) {
		t.Fatalf("after apply: %+v", status)
	}
	found := false
	for _, entry := range library.List("claude-code") {
		found = found || (entry.Name == "alpha" && entry.Source == SourceCookbook)
		if entry.Source == SourceBundled {
			t.Fatalf("an applied cookbook must replace the bundled skills, got %q from bundled", entry.Name)
		}
	}
	if !found {
		t.Fatal("applied cookbook skill missing from list")
	}
	remote.API = "http://127.0.0.1:1"
	remote.Client.Timeout = 0
	if err := library.Check(context.Background()); err == nil {
		t.Fatal("offline check must report failure")
	}
	if status := library.Status(); status.Source != SourceCookbook || status.Message == "" {
		t.Fatalf("offline must keep applied snapshot and say why: %+v", status)
	}
}

func TestApplyKeepsPreviousSnapshotWhenStateSaveFails(t *testing.T) {
	archive := tarball(t, []tar.Header{
		{Name: "r-sha/tau-shell.yaml", Typeflag: tar.TypeReg},
		{Name: "r-sha/skills/alpha/SKILL.md", Typeflag: tar.TypeReg},
	}, []string{"version: 1\nskills: [alpha]\n", goodSkill})
	remote, _ := fakeGitHub(t, testSHA, archive)
	library, err := NewLibrary(t.TempDir(), DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	library.remote = remote
	if err := library.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(library.statePath(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := library.Apply(context.Background()); err == nil {
		t.Fatal("expected applied-state persistence to fail")
	}
	status := library.Status()
	if status.Source != SourceBundled || status.Applied != short(library.bundledSHA()) || status.Message == "" {
		t.Fatalf("failed apply changed active snapshot or hid its error: %+v", status)
	}
	for _, entry := range library.List("claude-code") {
		if entry.Name == "alpha" && entry.Source == SourceCookbook {
			t.Fatal("failed apply made the downloaded cookbook snapshot active")
		}
	}
	if err := os.Remove(library.statePath()); err != nil {
		t.Fatal(err)
	}
	if err := library.Apply(context.Background()); err != nil {
		t.Fatalf("retry apply: %v", err)
	}
	if status := library.Status(); status.Source != SourceCookbook || status.Message != "" {
		t.Fatalf("retry did not activate and persist the snapshot: %+v", status)
	}
}

func assertSkillEnabled(t *testing.T, library *Library, name string, enabled bool) {
	t.Helper()
	for _, entry := range library.List("claude-code") {
		if entry.Name == name {
			if entry.Enabled != enabled {
				t.Fatalf("skill %q enabled = %t, want %t", name, entry.Enabled, enabled)
			}
			return
		}
	}
	t.Fatalf("skill %q not found", name)
}

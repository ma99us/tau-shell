# Cookbook skill sync playbook

TauShell ships a bundled copy of the ai-cookbook skills
(`internal/skills/bundled`) and can apply newer cookbook snapshots at run
time ([skill library](05-plugin-system.md#skill-library)). The sync copies the
cookbook's `THIRD-PARTY-NOTICES.md` when present. It keeps Markdown links
relative when their targets are also bundled; otherwise, links to existing
cookbook files are pinned to the source commit. Run this playbook whenever the
ai-cookbook changes its skills, their metadata, or `tau-shell.yaml`, and before
a TauShell release.

Goal: the bundled copy matches a known cookbook commit, TauShell understands
every structure the cookbook now uses, and nothing in TauShell still names a
skill the cookbook renamed or retired.

## 1. Prepare

- Check out the cookbook next to this repo (the script default is
  `..\ai-cookbook`), on its default branch, clean and pulled.
- Start TauShell work from a clean `main`.
- Note the old and new commits:
  - old: `commit:` in `internal/skills/bundled/SOURCE`;
  - new: `git -C ..\ai-cookbook rev-parse HEAD`.

## 2. Find what changed

```powershell
pwsh scripts\sync-cookbook-skills.ps1 -Check      # exit 1 = bundled copy is stale
git -C ..\ai-cookbook log --oneline <old>..HEAD -- skills tau-shell.yaml
git -C ..\ai-cookbook diff --name-status -M <old>..HEAD -- skills tau-shell.yaml
git -C ..\ai-cookbook diff <old>..HEAD -- tau-shell.yaml
git -C ..\ai-cookbook diff <old>..HEAD -G "^\s*(metadata|[a-z-]+):" -- "skills/*/SKILL.md"
```

The `-M` listing shows added (`A`), deleted (`D`) and renamed (`R`) skill
folders. The last command shows front-matter changes.

## 3. Classify each change

| Change in the cookbook | What TauShell needs |
|---|---|
| Skill text only | Nothing beyond the sync. |
| New skill | It must be listed under `skills:` in `tau-shell.yaml`; only listed skills are bundled and exposed. Check its `metadata.sdlc-stage`. |
| Renamed or retired skill | Search this repo for the old name (step 4). The applied snapshot replaces the bundled copy, so users stop seeing it after they apply the update. |
| New `metadata.sdlc-stage` value | The menu shows it with a capital letter (`ship` becomes **Ship**), ordered by the manifest `skills:` list. Update the expected groups below and in the tests that assert them. |
| Unreadable `metadata` | The skill gets no stage and lands in **Other**; it is never rejected. Report it to the cookbook. |
| New `tau-shell.yaml` top-level key | TauShell warns and ignores it (`Manifest` in `internal/skills/skills.go` reads `version`, `skills`, `presets`, `groups`). Implement it only if TauShell should act on it. Older TauShell builds reject unknown keys, so ship TauShell before the cookbook relies on one. |
| New preset field | `Preset` in `internal/presets/presets.go` reads `name`, `text`, `tools`, `submit`, `group`, `description`, `skill`. Add a field only with a use for it; update [YAML schema](18-yaml-schema.md). |
| New `SKILL.md` metadata key | TauShell reads `sdlc-stage` for grouping and `requires-skills` for warnings when an enabled skill's dependencies are unavailable or disabled. |
| `groups:` map added or changed | An explicit group beats a stage; one group per skill per source. Re-check the menu. |
| Preset `skill:` points to a renamed skill | The preset is hidden. Fix it in the cookbook, not here. |

## 4. Search TauShell for affected names

For every renamed, retired or new skill, search code, tests and docs:

```powershell
git grep -n -E "old-skill-a|old-skill-b" -- . ":(exclude)internal/skills/bundled"
```

Typical hits: `internal/skills/skills_test.go`, `docs/v2/05-plugin-system.md`,
`docs/v2/29-prompt-presets-plan.md`, `docs/README.md` and `AGENTS.md`. The
sync log at the end of this page names old skills on purpose; ignore it.
TauShell no longer keeps project copies of cookbook skills under
`.github/skills/`; link to `internal/skills/bundled/skills/<name>` instead.
Never edit the bundled copy by hand.

## 5. Sync

```powershell
pwsh scripts\sync-cookbook-skills.ps1             # rewrites bundled/ and SOURCE
pwsh scripts\sync-cookbook-skills.ps1 -Check      # must print "Bundled skills match the cookbook."
```

The script copies only the skills listed in `tau-shell.yaml`, leaves out Python
caches (`__pycache__/`, `*.pyc`), normalizes text
files to LF UTF-8, and refuses NUL or non-UTF-8 text files.

## 6. Verify

```powershell
go test ./internal/skills/ ./internal/presets/
go test ./...
gofmt -l cmd internal                             # must print nothing
```

If frontend code changed: `npx tsc --noEmit`, `npm test` and
`npm run check:tokens` in `frontend/`.

In a built app (a separate executable, or the installed one after restarting
it with no sessions running):

- First check which skill copy the profile uses. Home's skills section shows
  the source and commit (`Library.Status`). An applied cookbook snapshot
  replaces the bundled copy completely, even when the bundled copy is newer.
  A profile with a snapshot from before the cookbook change keeps the old
  skills and groups until the user presses **Update skills (<commit>)**. Tell
  the user to update; checking the menu before that tests the old snapshot.
- Without starting the user's app, the same menu can be built headlessly: a
  throwaway Go test in `cmd/taushell` that calls `skills.NewLibrary` (on
  `~/.tau_shell` with the settings' `Skills.Resolve()`, and on an empty temp
  folder for the bundled copy), then `PromptMenu` with every enabled skill
  attached, then `presets.BuildMenu`, and logs `menu.Groups`. Both calls only
  read. Delete the test afterwards.
- Open the Prompt presets menu of a session with skills on. Groups appear in
  this order, each non-empty group once: **My prompts**, then the stage groups
  in manifest order, then **Templates**, then **Other**. Expected stage
  groups (2026-12-10): Plan, Build, Verify, Ship, Govern, Jira, Util.
- Every entry has a readable description hint.
- Renamed or retired skills are gone.
- Plugin folders under `~/.tau_shell/plugins/<harness>/<hash>` hold a
  content-hashed copy per skill set. Startup (`Library.GC`) removes those
  untouched for 30 days, so folders from before the update stay until then;
  check only that new launches use a new hash folder without retired skills.

Personal copies win over TauShell's copy by folder name. List the ones that
shadow a cookbook skill with
`bash <ai-cookbook>/skills/github-pr-flow/sync.sh --shadows` and tell the
user; TauShell does not detect identical personal copies.

## 7. Update docs, commit, push

- Update the docs touched in step 3 or 4, and add an entry to the sync log
  below.
- Commit the bundled copy separately from code changes, for example
  `chore(skills): sync bundled cookbook skills to 574358d` and
  `feat(skills): ...` for TauShell support.
- Push to `main` and wait for CI to pass.

## Sync log

Add the newest entry first: date, cookbook commit, what changed, follow-ups.

### 2026-12-11: cookbook a05a80e (24 skills)

- The bundled `plan-only` skill requires both approval of the finished plan
  and an explicit instruction to start. Its name and stage are unchanged.

### 2026-12-11: cookbook 4a53487 (24 skills)

- The only upstream commit since `10f34d2` changes CI; no skill, manifest or
  notice content changed. The refreshed bundle updates `SOURCE` and includes
  `THIRD-PARTY-NOTICES.md` so relative license links in bundled skills resolve.
- TauShell's sync script pins links to non-bundled files in copied Markdown to
  the exact cookbook commit.

### 2026-12-10: cookbook 574358d (24 skills)

- The cookbook became one AI SDLC suite: stages plan, build, verify, ship,
  govern, jira and util, declared in each `SKILL.md` as
  `metadata.sdlc-stage`. `tau-shell.yaml` lists skills in stage order and has
  no `groups:` map.
- Renamed or retired: `windows-screenshot` and `android-screenshot` became
  `app-screenshot`. The documentation workflows moved from
  `repository-governance` to `docs-governance`.
- New: `pr-split`, `pr-describe`, `plan-critique`, `pre-push`, `triage`,
  `jira-review`, `jira-ac-recheck`, `jira-size`, `jira-pi-planning`.
- TauShell changes (`23b1bd4`, `b88badf`):
  - `Skill.Stage` reads `metadata.sdlc-stage`. `mergeGroups` uses an explicit
    group first, else the capitalized stage, ordered by `Loaded.Order`.
  - An applied snapshot that loads at least one skill replaces the bundled
    copy; before, retired skills kept appearing.
  - The bundled preset description backfill (`menuPresets`) was removed; the
    cookbook supplies every description and puts templates in
    `group: Templates`.
  - The stale `.github/skills/repository-governance` copy was deleted; docs
    link to the bundled skills.
- Follow-ups:
  - Done in `c92f869`: warn when the user turns off a skill another skill
    lists in `metadata.requires-skills` (for example, turning off
    `github-pr-flow` breaks `pr-to-main` and `jira-to-pr`).
  - Menu groups, checked headlessly through `PromptMenu` and
    `presets.BuildMenu` (step 6), not in the app window: the bundled copy
    gives Plan(2), Build(1), Verify(2), Ship(4), Govern(4), Jira(4),
    Util(2), Templates(5) with 15 enabled skills attached. **Other** appears
    only for entries without a group, so it is absent here.
  - Found: this machine's profile had an applied snapshot `328b7eb` from
    before the change. Because an applied snapshot replaces the bundled copy,
    its menu showed every entry under **Other** and still listed
    `android-screenshot`; this lasts until **Update skills** is pressed. Whether a newer
    bundled copy should win over an older applied snapshot is an open
    product question.
  - Not verified: the menu in the app window itself. Old plugin folders such
    as `~/.tau_shell/plugins/copilot-cli/<hash>` are not removed on update;
    `Library.GC` deletes them after 30 days untouched.

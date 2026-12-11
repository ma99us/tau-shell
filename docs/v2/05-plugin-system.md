# Plugin System

## Phase 1

Harnesses are described by declarative YAML manifests: the five built-in ones
(Claude Code, GitHub Copilot CLI, GSD, OpenAI Codex CLI, OpenCode) are
embedded in the binary, and users can add their own in
`~/.tau_shell/harnesses/` (confirmed once per manifest content on Home). A
manifest declares data; log parsing stays in named Go readers that a manifest
selects by name. A general plugin manager and third-party code loading are
still later work. See [`23-adding-a-harness.md`](23-adding-a-harness.md) for
the schema, trust model and readers.

Each harness (manifest plus the generic adapter) provides:

- Harness identity, executable detection, version information, and declared
  minimum/tested version ranges.
- An initial launch command that uses a caller-supplied session UUID.
- A resume command that targets that same explicit UUID.
- Capability probes for the launch/resume options and adapter operations TauShell
  intends to use.
- A clear error when the executable is absent or the CLI does not support the required option.

The session manager owns persistence, process/ConPTY lifecycle, configuration,
and runtime state. Adapters provide harness-specific argv, resume checks,
discovery and optional capability metadata. Shared discovery policy filters
pre-launch IDs and atomically claims only an unambiguous candidate; adapters
own the harness-specific store enumeration and parsing. A harness with a
TauShell-chosen ID uses `StartArgs`/`ResumeArgs`; Codex/OpenCode instead expose
pre-launch `ExistingSessionIDs` and post-launch `DiscoverSessionID`. Discovery
still correlates by working directory and launch time; an external conversation
created after the baseline can remain indistinguishable and must not be claimed
when multiple candidates match.

Session YAML supports one ordered `launch_args` list of user-configured
harness options, applied to both fresh start and restore.
These are discrete process arguments, not a shell command string. The adapter
remains responsible for the mode-specific TauShell-managed session/resume
identifier and must prevent a configured argument from overriding that
identity. Generated session templates provide editable defaults for supported
harnesses.

### Version support and tool setup

Use the installed version rather than silently pinning, downgrading, or
updating a harness. Record minimum requirements and tested ranges per adapter;
warn when installed versions fall outside those ranges. Probe needed
capabilities and report missing/regressed features explicitly. A version
outside the tested range alone is not a reason to block launch if required
capabilities are present.

At startup, discover supported harness executables and versions. Missing
harnesses do not block the desktop app; the UI offers a user-confirmed install
through a known package source or an official vendor setup link. Verify
installation by detecting the executable and version again. Show the resolved
executable path alongside its version so users can identify which installation
won PATH resolution; do not silently prefer a newer or separately installed
copy.

## Historical CLI option snapshot

The versions below record earlier CLI-contract discovery; they are not the
current support or tested-version matrix. Use the built-in manifests in
[`internal/harness/manifest/builtin/`](../../internal/harness/manifest/builtin/) for current ranges,
and the [backlog](20-mvp-backlog.md#remaining-harness-live-verification-gaps) for live-verification
status.

| Harness | New managed conversation | Resume |
| --- | --- | --- |
| Claude Code | `claude --session-id <uuid>` | `claude --resume <uuid>` |
| GitHub Copilot CLI | `copilot --session-id <uuid>` | `copilot --resume <uuid>` |
| GSD (>= 1.12.0) | `gsd --session <path>` (TauShell-owned file under `~/.gsd/sessions/tau/`) | same `--session <path>` |
| OpenAI Codex CLI | `codex` (ID discovered from the rollout log) | `codex resume <id>` |
| OpenCode | `opencode` (ID discovered from `opencode.db`) | `opencode --session <id>` |

Codex and OpenCode choose their own conversation IDs. TauShell records the ID after launch by matching the new conversation to the session's working directory, skipping IDs owned by other sessions; an ambiguous match records nothing and the session shows "Resume ID unknown". Codex 0.166.0 was verified through TauShell and ConPTY: it created a resumable ID, answered prompts, stopped gracefully, restored the same conversation and recalled prior context. Its `task_started`/`task_complete` rollout events were observed as working/idle activity.

The locally installed Claude Code 2.1.263 and Copilot CLI 1.0.96-2 help output documents these options. This is CLI-contract discovery only; successful conversation restoration still requires a controlled integration test. Avoid `--continue` for managed restore because it selects the most recent session rather than TauShell's recorded session.

To add another harness, follow [`23-adding-a-harness.md`](23-adding-a-harness.md).

### Widget metadata

An adapter's `Spec.Widgets` (`internal/tools/tools.go`) declares the
quality-of-life actions TauShell may offer for a running session: slash
`Commands` (extendable per harness in `~/.tau_shell/config.yaml` or per session, see [`18-yaml-schema`](18-yaml-schema.md#command-shortcuts)), suggested `Models` for `/model <id>`, the `InterruptKeys` pressed in
order (Copilot CLI needs Esc twice; Claude Code one Esc), and the `CompactText`
command. The UI shows a widget only for adapters that declare it, and the
Model menu additionally requires the `--model` capability probe. These are
keystrokes typed into the harness, not a harness-confirmed action. If the
composer is empty, TauShell submits the action (unless the harness is waiting
for input); if it already contains a draft, TauShell appends the action and
leaves it unsent for the user to review. Desktop prompt presets with
`submit: false` only insert text for editing. A harness without
`/model <id>` (OpenCode) declares `model_picker` (the picker command, here
`/models`); each `models` entry is then typed into the picker search box and
confirmed with Enter (and a second Enter that accepts the default reasoning variant when the model has variants), and only with an empty composer. The
lists are the fallback: the Model menu merges them with models the installed harness reports and ranks them with MEI data when available (see [Model menu](#model-menu)). The lists are tied to the tested version range. Codex 0.166.0's declared command
widgets are limited to `/compact` and `/status`; its live test also verified
single-Esc interruption, opening the model picker, switching to another
available model, and successful compaction. `/new` and `/help` are not exposed
because their behavior was not verified. Adding a harness means declaring
verified actions or leaving `Widgets` nil, in which case the terminal has no
widgets.

The toolbar for a running session offers **Prompts**, **Commands**, **Model**,
**Compact** and **Interrupt**, plus the command palette (Ctrl+Shift+P) and tab
shortcuts (Ctrl+1..9, Ctrl+Tab / Ctrl+Shift+Tab). The Prompts, Queue, Commands
and Model fly-outs carry a heading (`ToolbarMenu` `heading`). Desktop prompt
presets come from `~/.tau_shell/prompts.yaml`, session YAML `presets:` and the
skill library (see the [preset schema](18-yaml-schema.md#prompt-presets) and
the [grouped presets plan](29-prompt-presets-plan.md)). The
Commands menu merges the manifest's `widgets.commands`, then `commands:` per
harness id in `~/.tau_shell/config.yaml`, then the session YAML's `commands:`
(`GetCommands` in `cmd/taushell/presets_windows.go`); both files are re-read
each time the menu opens, and "Edit commands..." opens `config.yaml`. The
idle/input decision reuses [attention detection](08-attention-detection.md);
when idle cannot be established, text is only inserted. Multiline and tabbed
insert-only presets require bracketed paste so text is not submitted by
accident.

Widget evidence and limits:

- Copilot CLI 1.0.104 (real ConPTY, probe removed afterwards): text followed by
  a separate Enter 150 ms later was accepted and answered; `/model` opened the
  picker and Esc closed it; a single Esc did not interrupt a working Copilot,
  two Escs 250 ms apart did, so its `InterruptKeys` are two Esc presses;
  `/compact` sent while working is queued by the harness, which is why delivery
  is insert-only unless the harness is idle.
- Claude Code's slash commands, `/model` and Esc interrupt were not verified
  live (an earlier attempt hit a provider 401; later checks with a working login
  did not cover them). Its command list comes from Claude Code's documented
  built-ins.
- The built-in command lists were extended from each harness's own answer to a
  "most useful slash commands" prompt, plus `/insights` and `/chronicle tips`.
  Verified from the command line only: Claude Code `/insights` generates a
  report. `/chronicle tips` is interactive-only, and the Codex additions
  (`/new`, `/diff`, `/review`, `/init`) could not be confirmed (HTTP 403 from
  the API). Typing these from the menu into a live session is not verified.
- There is no general success confirmation from the harness. The packaged
  toolbar, palette and shortcuts have not been driven end to end; frontend unit
  tests cover draft-aware delivery.

### Model menu

The Create dialog has no Model field; add `--model <value>` to the launch
arguments instead. The **Model** menu (toolbar and palette) is shown only for
harnesses that declare widgets and whose `--model` capability probe succeeded.
It types `/model <id>`, or `/model` alone to open the harness's own picker, and
reports that the text was sent, not that it was applied. Separately, the top bar
shows the last model recorded in the harness's own session records, read-only;
that is not confirmation that a particular command succeeded. The manifest's
`widgets.models` entries are suggestions only: a custom ID can be entered, and
availability depends on the account.

The menu lists "Top coding models (MEI)" (first 8, with score and cost
badges), then other models, then the custom ID form. Code: `internal/mei`
(fetch, parse, cache, snapshot), `internal/models` (matcher, per-harness probes,
probe cache), `cmd/taushell/models_windows.go` (`ListModels`, `RefreshModels`).

- MEI (https://git-aarvin.github.io/mei/) has no JSON API; TauShell parses the
  ranking table in the page HTML. The fetch is background-only (startup, hourly
  checks, refreshed daily), https to that host only, 10 s timeout, 2 MB cap. A
  page that does not validate never replaces good data. Failures back off 1 h,
  3 h, 12 h, then daily. There is no setting to turn the fetch off yet.
- Data order: cache (any age, shown as "as of <date>", flagged stale after
  72 h), then the embedded snapshot (`internal/mei/snapshot.json`, regenerate
  with `$env:MEI_UPDATE_SNAPSHOT='1'; go test ./internal/mei -run
  TestGenerateSnapshot`), then the unranked manifest list. The menu always
  renders and sending always works.
- Availability probes (daily, background): Codex `debug models` and OpenCode
  `models --verbose` replace the manifest list; Claude Code `settings.json` pins
  and Copilot CLI `recentModelIds` are added to it. GSD uses the manifest list.
- Matching MEI names to harness ids is heuristic; an ambiguous model stays
  unranked. Ranking is relative: small gaps are not meaningful.

Verified: Go and frontend unit tests; live probes through installed Codex (9
models), OpenCode (60) and Claude Code. Copilot CLI 1.0.104 through the real
manager and ConPTY: `/model auto` and `/model claude-haiku-5.5` changed the model
and footer, and bare `/model` opened the picker. Codex 0.166.0 opened the picker
and switched to another model in its signed-in catalog; the next turn's rollout
confirmed it. OpenCode's picker switch is covered in the
[backlog](20-mvp-backlog.md#remaining-harness-live-verification-gaps). Not
verified: Claude Code `/model`, the menu in a real window, and that the
OpenCode picker selects the intended provider when names repeat.

### Skill library

`internal/skills` provides one harness-neutral skill library. Sources, first
match wins: local folders (`skills.local_sources`), the applied GitHub snapshot
(`skills.repo`, default the ai-cookbook repo; its `tau-shell.yaml` lists the
exposed skills and prompt presets, with optional `skill:` gating), then the
bundled snapshot (`internal/skills/bundled`, refreshed with
`scripts/sync-cookbook-skills.ps1`; follow the
[cookbook skill sync playbook](30-cookbook-skill-sync.md)). The bundled snapshot is only a fallback:
once an applied snapshot loads at least one skill, the bundled one is left out,
so skills the cookbook renamed or retired disappear with the update. Skills the
user already has personally (Claude `~/.claude/skills`, Copilot
`~/.copilot/skills`, `~/.agents/skills`) are left out so the personal copy wins.

Desktop prompt groups come from each skill's `metadata.sdlc-stage` in its
`SKILL.md` (`ship` becomes **Ship**), ordered by the manifest's `skills:` list.
The manifest can still declare `groups:` as an ordered mapping from domain
names to skill IDs to override that, for example `Jira flows: [jira-flow,
jira-to-pr]`. A source can place a skill in only one group. The highest
priority source that assigns a skill wins, and an explicit group beats a stage.
An unlinked preset can set its own `group:` (use an empty list in `groups:` to
set its section order) and presets can supply a short `description:`.
Entries with neither a group nor a stage go in **Other**. A `metadata` value
TauShell cannot read gives no stage; it never rejects the skill.
A skill can list the skills it calls in `metadata.requires-skills` (a comma
list or a YAML list). When an enabled skill needs one that is turned off or
that no source offers, the library status (Home) warns, naming both; a
personal copy counts as available. TauShell never turns a skill on by itself.

The Home Skills panel uses the same groups, in the same order, with **Other**
last (`Library.List` returns each skill's group and `requires-skills`). Each
skill shows its description, a note when a personal copy is used or it comes
from a source other than the active one, and an amber edge with "Needs <skill>
(turned off)" or "(not offered)" when the requirement check fails. The panel
has a search over names, descriptions and group names, an All / On / Off /
Needs attention filter (the last appears only when something needs
attention), per-group "n of m on" counts, and collapsible groups whose folded
state is kept in WebView storage (`taushell.skill-groups.v1`); a search or
filter opens folded groups without changing that state. There is no per-group
toggle: turning a whole stage off could break skills in other stages.
Unknown top-level keys and references to unknown skills produce source
warnings; invalid group definitions invalidate the source. Older TauShell
versions reject these new keys, so update TauShell before applying a cookbook
snapshot that uses them.

At launch and resume the session manager asks the library for a content-hashed
plugin folder (`.claude-plugin/plugin.json`, `plugin.json`, `skills/<name>`) and
appends the adapter's declared skill-directory option. Copilot CLI and Claude
Code use `--plugin-dir <dir>`. Codex uses `--add-dir <dir>` and receives a
per-launch `.agents/skills` copy so it cannot modify a shared skill snapshot.
The route is skipped when the session sets `skills: false`, when the adapter
has no verified route, when the relevant CLI help does not list the option, or
when preparing fails; each case is logged and never blocks launch. Codex
0.166.0's native project and additional-directory discovery were first checked
with disposable `codex exec --ephemeral` probes; the TauShell per-launch skill
route then returned its expected response in the live ConPTY test. That test
uses and removes a temporary Codex profile trusting only its disposable
project. Copilot CLI 1.0.105 lists skills; Claude Code 2.1.312 validates the
manifest only. Resume with skill directories and same-name duplicates across
sources remain untested.

Future adapters may add supported actions and state hints, but tool-specific behavior must remain out of the core session manager.

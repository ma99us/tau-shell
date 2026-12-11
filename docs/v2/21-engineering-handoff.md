# Engineering Handoff

**Updated:** 2026-11-07
**Project state:** Phase 1 desktop migration in progress; not release-ready.

This is the implementation handoff for the next engineering session. Lasting
constraints are in "Product boundaries", "Gotchas and settled boundaries" and
"Do not overstate current readiness"; "Verified on the current Windows 10
development machine" and "Recommended next actions" are dated snapshots, so
recheck them against the tree. Prefer the numbered docs and AGENTS.md as default
context. The
active product and engineering requirements are in `docs/v2/`; earlier desktop
interaction decisions and the original feasibility gate are recorded historically in
`docs/v1/08-UI-Design.md` and `docs/v1/09-UI-Implementation-Plan.md`.

For the open architecture-cleanup findings, priorities, safeguards, and
regression-test plans, see the
[architecture audit handoff](26-architecture-audit-handoff.md).

## WSL runtime status

Built (Phases 1-5): the `internal/runtime` seam, WSL launch and process cleanup,
per-session home readers, git inside the distro, files drawer over UNC, skills,
runtime picker and badge, frozen clone runtime, optional PowerShell 7, WSL and
distro install/update actions, and update-available detection. Live-verified on
one machine (WSL 2.6.2, Ubuntu) with Claude Code and Copilot CLI only.

Open gaps are tracked only in [`docs/wsl/06-backlog.md`](../wsl/06-backlog.md)
(section 2a is the short list); do not restate them here.

## Product boundaries

- Phase 1 is a local Windows desktop app using PowerShell 7 through ConPTY. An
  experimental per-session WSL2 runtime also exists (`internal/runtime`); see
  "WSL runtime status" below and [`docs/wsl/`](../wsl/).
- Session intent lives in human-editable YAML; runtime and harness resume state
  live separately in SQLite.
- Claude Code, GitHub Copilot CLI, GSD, OpenAI Codex CLI and OpenCode have
  built-in launch/restore adapters. The last three were added after the others
  (GSD 1.18.0 currently installed for probing; manifest-tested range starts at
  1.22.0; Codex 0.166.0 and OpenCode 1.19.5). Codex and OpenCode use discovered
  resume IDs (`Adapter.DiscoverSessionID`); GSD uses a TauShell-owned session
  file path. Codex rollout discovery and assistant response parsing have been
  probed live, while unit tests cover argv shapes, rollout parsing, activity
  events, OpenCode database discovery (temp fixtures, including the Windows
  `file:` read-only SQLite path), GSD/Codex usage parsing, OpenCode usage
  ingestion, and OpenAI prices.
  Live results (opt-in `TAUSHELL_LIVE=gsd|opencode|codex go test
  ./internal/sessionhost -run TestLiveHarness`, drives the real manager and
  ConPTY): OpenCode and GSD launch, accept injected prompts, record their
  resume ID (OpenCode ~14 s via read-only `opencode.db`; GSD session file),
  report the current model, stop gracefully (`/exit` or `/quit`, about 1 s)
  and restore into the earlier conversation. GSD 1.18.0 additionally passed
  live model/thinking detection (`medium`), usage recording, working/idle
  activity, restored conversation recall, model picker selection and return to
  the original model, successful compaction with sufficient disposable
  history, and single-Esc interruption of a controlled tool call. Selecting
  the alternate model changed the recorded model, but its follow-up reply was
  not verified. A disposable project skill returned its sentinel once with
  project preferences configured; repeated probes were inconsistent, so native
  skill loading is not considered reliable. The skill probe is opt-in because
  a missing skill can cause the harness to search the filesystem. GSD 1.18.0
  is below the manifest-tested range; its installed help documents `--thinking`
  and not `--yolo`, and TauShell launches it with no default arguments. OpenCode
  exits non-zero after `/exit` and `pwsh -Command` propagates that, so a
  requested quit with a non-zero exit is reported as stopped. OpenCode's
  model replies and usage/cost ingestion remain unproven (its free model
  returned Forbidden from this network). Codex 0.166.0
  passed the opt-in live ConPTY test: TauShell attached a custom skill and
  received its sentinel response, observed working and idle activity, captured
  usage, stopped gracefully, restored the same conversation, and verified
  cross-turn recall. The test trusts only its disposable project through a
  temporary Codex profile, which is removed afterward. Codex skills use
  isolated `.agents/skills` copies passed through `--add-dir`; the harness can
  modify that copy. A restored session also returned the TauShell skill's
  expected response. Codex 0.166.0's live probe verified single-Esc
  interruption, `/status`, `/compact`, opening the model picker and switching
  to another available model. Only `/status` and `/compact` are exposed as
  command widgets; `/new` did not prove a distinct conversation was created,
  and `/help` was not verified. See "Remaining: harness live verification
  gaps" in `20-mvp-backlog.md`.
- The desktop app is the only interactive TauShell interface. Bubble Tea has
  been removed. `list`, `start <session-id>`, and `restore <session-id>` remain
  standalone commands.
- The desktop opens Home by default. Per-session `auto_resume` and global
  `auto_resume_all` are opt-in and restore only stopped sessions with a saved
  harness ID and no resume warning.
- Windows 10 terminal encoding, Unicode/emoji bytes, ANSI output, and
  provider-preserving output remain requirements. TauShell must not rewrite
  harness output.
- Do not add remote access, mobile integration, or web dashboards in Phase 1.
  Local attention alerts (taskbar flash and Windows toast) are in Phase 1; see
  `22-local-attention-notifications.md`. Do not inspect or modify `docs/.todo`.

## Current implementation

- `cmd/taushell/main_windows.go` routes no-argument launch to the desktop app
  and keeps the CLI commands available.
- `cmd/taushell/desktop_windows.go` checks the Evergreen WebView2 registry
  registration before host startup; creates a Wails window with embedded
  frontend assets; binds session operations; exposes directory selection;
  detects tool executables and versions; and confirms app close when sessions
  are running. Its Wails close callback returns immediately while confirmation
  and session stopping run asynchronously, avoiding a blocked native message
  loop. The Home tool inventory shows the resolved executable path and
  detected version so PATH precedence is visible. The shutdown prompt uses
  Yes/No responses and defaults safely to No.
  Sessions can be deleted from Home cards and the sidebar (`x`, with a
  confirmation warning): `DeleteSession` removes the YAML and the runtime row,
  refuses running/starting sessions, and never touches the harness's own data
  or the working directory.
  Sidebar rows and tabs show a state icon (`StateIcon` in `sessionVisuals.tsx`):
  spinner = working, solid green = quiet, grey = not running, red = failed. A
  quiet session that was not selected+focused glows amber ("unseen") until
  selected or typed in. Signals
  are harness-specific (`frontend/src/attention.ts`), never whole-screen
  comparison: Copilot CLI = its interrupt control ("esc esc interrupt",
  "ctrl+c interrupt"; Fusion's ctrl+c form seen in a screenshot) / "? help"
  footer, read from normalized bounded `footer` lines (at most the last 8
  visible rows, drafts excluded; mode labels and active background-agent
  counts tolerated by unit tests, not all verified live) and, for "waiting for
  your answer", the selection-prompt footer "enter to select ... esc to
  cancel" (verified live
  on Copilot CLI 1.0.103 with a permission prompt in a session started without
  `--yolo`; shown as an orange square, glowing until seen, cleared when the
  prompt is answered). Other Copilot pickers share that footer and are also
  treated as waiting for input. Claude Code = terminal title (braille
  spinner = working, U+2733 = idle; verified live on 2.1.316 with a
    working login: idle `✳ Claude Code`, working animates U+25D0-25D3 as well as
    braille, and the title stays `✳` while a permission prompt is open, so it
    cannot signal input). Its "needs input" cue uses the same bounded footer
    reader: "Enter to confirm ... Esc to cancel" (trust-folder),
    "Esc to cancel · Tab to amend" (shell and file-edit permissions),
    "Enter to select ... Esc to cancel" (questions) and "/plan to preview"
    (plan approval); all captured live. Visible input cues take precedence,
  then a working signal from either the screen or a fresh activity reader
  (Copilot Fusion defers log turn events), then idle.
  GSD and Codex have activity readers. Output timing is used only when a
  harness declares neither cues nor an activity reader, currently OpenCode;
  output within 400 ms of a keystroke is ignored as echo. "Quiet" is not
  proof the harness awaits input. OpenCode observations (2026-11-03, raw
  output only, not enough for cues): idle title `OpenCode`; the title becomes
  `OC | <topic>` after the first prompt and stays, so it cannot signal state;
  while a reply streams a `⬝`/`■` bar is drawn above the footer, and the
  reply ends with `· <seconds>s`. The rendered idle/working screens were not
  captured, so no OpenCode cue is shipped. Live check (2026-11-03, disposable
  profile, Claude Code, driven with UI Automation and `ctl`): the History
  drawer lists both conversations of a session (latest badge, id, model,
  tokens), filters by text, copies the id, disables Resume while the session
  runs, and choosing an older conversation in the confirm dialog restarted
  the session on it; `ctl start --restore` resumed the latest one. The Queue
  menu sent queued prompts one at a time in order once idle, held the rest
  while the harness worked, removed and cleared items, and audited "queue
  send". The Queue menu does not exist for a stopped session. Not covered:
  a queue paused by a draft in the prompt (typing into xterm could not be
  automated). Right-clicking a preset in the Prompts menu offers "Send now"
  and "Queue"; Queue appends the preset text through the same
  `enqueuePrompt` path as the Queue menu, so the usual idle, draft and
  permission-prompt guards apply (disabled for harnesses without an idle
  cue). Not verified in a real window. Ctrl+Enter in the terminal (all
  harnesses) moves the typed draft to the queue and is never passed to the
  harness. Earlier builds passed it through whenever the draft read as
  empty, and xterm sends Ctrl+Enter as a plain Enter, so the prompt was
  submitted. Copilot CLI 1.0.124 drafts were captured through ConPTY
  (2026-12-10, disposable folder, nothing submitted) and replayed in a
  headless xterm. The input sits between two full-width rules, with wrapped
  rows indented; the old reader saw only the first row and scanned 12 rows,
  so a tall draft read as empty. The ruled reader reads every row. The box
  stops growing at rows/2 - 2 rows (24, 40 and 60-row terminals) and then
  scrolls, hiding part of the draft, so a box at that height is refused
  with a notice instead of being queued. Short and wrapped drafts were cleared
  by the queue's Backspaces; a draft at the cap was not. Not verified in a
  real TauShell window. Copilot
  sends only topic titles, no BEL/OSC 9/777/133.
  Frontend unit tests cover attention helpers and shared send planning; React
  component and packaged-widget lifecycle behavior does not yet have direct
  component tests.
  The session name is optional: when blank, `CreateSession` uses the project
  name from `package.json`, `go.mod`, `Cargo.toml`, or `pyproject.toml` in the
  folder, else the folder name, adding suffixes such as (2) and (3) on
  collisions.
  Session creation returns its never-started snapshot from the
  validated configuration after saving, without rereading the full session
  list; an unrelated listing failure can no longer make a successful save look
  like a failed create. Desktop tests cover the returned snapshot, persisted
  launch arguments, no-list behavior, invalid configuration, and duplicate-ID
  rejection without overwriting an existing YAML file.
- `frontend/` contains the React launcher, session creation form, Home tool
  inventory, local tab-order/selection storage, xterm.js panes, and typed
  frontend bridge declarations. Start and restore now open and size the
  xterm.js pane before launching the harness so initial output has a mounted
  terminal to receive it.   Closing a live tab now asks to interrupt the session, so a running session always
  keeps its xterm pane mounted; the buffer continues receiving output and the
  screen is reused when its tab is reselected. Built assets are embedded
  from `cmd/taushell/frontend/dist/`; build the frontend before Go compilation.
- Optional Node.js/npm and Git for Windows appear as general Home tools and do
  not gate Home. Existing PATH installs are used until a TauShell-managed
  version is active; managed Node/Git paths then take precedence in the
  TauShell process only. Node uses a verified current-LTS ZIP and per-user npm
  prefix; Git uses full PortableGit. A non-elevated live smoke verified Node
  26.13.0, Git for Windows 2.56.0.windows.4, a local npm CLI shim launched
  through PowerShell 7, and `git init` under a Unicode/spaced temp path. No
  user/machine PATH registry values changed. npm installs are separately
  confirmed after the Node prerequisite, and use `node.exe` with npm's CLI JS
  entry point to preserve argv across Windows paths with spaces. Node below 22
  is below minimum; broader runtime/package compatibility is not claimed.
- `internal/sessionhost/manager_windows.go` owns the desktop session lifecycle:
  session listing, start/restore/fresh, ConPTY output events, terminal input
  and resize, exit supervision, and bounded graceful/forced shutdown. Fake
  process tests now cover concurrent session I/O and resize, graceful and
  forced shutdown, cleanup, restore failure without losing the saved harness
  session ID, manager-close idempotence, supervisor completion, and retry after
  stop timeout or database-close failure. A running runtime record without a
  process ID and an abandoned `starting` record are reconciled to failed
  without discarding their harness resume IDs. A live recorded process owned
  by another window remains marked running but not `RunningHere`. Manager-close
  tests also verify the output pipe handles close and manager supervisor
  goroutines return to their baseline. Desktop close-path tests keep the window
  open when listing sessions fails and retry a forced-stop notice if its native
  dialog fails.
- `internal/session/` validates strict YAML, safely creates session files,
  stores runtime state, and generates new harness IDs for fresh starts.
  `launch_args` is ordered and adapter-managed identity flags are rejected.
- `internal/conpty/`, `internal/harness/`, and `internal/terminal/` provide the
  shared process, adapter, and standalone CLI hosting behavior.
  ConPTY lifecycle tests verify that termination followed by `Close` clears
  every owned process, job, console, and pipe field and that a second close is
  safe. A process-wide handle-count stress test was inconclusive because the
  Go test process's handle count also rose during ordinary child-process runs;
  this does not establish a ConPTY leak or prove its absence.
- TUI-specific Bubble Tea, ultraviolet, and x/vt modules were removed by
  `go mod tidy`. The generated, gitignored `cmd/taushell/frontend/dist/`
  directory is required by Go's `embed` directive; build `frontend/` first.
- IDE launcher (`internal/ide`, top-bar split button): detection and icon
  extraction were verified live for VS Code, IntelliJ IDEA, Android Studio and
  Visual Studio, and the button and menu were seen in a real window. Launching
  each IDE, Cursor, Eclipse (no confirmed folder-import command line), the
  other JetBrains products and the WSL path are not verified. See
  [IDE integration](../v3/features/12-ide-integration.md).

## Distribution

Releases are portable, unsigned-by-default ZIPs built by
`scripts/build-release.ps1` (see the contributor guide). Not verified: signing
(no certificate configured), behavior under Windows 11 Smart App Control, and
the in-app update click-through (the download, checksum, extract, swap and
rollback steps were run against the published v1.0.1 release in a temp folder;
the restart, session restore and UI dialog are unit/type-checked only). The first published release is cut manually by
pushing a tag.

## Verified on the current Windows 10 development machine

The following checks passed after the latest implementation changes:

```powershell
Push-Location frontend
npm ci
npm run build
Pop-Location
go test -count=1 ./...
go vet ./...
go build -tags production -ldflags "-H=windowsgui" -o taushell.exe ./cmd/taushell
```

The production-tagged GUI-subsystem executable was smoke-launched and opened a
responsive, styled TauShell window using the installed WebView2 Runtime. The
`-H=windowsgui` linker flag is required for direct `go build` use; without it,
the console window can cover the desktop window when Wails writes startup
logs. The Windows tests include the
existing ConPTY/CLI tests, YAML and runtime-store tests, a session-output test
that verifies base64 transport preserves raw terminal bytes, and manager tests
for concurrent independent I/O/resize, process exit, graceful and forced
shutdown, restore failure, and cleanup.

The navigation guard is also verified separately: a temporary production-mode
Wails host attempted a top-level navigation to a reserved `.invalid` origin,
and WebView2 raised `NavigationStarting` and cancelled it. That temporary
smoke host and its logs were removed; the check is not yet a checked-in
repeatable integration test. The host allows only the configured top-level
`http://wails.localhost` origin. Frame navigation and negative bridge-dispatch
tests remain open; Wails' origin validator is still an independent guard on
bound methods. Code review of frame/new-window exposure: the UI has no
iframes, `innerHTML`, or `window.open`, and the vendored Wails host handles
only top-level `NavigationStarting` (no `NewWindowRequested` handler). The one
`target="_blank"` link (tool-install notice) was therefore replaced by a button
that calls the metadata-restricted `OpenToolSetupPage` binding; a live frame
injection test is still not automated.

A browser-canvas interaction smoke with a mocked Wails bridge confirmed (when closing a live tab to the background was still offered; that option has since been removed) that
closing a live tab to the background retains the same xterm instance, buffers
output received while hidden, restores that output when the session is opened
again, and routes keyboard input to the reopened session. This tests frontend
state handling only; it does not verify xterm behavior inside Wails or the
ConPTY/PowerShell data path.

The same browser-only smoke exercised split UTF-8/emoji chunks, ANSI color,
alternate-screen switching, device-status query replies, mouse-tracking input
encoding, and fit-driven resize forwarding. These browser-only checks do not
prove the production path; the later production-window fixture is recorded
below.

The frontend browser preview was also exercised with 20 seeded persisted tabs:
ArrowLeft moved selection to the preceding tab, horizontal overflow controls
were enabled and scrolled the tab list, and the session form exposed the
persisted recent-folder suggestions. This is frontend-only coverage; browser
preview without the Wails bridge displays the bridge error and cannot exercise
session lifecycle or terminal transport.

The latest repeat of `npm run build`, `go test -count=1 ./...`, `go vet ./...`,
and the production-tagged build passed using a temporary Go 1.27.2 toolchain.
The frontend output has a non-failing Vite warning because its 566 kB JavaScript
chunk exceeds the default 500 kB advisory threshold. The Go archive SHA-256 was
verified against the recorded official value, and both archive and extracted
toolchain were removed afterward. `go.exe` is not currently discoverable on
this checkout's PATH; the older machine-specific handoff path below names
`C:\Users\Mike\...`, while this host profile is `C:\Users\Ira`. Use an installed
Go 1.26+ toolchain or redownload and verify the official archive before
repeating Go checks. Node.js/npm and the required WebView2 Runtime were
available.

The latest asynchronous close-flow update passed `go test -count=1 ./...`,
`go vet ./...`, and a production-tagged build. It adds a regression test that
the Wails close callback returns while confirmation is blocked, ignores
duplicate close attempts during that work, and allows the app to close only
after confirmation completes. A separate native production smoke with an
inert fixture verified the responsive Yes/No dialog behavior.

This verification used Windows 10 Pro 22H2 (build 19045), Go 1.27.2,
PowerShell 7.6.7, GitHub Copilot CLI 1.0.99-2, and WebView2 Runtime
155.0.4283.60. Claude Code 2.1.302 was installed after the user confirmed the
verified `Anthropic.ClaudeCode` winget package. An existing npm-installed
Claude Code 2.1.133 is earlier on PATH, so `claude` currently resolves to that
version while the winget executable is at its package path. At the time of this
environment snapshot, neither CLI had passed provider-backed testing; later
walkthroughs and live manager/ConPTY checks are recorded below. TauShell follows the first
executable resolved from `PATH`; Home now displays that exact path beside the
detected version, making the selected installation visible without changing
precedence. The Go toolchain used for
this run was downloaded to the system temp directory and its official archive
SHA-256 was verified; it was not installed system-wide.

A deterministic terminal fixture in `cmd/terminal-fixture/` was built as
`copilot.exe` and run from an isolated TauShell profile through the production
Wails window, session bridge, PowerShell 7, and real ConPTY. The hosted xterm
rendered Greek/Japanese text, a combining mark, emoji, ANSI colors, cursor
movement/erase, and a four-byte emoji split across writes 50 ms apart; it
replied to a cursor-position query (`ESC[10;1R`), forwarded typed input
(`tau-proof`), and forwarded a live resize from 117x35 to 94x28. The fixture's
explicit `q` exit was also recorded. This is fixture-path evidence only, not
Claude Code or Copilot CLI compatibility evidence. The explicit exit restored
the preserved primary-screen marker. Repeated hosted clicks produced no
captured mouse report. A later post-start device-status reply was accepted and
written by the Go bridge but did not reach any fixture input chunk. A repeated
cursor-position query produced a fixture-visible seven-byte input chunk
without a matching bridge marker. These earlier inbox-ConPTY observations
were explained by the later bundled-ConPTY comparison below.
The shutdown prompt exposed a native Wails Yes/No return-value mismatch; the
host now treats `Yes` as confirmation and defaults/cancels to `No`. Unit tests
check the native choice values and safe default. A production Wails smoke with
an inert live fixture verified the active-session prompt remains responsive:
No left TauShell and the fixture running, while Yes stopped the fixture
process and closed TauShell. The fixture's PowerShell process exited with code
1 during interruption, so this does not prove graceful-stop success or cover
the forced-termination notice. The native close flow runs outside Wails'
synchronous `OnBeforeClose` callback. Automated real-window close coverage is
an accepted limitation; callback unit tests and manual production-window
smoke cover the available paths.

## Do not overstate current readiness

The Step 1 WebView2/xterm.js feasibility gate is substantially closed: Claude
Code and Copilot CLI were exercised inside the hosted terminal, and later
signed-in manager/ConPTY checks are recorded below. A clean-environment test
without WebView2 will not be performed (user decision; the existing prompt is
accepted as working). Also open: completing an actual OAuth login flow for
Claude Code (deliberately not attempted, to avoid live browser-based
authentication during automated testing). The visible window alone is still not evidence that terminal
behavior, harness restore, or application security has passed in general -
rely on the specific verified findings below, not on the window simply
rendering.

Known gaps and risks:

- **Terminal feasibility:** the original gate called for xterm input/output,
  split UTF-8 sequences, ANSI, terminal queries, alternate screen, cursor
  movement, resize, mouse modes, and Unicode/emoji against a controllable
  full-screen fixture, followed by non-destructive Claude Code and Copilot CLI
  walkthroughs on Windows 10. Recorded results and their limits follow.
  The checked-in fixture has verified Unicode/emoji, split UTF-8 output, ANSI,
  cursor movement, cursor-position query replies, typed input, explicit exit,
  primary-screen restoration, and live resize through the production
  WebView2/ConPTY path.
  - **Resolved: real harness walkthroughs, user-authorized.** With explicit
    user authorization, real Claude Code and GitHub Copilot CLI processes
    were launched through the production app in the real (non-test)
    user profile. Claude Code rendered its genuine first-run wizard (ASCII-art
    banner, theme-selection menu, syntax-highlighted diff preview) correctly;
    one menu step was confirmed via Enter to reach "Select login method",
    where testing deliberately stopped rather than complete a real OAuth
    login. GitHub Copilot CLI rendered its full real UI (tab bar, AI
    disclaimer, live org-policy error banners, status bar) correctly and a
    local `/exit` command (not an actual model prompt, to avoid consuming
    real AI credits) was used to exit cleanly. Both harnesses correctly
    render Unicode/ASCII art, ANSI/syntax-highlighting colors,
    inline-autocomplete/ghost-text, and multi-line interactive menus through
    the real production WebView2 + bundled ConPTY + PowerShell 7 path. See
    the Start Fresh/restore bullet below for the corresponding restore
    findings from this same walkthrough.
  - An isolated browser-side xterm check emitted `ESC[0n` for a device-status
    query and SGR mouse reports when tracking was enabled and the terminal was
    clicked. This does not validate the Wails bridge/ConPTY path. Payload-free
    diagnostics now log the first successfully forwarded device-status,
    cursor-position, SGR mouse, and X10 mouse report category per session, plus
    pointer-event categories and xterm's effective mouse-tracking mode without
    coordinates. An earlier production run (on inbox ConPTY, before the
    bundled-ConPTY adoption) observed `pointerdown`/`mousedown` events but
    xterm stayed in `none` mode and emitted no mouse report; a direct ConPTY
    probe found that Windows' inbox ConPTY consumes `CSI ? 1000 h`/
    `CSI ? 1006 h` DECSET controls before they reach xterm, while preserving
    adjacent text output.
  - **Resolved by the bundled-ConPTY adoption.** Re-running the same fixture
    (built as `copilot.exe`, isolated profile, production WebView2/ConPTY
    host) with bundled `conpty.dll`/`OpenConsole.exe` present no longer
    reproduces any of the above gaps: the diagnostic log recorded
    `terminal mouse tracking mode changed` -> `vt200` immediately after
    startup, a `mousedown` pointer event, and a matching `mouse-sgr` forwarded
    marker on the very first hosted click; the fixture's own event log shows
    the startup device-status and cursor-position replies each arriving as a
    distinct, correctly-sized input chunk with a matching report line, and a
    manual re-query (`d`/`c` keys) after that produced another correctly-sized
    input chunk and matching report in the fixture log (the Go-side
    diagnostic marker is logged only once per category per session by
    design, so it does not re-fire on the second query - this is not a gap).
    Do not force mouse tracking unconditionally regardless; that still
    changes normal selection and input behavior. Mouse support only needed an
    explicit design decision while inbox ConPTY was in use; bundled ConPTY
    removes the underlying DECSET-consuming behavior that motivated it.
    Fixture input chunk sizes are recorded without contents.
  - A repeated native handle-close test now verifies that the process, job,
    input-pipe, and output-pipe handles are valid before `Close` and invalid
    afterward. It passed 10 consecutive runs. The opaque pseudoconsole handle
    is not compatible with `GetHandleInformation`; its successful close and
    cleared field are still covered by the existing cleanup test. Callback
    unit tests and a manual production-window smoke cover the Wails close flow;
    automated real-window coverage is an accepted limitation.
  Close-flow unit tests now cover cancellation, successful stop and
  verification, forced-stop reporting, stop failure, and keeping the window
  open when a managed session remains running after `StopAll` or the shutdown
  confirmation dialog fails. Confirmation-dialog failures are logged rather
  than silently ignored. The close path also reports session-list failures
  without allowing the window to close; forced-stop notices remain pending and
  retry after a native-dialog failure.
  A production-window smoke exercised both No and Yes with an inert fixture.
  Forced termination and graceful exit are covered against real ConPTY
  sessions (`TestRealSessionStopReportsForcedTerminationWhenInterruptIgnored`,
  `TestRealSessionGracefulExitIsNotReportedAsForced`) and the notice path by
  `TestBeforeCloseStopsSessionsAndReportsForcedTermination`; only a scripted
  real-window `OnBeforeClose` test is not automated. Decision: a fully automated real-window
  `OnBeforeClose` CI test is deemed infeasible without new Windows GUI test
  infrastructure (Wails does not expose a navigation/close-denied callback
  suitable for scripted assertions); this is treated as an accepted,
  documented limitation covered by the mocked unit tests plus manual
  production-window smokes above, not a pending action item.
  Extend stale-runtime recovery tests beyond an abandoned startup, recent
  starting state, running records with missing or exited PIDs, and a live
  other-window process.
- The ConPTY job-cleanup test now launches a direct child fixture and verifies
  that inherited job members are terminated. A PowerShell `Start-Process`
  experiment produced a child outside the TauShell job; that detached launch
  survived `TerminateJobObject`. The agreed boundary is to manage only
  processes in TauShell's job and document that detached shell/broker launches
  are unmanaged; do not guess at process ancestry or terminate unrelated
  processes.
- The Windows host now blocks top-level navigation outside
  `http://wails.localhost` in WebView2's native `NavigationStarting` event,
  before the destination loads. A small repository-local Wails/WebView2 fork
  exposes this callback; Wails' existing origin validation remains enabled
  as a separate guard on bound-method dispatch. Origin-policy unit tests,
  a production host smoke test, and a production-mode WebView2 smoke that
  attempted a `.invalid` external navigation all passed on this machine.
- Missing-WebView2 native prompt and download handoff: runtime detection and
  prompt exist; a clean-environment test will not be performed (user
  decision) and the path is accepted as working.
- Tool detection, version support ranges, capability probes, first-run
  PowerShell setup, winget consent/install actions, and vendor-link fallback
  are implemented in `internal/tools` and wired through
  `cmd/taushell/tools_windows.go` and the Home/Setup frontend. Verified via
  unit tests and a production Wails smoke of the rendered Home/Setup UI; a
  live winget install run was not exercised (only the declined-confirmation
  and concurrent-install-rejection paths were).
- Session creation saves validated YAML. Generated harness-specific launch
  templates (Claude Code ->
  `--dangerously-skip-permissions`, Copilot CLI -> `--yolo`) and a live
  effective-argv preview (resolved executable, full argv including the
  managed `--session-id` placeholder, and unsupported-option warnings probed
  against the harness's own `--help` output) are implemented via
  `Adapter.DefaultLaunchArgs()` and the new `GetSessionTemplate`/
  `PreviewSessionLaunch` bound methods, verified with new Go unit tests and an
  isolated-profile UI smoke test for both harnesses.
  The full-YAML preview is editable, follows the form until hand-edited, and
  is validated before saving. Creation selects and starts the new session.
  The form suggests up to five recently created session folders, persisted in
  WebView local storage.
- Tabs and selected tab persist in WebView local storage. They do not
  auto-launch sessions. In-process background tabs retain their xterm buffer.
  The tab strip now has tab semantics, arrow/Home/End keyboard selection,
  active-tab scrolling, and horizontal overflow buttons. A mocked-browser
  keyboard smoke verified Home/End selection, arrow-key wraparound, focus
  movement, and synchronized selected-tab state. A production-host smoke
  exposed a missing flex layout on the tab strip; after the CSS fix, Home and
  Right switched focus/selection between Home and a stopped fixture tab. With
  eight inert fixture tabs open, the native left/right controls scrolled
  between earlier and later tabs.
  A production-host smoke starting from a fresh profile with zero mouse
  clicks confirmed `Tab` from window launch reaches the tab strip directly
  (seeding focus on "Home" without a click), and a further keyboard-only walk
  (`Tab`/`Enter`/typed text) opened New Session, filled every field, and
  submitted the dialog. Multi-tab switching with a second open session tab
  was then verified without invoking any live harness, by resolving
  `exec.LookPath("copilot")` to the checked-in `terminal-fixture` binary
  (copied to an isolated profile's `PATH` as `copilot.exe`) so `StartSession`
  launches the harmless fixture instead of a real credentialed CLI. With
  "Home" and the running fixture tab both open, repeated `Shift+Tab`/`Tab`
  reached each session's left-sidebar list entry, and pressing `Enter` on
  either entry switched the active top tab and rendered its content
  correctly in both directions (Home -> fixture tab and back) with zero
  mouse clicks.
  Verified 2026-11-02 against the production-tagged window (isolated profile,
  `terminal-fixture` as `copilot.exe`, driven over the Chrome DevTools
  Protocol; the probe build appended `--remote-debugging-port` through a
  temporary, reverted patch to the vendored Wails loader, so no debug hook
  ships):
  - Historical background terminal path: at the time, closing a running
    session's tab and choosing "Keep running" kept it running with its xterm
    instance; `WriteTerminal` input sent while hidden reached the fixture,
    and reopening the session showed the output and still routed input. That
    option has since been removed: closing a running tab now requires
    confirmation and stops the session.
  - Persisted presentation state: tabs survive a restart (WebView local
    storage). The WebView profile lives in
    `%APPDATA%\<exe name>\EBWebView`, so renaming the executable starts with
    empty tabs and recent folders (sessions themselves are unaffected).
    Corrupt or wrong-shaped stored values fall back to defaults, are logged as
    `storage.tabs` / `storage.recent-folders` failures, and are rewritten;
    reads, writes and de-duplication are in `frontend/src/storage.ts`
    (tests in `frontend/test/storage.test.ts`). A failing write is now
    reported instead of throwing inside an effect.
  - The fixture now answers `--help` and reports version 1.0.103 so the
    capability probe accepts it as a Copilot stand-in.
- Start Fresh is explicitly confirmed in the UI and rotates the persisted
  harness ID. An earlier user-authorized hosted-terminal walkthrough checked
  restore before either session had a real conversation turn:
  - **Claude Code:** restoring a session that had never progressed past its
    first-run onboarding (no completed login) re-launched the wizard from the
    same theme-selection step, which is the harness's own expected behavior
    for a session with no real conversation state to resume - not a TauShell
    defect.
  - **GitHub Copilot CLI:** restoring a session that had been cleanly exited
    via `/exit` before any real prompt was sent invoked `copilot --resume=<id>`
    with TauShell's session UUID. The real `copilot.exe` rejected it
    (`Error: No session, task, or name matched '<uuid>'`) and printed its own
    usage guidance. TauShell correctly surfaced this as a failed session
    (`PowerShell exited with code 1`) rather than claiming success, matching
    the documented "do not claim restored unless harness confirms" principle.
    This is most likely because a session with zero real turns was never
    registered as resumable by Copilot CLI's own internal session tracking.
    Decision (user): Restore is not offered for such sessions. The Copilot
    adapter's `CheckResume` requires
    `~\.copilot\session-state\<id>\events.jsonl` (present for sessions with
    turns, absent for zero-turn ones; undocumented Copilot internals, so it
    fails open if the session-state folder is missing). Home and the toolbar
    hide Restore entirely (the reason is the Start fresh tooltip) and keep
    Start fresh. If a restore is invoked despite that state, the backend
    starts a new conversation and explicitly warns that resume was unavailable.
    Covered by unit tests. The earlier smoke showed Restore disabled; the
    UI was later changed to hide it, and that change is build-verified only.
- The WebView bridge currently receives terminal chunks as base64 events.
  Evaluate event volume and backpressure with long-running/high-output
  harnesses; do not switch to text decoding in Go.

### Gotchas and settled boundaries

- The repository-local Wails fork is wired through two `go.mod` replacements:
  Wails v2.16.0 and its nested go-webview2 v1.0.22 source. When refreshing
  either upstream dependency, preserve both licenses and reapply the narrow
  native `NavigationStarting` callback patch documented in
  `third_party/wails/TAUSHELL_PATCHES.md`; changing only the top-level Wails
  copy will not update the WebView2 event wrapper.
- Navigation policy currently covers top-level navigation only. The app
  cancels destinations outside exactly `http://wails.localhost`; it does not
  open external links in a browser. Do not widen allowed origins to make a
  dev server or external link work. Keep bridge-origin validation enabled,
  and add explicit frame/bridge tests before claiming the surface is secure.
- Multiple Claude Code versions exist on the machine: npm Claude Code 2.1.133
  is earlier on PATH than the winget 2.1.302 binary. Do not silently change
  PATH; use the explicit winget path for any authorized 2.1.302 check.
- Terminal sizing: xterm's `FitAddon.fit()` is a silent no-op until the first
  render measures a cell, which leaves `cols/rows` at 80x24. `launch()` awaits
  `fitTerminalNow` before `StartSession`, and the size is re-sent 0.5 s and 2 s
  after start because a resize during harness initialization can be lost.
  Padding for the terminal lives on `.xterm` (the fit addon does not subtract
  its parent's padding). The terminal has `scrollback: 0` and no scrollbar by
  design: scrolling belongs to the harness.
- Clipboard keys use the Wails runtime clipboard (native, no WebView2 prompt):
  Ctrl+C copies only with a selection, so Ctrl+C still interrupts the harness
  otherwise.
- Session `name` and `color` are edited in place in the YAML
  (`session.UpdateConfigField`, preserving comments); `id` and the file name
  never change. Recovery of a `running` runtime row checks the process
  creation time against the row's update time so a reused PID is not mistaken
  for a live session.
- Go-side confirmations (shutdown, forced-stop notice, tool installs) go
  through `App.messageDialog`, which shows an in-app modal via the
  `dialog-request` event and `AnswerDialog` (`cmd/taushell/dialog_windows.go`)
  once the page has called `DialogHostReady`. Before that, or if it never
  registers, it falls back to the native Wails message box. Only the
  pre-window WebView2 prompt and the startup error box stay native.
- PowerShell `Start-Process` can detach a child outside the ConPTY job.
  TauShell intentionally manages only job members and must not infer ancestry
  or kill detached processes.
- The temporary WebView2 navigation smoke proved event cancellation, not
  full xterm behavior, frame isolation, or provider restore. It was not kept
  in the repository.
- A process-wide Windows handle-count stress check is noisy in the Go test
  process. An isolated comparison rose by 59 handles across 20 ConPTY
  Start/Wait/Close cycles and by 41 handles across 20 ordinary PowerShell
  launches in its control process. The difference is not reliable enough to
  attribute to ConPTY, so the experiment was discarded as a regression test.
  A follow-up isolated `CreatePseudoConsole`/`ClosePseudoConsole` probe, with
  no client process and all four pipe handles closed, observed one additional
  handle targeting `C:\Windows\System32\conhost.exe`. The conhost process had
  exited after close, but its process handle remained in the calling test
  process. This local Windows 10 result points to ConPTY/conhost lifecycle
  behavior rather than an unclosed handle field in TauShell's `Process`; do
  not add an unsafe handle-table workaround or brittle process-wide threshold.
  A deterministic test now verifies that process, job, and input/output pipe
  handles are valid before `Close` and invalid afterward, repeated 10 times.
  The opaque pseudoconsole handle cannot be checked with `GetHandleInformation`;
  its successful close and cleared field remain verified. Existing tests also
  assert cleared resource fields, idempotent close, and manager
  pipe/supervisor cleanup. The bundled-ConPTY spike measured no handle growth
  over 10 start/close cycles with `OpenConsole.exe`, versus +16 with inbox
  ConPTY, so the residue is inbox console-host behavior; see
  [`02-conpty-integration.md`](02-conpty-integration.md#bundled-conpty).

## Model selection

The Create dialog has no Model field. A model can be set by adding
`--model <value>` to the editable launch arguments.

Running sessions have a **Model** menu in the terminal toolbar (and in the
command palette). It is shown only for harnesses that declare widgets and whose
`--model` capability probe succeeded. It types `/model <id>` into the harness,
or `/model` alone to open the harness's own picker, using the
[historical widget delivery policy](../v1/08-UI-Design.md#10-harness-widgets).
The command reports that it was sent, not that it was applied. Separately,
TauShell polls the harness's own session records for the last recorded model
and shows it read-only in the top bar when available; this is not a general
confirmation that a particular command succeeded. The
suggested IDs live in `internal/tools/tools.go` (`Widgets.Models`) and are only
suggestions: a custom ID can be entered, and availability depends on the
account.

### Command shortcuts and panel titles

The Commands menu merges the manifest's `widgets.commands`, then `commands:` per harness id in `~/.tau_shell/config.yaml`, then the session YAML's `commands:` (`GetCommands` in `cmd/taushell/presets_windows.go`); both files are re-read each time the menu opens, and "Edit commands..." opens `config.yaml` (`OpenCommandsFile`). See [`18-yaml-schema`](18-yaml-schema.md#command-shortcuts). The built-in lists were extended from the harnesses' own answers to a one-shot "most useful slash commands" prompt, plus `/insights` and `/chronicle tips` on request. Verified from the command line: `/insights` (Claude Code) generates a report, and `/insights` with trailing instructions returns tips. `/chronicle tips` is interactive-only (`copilot -p` refuses it), and the Codex additions (`/new`, `/diff`, `/review`, `/init`) could not be confirmed (HTTP 403 from the API). Not verified: the menu typing these into a live session. The Prompts, Queue, Commands and Model fly-outs now carry a heading like the Files and History drawers (`ToolbarMenu` `heading` prop).

### Conversations (New conversation, History, in-harness switches)

The Clear toolbar button was replaced by a New conversation button (`NewConversationButton`, `frontend/src/conversationsDrawer.tsx`) placed beside History in the side rail; it confirms, then `StartFresh` stops a running session (`stopForSwitch`) and relaunches. History's Resume now works on a running session after a confirmation, and the drawer refreshes about every 6 seconds. The host adopts conversations the harness starts itself (Claude Code, Copilot CLI, Codex, OpenCode; GSD is button-only); details and limits are in [`04-session-restoration`](04-session-restoration.md#conversations-the-harness-starts-itself) and the plan [`28-conversations-plan`](28-conversations-plan.md). Verified live (opt-in `TAUSHELL_LIVE_CONV=claude-code|copilot-cli`, optional `TAUSHELL_LIVE_CONV_CMD`, `go test ./internal/sessionhost -run TestLiveConversationSwitch -v`): Claude Code `/clear` and Copilot CLI `/new` are adopted and both conversations appear in History; Resume on a running session works and tracking does not move it afterwards. One Copilot CLI `/new` run out of five did not adopt, cause unknown. Not verified: Codex/OpenCode/GSD live, WSL, and the buttons and dialogs in a real window (the built app only passed the Home render and bridge checks of the smoke test; the version checks failed because the test build was not version-stamped).

### Voice typing button

A mic button at the bottom of the session side rail focuses the terminal and presses Win+H through `SendInput` (`ToggleVoiceTyping` in `cmd/taushell/voice_windows.go`, `frontend/src/voiceButton.tsx`). The Windows Voice typing panel stays visible and TauShell cannot read its listening state; the pulse only shows that TauShell toggled it. Verified: type check, token check, build, and the `SendInput` call succeeds. Not verified: the button in a real window.

### MEI-ranked model menu

The Model menu lists "Top coding models (MEI)" (first 8, with score and cost
badges), then other models, then the custom ID form. Code: `internal/mei`
(fetch, parse, cache, snapshot), `internal/models` (matcher, per-harness probes,
probe cache) and `cmd/taushell/models_windows.go` (`ListModels`,
`RefreshModels`).

- MEI (https://git-aarvin.github.io/mei/) has no JSON API; TauShell parses the
  ranking table in the page HTML. The fetch is background-only (at startup and
  hourly checks, refreshed daily), https to that host only, 10 s timeout, 2 MB cap.
  A page that does not validate (too few rows, bad numbers, changed layout) never
  replaces good data. Failures back off 1h, 3h, 12h, then daily.
- MEI may be offline at any time. Data order: cache (any age, shown as "as of
  <date>", flagged stale after 72 h) -> embedded snapshot
  (`internal/mei/snapshot.json`, regenerate with
  `$env:MEI_UPDATE_SNAPSHOT='1'; go test ./internal/mei -run TestGenerateSnapshot`)
  -> unranked manifest list. The menu always renders and sending always works.
  There is no setting to turn the fetch off yet.
- Availability probes (daily, background): Codex `debug models` and OpenCode
  `models --verbose` replace the manifest list; Claude Code `settings.json` pins
  and Copilot CLI `recentModelIds` are added to it. GSD uses the manifest list only.
- Matching MEI names to harness ids is heuristic; an ambiguous model stays
  unranked. Ranking is relative: small gaps are not meaningful.
- Verified: Go tests (parser failures, fetch failures, matcher, probes, bridge with
  no data), frontend unit tests, and live probes through installed Codex (9 models),
  OpenCode (60) and Claude Code. Not verified: the menu in a real window, and that
  the OpenCode picker selects the intended provider when names repeat.

Verified on Copilot CLI 1.0.104 through the real session manager and ConPTY
(rendered with pyte): `/model auto` and `/model claude-haiku-5.5` both changed
the model and the footer, and bare `/model` opened the picker. Claude Code's
`/model` was not exercised; an earlier attempt encountered provider 401, and
the later working-login checks did not verify this command.
Codex 0.166.0's live test opened the picker and changed from the current model
to another model present in its signed-in catalog; the next assistant turn's
rollout confirmed the selected model.

## Declarative harness manifests (implemented)

Harnesses are YAML manifests (`internal/harness/manifest/builtin/*.yaml`
embedded; user ones in `~/.tau_shell/harnesses/`, confirmed once per content
hash in `~/.tau_shell/harness-trust.json`, enforced at launch including the
CLI). Log parsing stays in named Go readers chosen by plain string. See
[`23-adding-a-harness.md`](23-adding-a-harness.md).

Verified: `go test ./...`, frontend tests and build; characterization and
golden tests freeze the old adapter behavior; live GSD, OpenCode and Codex
launch, resume and restore; a user manifest loads, is refused until confirmed,
then passes the trust gate (CLI). Also checked live on 2026-11-03 in a
disposable profile driven by Windows UI Automation: the Home "Not confirmed"
row and Confirm button (the session launched afterwards), the error row for
an invalid manifest, the phone address picker (lists the PC's addresses and
writes `mobile.interface` to that profile's config), the workspace group
Resume and Stop (with its confirmation), and `ctl start/read/stop`. Not
verified: OpenCode cues and reliable GSD native skill loading. Manifest
changes require a restart. GSD activity and interruption were verified live.

## Harness widgets (implemented)

Terminal toolbar for running sessions: **Prompts**, **Commands**, **Model**,
**Compact**, **Interrupt**; plus a command palette (Ctrl+Shift+P) and shortcuts
Ctrl+1..9 (Nth session tab), Ctrl+Tab / Ctrl+Shift+Tab (cycle Home and tabs).
Desktop prompt presets come from `~/.tau_shell/prompts.yaml`, optional session
YAML `presets:`, and the skill library. The desktop menu groups library
entries by domain, shows descriptions, and offers an insert-only starter for
a managed skill attached at launch when it has no visible preset. The phone
preset endpoint is unchanged. See the [preset schema](18-yaml-schema.md#prompt-presets)
and [grouped presets plan](29-prompt-presets-plan.md).

Evidence (Copilot CLI 1.0.104, real ConPTY, probe removed afterwards):
text followed by a separate Enter after 150 ms was accepted and answered
(`PRESETOK`); `/model` opened the picker and Esc closed it; **a single Esc did
not interrupt a working Copilot, two Escs 250 ms apart did** ("Operation
cancelled by user"), so Copilot's `InterruptKeys` are two Esc presses; `/compact`
sent while working is queued by the harness, which is why delivery is
insert-only unless the harness is idle. Not verified live: Claude Code's slash
commands, `/model`, and Esc interrupt (an earlier attempt encountered provider
401; later separate checks used a working login); its command list comes
from Claude Code's documented built-ins. The idle/input decision reuses
attention detection from visible cues and activity readers; when idle cannot
be established, the text is only inserted. For toolbar and palette commands,
a nonempty composer draft receives
the action appended but is not submitted; with an empty composer, TauShell
submits it unless the harness shows a permission or input prompt (the idle
signal is not required). Desktop presets with `submit: false` insert only;
multiline and tabbed insert-only presets require bracketed paste to avoid
submitting text accidentally. OpenCode model switching
uses the manifest `model_picker` (`/models`, search text, Enter); the picker
switch was verified live for all five listed entries (see the backlog). OpenCode drafts are read from its indented input box (bottom border `╹▀`), checked by feeding captured raw output to a headless xterm: empty placeholder reads empty, typed text reads as a draft, so auto-send does not land over unsent text. Conversation-time screens were not re-captured. The shared send-planning behavior has focused frontend tests.

Known limits: there is no general success confirmation from the harness. The
frontend unit test covers draft-aware delivery, but the packaged toolbar,
palette, and shortcuts have not been driven end to end.

## Recommended next actions

1. Done: the bundled-ConPTY spike passed and was adopted. `conpty.StartPreferred`
   uses `conpty.dll` + `OpenConsole.exe` from the executable directory (placed
   by `scripts/fetch-conpty.ps1`) and falls back to inbox ConPTY. Run the
   opt-in comparison with `TAUSHELL_CONPTY_SPIKE_DLL=<abs path to conpty.dll>
   go test -v -run TestConPTYBackendSpike ./internal/conpty`.
2. Done: real Claude Code and Copilot CLI walkthroughs (see Known gaps).
   Remaining manual checks: Copilot restore of a session with at least one
   real turn hosted in the app. Claude Code restore after a completed login
   and the title cue were re-run on 2026-11-02 with a working login (2.1.316):
   recall after restore passes, see the results table in
   [`24-claude-code-verification-plan.md`](24-claude-code-verification-plan.md).
   Mouse wheel in the app window passed. Still open: tab switching and focus
   checks. A real OAuth login is accepted as untested (the owner's setup only
   allows a Foundry key); flags were probed on 2.1.100 and 2.1.133 too. The gaps
   (G1-G12) and the test plan (T1-T9) are in
   [`24-claude-code-verification-plan.md`](24-claude-code-verification-plan.md).
   Test sessions `kbd-test-1` and `copilot-smoke-1` were removed from the dev
   profile with the new delete feature.
3. Done: Step 3 tool metadata/version ranges, capability probes, and
   confirmed winget installs are implemented (`internal/tools`,
   `cmd/taushell/tools_windows.go`, Home/Setup frontend). Done: Step 4
   session templates with argv preview (`Adapter.DefaultLaunchArgs()`,
   `GetSessionTemplate`/`PreviewSessionLaunch`); done: the Create dialog's
   "Edit session YAML" section (`PreviewSessionYAML`/`CreateSessionFromYAML`,
   strict `session.ParseConfig`) follows the form until hand-edited, then is
   validated and saved; the empty `powershell:` block is no longer written.
   A newly created session is now selected and started automatically. Does not depend on
   the terminal path.
   A clean-Windows-10/missing-WebView2 test will not be performed (user
   decision); registry-detection unit tests are the coverage.
4. Done: the recorded keyboard-only workflow, close-callback unit coverage,
   and manual Wails-host close smoke.
   A mocked-browser smoke verified frontend Home/End and arrow-key tab
   selection, and a production-host smoke verified Home/Right switching after
   fixing tab-strip layout; native left/right overflow controls also scrolled
   eight inert fixture tabs. A zero-click production smoke confirmed window
   launch seeds tab-strip focus and a full keyboard walk can create a
   session; multi-tab keyboard switching was verified using the
   `terminal-fixture` binary as a harmless stand-in harness (no live
   credentials). Automated real-window `OnBeforeClose` CI coverage is an
   accepted limitation (see Known gaps) given current mocked-unit-test plus
   manual-smoke coverage.
5. Run `npm ci`, `npm run build`, `go test -count=1 ./...`, `go vet ./...`, and
   a production-tagged build after code changes. Re-run the executable startup
   smoke test when changing host/runtime code.
6. Keep README, V2 architecture/schema/backlog, and this handoff aligned with
   observed behavior. Do not mark a feasibility item complete based on a
   compile-only check.

## Diagnostics logging

- Every process truncates `%TEMP%\TauShell\taushell.log` at startup and emits
  JSON records with timestamps, severity, source locations, and safe
  operational metadata. The Home screen displays the resolved path.
- Go command failures and top-level panics, Wails framework errors, session
  lifecycle outcomes, UI operation failures, browser errors/unhandled promise
  rejections, and React render errors are recorded. The Wails bridge logger
  suppresses failed request payloads so terminal input is not copied into the
  diagnostic log.
- Do not add prompt text, terminal bytes/text, environment values, credentials,
  or launch argument values to diagnostic attributes. Error messages and
  frontend stacks are bounded and credential-like strings are redacted.
- Log initialization failure is surfaced and prevents the process from
  starting without the requested diagnostic file. A process terminated by the
  OS or a runtime failure before Go initialization cannot write an app log.

## Build and workspace notes

Use Go 1.26 or newer and Node.js/npm on Windows. A production executable must
be built with Wails' `production` build tag; a plain `go build` can produce
Wails' diagnostic stub instead of the desktop host. Direct `go build` also
needs `-ldflags "-H=windowsgui"` to prevent the console subsystem window from
covering the desktop app. Run the frontend build first because Go embeds its
output. Generated frontend files are part of the application build input, not
a substitute for frontend source.

Go is installed at `C:\Program Files\Go\bin` but is not on this machine's
default PATH; add it per shell (`$env:Path += ";C:\Program Files\Go\bin"`).
Do not hard-code machine-specific toolchain paths in project scripts; local
VS Code terminal settings may configure the installed toolchain path.

VS Code launch/tasks/settings in `.vscode/` are ignored workspace-local files,
not included in a fresh checkout (see
[`17-contributor-guide.md`](17-contributor-guide.md)). The icon generator is
tracked, but its PNG/ICO and `.syso` outputs are ignored; run it before building
to include the custom app icon.

## Quick start for the next session

- **Graceful stop:** `Manager.stop` first runs the adapter's `GracefulExit`
  input (Copilot CLI: Ctrl+C, `/exit`, Enter) and waits up to 8 s for the
  harness and `pwsh` to quit. If that is absent, fails, or times out, it falls
  back to a single Ctrl+C (3 s) and then force-termination, which is shown as
  "Graceful interrupt failed or timed out". Claude Code's manifest also sends
  Ctrl+C, `/exit`, Enter. Claude Code 2.1.316 later passed busy graceful stop
  and real-turn restore/recall through the session manager and ConPTY; see
  [`24-claude-code-verification-plan.md`](24-claude-code-verification-plan.md)
  for the recorded limits.
  Unit tests
  use fake processes; the real Copilot `/exit` path was smoke-tested in the
  production window (clean exit in about 1.5 s, exit code 0, not forced). That
  a later Restore resumes the conversation is now verified: a real `Manager`
  run on Copilot CLI 1.0.104 (stop 2.2 s, not forced) restored the session,
  replayed the prior turn, and the model recalled a word given before the
  stop. An earlier Claude provider 401 blocked model-dependent checks at the
  time; the later 2.1.316 run used a working login.
  Stop/shutdown
  timeouts were raised to 25 s to fit the longer sequence.

1. Read "Product boundaries", "Do not overstate current readiness", and
   "Known gaps" here, then [`22-local-attention-notifications.md`](22-local-attention-notifications.md)
   for implemented flash/toast alerts and their remaining live-verification
   limits, shared session order (`session_order` in `state.db`), clone session, and
   `~/.tau_shell/config.yaml`.
2. Build and verify with the commands in the contributor guide. Check
   `git status` for the current workspace state; commit only when the owner
   asks.
3. Copilot Restore gating (`Adapter.CheckResume`,
   `Snapshot.ResumeNote`; Restore hidden with Start fresh when Copilot has no
   `events.jsonl` for the session). It relies on Copilot's undocumented
   session-store layout and fails open if the store is missing.

## Install fallbacks and dialog fixes

- Managed Node.js install verifies `SHASUMS256.txt.sig` with `github.com/ProtonMail/go-crypto/openpgp`; the old `x/crypto/openpgp` rejected the Node release EdDSA key (algorithm 22) on fresh PCs. Verified live against nodejs.org.
- A confirmed winget install that fails and leaves the tool undetected falls back to a per-user `npm install --global` when the manifest declares `install.npm_fallback` (Claude Code: `@anthropic-ai/claude-code`) and Node.js is usable. The result is still verified by re-detection and the winget failure stays in the message. Admin detection was not added; the fallback needs no elevation. Not verified on a fresh PC.
- Home quotas keep the last good value on a failed read and retry after one minute (previously a failure hid the widget for five minutes).
- Esc closes dialogs through `useEscape` (topmost only); the New/Clone dialog disables harnesses that detection reports missing or unusable (PowerShell runtime only). It also disables the PowerShell runtime when PowerShell 7 is unusable and WSL when no distro exists (not verified in a real window).
- Sessions that were running when TauShell closed are recorded (SQLite setting `closed_with_app`) by `StopAll` and resumed on the next launch even without an auto-resume flag, using the normal restore rules (resume ID present, no resume note). The record is read once and cleared. Not verified in a real close/relaunch.
- WSL install (`wsl --install --no-distro`) now runs through a Windows UAC prompt (`ShellExecuteEx` runas, after the native confirmation); run unelevated it exited 1 on a fresh PC. A declined prompt reports cancelled. Distro install and update still run unelevated. Distro install waits up to two minutes for the distro to register. Not verified on a fresh PC.

## Tool updates across installer types

- The release exe is a GUI-subsystem app, so the visible winget console helper now calls `AllocConsole`; before that, Tools-page updates ran with no console and failed. The helper returns winget's real exit code, and `WingetExitError` (`internal/tools/winget_errors.go`) turns `0x8A15xxxx` codes into plain-text errors. An update whose re-detected version did not change is reported as failed with the vendor link.
- `PlanWingetUpdate` (`internal/tools/installtype.go`) classifies the installed copy (`installtype_windows.go`: `WindowsApps` path = MSIX, else the Apps & Features entry matching winget's list name: MSI or EXE) and asks `winget show` which installer the new version uses. Results are `update`, `switch` (MSIX/MSI/EXE) or `vendor` (portable, ZIP). After an update fails with `0x8A15008E`, the host re-plans that tool so the row offers the switch.
- `Installer.SwitchInstaller` (`internal/tools/switch.go`): blocked while running local sessions use the tool; native confirmation; `winget download` (hash-verified) to a temp folder; `RunInstallerFile` (`installer_file_windows.go`); confirm the new version in `winget list`; only then `winget uninstall --product-code`; re-detect. See the [security model](11-security-model.md#installer-type-changes). `winget install --installer-type` cannot do this: winget converts an install of an installed package into an update and filters out the other type.
- Built-in manifests may set `install.installer_type` (validated); fresh installs retry once without it on `0x8A150010`. No built-in manifest sets it yet.
- Verified live on one PC (PowerShell 7.6.10 MSI, winget 1.30.310): the plan reports switch MSI to MSIX 7.7.0.0 with the correct MSI product code, and `winget download --installer-type msix` produced one hash-verified `.msix`. Not verified: the real switch (install, uninstall, UAC prompts), EXE/MSI targets, the buttons in a real window, and switching a harness.

## Architecture audit follow-ups (2026-12-08)

A second read-only audit raised ARCH-001 to ARCH-008; all were approved and applied. Checks: frontend type check, 114 unit tests, token check and build; gofmt, go vet, full `go test ./...` and a production build. Not run: the race detector and a check in a real window.

- ARCH-003, closing TauShell: shutdown failures and forced terminations now show in the closing progress popup (`ShutdownProgress` phase `failed`, row state `failed`, `error`), not in second native dialogs. Native dialogs remain only when the UI never loaded. Forced terminations hold the window for `forcedShutdownHold` (2 s). Go tests cover both paths; not verified in a real window.
- ARCH-002 and ARCH-001: yes/no confirmations share `ConfirmDialog` and menus share `useDismiss` (see the [UI design system](25-ui-design-system.md#interaction-decisions)). Menus close on `pointerdown`, not `mousedown`. Not verified in a real window.
- ARCH-004: `TestHostEventsMatchFrontendSubscriptions` (`cmd/taushell/events_windows_test.go`) fails when a Go event name and the frontend subscriptions drift apart. `models-updated` is emitted but deliberately unsubscribed (the model menu polls).
- ARCH-006: removed the unused `GetGitBranch` binding and the unused `bridge.ts` declarations for `PreviewSessionLaunch`, `PreviewSessionYAML` and `CreateSession` (the Go methods stay; tests use them).
- ARCH-008: `GetMobileStatus` reports an unreadable settings file in `settingsError`; the Phone panel shows it instead of an empty address.
- ARCH-005: `gitStatus.ts` shares `GetGitStatus` between the sidebar and the top bar: one request per session in flight, results reused for 2 s, and reads after a sync or fetch bypass the cache.
- ARCH-007: all tracked text files are LF in the working tree (`.gitattributes` already required it).

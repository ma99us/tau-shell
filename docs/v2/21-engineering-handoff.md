# Engineering Handoff

**Updated:** 2026-12-11 (rewritten as a status-and-limits record; dated
observations keep their own dates)
**Project state:** working Phase 1 desktop prerelease (v1.0.x), not
production-stable; see "Do not overstate current readiness".

This is TauShell's status-and-limits record: what is in scope, what has and has
not been verified, and the settled boundaries that are easy to break. Design
and behavior live in the numbered specs; this file links to them instead of
repeating them. Dated items are observations from that day, not guarantees
about the current checkout. Prefer the numbered docs and `AGENTS.md` as
default context. Earlier desktop interaction decisions and the original
feasibility gate are historical (`docs/v1/08-UI-Design.md`,
`docs/v1/09-UI-Implementation-Plan.md`).

## Where the detail lives

| Topic | Spec |
|---|---|
| Open Phase 1 work and per-harness live gaps | [`20-mvp-backlog`](20-mvp-backlog.md#remaining-harness-live-verification-gaps) |
| Stop ladder, shutdown, create and delete, startup resume | [`03-session-lifecycle`](03-session-lifecycle.md) |
| Restore, Conversations and History | [`04-session-restoration`](04-session-restoration.md#conversations-the-harness-starts-itself) |
| Toolbar widgets, command shortcuts, model menu and MEI | [`05-plugin-system`](05-plugin-system.md#widget-metadata), [Model menu](05-plugin-system.md#model-menu) |
| Attention cues, state icons, prompt queue and drafts | [`08-attention-detection`](08-attention-detection.md) |
| Tool installs, updates, installer-type switches, bridge, IDE launcher | [`11-security-model`](11-security-model.md) |
| Terminal sizing, clipboard, rendering | [`15-terminal-rendering`](15-terminal-rendering.md) |
| ConPTY, bundled ConPTY, handle-count notes | [`02-conpty-integration`](02-conpty-integration.md#bundled-conpty) |
| Build, CI, releases, diagnostics log | [`17-contributor-guide`](17-contributor-guide.md) |
| Manifests and trust | [`23-adding-a-harness`](23-adding-a-harness.md) |
| Claude Code verification | [`24-claude-code-verification-plan`](24-claude-code-verification-plan.md) |
| UI conventions, dialogs, voice button | [`25-ui-design-system`](25-ui-design-system.md#interaction-decisions) |
| Architecture audits (A1-A9, ARCH-001..008) | [`26-architecture-audit-handoff`](26-architecture-audit-handoff.md) |
| WSL runtime | [`docs/wsl/`](../wsl/) |

## WSL runtime status

Built (Phases 1-5): the `internal/runtime` seam, WSL launch and process cleanup,
per-session home readers, git inside the distro, files drawer over UNC, skills,
runtime picker and badge, frozen clone runtime, optional PowerShell 7, WSL and
distro install/update actions, and update-available detection. Live-verified on
one machine (WSL 2.6.2, Ubuntu) with Claude Code and Copilot CLI only.

Open gaps are tracked only in [`docs/wsl/06-backlog.md`](../wsl/06-backlog.md)
(section 2a is the short list); do not restate them here.

## Product boundaries

- Phase 1 is a local Windows desktop app (Windows 10 and later) using
  PowerShell 7 through ConPTY. An experimental per-session WSL2 runtime also
  exists; see "WSL runtime status".
- Session intent lives in human-editable YAML; runtime and harness resume state
  live separately in SQLite.
- Claude Code, GitHub Copilot CLI, GSD, OpenAI Codex CLI and OpenCode have
  built-in manifests. Codex and OpenCode use discovered resume IDs; GSD uses a
  TauShell-owned session file; Claude Code and Copilot CLI use IDs TauShell
  chooses. Live results and gaps per harness are in the
  [backlog](20-mvp-backlog.md#remaining-harness-live-verification-gaps).
- The desktop app is the only interactive interface; the Bubble Tea TUI was
  removed. The CLI keeps `list`, `start <id>`, `restore <id>` (both reject WSL
  sessions) and `ctl` (`list`, `wait`, `send`, `start`, `stop`, `read`; needs
  the opt-in `control.enabled` setting).
- The desktop opens Home by default and resumes sessions active at the previous
  app close or unexpected termination, regardless of auto-resume preferences.
  Per-session `auto_resume` and global `auto_resume_all` additionally restore
  stopped sessions. A saved ID and no resume warning are required; sessions
  still running or starting elsewhere are excluded.
- Terminal encoding, Unicode/emoji bytes, ANSI output and provider-preserving
  output remain requirements. TauShell must not rewrite harness output.
- No general remote access or web dashboards. Local attention alerts are in
  Phase 1 ([`22`](22-local-attention-notifications.md)); the LAN phone server
  and Android companion are experimental and off by default.

## Implementation map

One line per area; details are in the specs above.

- `cmd/taushell`: entry point (no arguments opens the desktop app, otherwise
  the CLI), Wails host, bound methods, WebView2 registry check before host
  startup, asynchronous close flow (the Wails close callback returns at once;
  confirmation and stopping run outside it).
- `internal/sessionhost`: desktop session lifecycle (start, restore, fresh,
  ConPTY output events, input, resize, exit supervision, bounded graceful and
  forced shutdown). Fake-process tests cover concurrent I/O, graceful and
  forced stop, restore failure without losing the saved ID, retry after stop
  timeout or database-close failure, pipe and goroutine cleanup.
- `internal/session`: strict YAML, runtime store, ID generation; `launch_args`
  is ordered and adapter-managed identity flags are rejected.
- `internal/conpty`, `internal/harness`, `internal/terminal`: process,
  manifest/adapter and standalone CLI hosting. ConPTY close tests verify every
  owned field is cleared and a second close is safe.
- `internal/tools`: detection, version ranges, capability probes, confirmed
  installs and updates, managed Node.js and Git.
- `frontend/`: React UI and xterm.js panes, embedded from
  `cmd/taushell/frontend/dist/` (build the frontend first). Frontend unit
  tests cover helpers such as attention and send planning; React components
  and the packaged widgets have no direct component tests.

## Verification record (dated)

What was checked, where, and what it does not prove. Per-feature evidence is in
the owning spec.

- Machines: the early desktop checks (feasibility fixture, close flow,
  keyboard smokes) ran on Windows 10 Pro 22H2 (build 19045); the Claude Code
  2.1.316 re-run used Windows 11; the current development machine is
  Windows 11 (build 26200). Results from one machine are not a support matrix.
- Production-window fixture: `cmd/terminal-fixture` built as `copilot.exe`
  in an isolated profile verified Unicode, split UTF-8, ANSI, cursor queries,
  input and resize through WebView2, PowerShell 7 and ConPTY
  ([02](02-conpty-integration.md#repeatable-hosted-terminal-fixture)). It is
  fixture-path evidence, not harness compatibility evidence.
- Browser-only smokes with a mocked bridge (tab keyboard selection, overflow,
  recent folders, split UTF-8, mouse encoding) test frontend state only, not
  xterm inside Wails or the ConPTY data path.
- Keyboard-only production-window walk (2026-11-02, fixture as harness): Tab
  from launch reaches the tab strip, a full keyboard walk created a session,
  and Tab/Shift+Tab plus Enter switched between Home and a running fixture tab.
  The probe used a temporary, reverted remote-debugging patch; no debug hook
  ships.
- Real harness walkthroughs (user-authorized, real profile): Claude Code's
  first-run wizard and Copilot CLI's full UI rendered correctly through the
  production path; testing stopped at Claude's login method choice and used
  Copilot's local `/exit` only.
- Close flow: callback unit tests (cancel, stop, forced-stop notice, stop
  failure, list failure keeps the window open) plus real ConPTY stop tests and
  a manual production smoke with an inert fixture. A scripted real-window
  `OnBeforeClose` test is an accepted limitation: Wails exposes no callback
  suitable for scripted assertions.

### Real-window checks (2026-11-03)

A disposable profile driven by Windows UI Automation and `ctl` checked: the
Home "Not confirmed" manifest row and Confirm button (the session launched
afterwards), the error row for an invalid manifest, the phone address picker
(lists the PC's addresses and writes `mobile.interface` to that profile), the
workspace group Resume and Stop (with its confirmation), `ctl start/read/stop`,
the History drawer ([04](04-session-restoration.md#conversations-the-harness-starts-itself))
and the Queue menu ([08](08-attention-detection.md#prompt-queue-and-drafts)).
Not covered: a queue paused by a draft (typing into xterm could not be
automated).

## Do not overstate current readiness

The WebView2/xterm.js feasibility gate is substantially closed, but a visible
window is not evidence that terminal behavior, harness restore or security has
passed in general. Rely on the specific recorded findings. Known limits:

- **Authentication:** a real OAuth login for Claude Code was not attempted
  (the owner's setup uses a Foundry key); flags were probed on 2.1.100, 2.1.133
  and 2.1.316.
- **WebView2 missing:** detection and the native prompt exist; a clean
  environment without WebView2 will not be tested (user decision).
- **Tool installs:** confirmed winget installs are implemented, but a live
  winget install run was not exercised through the Home UI (only the declined
  confirmation and concurrent-install rejection paths). Further install and
  update limits are in the [security model](11-security-model.md#tool-installation).
- **Distribution:** signing, Smart App Control and the in-app update
  click-through are not verified ([17](17-contributor-guide.md#ci-and-releases)).
- **Restore:** Copilot restore of a session with real turns is verified
  through the manager (1.0.104) but not hosted in the app window; Claude Code
  restore and recall are verified through the manager (2.1.316). Claude tab
  switching and focus checks remain open
  ([24](24-claude-code-verification-plan.md)).
- **Harness coverage:** OpenCode cues and interrupt, GSD native skills, model
  replies after a switch and other per-harness gaps are in the
  [backlog](20-mvp-backlog.md#remaining-harness-live-verification-gaps).
- **Bridge security:** the navigation guard is verified only for top-level
  navigation by a temporary smoke; frame-navigation, frame-injection and
  negative bridge-dispatch tests are open
  ([11](11-security-model.md#desktop-ui-bridge)).
- **Terminal transport:** base64 event volume and backpressure under
  high-output harnesses are not evaluated
  ([15](15-terminal-rendering.md)).
- **Real-window UI:** many recent UI features (Conversations buttons, voice
  button, preset Queue action, Ctrl+Enter, draft cap, closing popup, model
  menu, packaged toolbar and palette) are unit-, type- or build-checked only.
  Each spec says which.
- **Process scope:** a PowerShell `Start-Process` child can detach outside the
  TauShell job and survive termination; TauShell manages only job members.
- **Stale runtime recovery:** tests cover the main cases
  ([03](03-session-lifecycle.md#runtime-recovery)); more could be added.

## Gotchas and settled boundaries

- The repository-local Wails fork is wired through two `go.mod` replacements
  (Wails v2.16.0 and its nested go-webview2 v1.0.22). When refreshing either,
  preserve both licenses and reapply the `NavigationStarting` patch from
  `third_party/wails/TAUSHELL_PATCHES.md` to both; changing only the top-level
  Wails copy does not update the WebView2 event wrapper.
- Navigation policy covers top-level navigation only and allows exactly
  `http://wails.localhost`. Do not widen it for a dev server or external link;
  keep bridge-origin validation enabled; add frame and bridge tests before
  calling the surface secure.
- Multiple installs of one harness: TauShell follows the first executable on
  `PATH` and Home shows the resolved path and version. Do not change PATH
  silently; use an explicit path for checks against another install.
- Do not force xterm mouse tracking; it is enabled only when the harness asks
  for it, so normal selection keeps working.
- Terminal sizing, `scrollback: 0` and Ctrl+C copy-or-interrupt are deliberate
  ([15](15-terminal-rendering.md)).
- Session `name` and `color` are edited in place (`session.UpdateConfigField`,
  comments preserved); `id` and the file name never change
  ([18](18-yaml-schema.md)).
- Go-side confirmations use the in-app modal once the page is ready, with a
  native fallback ([25](25-ui-design-system.md#interaction-decisions)).
- Do not guess at process ancestry or kill detached processes.
- Do not add a handle-table workaround or a process-wide handle threshold
  test; see [02](02-conpty-integration.md#bundled-conpty).
- Do not mark a feasibility item complete based on a compile-only check. After
  code changes run the build and test commands in the
  [contributor guide](17-contributor-guide.md#build-test-run) and re-run the
  executable smoke test when host or runtime code changes.

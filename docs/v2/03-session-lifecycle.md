# Session Lifecycle

TauShell manages persistent session definitions, not terminal tabs. Session
intent is stored in YAML; mutable process and harness-resume state is stored
separately in SQLite. A tab is only a presentation reference to a configured
session and never starts a process by itself.

## Phase 1 runtime states

| State | Meaning |
| --- | --- |
| `never-started` | No harness conversation has been created for this session. |
| `starting` | TauShell has persisted the launch intent and is creating PowerShell/ConPTY and starting the harness. |
| `running` | The TauShell-managed PowerShell (or `wsl.exe`) process is alive. This does not claim that the harness is generating a response. |
| `stopped` | The managed process exited normally or was deliberately stopped. |
| `failed` | Launch, terminal transport, restore, or shutdown failed, or startup recovery found an abandoned process record. The error remains visible for recovery. |

Thinking, waiting-for-user, frozen, suspended, snapshot, and archived states
are not part of the Phase 1 contract. The UI must not infer harness activity
from terminal text or whether a tab is selected.

## Start, restore, and fresh start

1. Load and validate the session's human-edited YAML definition.
2. Read runtime state and reconcile a stale process record without replacing
   the saved harness session ID.
3. Persist `starting` and a harness session ID before invoking the adapter.
4. Launch PowerShell 7 through ConPTY in the configured working directory,
   applying the session-scoped environment and UTF-8 setup. A session with
   `runtime: wsl` instead launches `wsl.exe --exec` in its distro and Linux
   working directory, forwards the environment through `WSLENV`, and cleans up
   leftover Linux processes after exit.
5. Pass configured harness arguments as discrete argv values, followed by the
   adapter-managed session identity and mode-specific arguments.
6. Report process launch and harness restore outcomes separately. A new
   PowerShell process is not proof that the prior conversation was restored.

**Start** creates a harness session only when no saved harness session ID
exists. **Restore** explicitly asks the adapter to resume the saved ID.
**Start fresh** is a separate, user-confirmed operation that replaces the
saved ID before launching a new conversation. Failed launch or restore remains
visible and must not be reported as successful recovery.

Restore starts a new PowerShell (or WSL) ConPTY process. It does not recreate the prior
PowerShell process, its environment mutations, or its terminal buffer.
Sessions active when TauShell closes or terminates unexpectedly are resumed on
the next startup, regardless of `auto_resume` or `auto_resume_all`. A normal
shutdown records them in SQLite setting `closed_with_app`; recovery of an
orphaned running record atomically marks it failed and records a
`resume_after_exit:<session-id>` marker. Startup consumes both sets of markers
once. Deliberately stopped sessions stay stopped unless their `auto_resume`
flag or global `auto_resume_all` is enabled. Sessions must have a saved ID and
no resume warning; sessions still running or starting in another app instance
are not relaunched. Automated tests cover normal shutdown, orphaned runtime
recovery, marker consumption and startup selection; a real close/kill and
relaunch in the app window has not been verified.

## Creating and deleting sessions

The session name is optional: when blank, `CreateSession` uses the project name
from `package.json`, `go.mod`, `Cargo.toml` or `pyproject.toml` in the folder,
else the folder name, adding suffixes such as (2) and (3) on collisions
(`cmd/taushell/project_name.go`). Creation saves validated YAML and returns the
never-started snapshot from that configuration without rereading the full
session list, so an unrelated listing failure cannot make a successful save
look like a failed create; the new session is then selected and started.
Desktop tests cover the snapshot, persisted launch arguments, invalid
configuration, and duplicate-ID rejection without overwriting existing YAML.

Deleting a session (the `x` on a Home tile or sidebar row, after a
confirmation) refuses a starting or
running session, including one active in another TauShell process, removes the
YAML and runtime state as described in [storage](12-storage-layout.md), and
never touches the harness's own data or the working directory. Only a
TauShell-created worktree may be removed with it; see
[git worktrees](27-git-worktrees.md).

## Runtime recovery

The runtime database records the TauShell-managed process ID and last update.
On listing or starting a session, TauShell checks a recorded running process
and reconciles it to `failed` when it is no longer alive. A recent `starting`
record is allowed a short recovery window; an abandoned startup is then marked
failed with an actionable retry message. Reconciliation uses a conditional
update so it cannot overwrite a newer process state, and preserves the saved
harness session ID. A live process whose creation time is after the record's
last update is a reused PID, not the session (`internal/session/process_windows.go`).
Stale-runtime recovery tests cover an abandoned startup, a recent `starting`
state, running records with missing or exited PIDs, and a live process owned by
another window (marked running but not `RunningHere`); other cases could be
added.

Two TauShell processes cannot start the same configured session concurrently.
The runtime store uses a SQLite write transaction to reject duplicate live
starts. Do not infer process ownership from ancestry or terminate a process
that is not managed by TauShell's ConPTY job.

## Stop and application shutdown

Stopping a session requests graceful interruption, waits for the configured
grace period, and force-terminates remaining processes in TauShell's job when
needed. Concretely, `Manager.stop` first types the manifest's `graceful_exit`
input (Claude Code and Copilot CLI: Ctrl+C, `/exit`, Enter; Codex, GSD and
OpenCode use Esc and `/exit` or `/quit`) and waits up to 8 s for the harness
and its host process to quit. If that input is absent, fails or times out, it
sends a single Ctrl+C (3 s) and then force-terminates, shown as "Graceful
interrupt failed or timed out". Desktop stop and shutdown calls allow 25 s for
this sequence. A graceful stop does not guarantee resume. Recorded results:
Copilot CLI `/exit` in the production window (about 1.5 s, exit code 0, not
forced), Copilot CLI 1.0.104 stop then restore with recall through the manager
(stop about 2.2 s), and Claude Code 2.1.316 busy and idle stop (see the
[Claude results](24-claude-code-verification-plan.md#5b-re-run-with-a-working-login-2026-11-02-claude-code-21316-windows-11)).
OpenCode exits non-zero after `/exit` and `pwsh -Command` propagates that, so a
requested quit with a non-zero exit is reported as stopped. Forced termination
and cleanup failures are reported. If shutdown
fails or times out, the manager remains retryable and the UI must not silently
claim that all sessions stopped.

Before closing with managed sessions active, ask for confirmation. Cancelling
keeps the window and sessions available. Confirming attempts to stop all
managed sessions and shows each outcome in the closing progress popup:
force-stopped sessions stay listed for a few seconds before the window closes,
and a failure keeps the window open with the reason and the sessions that did
not stop. Without the popup (the UI never loaded), native dialogs report the
same outcomes. Shell or broker
processes explicitly detached outside the job are unmanaged and are not
guaranteed to stop with TauShell.

## CLI recovery

The standalone `list`, `start <session-id>`, and `restore <session-id>`
commands remain available without the desktop UI. They use the same YAML,
runtime store, and harness adapter semantics; `start` and `restore` reject WSL
sessions. `ctl` (`list`, `wait`, `send`, `start`, `stop`, `read`) drives a
running desktop app through its opt-in control channel (`control.enabled` in
`config.yaml`).

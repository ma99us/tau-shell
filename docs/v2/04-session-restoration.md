# Session Restoration

TauShell stores editable session configuration separately from changing runtime state. A restored session is a newly launched PowerShell/ConPTY process; it is not the original process or a replay of its terminal buffer.

## Phase 1 flow

1. Load one session definition from its YAML file.
2. Load its persisted harness conversation ID from runtime state, when one is available.
3. Start a new PowerShell 7 ConPTY in the configured working directory and apply the session environment/bootstrap.
4. Invoke that harness adapter's explicit resume command for the persisted ID.
5. Report launch and resume outcomes separately. Unsupported or failed resume must not be represented as a successful conversation restore.

Sessions active at app close or unexpected termination are automatically
restored at next startup, even without per-session `auto_resume` or global
`auto_resume_all`. Those preferences additionally restore eligible sessions
that were deliberately stopped; see [startup recovery](03-session-lifecycle.md).
The
CLI exposes `taushell start <session-id>` and `taushell restore <session-id>`.
The Bubble Tea TUI was removed; the local desktop GUI has Home/setup and
embedded terminal tabs. It opens Home by default and automatically restores only
inactive sessions with a saved harness ID and no resume warning. Sessions still
running or starting in another window are excluded. Otherwise the user
chooses Start or Restore; Start fresh requires confirmation before replacing a
saved ID. Live sessions continue running when their tab is not selected, and
closing a live tab stops it only after confirmation. A running session always
has a tab and sidebar item.

Only TauShell-launched sessions are managed. Concurrent starts of the same
session are rejected using a SQLite write transaction; active state is checked
against the recorded PowerShell process. The UI hides Restore when an adapter
already reports the saved conversation unavailable. If a restore is invoked
and its resume check rejects the ID, the session instead starts a new
conversation and the desktop shows "Could not resume: ... Started a new
conversation instead."; the CLI prints a corresponding warning to stderr.

The managed PowerShell process exits when its harness command exits. Restoration recreates the configured working directory and environment; it does not preserve arbitrary shell variables, functions, or the original PowerShell process.

## Harness resume IDs

Claude Code and Copilot CLI use a TauShell-generated UUID, persisted before
launch; their current manifests pass `--session-id <id>` on start and
`--resume <id>` on restore. GSD uses a TauShell-named session file. Codex and
OpenCode choose their own IDs, which TauShell discovers after launch and claims
only when the match is unambiguous. Do not use a harness's "continue most
recent" behavior for automated restore because it can select a different
conversation.

Earlier help probes on Claude Code 2.1.263 and Copilot CLI 1.0.96-2 established
CLI-level options, not provider-backed restore. The earlier Copilot
implementation used `--session-id` for both start and resume; the current
manifest uses `--resume`. A fake-executable smoke verified persisted-ID reuse
and child environment delivery. A disposable provider-backed Copilot CLI
1.0.100-1 test restored the exact session and recalled a prior response; it
used a temporary working directory and made no file changes. A later
manager/ConPTY run also verified Copilot 1.0.104 recall. Claude Code 2.1.316
restored and recalled a real conversation through the session manager and
ConPTY on 2026-11-02; this was not a full hosted-xterm restore test. See the
[Claude verification results](24-claude-code-verification-plan.md#5b-re-run-with-a-working-login-2026-11-02-claude-code-21316-windows-11)
and the [backlog](20-mvp-backlog.md#phase-1-status-and-remaining-work).

## Choosing an earlier conversation

A session that has had several conversations (Start fresh rotates the ID) lists
them under the History icon in the side rail. Resuming a chosen one runs the
harness resume check, records the outgoing conversation's usage, swaps the saved
`harness_session_id` (refused when another session owns that ID) and restores.
On a running session the UI first warns that it will be closed; the host then
stops it with the normal ladder (graceful exit, interrupt, forced termination)
before switching. If the launch fails the previous ID is put back and the error
is shown; success is still only claimed as far as the harness confirms it. Only
conversations the usage ledger or the saved ID already knows are offered, and
titles come from the harness's own files (Claude Code, Copilot CLI).

The New conversation button (side rail, next to History) confirms, stops a
running session the same way and starts fresh; the old conversation stays in
History. The former Clear button, which sent `/clear` and left TauShell on the
old ID, was removed.

### Conversations the harness starts itself

While a session runs (and once after it exits) the host looks for the
conversation of the same folder the harness is now writing to, in the harness's
own files, and records it as the saved ID, so History lists it, a plain Resume
continues the latest one, and the top bar's model and the busy/idle state follow
it (`internal/sessionhost/conversation_track_windows.go`,
`internal/harness/latest.go`). This covers `/clear`, `/new` and an in-harness
`/resume` of another conversation.
Detection covers Claude Code (`~/.claude/projects/<folder>/*.jsonl`), Copilot CLI
(`~/.copilot/session-state/*/` matched by `cwd`), Codex and OpenCode (Windows
home only); GSD has no reliable signal and is button-only. Claude Code and
Copilot CLI pick the most recently written conversation, and the current one
competes too, so it stays while it is in use and switching back to an earlier
one is followed. Codex and OpenCode discovery orders by creation, so it adopts
only a conversation this launch has not had yet. The ID is changed
only by a compare-and-set against the launch token and the expected current ID,
so a conversation chosen in History or a newer launch is never overwritten, and
tracking pauses while the session is being closed to switch. A conversation
already owned by another session is never adopted. Candidates written within 5
seconds of the newest are a tie: one this launch has not had yet wins it, else
the current one stays, else nothing is adopted. A conversation with no usage yet
may not appear in History.
Fixed 2026-12-10: the current conversation used to be excluded from the search,
so after an in-harness `/resume` the conversation just left looked newest and the
saved ID flipped between the two every 5 seconds; the model and busy/idle state
flipped with it.
Live check (2026-11-25, disposable folders, Windows): Claude Code `/clear` and
Copilot CLI `/new` were adopted and both conversations listed; Resume on a
running session switched back. Copilot CLI `/clear` keeps the same conversation
ID, so it is not a new conversation to TauShell. Codex and OpenCode detection
reuse the launch-time discovery and were not run live for this feature.
The opt-in live test is `TAUSHELL_LIVE_CONV=claude-code|copilot-cli` (optional
`TAUSHELL_LIVE_CONV_CMD`) `go test ./internal/sessionhost -run
TestLiveConversationSwitch -v`. One Copilot CLI `/new` run out of five did not
adopt the new conversation; the cause is unknown. The History drawer refreshes
about every 6 seconds (`frontend/src/conversationsDrawer.tsx`). Not verified:
Codex, OpenCode and GSD live, WSL, and the New conversation and History
buttons and dialogs in a real window. An earlier window check (2026-11-03,
disposable profile, Claude Code, Windows UI Automation) saw History list both
conversations of a session with id, model and tokens, filter and copy the id,
and restart the session on an older conversation; `ctl start --restore`
resumed the latest one.

## Limits

- A clean Ctrl+C and process shutdown may improve the harness's ability to persist its session but cannot guarantee that in-progress work or uncheckpointed state is saved.
- PowerShell restoration and AI conversation restoration are distinct outcomes.
- Record/report failures and allow a user to retry or start a fresh harness session explicitly.

## WSL sessions

A WSL session restores the same way: a new `wsl.exe` ConPTY process in the same
distro and Linux working directory, never the original process. The harness
resume check, model, title, usage and activity readers use the distro home
learned at launch and only read while the distro is running; a stopped distro
is not started to read state, so final usage is ingested on the next launch. Launch
or restore failures, including an unavailable distro, are reported, not hidden. Harnesses that
discover their own session ID (Codex, OpenCode) are rejected for WSL, and Clone
of a WSL session is refused for them. Design, status and backlog: [`docs/wsl/`](../wsl/).

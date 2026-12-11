# Attention Detection

Session activity is inferred from harness-owned cues where available; TauShell
does not compare whole-screen text or use cursor position to infer state.
Harness-specific parsing is in `frontend/src/attention.ts`.

## Signals

- **Claude Code:** terminal-title spinner glyphs indicate working and the
  idle title glyph indicates idle unless the footer still advertises an
  interrupt control or explicitly running background agents/tasks. Recognized trust, permission, question, and
  plan-approval footers indicate input; the title alone does not. Working and
  input cues were recorded on Claude Code 2.1.316 through the session manager
  and ConPTY: the idle title is `✳ Claude Code` (U+2733); working animates
  U+25D0-25D3 as well as braille; the title stays `✳` while a permission prompt
  is open, so it cannot signal input. Input footers captured live: "Enter to
  confirm ... Esc to cancel" (trust folder), "Esc to cancel · Tab to amend"
  (shell and file-edit permissions), "Enter to select ... Esc to cancel"
  (questions) and "/plan to preview" (plan approval).
- **GitHub Copilot CLI:** busy/idle come from the harness's own session log
  (`activity: copilot-events`, `internal/harness/activity.go`): a user message,
  turn start or tool call means working; a turn end with nothing following for
  2 s means idle. The log reader does not depend on footer wording, which changes
  between modes (for example autopilot's `Autopilot · Allow All · Working ·
  286 B esc esc interrupt`). A visible Working footer overrides a log idle
  answer: Copilot Fusion can defer normal turn events until committing its
  result, leaving the bounded log tail without current lifecycle events.
  Both the older `esc` footer and the observed 1.0.124/Fusion
  `Working ... ctrl+c interrupt` footer are recognized.
  The selection footer ("enter to select ... esc to cancel") still indicates a
  prompt that needs user input (the log does not record it); this was verified
  live on Copilot CLI 1.0.103 with a permission prompt in a session started
  without `--yolo`. Other Copilot pickers share that footer and are also
  treated as waiting for input. Cues were observed on Copilot CLI 1.0.103 and
  autopilot on 1.0.105. `combineSignal` merges the two. Copilot sends only
  topic titles, no BEL or OSC 9/777/133 notifications.
- **GSD and Codex:** working/idle are read from their own session logs
  (`gsd-jsonl` and `codex-rollout`), rather than inferred from terminal output.
  Codex recognizes both legacy `task_started`/`task_complete` and newer
  `turn_started`/`turn_complete` rollout events. Reasoning deltas and active
  tool/command items also keep the session marked working when lifecycle
  events are delayed.
- **Tools without a cue or activity reader:** recent terminal output is the
  fallback. This currently includes OpenCode. Output within 400 ms after a
  keystroke is treated as echo; output within the last 2.5 seconds indicates
  working. Silence is not proof that the harness is waiting for input.
  OpenCode observations (2026-11-03, raw output only, not enough for cues): the
  idle title is `OpenCode`; after the first prompt it becomes `OC | <topic>`
  and stays, so it cannot signal state; while a reply streams a bar is drawn
  above the footer, and the reply ends with `· <seconds>s`. The rendered
  idle/working screens were not captured, so no OpenCode cue is shipped.

The screen reader checks only the harness title or specific status/footer rows,
not the full terminal buffer. A visible input cue wins over a fresh log signal;
otherwise working from either source wins over idle. With no working or input
cue, a fresh log idle answer or a screen idle cue is used. This also prevents
queued prompts from being sent while a visible Working footer contradicts an
idle log. Output
timing is used only when the harness declares neither screen cues nor an
activity reader. If either is declared but supplies no signal, the session
counts as not working rather than inferring work from redraws. For a harness
without an activity reader, a screen working cue with no non-echo output for
15 seconds is treated as stale. These rules are in `combineSignal` and
`nextActivity` in `frontend/src/attention.ts`, with focused tests in
`frontend/test/attention.test.ts`. Output-timing state is heuristic and is not
treated as a confirmed harness cue for automation.

### Footer compatibility

Copilot and Claude use manifest `footer` cues over at most the bottom eight
visible physical rows, never scrollback or the whole transcript. The reader:

- Rejoins xterm soft-wrapped lines, normalizes Unicode spacing and invisible
  joiners, and accepts `Ctrl+C`, `Ctrl + C`, `Ctrl-C` and `Control+C`.
- Excludes ruled input drafts. Only the status line immediately above the input
  and footer below it remain eligible; if a tall draft hides its top rule,
  only the footer below its bottom rule is eligible.
- Without rules, reads the bottom contiguous text block, ignoring trailing blank
  rows and stopping at an input marker or blank separator. Separate logical rows
  are not joined, so unrelated output cannot assemble a control phrase.

The patterns recognize semantic controls such as `Esc to interrupt` and
`ctrl+c stop`, not mode names, model names, spinner verbs or timers. Selection
controls tolerate optional "to", casing and reordered Enter/Esc hints. Explicit
positive running/working/active agent or task counts veto idle; zero, completed
or inactive counts and mode labels alone do not prove work. Input cues take
priority even when background work is running. Broader input detection does
not broaden phone approval: the separate permission and highlighted-Yes checks
are unchanged.

Synthetic footer replays cover mode/approval combinations, wrapped controls,
scrollback bounds, drafts, background work and permission precedence. The
1.0.124/Fusion footer was observed in the app; the variation matrix is not a
claim of live verification of every provider mode/version. Arbitrary future
layout or control changes can still require adapter updates; unknown text is
not itself evidence of idle. Existing log/title readers remain in use.

## User attention

Sidebar rows and tabs show `StateIcon` (`frontend/src/sessionVisuals.tsx`):
spinner = working, solid green = quiet, grey = not running, red = failed, and
an orange square = waiting for your answer. A quiet or waiting session that was
not selected and focused glows ("unseen") until it is selected or typed in.

A transition into a recognized input prompt can raise an input alert. A
transition from working to idle can raise a completion alert after at least
three seconds of work. Alerts are delivered only while TauShell is in the
background; selecting and viewing the session clears its unseen indicator.
Unknown or unsupported prompt types are not claimed as input-required.

## Prompt queue and drafts

Queued prompts are per session and persist as described in
[storage](12-storage-layout.md#queued-prompts). The Queue menu exists only for a
running session whose harness has an idle cue. It sends one prompt at a time,
in order, only on a confirmed idle signal, never into a permission prompt, an
unknown state or an unsent draft. Right-clicking a prompt preset offers "Send
now" (or "Insert for editing") and "Queue"; Queue goes through the same
`enqueuePrompt` path (`frontend/src/promptQueue.ts`), so the same guards apply.
Ctrl+Enter in the terminal (all harnesses) moves the typed draft into the queue
and is never passed to the harness. Earlier builds passed it through when the
draft read as empty, and xterm sends Ctrl+Enter as a plain Enter, so the prompt
was submitted.

Draft reading: Copilot CLI's input sits between two full-width rules with
wrapped rows indented, and the ruled reader reads every row (an earlier reader
saw only the first row and scanned 12 rows, so a tall draft read as empty). The
box stops growing at rows/2 - 2 rows (measured on 24, 40 and 60-row terminals)
and then scrolls, hiding part of the draft, so a draft at that height is
refused with a notice instead of being queued. OpenCode drafts are read from
its indented input box (bottom border `╹▀`).

Verification:

- 2026-11-03 (disposable profile, Claude Code, Windows UI Automation and
  `ctl`): the Queue menu sent queued prompts in order once idle, held the rest
  while the harness worked, removed and cleared items, and audited "queue
  send". Not covered: a queue paused by a draft (typing into xterm could not be
  automated).
- 2026-12-10: Copilot CLI 1.0.124 drafts were captured through ConPTY
  (disposable folder, nothing submitted) and replayed in a headless xterm.
  Short and wrapped drafts were cleared by the queue's Backspaces; a draft at
  the cap was not.
- OpenCode drafts: captured raw output replayed in a headless xterm; the empty
  placeholder reads empty and typed text reads as a draft. Conversation-time
  screens were not re-captured.
- Not verified in a real TauShell window: the preset Queue action, Ctrl+Enter
  and the draft cap. Frontend unit tests cover the attention helpers and shared
  send planning; React components and the packaged widgets have no direct
  component tests.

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
  and ConPTY.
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
  The selection footer still indicates a prompt that needs user input (the log does
  not record it). Cues were observed on Copilot CLI 1.0.103 and autopilot on
  1.0.105. `combineSignal` merges the two.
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

A transition into a recognized input prompt can raise an input alert. A
transition from working to idle can raise a completion alert after at least
three seconds of work. Alerts are delivered only while TauShell is in the
background; selecting and viewing the session clears its unseen indicator.
Unknown or unsupported prompt types are not claimed as input-required.

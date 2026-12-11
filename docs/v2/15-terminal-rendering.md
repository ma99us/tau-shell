# Terminal Rendering

## Phase 1: Windows 10 local terminal compatibility

- Preserve ANSI colors and correctly pass Unicode text through the ConPTY/PowerShell pipeline.
- Validate UTF-8 input/output and code-page configuration, including the PowerShell bootstrap's `chcp 65001` setting.
- Keep TauShell-owned prompts, controls, and picker decorations ASCII so they do not depend on a special font; session IDs remain available alongside user-defined names as a readable selection fallback.
- Treat session names and harness output as user/provider text: pass them through without font-dependent substitutions, and do not silently alter system font settings or promise glyphs the installed font cannot render.
- Nerd Font glyphs are relevant only when user/provider text includes them; document that their appearance depends on the terminal font.
- Test on the project's Windows 10 development environment as well as any later supported Windows versions.

General mobile-friendly terminal rendering is outside Phase 1. The
experimental phone companion can show a bounded, read-only view of visible
terminal text; it is not a full terminal renderer.

The CLI sets UTF-8 console code pages around interactive commands and
restores the previous values afterward. The Bubble Tea TUI was removed; the
desktop uses WebView2 and one xterm.js instance per open session, continuing
to drain output when its tab is not selected. Automated stream/process checks
cover supplementary-plane emoji input, Unicode/emoji output bytes, ANSI,
resize, and concurrent fake sessions. Those checks alone do not prove desktop
rendering. A separate Windows 10 production-window fixture verified Unicode,
split UTF-8, ANSI, cursor movement, input, and resize through the full path;
hosted Claude Code and Copilot CLI walkthroughs were also recorded. See the
[backlog](20-mvp-backlog.md#phase-1-status-and-remaining-work) and
[ConPTY fixture results](02-conpty-integration.md#repeatable-hosted-terminal-fixture)
for backend and verification limits. TauShell does not detect font coverage or
rewrite provider text; glyph appearance depends on the renderer and installed
fonts.

Terminal sizing: xterm's `FitAddon.fit()` does nothing until the first render
measures a cell, leaving 80x24. `launch()` awaits `fitTerminalNow` before
`StartSession`, and the size is re-sent 0.5 s and 2 s after start because a
resize during harness initialization can be lost. Terminal padding lives on
`.xterm` (the fit addon does not subtract its parent's padding). The terminal
has `scrollback: 0` and no scrollbar by design: scrolling belongs to the
harness. Terminal chunks reach the WebView as base64 events; event volume and
backpressure under long-running, high-output harnesses have not been
evaluated. Do not switch to text decoding in Go.

Clipboard: Ctrl+C copies when text is selected (otherwise it still interrupts the harness), Ctrl+V pastes, both through the native clipboard. Clipboard images: harnesses read the image from the Windows clipboard themselves, each on its own key, declared as the manifest's `widgets.image_paste_input`. When the clipboard holds an image and no text, Ctrl+V and right-click Paste send that key; text is always pasted as text, even when an image is also present, and with neither text nor an image nothing is sent. The Go host only checks which clipboard formats are available (`ClipboardHasImage`); it never reads the image. Probed through ConPTY with an image-only clipboard: Claude Code (2.1.337) and GSD (1.23.0) read the image only on Alt+V, Copilot CLI on Ctrl+V, Alt+V or an empty bracketed paste, OpenCode (1.19.5) on Ctrl+V or an empty bracketed paste. Codex is set to Ctrl+V from its source keymap; not verified live (not signed in on the test machine). Not yet confirmed in a real TauShell window. Harnesses that select text themselves (Claude Code, Copilot CLI) copy with the OSC 52 escape; the embedded terminal writes that text to the clipboard and refuses read requests (`frontend/src/osc52.ts`). Manually confirmed on Claude Code and Copilot CLI.

WSL sessions: the stream comes from `wsl.exe` (no PowerShell `chcp 65001` bootstrap; Linux defaults to UTF-8). Rendering, resize, bracketed paste and clipboard images through `wsl.exe` in a real TauShell window are not yet verified; see [`docs/wsl/06-backlog.md`](../wsl/06-backlog.md).

# UI design system

Status: describes the shipped Phase 1 desktop UI (React in WebView2). The
tokens live in code; this document explains them and the GUI decisions behind
the screens. If the two disagree, fix whichever is wrong in the same change.

## Where the theme lives

| File | Role |
|---|---|
| `frontend/src/theme/dark.css`, `light.css` | The same color tokens per theme (`:root[data-theme]`), including terminal, ANSI palette, brand-mark and session tag colors. Values only. |
| `frontend/src/theme/base.css` | Theme-independent tokens: fonts, the `--fs-N` type scale (`calc(Npx * var(--font-scale))`), radii, terminal font size. |
| `frontend/src/theme/appearance.ts`, `appearanceModel.ts` | Applies `data-theme`, `--font-scale` and the terminal size, follows the OS for System, and reports the resolved theme to the host. |
| `frontend/src/theme/theme.ts` | JavaScript access to those tokens (xterm options, tag swatches, brand fills). It reads the CSS variables at runtime and contains no color or size literals. |
| `frontend/src/style.css` | Layout and components. It must not contain raw color, font-size or border-radius literals; use tokens. |
| `frontend/scripts/check-tokens.mjs` | `npm run check:tokens` fails on hard-coded colors, font sizes or radii anywhere in `src/` outside `src/theme/`, and when dark and light define different token sets. Run it before committing UI changes. |

Rules for changes:

- Never hard-code colors, font sizes or radii in screen code (`main.tsx`,
  components, `style.css`). Always use a token.
- Add a token before using a new color. Reuse the nearest existing one first.
- Need a value in JavaScript? Add a token and read it through `theme.ts`.
- Per-session colors are the one runtime theme input. A session tag sets
  `--session-color` inline (`sessionColorStyle`), and the CSS mixes it with
  `color-mix()` against `--bg-panel` using the shares published as
  `--session-tint-*`. Untagged sessions retain the neutral session surface;
  their active tab and sidebar row use the high-contrast accent outline. Text on a tinted surface is chosen per state by contrast
  (`sessionColor.ts`, WCAG 4.5:1 with a pure black/white fallback); the project
  icon text uses the same rule.
- TauShell-owned UI text is ASCII (`~$`, `k`, `M`, `x`, `|`). Provider output
  in the terminal is never rewritten.
- No `target=_blank`; links go through the host.

## Themes and text size

Themes: Dark (default), Light and System (follows the OS). Chosen on Home > Appearance or the command palette and stored in the `appearance:` section of `config.yaml` (`theme`, `fontScale` 0.8-1.6, `terminalFontSize` 9-28). External edits apply at the next start. The title bar follows the theme. UI text size scales every `--fs-N` token; the terminal size is a separate setting.

Tokens keep their component-facing names (`--text-N`, `--accent-bg-N`); dark and light define the same set. A full rename to a two-layer semantic set was not done.

Harnesses: TauShell sets the xterm palette, selection and a minimum contrast ratio (4.5 in light), and exports `COLORFGBG` (user value wins) to new sessions. A running harness that draws fixed truecolor or 256-color backgrounds keeps them; some offer their own theme command (for example `/theme`). Not verified live: light rendering in real harnesses and the visual polish of the light palette; contrast is covered only by token unit tests.

### Tokens

Neutral surfaces (darkest to lightest): `--bg-app` (window and terminal),
`--bg-inset`, `--bg-panel` (sidebar, tab strip, empty cards), `--bg-card`
(session tiles), `--bg-raised`, `--bg-hover`, `--bg-control`,
`--bg-control-hover`, `--bg-elevated`. Overlays: `--scrim`, `--shadow-soft`,
`--shadow-deep`.

Borders: `--border-subtle` (structural dividers, 1px), `--border` (cards),
`--border-strong` (dashed empty state, controls), `--border-hover`,
`--border-muted`, `--border-control-hover`.

Text ramp: `--white`, `--text-1` (strongest, hover) to `--text-11` (dimmest).
Typical use: `--text-2` body, `--text-title` headings, `--text-7` muted copy,
`--text-9` and dimmer for small labels and meta.

Accent (green) is the brand color. `--accent` is the primary button and focus
family; `--action` is the bright green tile button (Resume/Start). Active
navigation, tabs and selected items use the dark green ramp
(`--accent-bg-*`, `--accent-border-*`, `--accent-text-*`).

Status colors, always paired with a shape or label, never color alone:

| Token | Meaning |
|---|---|
| `--status-ok` | running / healthy (green dot) |
| `--status-warn` | warning (yellow dot) |
| `--status-unseen` | finished, not yet seen (pulsing yellow circle) |
| `--status-input` | waiting for you (orange **square**, pulsing when unseen) |
| `--status-failed` | failed (red) |
| `--drop-indicator` | drag-and-drop insertion line (blue) |

Danger (delete, errors, failed notices) has its own text, background, border
and solid ramps (`--danger-*`).
Project file icons use the `--file-*` palette; folder and conversation-history
warnings retain their existing amber through `--file-folder`. Mathematical
black/white contrast fallbacks are computed in `sessionColor.ts`, not theme
styling literals.

### Type

- UI font `--font-ui` ("Segoe UI", Inter, sans-serif), base 14px on `:root`.
- Monospace `--font-mono` for paths, commands and toggles. The terminal uses
  `Cascadia Code, Consolas, monospace` at 14px (`theme.fontMono`).
- Scale `--fs-10` to `--fs-22`. Most chrome is 12px; small meta and labels
  are 10-11px; card and modal titles 15-16px; the Home title is
  `clamp(25px, 3vw, 34px)` at weight 650 with `-0.035em` tracking.
- Uppercase labels use `--tracking-label` (0.12em); the eyebrow uses
  `--tracking-eyebrow` (0.13em).

### Radius and spacing

Radius scale `--radius-2` to `--radius-20`. Buttons and tabs 6px, cards 9px,
empty cards 10px, modals larger, status dots 50%. Tabs round only the top
corners. Spacing is plain px in `style.css` (no spacing tokens yet); common
gaps are 8, 10 and 13px, card padding 15px, Home padding `34px 36px 42px`.

## The eyebrow style

A small, bold, wide-tracked, uppercase, green label above a heading. It was
used on the Home hero as "LOCAL SESSION WORKSPACE"; the owner likes the style
but the Home text was removed (the hero is now just the title and subtitle).
The style remains in use above modal titles ("NEW WORKSPACE", "RENAME
SESSION", "DELETE SESSION", "CLOSE SESSION TAB" and dialog notices).

```css
.eyebrow {
  margin: 0 0 10px;
  color: var(--accent-eyebrow);   /* #83d5a7 */
  font-size: var(--fs-10);        /* 10px */
  font-weight: 700;
  letter-spacing: var(--tracking-eyebrow); /* 0.13em */
}
```

Text is written in uppercase in the source (no CSS `text-transform`), and
stays ASCII. Use it for a short category label directly above an `h1` or `h2`,
never for body text or inside buttons.

## Layout

- **Shell:** a sidebar (244px, collapsible to a 58px icon rail, remembered in
  `localStorage`) and a main area with a 42px tab strip over the content.
  Below 820px the sidebar narrows to 205px; below 620px chrome compacts.
- **Sidebar:** brand row, a Home nav row, then workspace groups of session rows
  for sessions that have an open tab. Each session row
  has a state icon, the name and a small second line. Rows can be reordered by
  drag; the blue drop line shows the target. The active Home row uses the green
  ramp; an active session row shows an outline in its readable text color.
- **Tabs:** persistent session tabs next to a fixed Home tab; the strip
  scrolls with hidden scrollbars and arrow buttons. Active tab uses the green
  ramp. A tagged session colors its tab, sidebar row, top bar (tint plus a 3px
  bottom border) and the terminal's left edge so a prompt is not typed into the
  wrong session; the active tab/row gets an outline and a bold label. A running
  session's tab closes only after a confirmation that interrupts it.
- **Top bar:** state dot and tool, the project path with an Open in File
  Explorer button, the git branch with sync button, model and usage. A green
  `*` after the branch means uncommitted changes; a green `*` after the `+N -M`
  counts means unpushed or missing commits.
- **Home:** hero (title, subtitle, actions), the sessions header with the
  month usage totals, a grid of session tiles
  (`repeat(auto-fill, minmax(min(100%, 300px), 330px))`, 13px gap), then the
  tools panel.
- **Session tile:** project icon and state pill on top; the name line with
  total tokens and `~$` price pulled to the right (name ellipsizes, usage
  never wraps); path and meta; error text; actions (primary tile button plus
  text buttons).
- **Tools panels:** general tools first, then AI Harnesses in a separate panel
  underneath. Each tile has a non-wrapping name/version heading, executable
  path on the second line, optional warnings below, then optional install or
  update actions. Long names and paths ellipsize with full-text tooltips. The
  status dot is vertically centered on the left, opposite the config gear in
  a reserved right-hand column. Harness config gears keep their existing host
  action. An "Update to X" button appears only when an update is detected;
  when X ships only with a different installer type it reads "Switch to
  MSIX X" (with a Vendor page link), or "Get X from vendor" when TauShell
  cannot switch to that type.
  Refresh in the Tools header refreshes both panels, with a spinner to its
  left; the button is disabled while refreshing and always re-enabled.
- **Session top bar:** `tool | path | branch | model | tokens | ~$cost`,
  with dim `|` separators (`.toolbar-sep`). A part with no value is dropped
  together with its separator. An expensive model (Opus, "pro", "max", o1/o3;
  `modelTier.ts`) is shown bold in the warning color; on a tagged session the
  warning hue is adjusted per color (`warnOn`) to keep 4.5:1 on the tinted bar.
  Status text and the harness widgets (Commands,
  Prompts, Model, Resume) sit on the right.
- **Home panel feedback:** Home panels share `HomePanel` and `PanelFeedback`.
  Progress, success, warning, and error messages render in the footer of the
  panel that owns the action. Tool install/update results route to Tools or AI
  Harnesses; refresh, skills, phone, control-channel, secrets, and session
  feedback stay with their own panels. Do not add a floating Home result banner.
- **Toasts:** `toasts.ts`/`toast.tsx` (`useToasts`, `ToastStack`) are the one
  toast flow. A toast has a scope: `APP_SCOPE` for TauShell-wide results, which show
  above every tab, or a session id, which floats over the top of that session's
  terminal (`.toast-overlay`, so the layout and side rail never move) and only
  while its tab is selected. Session failures (launch, stop,
  terminal, Git sync, queue send) pass the session id to `showError`/`notify`. A
  scope keeps one toast per tone; info toasts may expire, errors stay until dismissed.
- **Modals and palette:** centered over `--scrim`; eyebrow, then `h2`;
  actions right-aligned; Escape closes only the topmost dialog (`useEscape`).
  The command palette (`Ctrl+Shift+P`) is a grouped, keyboard-navigable list.
  The New and Clone dialogs disable harnesses that detection reports missing or
  unusable (PowerShell runtime only), the PowerShell runtime when PowerShell 7
  is unusable, and WSL when no distro exists (not verified in a real window).

## Interaction decisions

- **Primary vs secondary:** one primary (green) action per surface; others are
  secondary or text buttons. Destructive actions use the danger button and a
  confirmation naming the session.
- **State is never color only:** running is a dot, "waiting for you" is a
  square, unseen is animated, failed is red with text.
- **Focus:** a 2px `--accent-focus` outline with 2px offset on all controls
  and tab panels. Disabled controls are 55% opacity with a not-allowed cursor.
- **Motion:** one spinner (`state-spin`, 0.9s) reused for working states and
  Refresh; glow pulses (1.4s) for unseen states; 120ms color transitions on
  buttons. No other animation.
- **Opening files:** settings, prompts and tool configs open in the system
  default editor through `ShellExecute` (notepad as fallback), never through a
  console window.
- **Honest numbers:** token and price figures are estimates; unpriced usage
  shows a trailing `+` or `$?`, and tooltips say "estimate".
- **Errors surface:** failures show a banner or notice; nothing is swallowed
  silently.
- **Open-state icon buttons:** an icon button that opens a drawer, menu or
  dialog stays highlighted (`--bg-control-hover`) while it is open, through
  `aria-pressed="true"` (drawers, voice) or `aria-expanded="true"` (menus,
  dialogs). The state comes from the open flag, so every way of closing it
  restores the normal look.
- **IDE split button:** top bar, after the path. The main part opens the last
  IDE; the caret opens a `position: fixed` menu (the toolbar clips overflow).
  Icons come from the installed executable, not bundled assets.
- **Voice typing button:** a mic button at the bottom of the session side rail
  of a running session. It focuses the terminal and presses Win+H through
  `SendInput` (`ToggleVoiceTyping` in `cmd/taushell/voice_windows.go`,
  `voiceButton.tsx`). Windows does not report whether voice typing is
  listening, so the pulse only shows that TauShell toggled it. Verified: the
  `SendInput` call succeeds; not verified: the button in a real window.
- **Confirmations:** yes/no prompts use `ConfirmDialog` (`dialogs.tsx`): an
  `alertdialog` with an eyebrow, a title, Cancel focused first, Esc to cancel,
  Tab kept inside, and focus returned to the opener. The backdrop does not
  dismiss it. Pass `danger` for destructive actions. Forms such as Rename and
  Notes keep their own dialogs. Go-side confirmations (shutdown, forced-stop
  notice, tool installs) go through `App.messageDialog`, which shows the in-app
  modal via the `dialog-request` event and `AnswerDialog`
  (`cmd/taushell/dialog_windows.go`) once the page has called
  `DialogHostReady`; before that it falls back to the native Wails message box
  (default No). Only the pre-window WebView2 prompt and the startup error box
  are always native.
- **Menus and popovers:** close through `useDismiss` (`useDismiss.ts`): a press
  outside, Esc, and optionally window blur or resize. A context menu inside
  another menu handles Esc itself, so only the inner menu closes. The toolbar
  menus do not close on blur, so a queue draft survives Alt+Tab.
- **Prompt presets:** the popover uses a non-modal dialog with collapsible
  groups, one-line descriptions and a hover/focus preview. More than eight
  entries show a filter. Up/Down selects a result, Enter activates it, and
  Ctrl+Enter queues it or opens a draft for an **Edit first** item. Esc first
  clears the filter, then closes the popover.
- **Closing TauShell:** after the confirmation, a progress popup lists each
  session as it stops. Force-stopped sessions stay listed for a few seconds
  before the window closes. If closing fails, the popup turns into "Unable to
  close TauShell" with the reason, rows that did not stop read "Not stopped",
  and the window stays open. No second native dialog appears.

## Changing the look

1. Edit a value in `dark.css` and `light.css` to re-tone everything that uses it.
2. For a new color, add a token with a role name, then use `var(--name)`.
3. If the value is also needed in JavaScript, mirror it in `theme.ts` with a
   comment naming the token.
4. Rebuild with `npm run build` in `frontend/`, then check Home, a session
   tab, the sidebar (expanded and collapsed) and a modal.

# Prompt presets: domain groups, hints, and skill entries

Status: implemented. Automated checks passed; the live window and upstream
ai-cookbook manifest update have not been verified or performed.

## Problem

A flat list is hard to scan once presets and ai-cookbook skills accumulate.
Raw prompt text does not always explain what a preset does. Some skills have
no preset, and the desktop menu and palette used to submit even presets
marked `submit: false`.

## Approved decisions

- Local global and session presets are always in **My prompts**, listed
  first. Cookbook skill presets inherit explicit domain groups from the
  manifest's ordered `groups:` map, else the skill's declared
  `metadata.sdlc-stage` (amended 2026-12-10: the cookbook groups by SDLC
  stage). Unlinked cookbook presets can set
  `group:` directly. Unassigned entries go in **Other**, listed last. TauShell
  does not infer domains from names or descriptions.
- Show an optional one-line `description`, falling back to the linked
  library skill's description. Hover or keyboard focus shows the full hint,
  resolved prompt text, and send mode.
- Remember folded groups locally. Show a filter when there are more than
  eight entries. Match name, description, or group without regard to case;
  show matches even in folded groups. Up/Down selects, Enter activates,
  Ctrl+Enter queues, and Esc clears the filter before closing.
- Offer an insert-only starter for a managed skill attached at launch if it
  has no visible preset. Do not list personal or unattached skills as
  generated actions.
- Honor `submit: false` in both the menu and command palette. These entries
  show **Edit first**. Queue opens a draft and does not enqueue it until Add.
  Ordinary presets and the existing prompt queue retain their delivery
  guards. The phone endpoint is unchanged.
- Warn and continue on unknown top-level cookbook manifest keys. Local
  preset files and session YAML remain strict.

## Implementation and critique

1. Extend the preset and cookbook manifest schemas and bundle explicit groups
   and descriptions. Validate group syntax per source, resolve skill
   assignments by source precedence, and warn on unknown skill references
   after merging. Fill in missing display metadata for unchanged prompts
   in earlier cookbook snapshots from their identical bundled copies.
   (Removed 2026-12-10: the cookbook now carries the descriptions and the
   Templates group itself, and an applied snapshot replaces the bundled one.)
2. Build a typed desktop menu response using the skills actually attached
   by the session host. Preserve preset overrides, provide stable row IDs,
   and avoid generating a starter that duplicates an existing preset.
3. Use a non-modal toolbar popover with an independent scroll area for
   results. Keep the filter and edit action visible. Esc dismisses an open
   context menu before the parent. Queue opens after the preset popover is
   dismissed, with the draft scoped to that session.
4. Share activation with the command palette. For insert-only delivery,
   preserve trailing text and do not send Enter. Refuse control characters,
   and require bracketed paste for line breaks and tabs.
5. Update the preset schema, skill manifest guide, design system, and
   engineering handoff. Updating the upstream ai-cookbook manifest is a
   separate rollout: older TauShell versions reject the new keys.

## Verification

- Go tests cover group parsing and precedence, warning behavior, session
  overrides, description fallback, and attached-skill gating.
- Frontend tests cover filtering folded groups, keyboard routing,
  insert-only content and the draft handoff decision. The queue suite checks
  that actual delivery still waits for confirmed idle and an empty draft.
- Build the frontend and Windows executable, and run type and theme token
  checks. Visual checks in a running TauShell window are separate from these
  automated checks.

Completed checks: `go test ./...`, `gofmt -l cmd internal` (no output),
`npx tsc --noEmit`, `npm test` (117 tests), `npm run check:tokens`,
`npm run build`, and a production Windows executable build. No app was
launched for verification. These checks do not establish real-window menu
behavior or live delivery against every harness.

## References

- [VS Code Quick Picks](https://code.visualstudio.com/api/ux-guidelines/quick-picks):
  labeled sections, filtering, and brief item details.
- [WAI-ARIA Menu and Menubar](https://www.w3.org/WAI/ARIA/apg/patterns/menubar/):
  keyboard interaction for the row context menu.

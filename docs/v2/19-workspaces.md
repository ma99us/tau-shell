# Workspaces

Status: automatic project grouping is implemented as a view over the shared
ordered session list. Broader workspace management remains future planning,
not a Phase 1 requirement; see the
[V3 workspace spec](../v3/features/09-lightweight-workspaces.md).

A workspace groups sessions.

## Implemented behavior (code state, not an approved requirement)

What the code does, with frontend unit tests (`frontend/test/workspaces.test.ts`):

- The host maps each session to its Git repository root, or its working folder
  outside a repository (`App.GetWorkspaces`, `internal/workspaces`). A linked
  worktree (a `.git` file pointing into `<main>/.git/worktrees/`) joins its main
  repository's group; a submodule stays its own group. See
  [git worktrees](27-git-worktrees.md). Missing
  folders have their own group; sessions without a mapping fall into "Sessions".
- Groups keep the shared session order: a group sits where its first session
  appears, and grouping is only a view over the flat order.
- Home has a "Group" segmented control, None or Workspace. It defaults to None
  and is saved in WebView local storage (`taushell.home-grouped.v1`). None lists
  every session in one flat grid. The sidebar always groups, and shows only
  sessions that have an open tab.
- Next to it, a "Sort" segmented control picks Recent (the default, saved as
  `taushell.home-sort-recent.v1`) or Manual (the saved order). Both controls
  show every option and highlight the active one, so the current view is always
  visible (segmented controls, not toggle buttons whose caption changes).
  Recent lists running sessions, then the latest `lastActive` time (the
  runtime state's last update: start, stop or recorded conversation), and orders
  groups by their newest session. It is only a view; the saved order is not
  changed, and dragging is disabled while it is on. Not verified in a real window.
- Dragging within a group moves one session; dropping onto a session of another
  group moves the whole group (`moveGroup`).
- Group Resume restores stopped sessions with a saved conversation and no
  resume warning. Group Stop asks for confirmation before stopping the
  running sessions in the group.

An isolated-profile desktop check on 2026-11-03 exercised group Resume and
Stop, including confirmation; see the
[engineering handoff](21-engineering-handoff.md#declarative-harness-manifests-implemented).
That check does not establish live coverage of every grouping or drag path.

Example:
- Claude Architect
- Claude Implementer
- Copilot Reviewer
- Gemini Researcher

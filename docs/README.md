# TauShell Documentation

## Current requirements

- **Version mapping:** V2 is authoritative for current product and engineering
  requirements, subject to the Phase 1 boundaries in [AGENTS.md](../AGENTS.md).
  V1 is historical; V3 is future planning only.
- [V2 product and engineering docs](v2/): authoritative for current scope and
  design. Phase 1 boundaries are summarized in the [product vision](v2/00-product-vision.md)
  and [engineering handoff](v2/21-engineering-handoff.md).
- [MVP backlog](v2/20-mvp-backlog.md) and [roadmap](v2/16-roadmap.md): implementation
  status and remaining Phase 1 work.
- [UI design system](v2/25-ui-design-system.md) and
  [terminal rendering](v2/15-terminal-rendering.md): current desktop UI and
  terminal guidance.

- [WSL runtime (experimental)](wsl/README.md): current design, per-phase status and
  the verification backlog; [`06-backlog.md`](wsl/06-backlog.md) is authoritative
  for what is unverified or missing. Not future-only, unlike V3.

- [Git worktrees](v2/27-git-worktrees.md): per-session worktrees (implemented,
  lightly verified); supersedes the V3 rejection.

- [Decision records](adr/0001-per-session-runtime.md): ADR 0001 (per-session runtime,
  accepted). Add new ADRs as `docs/adr/NNNN-title.md` with an explicit status.

## Recipes and verification

- [Adding a harness](v2/23-adding-a-harness.md): implementation recipe.
- [Cookbook skill sync](v2/30-cookbook-skill-sync.md): playbook for refreshing
  the bundled ai-cookbook skills after cookbook changes, with a sync log.
- [UI design system](v2/25-ui-design-system.md): shipped Phase 1 visual
  language and UI decisions.
- [Claude Code verification plan](v2/24-claude-code-verification-plan.md):
  harness-specific verification status and remaining checks.

## Implementation records and research

- [Conversations plan](v2/28-conversations-plan.md) and
  [prompt presets plan](v2/29-prompt-presets-plan.md): implemented plans kept for
  their decisions; current behavior is in the numbered specs they link.
- [Codex quota handoff](v2/27-codex-quota-handoff.md): quota reader status and
  pending live checks.
- [Harness capability research](v2/28-harness-capability-research.md): dated desk
  research, not requirements.
- Note: `27-` and `28-` are each used by two files; refer to them by full name.

## Audit records

- [Architecture audit handoff](v2/26-architecture-audit-handoff.md):
  read-only audit snapshot and follow-up implementation notes; revalidate
  findings against the current checkout before acting.

## Planning and history

- [Provider gateway study](provider-gateway/README.md): unimplemented feasibility
  study for provider selection, an optional local proxy, and per-launch harness
  connection overrides that preserve native defaults.
- [V3](v3/README.md): future planning only; not current requirements.
- [V1](v1/README.md): historical product and implementation documents.
- [V1 UI design](v1/08-UI-Design.md) and
  [UI implementation plan](v1/09-UI-Implementation-Plan.md): historical
  decisions and migration context, not current requirements.
- [Root README](../README.md): user-facing setup, behavior, download, and build instructions.

## Documentation workflow

- [Repository governance skill](../internal/skills/bundled/skills/repository-governance/SKILL.md)
  (architecture) and [docs governance skill](../internal/skills/bundled/skills/docs-governance/SKILL.md)
  (documentation): generic, ordered workflows from the ai-cookbook skill suite, served by
  TauShell itself. Repository-specific requirements remain in [AGENTS.md](../AGENTS.md).

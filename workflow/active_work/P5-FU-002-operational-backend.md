# P5-FU-002 — Operational backend integration

**STATE:** AUTHORIZED
**BRANCH:** phase-5/corrective-integration
**ORDER:** 2 of 5
**DEPENDS:** P5-FU-001-runtime-security-integrity.md

## Objective and acceptance
Resolve PM-014–015. Wire existing protected envelope secret resolver into actual API startup using existing custody and binding rules; missing prerequisites fail closed; no new secret store. Verify real wiring with synthetic sentinel references, revocation/rotation, stale plan, exact binding and no leakage. Wire startup recovery of persisted in-flight operations, fresh bounded agent inspection and report-only reconciliation. Mark unavailable or stale observations unknown/nonhealthy; ensure agent restart/sequence handling does not reject all fresh observations or replay mutations. Use simplest existing service paths; on-demand bounded inspection plus explicit freshness is preferred over background orchestration; no event bus, new scheduler, auto-repair or implicit runtime start. Test startup recovery, observation refresh after restart/outage, no replay, RBAC and unaffected runtimes. Retain existing SQLite and separate audit storage unless a necessary narrowly scoped fix is demonstrated (OE-007).

## Allowed surfaces
backend/cmd/api/, backend/internal/runtimeservice/, backend/internal/runtimeapi/, backend/internal/metadatastore/, backend/internal/registryservice/, backend/internal/secretstore/, directly related tests/docs; directly relevant evidence and workflow pointers.

## Authority and execution
Human request 2026-12-08: "make correction cwal." Bounded Phase 5 pre-merge correction on phase-5/corrective-integration, starting from audited 01acb5de9b58e96b5ab0c299bda0a5435215cddf; see docs/decisions/phase-5-premerge-correction.md. Follow AGENTS.md, operation cwal.md and BLACK_SHEEP_WALL.md. Preserve accepted ADRs and runtime contract; no unrelated refactor, new dependencies, infrastructure, roadmap phase, production operations, real credentials, real historian access, privilege escalation, shared Docker daemon, force push, main edits or agent PR actions. Docker only on verified disposable synthetic host. Required human-reviewed allow-list/security decisions remain gates.
Before implementation, create acceptance-by-criterion matrix and validate actual source; audit findings are leads, not permission to assume defects or weaken requirements. Record exact commands, selected tests, exit codes, counts/skips, versions and evidence. If required check cannot run or architecture decision is needed, retain CURRENT and report TASK_BLOCKED. No archive on partial pass. On success archive this file, update both pointers atomically with evidence/code, non-force push and verify remote SHA/tree; then continue only next authorized task.

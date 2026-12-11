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

## Reopened acceptance — pre-PR audit at 0cd344d6e7753c11a900461b2ce4095ddbf2b684

The human's 2026-12-08 instruction "create correction cwal" reopens this incomplete task; retain existing useful edits. PM/OE numbers are external audit identifiers, NOT missing documents. All actionable findings are in this file. Do not search for an original audit report.

- Inspect backend/cmd/api/main.go openRuntimeAPI and backend/internal/runtimeservice/service.go Observe/Reconcile/Snapshot/List, backend/internal/metadatastore/runtime_repository.go RecordObservation, and directly related tests. Secret resolver and Recover/Reconcile startup calls exist; preserve and verify them, not reimplement blindly.
- Reconcile currently reads stored observations, so merely calling it at startup is not fresh inspection. Implement bounded fresh inspection via existing agent/service path, including read model freshness on demand; failed inspection or stale data must not show healthy. Ensure agent sequence reset after restart allows newer valid observation without accepting stale/reordered data. Report-only, no automatic side effect/replay.
- Review startup recovery failure handling so readiness and mutation safety do not imply recovery success. Test actual API startup wiring with synthetic temporary store/key/token/policy and controlled agent; verify secret resolution, missing/invalid key, revocation/rotation/exact plan, restart recovery, agent outage/fresh observation, no replay, RBAC and unaffected runtimes. Ensure startup logging cannot expose sensitive values.
- Fix any directly related format/build/test failures. Update docs/P5-FU-002-ACCEPTANCE-MATRIX.md in place with actual per-criterion outcomes and exact commands/results/skips/test names; a plan is not evidence. No archival until every required criterion passes and remote checkpoint is verified. No new infrastructure.

## V2 migration — owner authorized 2026-12-11
Original acceptance, allowed surfaces, order and safety remain binding. References to root operation/BLACK SHEEP WALL and dual root pointers are historical workflow mechanics; use AGENTS.md, versions/v2/ROUTER.md, EXECUTE.md, STATE.md, MAP.md and workflow/v2/state.md/handoff.md instead. Archive accepted V2 task under workflow/v2/archive/ and preserve original legacy copy; update only V2 authoritative pointers. Existing acceptance matrices must be updated in place; no new report duplication. Independent human review/PR remains mandatory after package readiness. No implicit ICC maintenance. Role: implementation; no independent self-certification. Non-force verified checkpoints only on phase-5/corrective-integration.

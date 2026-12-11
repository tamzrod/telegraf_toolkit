# P5-FU-003 — Runtime Manager completion

**STATE:** AUTHORIZED
**BRANCH:** phase-5/corrective-integration
**ORDER:** 3 of 5
**DEPENDS:** P5-FU-002-operational-backend.md

## Objective and acceptance
Resolve PM-010–013 and OE-004–005. Align actual Go wire contracts and TS runtime states, list/detail/operation/pin/log/stats fields and validators; logs bytes/redacted/truncated, stats sample/sampled_at/stale; inspect all endpoints and auth/token handling, not just paths. Use existing frontend patterns and shared request client; no new schema framework/dependencies. Implement authorized deploy approved revision and rollback with explicit confirmation, mapping pins, desired vs observed state, stale/unknown/drift/error/permission/empty/loading/truncation states, start/stop/restart and stopped-only remove as contract permits. Refresh inventory/detail/observations on demand and after operations with bounded cancellable requests; display freshness accurately and no mock-as-live. Preserve idempotency for retries and generation fencing; no mutation on mount. Dedicated interaction and real-backend contract fixture tests for successful and denied operations, stale states, log/stat schema, confirmations, errors and accessibility. Run frontend build/lint/tests and applicable integration checks.

## Allowed surfaces
ui/src/, ui/tests/, directly related frontend contract tests and existing API fixtures, relevant docs; directly relevant evidence and workflow pointers.

## Authority and execution
Human request 2026-12-08: "make correction cwal." Bounded Phase 5 pre-merge correction on phase-5/corrective-integration, starting from audited 01acb5de9b58e96b5ab0c299bda0a5435215cddf; see docs/decisions/phase-5-premerge-correction.md. Follow AGENTS.md, operation cwal.md and BLACK_SHEEP_WALL.md. Preserve accepted ADRs and runtime contract; no unrelated refactor, new dependencies, infrastructure, roadmap phase, production operations, real credentials, real historian access, privilege escalation, shared Docker daemon, force push, main edits or agent PR actions. Docker only on verified disposable synthetic host. Required human-reviewed allow-list/security decisions remain gates.
Before implementation, create acceptance-by-criterion matrix and validate actual source; audit findings are leads, not permission to assume defects or weaken requirements. Record exact commands, selected tests, exit codes, counts/skips, versions and evidence. If required check cannot run or architecture decision is needed, retain CURRENT and report TASK_BLOCKED. No archive on partial pass. On success archive this file, update both pointers atomically with evidence/code, non-force push and verify remote SHA/tree; then continue only next authorized task.

## V2 migration — owner authorized 2026-12-11
Original acceptance, allowed surfaces, order and safety remain binding. References to root operation/BLACK SHEEP WALL and dual root pointers are historical workflow mechanics; use AGENTS.md, versions/v2/ROUTER.md, EXECUTE.md, STATE.md, MAP.md and workflow/v2/state.md/handoff.md instead. Archive accepted V2 task under workflow/v2/archive/ and preserve original legacy copy; update only V2 authoritative pointers. Existing acceptance matrices must be updated in place; no new report duplication. Independent human review/PR remains mandatory after package readiness. No implicit ICC maintenance. Role: implementation; no independent self-certification. Non-force verified checkpoints only on phase-5/corrective-integration.

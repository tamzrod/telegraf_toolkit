# P5-FU-001 — Runtime security and integrity

**STATE:** AUTHORIZED
**BRANCH:** phase-5/corrective-integration
**ORDER:** 1 of 5
**DEPENDS:** Audited Phase 5 candidate; historical P5-002–011 archives retained

## Objective and acceptance
Resolve PM-006–009. Enforce managed marker + runtime ID + exact installation agent ID at lookup and immediately before side effects; refuse ambiguity and stale generations. Use immutable per-generation protected tmpfs configuration paths; observe the actual mounted generation and verify image/config/ownership identity. Failed create/start/convergence must preserve the old collector, its actual bytes and digest; clean only owned failed attempts. Test failed replacement, restart, duplicate generation and foreign-agent/ambiguous ownership. Keep accepted replacement semantics: overlapping collectors are a design concern (OE-006); document bounded overlap, resource accounting and duplicate-poll/write risk; do not switch to stop-first without explicit human architectural approval. If safe synthetic replacement cannot satisfy the contract, block and request that decision.
Protect logs during initial startup, failed replacement, rotation and agent restart; use exact-value coverage where safe and fail closed when unknown, never persist plaintext secrets for redaction. Use structured sanitized error codes, including daemon failures, observations, audit and operation records; sentinel tests for all boundaries and cross-runtime isolation. Verify independent runtime admission/concurrency/fencing with focused tests, not merely aggregate counts. Retain the narrow Docker client; no general Docker proxy or SDK replacement (OE-002). Move fake-only helpers to test files only if usage confirms safe and directly related (OE-003); no broad refactor.

## Allowed surfaces
backend/internal/hostagent/, backend/internal/runtimecontract/, directly affected runtime service/store code and tests, relevant technical docs; directly relevant evidence and workflow pointers.

## Authority and execution
Human request 2026-12-08: "make correction cwal." Bounded Phase 5 pre-merge correction on phase-5/corrective-integration, starting from audited 01acb5de9b58e96b5ab0c299bda0a5435215cddf; see docs/decisions/phase-5-premerge-correction.md. Follow AGENTS.md, operation cwal.md and BLACK_SHEEP_WALL.md. Preserve accepted ADRs and runtime contract; no unrelated refactor, new dependencies, infrastructure, roadmap phase, production operations, real credentials, real historian access, privilege escalation, shared Docker daemon, force push, main edits or agent PR actions. Docker only on verified disposable synthetic host. Required human-reviewed allow-list/security decisions remain gates.
Before implementation, create acceptance-by-criterion matrix and validate actual source; audit findings are leads, not permission to assume defects or weaken requirements. Record exact commands, selected tests, exit codes, counts/skips, versions and evidence. If required check cannot run or architecture decision is needed, retain CURRENT and report TASK_BLOCKED. No archive on partial pass. On success archive this file, update both pointers atomically with evidence/code, non-force push and verify remote SHA/tree; then continue only next authorized task.

# P5-FU-004 — Complete management packaging

**STATE:** AUTHORIZED
**BRANCH:** phase-5/corrective-integration
**ORDER:** 4 of 5
**DEPENDS:** P5-FU-003-runtime-manager-ui.md

## Objective and acceptance
Resolve PM-001–005 and OE-008. Deliver the accepted single non-root Go API + React SPA image with static assets and safe client-side route fallback (unknown API routes stay API errors); test actual HTTP routes. Provide separate versioned supervised host-agent installation, restricted filesystem UDS and UID/GID provisioning, protected tmpfs, secure external token/key/policy files, explicit API flags and socket mount, agent upgrade/rollback instructions; API has no Docker socket, no host privileges. Liveness is not readiness: verify configured authenticated runtime route/agent availability and distinguish disabled/unavailable service. Pin every base image by verified official digest and retain locked dependencies; record image digest, SBOM/provenance per P5-010, no invented digest or dependency upgrades. Remove redundant direct Compose collector example or make it non-executable documentation; collectors exclusively agent-managed. Synthetic deploy tooling requires independently established disposable host/daemon and unique project identity; refuse ambiguous target or destructive cleanup; do not suppress failures, avoid fixed global container names and unintended network exposure. Verify actual packaged build, SPA assets/deep link, authenticated API/UDS, non-root process, no baked secrets and isolated deployment. No production deployment. If required reviewed allow-list, tools, isolation or security decision unavailable, block.

## Allowed surfaces
Dockerfile, compose*.yml/yaml, deploy/, scripts/, testing/runtime/, backend/cmd/, backend/internal/httpapi/, directly related tests and deployment docs; directly relevant evidence and workflow pointers.

## Authority and execution
Human request 2026-12-08: "make correction cwal." Bounded Phase 5 pre-merge correction on phase-5/corrective-integration, starting from audited 01acb5de9b58e96b5ab0c299bda0a5435215cddf; see docs/decisions/phase-5-premerge-correction.md. Follow AGENTS.md, operation cwal.md and BLACK_SHEEP_WALL.md. Preserve accepted ADRs and runtime contract; no unrelated refactor, new dependencies, infrastructure, roadmap phase, production operations, real credentials, real historian access, privilege escalation, shared Docker daemon, force push, main edits or agent PR actions. Docker only on verified disposable synthetic host. Required human-reviewed allow-list/security decisions remain gates.
Before implementation, create acceptance-by-criterion matrix and validate actual source; audit findings are leads, not permission to assume defects or weaken requirements. Record exact commands, selected tests, exit codes, counts/skips, versions and evidence. If required check cannot run or architecture decision is needed, retain CURRENT and report TASK_BLOCKED. No archive on partial pass. On success archive this file, update both pointers atomically with evidence/code, non-force push and verify remote SHA/tree; then continue only next authorized task.

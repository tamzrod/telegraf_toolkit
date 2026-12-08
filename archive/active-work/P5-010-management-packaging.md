# P5-010 — Management packaging

**STATE:** AUTHORIZED
**BRANCH:** phase-5/runtime-manager-full
**ORDER:** 9 of 10
**DEPENDS:** P5-009.md

## Objective and acceptance
Runtime contract §11,15; ADR-0005.
Single non-root Go API + built SPA image; separate versioned agent deploy unit and isolated collectors. Verified official base digests, locked dependencies, SBOM/provenance evidence, agent upgrade/rollback procedure, no API Docker socket. Test reproducible build inputs, SPA routing, isolated synthetic Compose deployment, no secrets baked in.

## Allowed surfaces
Dockerfile, compose*.yml, compose*.yaml, deploy/, backend/cmd/, backend/internal/, ui/, scripts/, testing/runtime/, docs/; directly related tests, relevant docs/ICC and CWAL evidence/pointers. 

## Verification and checkpoint
Human authorization: consolidated Phase 5, 2026-11-30. Read AGENTS.md, operation cwal.md, BLACK_SHEEP_WALL.md, accepted ADRs and relevant runtime contract. Only CURRENT executable. Allowed paths below are proposed bounded surfaces; inspect actual layout and use existing equivalents, no unrelated changes. No production operations, real credentials, historian reads/writes, arbitrary Docker access, dependency upgrades, force push, main edits or agent PR creation/approval/merge. Docker only on verified disposable isolated synthetic host; no privilege escalation or shared/production daemon. Required image allow-list/digests must be verified, never invented; human-reviewed installation allow-list remains required. If unavailable, stop TASK_BLOCKED. Acceptance matrix first; record commands, exit codes, versions, results, limitations; required checks cannot be skipped. Archive task, synchronize pointers, commit/push and verify remote SHA/tree before automatic next. Stop only on genuine blocker or final WORK_PACKAGE_READY; no per-task human approval.

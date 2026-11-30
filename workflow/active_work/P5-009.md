# P5-009 — Runtime Manager UI

**STATE:** AUTHORIZED
**BRANCH:** phase-5/runtime-manager-full
**ORDER:** 8 of 10
**DEPENDS:** P5-008.md

## Objective and acceptance
Runtime contract §4–10.
Live API inventory, desired/observed state, unknown/drift/stale display, bounded logs/stats, revision and mapping pins, explicit deployment/rollback confirmation, permission states. Test UI and API integration; no mock-as-live or implicit deployment.

## Allowed surfaces
ui/src/, ui/tests/; directly related tests, relevant docs/ICC and CWAL evidence/pointers. 

## Verification and checkpoint
Human authorization: consolidated Phase 5, 2026-11-30. Read AGENTS.md, operation cwal.md, BLACK_SHEEP_WALL.md, accepted ADRs and relevant runtime contract. Only CURRENT executable. Allowed paths below are proposed bounded surfaces; inspect actual layout and use existing equivalents, no unrelated changes. No production operations, real credentials, historian reads/writes, arbitrary Docker access, dependency upgrades, force push, main edits or agent PR creation/approval/merge. Docker only on verified disposable isolated synthetic host; no privilege escalation or shared/production daemon. Required image allow-list/digests must be verified, never invented; human-reviewed installation allow-list remains required. If unavailable, stop TASK_BLOCKED. Acceptance matrix first; record commands, exit codes, versions, results, limitations; required checks cannot be skipped. Archive task, synchronize pointers, commit/push and verify remote SHA/tree before automatic next. Stop only on genuine blocker or final WORK_PACKAGE_READY; no per-task human approval.

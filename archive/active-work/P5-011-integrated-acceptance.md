# P5-011 — Integrated acceptance

**STATE:** AUTHORIZED
**BRANCH:** phase-5/runtime-manager-full
**ORDER:** 10 of 10
**DEPENDS:** P5-010.md

## Objective and acceptance
Runtime contract §16.
Execute every §16 acceptance criterion on disposable synthetic host including actual Telegraf deploy/restart/rollback, API outage continuity, host reboot recovery, isolation, security and packaging. Run make check, full race tests, policy, docs checks; record exact commands, versions, outcomes, skips. Reconcile roadmap and status; no Phase 6 promotion.

## Allowed surfaces
testing/runtime/, scripts/, docs/, README.md, IDENTITY.md, ICC/; directly related tests, relevant docs/ICC and CWAL evidence/pointers. 

## Verification and checkpoint
Human authorization: consolidated Phase 5, 2026-11-30. Read AGENTS.md, operation cwal.md, BLACK_SHEEP_WALL.md, accepted ADRs and relevant runtime contract. Only CURRENT executable. Allowed paths below are proposed bounded surfaces; inspect actual layout and use existing equivalents, no unrelated changes. No production operations, real credentials, historian reads/writes, arbitrary Docker access, dependency upgrades, force push, main edits or agent PR creation/approval/merge. Docker only on verified disposable isolated synthetic host; no privilege escalation or shared/production daemon. Required image allow-list/digests must be verified, never invented; human-reviewed installation allow-list remains required. If unavailable, stop TASK_BLOCKED. Acceptance matrix first; record commands, exit codes, versions, results, limitations; required checks cannot be skipped. Archive task, synchronize pointers, commit/push and verify remote SHA/tree before automatic next. Stop only on genuine blocker or final WORK_PACKAGE_READY; no per-task human approval.

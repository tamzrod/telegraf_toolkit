# HANDOFF — Operation CWAL

**STATE:** TASK_IN_PROGRESS
**BRANCH:** `phase-5/corrective-integration`
**CURRENT:** P5-FU-001-runtime-security-integrity.md
**NEXT:** P5-FU-002-operational-backend.md

**Package:** Phase 5 pre-merge correction (P5-FU-001–005)
**Re-audit baseline:** 0cd344d6e7753c11a900461b2ce4095ddbf2b684
**Authority:** docs/decisions/phase-5-premerge-correction.md (reopening addendum)

## Authorized ordered queue
1. `P5-FU-001-runtime-security-integrity.md`
2. `P5-FU-002-operational-backend.md`
3. `P5-FU-003-runtime-manager-ui.md`
4. `P5-FU-004-management-packaging.md`
5. `P5-FU-005-integrated-acceptance.md`

P5-FU-001 and P5-FU-002 were prematurely archived and are reopened by human instruction. Retain their code and prior evidence; the previous archive state is preserved in Git. P5-FU-003–005 remain unchanged and queued. Latest inspected CI 47973067933 failed backend formatting; vet/build/tests skipped. Frontend and policy passed. No new acceptance claimed. Update existing acceptance matrices with actual per-criterion results, not plans. PM/OE identifiers refer to external audit findings already embedded in the task; no separate audit report exists in the repo. Read only CURRENT, then inspect named source and act. Do not search for missing audit reports. No Phase 6 or agent PR authority.

## Next safe action
Fetch and verify the designated branch; preserve existing local work. If concurrent writer or conflicting local changes exist, stop. Execute CURRENT starting with the named source and tests. Do not reinitialize or repeat unchanged searches. Root directives remain canonical; historical V2 state is not a queue.

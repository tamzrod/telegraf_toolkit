# Phase 5 pre-merge corrective authorization record

Date: 2026-12-08
Human instruction: "make correction cwal." Interpreted in context of the immediately preceding Phase 5 pre-merge and overengineering audits as authorization to prepare and promote the bounded corrective package on the existing work branch; no new architecture approval implied.
Branch: phase-5/corrective-integration
Audited baseline: 01acb5de9b58e96b5ab0c299bda0a5435215cddf
Target main: f92d96725d5aa0cd96162166113d0f60c8cbbb5b

## Scope
Retain the existing implementation and accepted ADR-0004/0005, official Telegraf 1.40.1, single-host SQLite, restricted UDS, separate agent, Go+SPA, report-only drift, generation fencing, RBAC, secret protection and resource isolation. Correct PM-001–017 and address OE-001–008 only as specified in active tasks. No rewrite, new infrastructure, speculative abstraction, dependency upgrade, Phase 6, production action or agent PR authority. Blue/green versus stop-first is expressly NOT decided here; retain accepted semantics or stop for human decision. Keep distinct actual source evidence, plausible risk and unverified acceptance.

## Queue
1. `P5-FU-001-runtime-security-integrity.md`
2. `P5-FU-002-operational-backend.md`
3. `P5-FU-003-runtime-manager-ui.md`
4. `P5-FU-004-management-packaging.md`
5. `P5-FU-005-integrated-acceptance.md`

## Audit traceability
PM-001 runtime startup flags; 002 SPA; 003 agent install; 004 digest/SBOM; 005 synthetic cleanup; 006 ownership; 007 generation config; 008 redaction; 009 error leakage; 010 wire schemas; 011 UI workflow; 012 state/freshness; 013 frontend regression; 014 secret resolver; 015 recovery; 016 test selector; 017 actual integrated acceptance.
OE-001 duplicate reports; 002 narrow Docker client (retain); 003 fake helpers; 004 state representations; 005 TS/Go contract; 006 overlap risk (decision reserved); 007 audit storage (retain unless required); 008 Compose duplication.

## State reconciliation and acceptance
Previous completion claim is superseded pending correction; preserve old archives and reports as historical records until final consolidation. The root workflow is canonical as declared by repository AGENTS.md. Retire stale noncanonical V2 state explicitly; do not migrate or alter workflow methodology. All new task tests NOT_RUN at promotion. Human-only independent security review/PR/approval/merge after genuine package readiness. No claims of local clean tree or test execution from this remote-only promotion. Stop if conflicting local work, missing disposable environment or required human decision.

## Reopening addendum — 2026-12-08

Human instruction: "create correction cwal" following pre-PR audit at 0cd344d6e7753c11a900461b2ce4095ddbf2b684. Reopen P5-FU-001 and P5-FU-002 in their original order on the same branch; retain P5-FU-003–005 without scope changes. The prior checkpoints were incomplete: actual ownership/config integrity, secret redaction/error sanitization, observation freshness and behavioral evidence remain unresolved. CI 47973067933 failed formatting before backend vet/build/tests. Existing changes are retained; old archive paths are moved back to active work, with historical state preserved by Git. No new work package, architecture approval, or production authorization. The actionable audit findings are contained in the reopened task files; PM/OE identifiers do not refer to a standalone repository report. All previous acceptance requirements remain binding. Remote-only promotion does not certify local cleanliness or execution. Stop if a concurrent writer exists.

## Owner-directed V2 migration — 2026-12-11
Owner explicitly requests original CWAL V2 update and autonomous initialization, then removal of blocker with no active writer. This supersedes only earlier root-workflow/no-migration instructions. Same branch, same five tasks and order, all acceptance and safety gates unchanged. V2 state is sole execution authority; original root records retained historically. No new architecture or production permission.

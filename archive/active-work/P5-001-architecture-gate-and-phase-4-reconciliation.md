# P5-001 — Architecture gate and Phase 4 integration reconciliation

**STATE:** AUTHORIZED
**BRANCH:** `phase-5/runtime-manager`
**ORDER:** 1 of 1
**BASE:** 680e8bc285409787e2c321781833e1abd573a534

## Human decisions — 2026-11-30
ADR-0004 Option B: separate restricted host agent. ADR-0005 Option B: single Go API image serving built React SPA, agent and collectors separate. Proposed transport approved: restricted Unix domain socket. Single-host scope only; no production operations authorized. Only P5-001 is promoted; P5-002–P5-010 remain planning.

## Objective and allowed scope
Documentation and architecture contracts only. Record human decisions in ADR-0004/0005, distinguishing accepted selections from unresolved implementation details. Reconcile Phase 4 integration in README, IDENTITY status, architecture, roadmap, contract inventory, affected ICC and pointers without rewriting historical evidence. PR #11 merged at 680e8bc285409787e2c321781833e1abd573a534 on 2026-11-29T23:15:56Z; CI #291 (46321559937) passed backend/frontend/policy; no separate merge-SHA CI run was returned at planning review. Reverify remote facts.

Define decision-ready runtime and agent contracts in docs/contracts/runtime.md and docs/decisions/phase-5-architecture-gate.md (proposed paths). Specify runtime ownership, approved immutable pipeline revision and mapping pins, desired/observed state, operation IDs/idempotency, concurrency and recovery, rollback, bounded logs/stats, resource limits, RBAC/audit, socket peer authentication and permissions, allow-listed operations, denial of arbitrary commands/mounts/images and unmanaged containers. Specify protected runtime secret delivery design, revocation and leakage threat model, digest verification/base-image procedure and isolated synthetic acceptance plan. Do not assume unknown database write capability or unsupported pipeline features. Preserve official Telegraf 1.40.1 and independent collection/sync. No new architecture decisions beyond human approval: mark unresolved choices explicitly and request human review before dependent implementation.

## Acceptance matrix
- Verify PR #11 merge, ancestry and CI jobs against remote; record exact evidence and limitations.
- Record accepted ADR selections with date and explicit scope; distinguish unresolved details and alternatives.
- Reconcile current status documents and relevant ICC against actual source; retain historical archives.
- Produce reviewable runtime/agent contract and threat model covering all objective items, with explicit open decisions and dependency gates.
- Provide proposed P5-002–P5-010 plan outside Active Work, without promotion or implementation.
- Run repository policy and documentation consistency checks; record exact commands, exit codes, skips, versions and limitations. Run make check for package closeout per CWAL; if required verification unavailable stop TASK_BLOCKED.
- Archive only P5-001 after acceptance; synchronize pointers CURRENT/NEXT none, commit/push and verify remote SHA/tree and clean local tree before WORK_PACKAGE_READY.

## Safety
Follow AGENTS.md, operation cwal.md and BLACK_SHEEP_WALL.md. No application code, migrations, agent binaries, Docker operations, secret access, production deployment, historian writes, dependency upgrades, main edits, force push, PR creation/approval/merge or automatic phase expansion. Stop on unresolved blocking decisions or conflicting writer. Human PR authority remains.

## Final verification and closeout evidence (executed 2026-11-30)

**Outcome: PASS — documentation and contract gate complete on the branch.**
No application code, migration, agent binary, Docker operation, credential
access, production deployment, historian write, dependency change or `main`
edit was performed. No PR was created.

### Acceptance by criterion

| Criterion | Result | Evidence |
| --- | --- | --- |
| Verify PR #11 merge, ancestry and CI jobs against remote | PASS | `pulls/11`: merged 2026-11-29T23:15:56Z, merge commit `680e8bc`, base `main@c25b5124`, head `8946b19`. Runs: #291 `46321559937` (pull_request) success; #292 `46322366400` (push, `main`, `680e8bc`) success; #293 `46326930084` and #294 `46326972902` (push, branch, `680e8bc`/`c4f71d0`) success; all three jobs (backend, frontend, policy) success. `compare/680e8bc...c4f71d0` = ahead 1, behind 0. |
| Record accepted ADR selections with date and scope; separate unresolved details | PASS | ADR-0004 and ADR-0005 status blocks record Option B, 2026-11-30, single-host scope, restricted Unix domain socket; unresolved items are listed in the gate record §4 and runtime contract §17. |
| Reconcile current status documents and ICC against source; retain archives | PASS | README, IDENTITY, ARCHITECTURE, ROADMAP, contracts inventory, ICC context/INDEX, and secondary pointers updated; historical Phase 2/3 records annotated, not rewritten; `archive/active-work/` untouched. |
| Reviewable runtime/agent contract and threat model covering all objective items | PASS | `docs/contracts/runtime.md` §1–§18: ownership, immutable revision and mapping pins, desired/observed state, operation ID/idempotency, concurrency and recovery, rollback, bounded logs/stats, resource limits, RBAC/audit, socket peer authentication, allow-list, explicit denials, secret delivery and revocation, leakage model, digest verification, synthetic acceptance, open decisions. |
| Proposed P5-002–P5-010 plan outside Active Work, not promoted | PASS | `planning/phase-5/README.md`; no planning task promoted. |
| Policy and documentation consistency checks with recorded commands/exit codes/versions | PASS | See gate record §11: `make check` 0; tidy diff 0; `gofmt -l` 0; `go test -race` 0; 292 relative links resolve. Go `go1.27.3 linux/amd64`, Node `v24.21.0`, npm `11.19.0`, checksum-verified. |
| Archive only P5-001; pointers none; commit/push; verify remote SHA/tree and clean tree | PASS | This file moved to `archive/active-work/P5-001-architecture-gate-and-phase-4-reconciliation.md`; `handoff.md` and `workflow/active_work/README.md` both `STATE: WORK_PACKAGE_READY`, `CURRENT: none`, `NEXT: none`; checkpoint commit pushed and verified below. |

### Verification commands (executed this session)

- `make check` → exit 0. Backend `gofmt -l`, `go vet`, `go build`, `go test` pass (14 packages `ok`).
  UI `npm ci`, `lint`, `build`, `test`: 28 files / 300 tests passed, 1 file / 1 test skipped.
  `scripts/policy-check.sh` PASS.
- `cd backend && go mod tidy && git diff --exit-code go.mod go.sum` → exit 0 (no dependency change).
- `gofmt -l .` → empty.
- `go test -race -count=1 ./...` → exit 0, all packages `ok`.
- Relative Markdown link resolution over the repository → 292 links, 0 broken
  (path resolution only; anchors and external URLs not checked).

### Limitations

- Unmerged branch checkpoint. No PR, no PR CI for this documentation commit, and
  `main` is unchanged; human PR creation, review and merge remain required.
- The runtime/agent contract is design, not implementation, and has not been
  exercised. No Docker, container, Telegraf, InfluxDB, credential or historian
  interaction occurred.
- P5-002–P5-010 remain unauthorized. Open decisions in runtime contract §17 and
  gate record §4 must be resolved by a human before dependent implementation.
- Pre-existing and unchanged: UI chunk-size build warning, 9 moderate dev-dependency
  advisories, one skipped UI test.

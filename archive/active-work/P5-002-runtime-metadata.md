# P5-002 — Runtime metadata

**STATE:** AUTHORIZED
**BRANCH:** phase-5/runtime-manager-full
**ORDER:** 1 of 10
**DEPENDS:** P5-001 integrated

## Objective and acceptance
Runtime contract §2,4–7.
Versioned SQLite migrations; immutable revision/mapping pins, desired and observed state, generation CAS, operation records and principal/runtime idempotency uniqueness. Test migration, restart durability, conflicting replay, stale generation, no plaintext secrets.

## Allowed surfaces
backend/internal/metadatastore/, backend/internal/runtime*/; directly related tests, relevant docs/ICC and CWAL evidence/pointers. Record consolidated authorization in runtime contract and reconcile planning/status documents; retain historical evidence. Verify baseline CI and make check.

## Verification and checkpoint
Human authorization: consolidated Phase 5, 2026-11-30. Read AGENTS.md, operation cwal.md, BLACK_SHEEP_WALL.md, accepted ADRs and relevant runtime contract. Only CURRENT executable. Allowed paths below are proposed bounded surfaces; inspect actual layout and use existing equivalents, no unrelated changes. No production operations, real credentials, historian reads/writes, arbitrary Docker access, dependency upgrades, force push, main edits or agent PR creation/approval/merge. Docker only on verified disposable isolated synthetic host; no privilege escalation or shared/production daemon. Required image allow-list/digests must be verified, never invented; human-reviewed installation allow-list remains required. If unavailable, stop TASK_BLOCKED. Acceptance matrix first; record commands, exit codes, versions, results, limitations. Archive task, synchronize pointers, commit/push and verify remote SHA/tree before automatic next. Stop only on genuine blocker or final WORK_PACKAGE_READY; no per-task human approval.

---

## Acceptance evidence (executed 2026-11-30)

**Outcome: PASS.** Runtime metadata is implemented and tested on the branch. No
Docker operation, credential access, historian interaction, dependency change,
`main` edit or PR occurred.

Toolchain: Go `go1.27.3 linux/amd64` (official tarball, installed for this
session because the image shipped no Go toolchain). Baseline before any change:
`make backend-check` exit 0, all 14 test packages `ok`; CI for the base commit
`f92d967` and the promotion commit `6d72bb2` is green (backend, frontend,
policy).

### Acceptance by criterion

| Criterion | Result | Evidence |
| --- | --- | --- |
| Versioned SQLite migrations | PASS | Migrations 11–14 appended to `backend/internal/metadatastore/migrations.go` (append-only set, transactional, ordered). `TestRuntimeMigrationsUpgradePreservesExistingData` builds a database at version 10, writes a `pipeline_revisions` row, upgrades to 14, and asserts the row survives and all five runtime tables exist. |
| Immutable revision and mapping pins | PASS | `runtime_desired_state` records `revision_id`/`revision_hash`/`config_digest`/digest-pinned image; `runtime_mapping_pins` records kind, logical key, revision and content hash per generation with `ON DELETE CASCADE`. `TestRuntimeDesiredStateSurvivesRestart` asserts both pins round-trip; `TestRuntimeStaleGenerationIsRefused` asserts generation 2 pins are written once and a stale write cannot replace them. |
| Desired and observed state | PASS | `runtime_desired_state` + `runtime_observations` (migration 12). `TestRuntimeObservationNewestWins` proves newest-wins ordering, that an older report cannot move observed state backwards, and that `Converged`/`Drifted` refuse a stopped or digest-mismatched observation. |
| Generation CAS | PASS | `ReplaceRuntime` updates `WHERE runtime_id = ? AND desired_generation = ?` and maps zero rows to `ErrStaleGeneration` or `ErrNotFound`. `TestRuntimeStaleGenerationIsRefused` fails the stale retry and asserts the stored generation stays 2. |
| Operation records | PASS | `runtime_operations` (migration 13) with `accepted/dispatched/in_progress/succeeded/failed/unknown/cancelled`; `TransitionOperation` is a compare-and-swap on the source state. `TestRuntimeRecoveryMarksDispatchedUnknownAndCancelsAccepted` proves a dispatched operation becomes `unknown` and that `unknown` is not success. |
| Principal/runtime idempotency uniqueness | PASS | `UNIQUE (requested_by, runtime_id, idempotency_key)`; replay returns the original operation (`TestRuntimeReplayWithSameKeyReturnsOriginalOperation`: one operation row, same id, original state) and a different fingerprint is refused (`TestRuntimeConflictingReplayIsRefused`: `ErrIdempotencyConflict`, still one row). A partial unique index allows at most one in-flight mutation per runtime (`TestRuntimeRefusesSecondMutationWhileOneIsInFlight`). |
| No plaintext secrets | PASS | `runtimecontract.SecretPlan` carries references only and refuses rendered `@{toolkit:…}` entries. `Sanitize` redacts rendered references in `last_error`/`result_summary`/audit fields; `RecordAudit` refuses a rendered reference outright. `TestRuntimeMetadataHoldsNoSecretValue` asserts the redaction, that the database file bytes contain no rendered reference, and pins the exact column list of all four runtime tables so a value column cannot appear unnoticed. |
| Baseline CI and `make check` | PASS | CI for `f92d967` and `6d72bb2` green (verified via GitHub check-runs API). `gofmt -l .` empty, `go vet ./...` 0, `go build ./...` 0, `go test ./...` 0 (16 packages `ok`, 2 without tests), `go mod tidy` produces no `go.mod`/`go.sum` diff. |
| Consolidated authorization recorded; planning/status reconciled | PASS | `docs/contracts/runtime.md` status and new "Implementation status" table; `docs/METADATA_STORE.md` migration table now lists 7–14 and documents the runtime tables. Historical archives untouched. |

### Verification commands (executed this session)

- `cd backend && gofmt -l .` → no output.
- `cd backend && go vet ./... && go build ./... && go test ./...` → exit 0.
- `cd backend && go test ./internal/runtimecontract/ ./internal/metadatastore/` → exit 0.
- `cd backend && go mod tidy && git diff --exit-code -- backend/go.mod backend/go.sum` → exit 0.
- `curl api.github.com/repos/tamzrod/telegraf_toolkit/commits/{f92d967,6d72bb2}/check-runs` → 6 and 3 runs, all `success`.

### Limitations

- Metadata only. No agent, Docker call, container, rendered TOML, secret
  resolution, HTTP route or UI exists yet; §11–§16 remain unimplemented.
- Rollback is implemented only as the metadata precondition (a new generation
  via CAS). The deploy/rollback service arrives in P5-005.
- The `unknown`-on-restart rule assumes `dispatched` is written before the agent
  call; P5-005 must preserve that ordering. Documented in the repository.
- No performance or concurrency benchmark beyond the existing single-writer
  SQLite behaviour.

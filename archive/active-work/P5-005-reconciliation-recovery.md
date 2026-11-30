# P5-005 — Reconciliation and recovery

**STATE:** AUTHORIZED
**BRANCH:** phase-5/runtime-manager-full
**ORDER:** 4 of 10
**DEPENDS:** P5-004.md

## Objective and acceptance
Runtime contract §4–7.
Approved revision compile and pin validation, explicit deploy/rollback, transactional fencing, one mutation per runtime, durable idempotency, report-only drift, unknown outcomes, restart/reboot recovery and safe replacement. Test duplicate side effects, stale generations, missing pins, failed replacement preserving old revision, independent runtimes.

## Allowed surfaces
backend/internal/runtime*/, backend/internal/hostagent/, testing/runtime/; directly related tests, relevant docs/ICC and CWAL evidence/pointers.

## Verification and checkpoint
Human authorization: consolidated Phase 5, 2026-11-30. Read AGENTS.md, operation cwal.md, BLACK_SHEEP_WALL.md, accepted ADRs and relevant runtime contract. Only CURRENT executable. Allowed paths below are proposed bounded surfaces; inspect actual layout and use existing equivalents, no unrelated changes. No production operations, real credentials, historian reads/writes, arbitrary Docker access, dependency upgrades, force push, main edits or agent PR creation/approval/merge. Docker only on verified disposable isolated synthetic host; no privilege escalation or shared/production daemon. Required image allow-list/digests must be verified, never invented; human-reviewed installation allow-list remains required. If unavailable, stop TASK_BLOCKED. Acceptance matrix first; record commands, exit codes, versions, results, limitations. Archive task, synchronize pointers, commit/push and verify remote SHA/tree before automatic next. Stop only on genuine blocker or final WORK_PACKAGE_READY; no per-task human approval.

---

## Acceptance evidence (executed 2026-11-30)

**Outcome: PASS.** `backend/internal/runtimeservice` implements the §4–§7
lifecycle. Every test runs against the real metadata store and a real host agent
server over a real Unix domain socket, with the real agent client; only the
executor inside the agent is the protocol fake, which never claims a container.
The live Docker path was proven in P5-004 and is proven again end to end in
P5-011.

Toolchain: Go `go1.27.3 linux/amd64`, SQLite (pure-Go driver), Node test suite
for the frontend (`make check`).

### Acceptance by criterion

| Criterion | Result | Evidence |
| --- | --- | --- |
| Approved revision compile | PASS | `StoreResolver.Resolve` accepts only `approved` revisions and renders manual TOML verbatim or a graph through `pipelinecontract.Generate`; `TestUnapprovedRevisionIsRefused` proves a draft is refused with `revision-not-approved` and no side effect. |
| Pin validation | PASS | The resolver verifies the cited mapping profile revision (exists, approved, matching content hash) and its canonical schema revision. `TestMissingPinsRefuseDeployment` (unknown profile → `pins-missing`, no agent call, no desired-state row) and `TestPinMismatchRefusesDeployment` (hash disagreement → `pin-mismatch`). |
| Explicit deploy | PASS | `Deploy` requires runtime, agent, pipeline, revision, actor and idempotency key; `TestDeployCreatesRuntimeAndRecordsOperation` asserts the exact configuration bytes and digest reach the agent, the desired state carries the platform image pin, and the operation and audit row are correlated. |
| Explicit rollback | PASS | `Rollback` is a deploy of a named earlier revision; `TestFailedReplacementPreservesObservedRevision` rolls back to revision 1 as generation 3 and asserts the earlier bytes are delivered. |
| Transactional fencing | PASS | Desired state, pins and the operation record commit in one transaction with a compare-and-swap on the expected generation (`metadatastore.ReplaceRuntime`); `TestStaleGenerationIsRefused` proves generation 7 against generation 1 is refused and nothing changes. |
| One mutation per runtime | PASS | The repository refuses a second mutating operation while one is in flight; `TestSecondMutationWhileOneIsInFlightIsRefused` leaves a record in `accepted` and asserts the deploy is refused with `operation-in-flight` and the agent is not called again. |
| Durable idempotency | PASS | The key is looked up before any generation arithmetic and compared with the request fingerprint. `TestDuplicateDeliveryHasOneSideEffect` asserts one operation row and one agent call; `TestIdempotencyKeyReusedForDifferentRequestIsRefused` asserts `conflict` for a different revision under the same key. |
| Report-only drift | PASS | `Reconcile` only reads. `TestReconcileIsReportOnly` records a converged and a drifted runtime, asserts the drift is reported, and asserts the executor call count is unchanged. |
| Unknown outcomes | PASS | An agent that does not answer records the operation as `unknown`, returns `unknown-outcome`, stores no observation, and never reports success (`TestUnknownOutcomeWhenAgentIsUnreachable`). A refusal from the agent records `failed` with the agent's code (`TestFailedReplacementPreservesObservedRevision`). |
| Restart/reboot recovery | PASS | `Recover` marks dispatched operations `unknown` and accepted-but-undispatched ones `cancelled` and re-executes nothing; `TestRecoveryMarksInFlightUnknownAndCancelsUndispatched` asserts one unknown, the terminal state and an unchanged agent call count. |
| Safe replacement | PASS | The old container keeps running until the new generation converges (P5-004 blue/green); the service only records the observation the agent reports. `TestFailedReplacementPreservesObservedRevision` asserts the observed container and digest are unchanged after a failed replace, that the difference is reported as drift, and that an explicit rollback converges. |
| Failed replacement preserves the old revision | PASS | Same test: observation before and after the failure is byte-identical, and the desired record shows generation 2 with revision 2 while the observation still proves revision 1 — the drift an operator must decide on. |
| Independent runtimes | PASS | `TestIndependentRuntimesDoNotInterfere` deploys two runtimes with different configurations, asserts distinct digests and generations, and asserts a failure on one leaves the other's observation untouched. |
| Lifecycle and audit | PASS | `TestLifecycleOperationsAreRecordedAndAudited` runs stop (10-second grace), start, restart and remove, asserts four succeeded operations, four audit rows, the grace value reaching the agent, and a stale-generation refusal with no side effect. |
| Bounded logs and stats | PASS | `TestLogsAndStatsPassThroughTheAgent` asserts the truncated log response and the stale-labelled stats sample pass through, and that an unknown runtime is refused before the agent is called. |
| No configuration or secret in metadata | PASS | `TestMetadataNeverStoresRenderedConfiguration` reads the SQLite file and asserts neither the rendered plugin option nor a sentinel credential string appears anywhere in it. |

### Commands (executed this session)

- `go vet ./...` → 0.
- `go test ./internal/runtimeservice/` → `ok`.
- `go test ./...` → all packages pass (Docker-gated tests skip without the gate).
- `make check` → backend tests, frontend `vitest` (300 passed, 1 skipped), `policy-check: PASS`.

### Limitations

- The HTTP API, RBAC and audit correlation for callers are P5-008; this service
  exposes no endpoint.
- Secret values are not resolved here: the service passes references and the
  agent receives no value until P5-006 wires protected delivery.
- `Reconcile` uses the last recorded observation; a caller that wants a fresh
  observation calls `Observe`. A scheduler for periodic observation is P5-008.
- A failed deploy leaves the desired record at the new generation with the old
  container still observed; the drift is intentional and visible, and the
  operator resolves it with an explicit deploy or rollback.
- `InsertOperation` was added to `metadatastore.RuntimeRepository` so lifecycle
  operations obey the same idempotency and single-in-flight rules; it is a
  runtime-domain addition with its own tests.

# P5-008 — Runtime API and RBAC

**STATE:** COMPLETE
**BRANCH:** phase-5/runtime-manager-full
**ORDER:** 7 of 10
**DEPENDS:** P5-007.md

## Objective and acceptance
Runtime contract §4–10,12.
Server-side least-privilege runtime permissions and scope checks, operation/audit correlation, idempotent HTTP, sanitized errors, explicit deploy/rollback. Test every permission denial and scope isolation; no role escalation or secret exposure.

## Allowed surfaces
backend/internal/runtime*/, backend/internal/authz/, backend/cmd/, docs/; directly related tests, relevant docs/ICC and CWAL evidence/pointers.

## Verification and checkpoint
Human authorization: consolidated Phase 5, 2026-11-30. Read AGENTS.md, operation cwal.md, BLACK_SHEEP_WALL.md, accepted ADRs and relevant runtime contract. Only CURRENT executable. Allowed paths below are proposed bounded surfaces; inspect actual layout and use existing equivalents, no unrelated changes. No production operations, real credentials, historian reads/writes, arbitrary Docker access, dependency upgrades, force push, main edits or agent PR creation/approval/merge. Docker only on verified disposable isolated synthetic host; no privilege escalation or shared/production daemon. Required image allow-list/digests must be verified, never invented; human-reviewed installation allow-list remains required. If unavailable, stop TASK_BLOCKED. Acceptance matrix first; record commands, exit codes, versions, results, limitations; required checks cannot be skipped. Archive task, synchronize pointers, commit/push and verify remote SHA/tree before automatic next. Stop only on genuine blocker or final WORK_PACKAGE_READY; no per-task human approval.

---

## Acceptance evidence (executed 2026-11-30)

**Outcome: PASS.** Toolchain: Go `go1.27.3 linux/amd64`. No Docker operation was
needed for this task; the runtime API tests use the real agent server over a real
Unix domain socket with the protocol fake executor, which never claims a
container.

### Acceptance by criterion

| Criterion | Result | Evidence |
| --- | --- | --- |
| Server-side least-privilege permissions | PASS | `internal/runtimeapi` resolves a bearer token to a principal and checks one exact permission per route (`runtime.read`, `runtime.deploy`, `runtime.control`, `runtime.remove`, `runtime.logs`, `audit.read`). `TestPermissionDenialsAreExactAndAudited` covers viewer/operator/configurator denials on create, deploy, control, remove and audit. |
| No anonymous surface | PASS | `TestEveryRouteRequiresAuthentication` walks all twelve routes and asserts 401 with `authentication-required` and zero agent calls. `TestRuntimeRoutesAbsentWithoutRuntimeAPI` proves an installation without a runtime API mounts no runtime route. |
| Scope isolation | PASS | A runtime recorded for another agent answers `runtime-not-found` on read, logs, stats, restart and remove, identical to a runtime that does not exist, and the list route omits it (`TestScopeIsolationBetweenAgents`). `TestDeployOnAnUnknownRuntimeDoesNotCreateIt` proves a deploy to an unknown id is a 404 with no container. |
| No role escalation | PASS | Role map is explicit and additive: viewer `runtime.read`; operator adds `runtime.logs` and `runtime.control`; configurator adds `runtime.deploy`; administrator alone holds `runtime.remove`, `runtime.secret.bind` and `audit.read`. A secret plan is refused to a configurator before any reference is resolved (`TestSecretBindIsASeparatePermission`). |
| Operation/audit correlation | PASS | A deployment's `operation_id` is returned to the caller and appears in the runtime audit trail with outcome `succeeded` (`TestDeployIsIdempotentAndCorrelatedWithAudit`); every refusal is recorded with actor, permission and error code (`TestPermissionDenialsAreExactAndAudited`). |
| Idempotent HTTP | PASS | A replay of the same `Idempotency-Key` returns the original operation with exactly one agent side effect; the same key with different inputs is a 409; a mutation without a key is a 400. A create mints its runtime id on the server, so a replay is recognised by the key alone (`PriorOperation`, `OperationByRequestKey`). |
| Explicit deploy/rollback | PASS | `POST /api/v1/runtimes/{id}/deploy` and `/rollback` map to `runtimeservice.Deploy`/`Rollback` with `expected_generation` fencing; a stale generation is a 409 (`TestRollbackAndControlRoutes`). |
| Sanitized errors | PASS | Responses carry a stable code and a fixed message; agent-originated text is replaced at the API boundary, and a test asserts an injected credential reference and password never reach the response (`TestServiceErrorsAreSanitized`). |
| Bounded read surface | PASS | Log query bounds are clamped and an out-of-range bound is a 400 before the agent is called; truncation is reported; no read model carries rendered configuration (`TestLogAndStatsResponsesAreBoundedAndNeverLeakSecrets`). |
| No secret exposure | PASS | A deployment response and the runtime read model contain neither the credential value nor a rendered reference; the value is present only in the container config the agent receives (`TestSecretBindIsASeparatePermission`). |

### Commands (executed this session)

- `gofmt -l ./internal/runtimeapi ./internal/authz ./internal/runtimeservice ./internal/metadatastore ./cmd ./internal/httpapi` → no output.
- `go build ./...` → 0; `go vet ./...` → 0.
- `go test ./internal/runtimeapi/ -count=1` → `ok ... 0.23s` (9 tests).
- `go test ./internal/httpapi/ -count=1` → `ok`.
- `go test ./... -count=1` → all packages pass.
- `make check` → backend tests pass, frontend 300 passed / 1 skipped, `policy-check: PASS`.

### Limitations

- The runtime API does not implement per-principal runtime ownership: scope is
  the installation's single agent, and any principal holding a permission may
  act on any runtime of that agent. Multi-tenant ownership is outside the
  single-host scope of this phase.
- The runtime platform policy (image, budgets, restart policy, log budget) is
  read from a human-reviewed file at start-up; P5-010 packages that file with the
  management application. A missing or invalid policy disables the runtime
  routes rather than serving with a partial policy.
- `expected_generation` is optional on a deploy; when omitted the service's own
  in-flight and generation checks still apply, but a caller that omits it is not
  protected against overwriting a newer deployment it has not seen.
- Agent errors are replaced with a fixed message, so an operator diagnosing a
  refusal reads the agent's own audit log, not the HTTP response.

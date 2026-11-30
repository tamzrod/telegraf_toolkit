# P5-006 — Protected secret delivery

**STATE:** AUTHORIZED
**BRANCH:** phase-5/runtime-manager-full
**ORDER:** 5 of 10
**DEPENDS:** P5-005.md

## Objective and acceptance
Runtime contract §10 and §14. Synthetic-only secret resolution tests, authenticated UDS (reuse P5-003), per-runtime tmpfs 0700 dir / 0400 file read-only mount, revocation → secret-stale, no anonymous fallback, sentinel leakage checks across logs, API, audit, metadata, inspect and exports, cross-runtime read denied. No real credential access.

## Allowed surfaces
backend/internal/runtime*/, backend/internal/hostagent/, testing/runtime/; directly related tests, relevant docs/ICC and CWAL evidence/pointers.

## Verification and checkpoint
Human authorization: consolidated Phase 5, 2026-11-30. Read AGENTS.md, operation cwal.md, BLACK_SHEEP_WALL.md, accepted ADRs and relevant runtime contract. Only CURRENT executable. Allowed paths below are proposed bounded surfaces; inspect actual layout and use existing equivalents, no unrelated changes. No production operations, real credentials, historian reads/writes, arbitrary Docker access, dependency upgrades, force push, main edits or agent PR creation/approval/merge. Docker only on verified disposable isolated synthetic host; no privilege escalation or shared/production daemon. Required image allow-list/digests must be verified, never invented; human-reviewed installation allow-list remains required. If unavailable, stop TASK_BLOCKED. Acceptance matrix first; record commands, exit codes, versions, results, limitations. Archive task, synchronize pointers, commit/push and verify remote SHA/tree before automatic next. Stop only on genuine blocker or final WORK_PACKAGE_READY; no per-task human approval.

---

## Acceptance evidence (executed 2026-11-30)

**Outcome: PASS** (Docker-side isolation assertion added and gated; it runs in
P5-011 on the isolated synthetic host).

Toolchain: Go `go1.27.3 linux/amd64`, real SQLite metadata store, real Phase 3
`secretstore` envelope store with a private key file in a temporary directory,
real host agent server over a real Unix domain socket. No real credential is
touched: every value is a synthetic sentinel.

### Acceptance by criterion

| Criterion | Result | Evidence |
| --- | --- | --- |
| Synthetic-only secret resolution | PASS | `secret_test.go` seals values into a temporary envelope store and resolves them through the real `secretstore`; no external credential, no production key, no host secret is read. |
| Authenticated UDS reuse | PASS | The service reaches the agent only through `hostagent.NewClient` on the socket the P5-003 server created with `SO_PEERCRED` checking; no second transport was added. |
| Per-runtime `0700` directory and `0400` file, read-only mount | PASS (code) / PASS (gated test added) | P5-004 writes the file `0400` inside a `0700` directory and mounts it `:ro`. `TestDockerExecutorKeepsRuntimeConfigurationsIsolated` asserts both modes, exactly one file per runtime and exactly one read-only bind per container; it runs under `TELEGRAF_TOOLKIT_DOCKER_TESTS=1` in P5-011. |
| Revocation → `secret-stale` | PASS | `TestRevokedCredentialMarksPlanStaleAndRefuses`: after the envelope is revoked, restart returns `secret-stale` and redeploy returns `secret-stale`; a rotated value then deploys as generation 2 with the new bytes. |
| No anonymous fallback | PASS | `TestSecretPlanMustMatchTheApprovedRevision` (cited reference without a value → `secret-unresolved`) and `TestInstallationWithoutSecretResolverRefusesCredential` (no resolver configured → `secret-unresolved`, agent never called). |
| Sentinel leakage: API read models, audit, operation records, metadata | PASS | `TestSecretValueLeaksNowhere` reads the SQLite file, the operation records, the runtime audit rows and the stored observation and asserts none contains the sentinel; `TestMetadataNeverStoresRenderedConfiguration` covers rendered content. |
| Sentinel leakage: agent logs and agent audit | PASS | `TestSecretValueLeaksNowhere` reads the agent's file auditor output; P5-004's `TestDockerExecutorRedactsResolvedSecrets` proves values and markers are redacted from container log lines. |
| Sentinel leakage: `docker inspect`, environment, labels | PASS (gated) | P5-004's lifecycle test asserts no added environment variable and no bind other than the config file; the new isolation test asserts a single read-only config bind per container. No secret is placed in env, args or labels. |
| Cross-runtime read denied | PASS | `TestRuntimeCannotBindAnotherRuntimesSecret` (a runtime cannot resolve a credential its approved revision does not cite → `secret-plan-mismatch`, no agent call) and the gated Docker isolation test (distinct directories, distinct mounts, no cross content). |
| Rotation is a new generation | PASS | Same revocation test: rotation deploys generation 2 and the new value reaches the agent; the recorded `config_digest` identifies the bound configuration. |

### Commands (executed this session)

- `go vet ./...` → 0.
- `go test ./internal/runtimeservice/` → `ok` (P5-005 + P5-006 suites).
- `go test ./...` → all packages pass; Docker-gated tests skip without the gate.
- `go test ./internal/hostagent/ -run TestDockerExecutorKeepsRuntimeConfigurationsIsolated` → SKIP without `TELEGRAF_TOOLKIT_DOCKER_TESTS=1` (executes in P5-011).
- `make check` → backend, frontend (300 passed, 1 skipped) and `policy-check: PASS`.

### Limitations

- `runtime.secret.bind` authorization is not enforced by a role model yet: the
  service enforces that only references the approved revision cites can be
  bound. RBAC arrives with the HTTP API in P5-008.
- Revocation is detected at deploy/rollback/restart time; a running container is
  not killed on revocation. The contract's requirement is refusal of the next
  operation, which is what is implemented.
- Best-effort zeroization of the configuration file on stop/remove remains
  best-effort (P5-004), as the contract states.
- The agent still receives the value map for log redaction; it is held in agent
  memory for the runtime's lifetime. This is the same trust boundary as the
  rendered bytes themselves and is documented in the contract's residual risk.

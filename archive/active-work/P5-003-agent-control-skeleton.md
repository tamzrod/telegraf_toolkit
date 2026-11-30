# P5-003 — Agent control skeleton

**STATE:** AUTHORIZED
**BRANCH:** phase-5/runtime-manager-full
**ORDER:** 2 of 10
**DEPENDS:** P5-002.md

## Objective and acceptance
Runtime contract §11–13.
Linux filesystem UDS, SO_PEERCRED UID/GID verification, bounded versioned JSON frames, timeouts, fixed installation path and group, allow-list and fake executor. Test wrong peer/mode, TCP refusal, oversized/unknown version, every explicit denial.

## Allowed surfaces
backend/internal/hostagent/, backend/cmd/hostagent/; directly related tests, relevant docs/ICC and CWAL evidence/pointers.

## Verification and checkpoint
Human authorization: consolidated Phase 5, 2026-11-30. Read AGENTS.md, operation cwal.md, BLACK_SHEEP_WALL.md, accepted ADRs and relevant runtime contract. Only CURRENT executable. Allowed paths below are proposed bounded surfaces; inspect actual layout and use existing equivalents, no unrelated changes. No production operations, real credentials, historian reads/writes, arbitrary Docker access, dependency upgrades, force push, main edits or agent PR creation/approval/merge. Docker only on verified disposable isolated synthetic host; no privilege escalation or shared/production daemon. Required image allow-list/digests must be verified, never invented; human-reviewed installation allow-list remains required. If unavailable, stop TASK_BLOCKED. Acceptance matrix first; record commands, exit codes, versions, results, limitations. Archive task, synchronize pointers, commit/push and verify remote SHA/tree before automatic next. Stop only on genuine blocker or final WORK_PACKAGE_READY; no per-task human approval.

---

## Acceptance evidence (executed 2026-11-30)

**Outcome: PASS.** The restricted agent control skeleton is implemented and
tested. No Docker call, container, credential, historian interaction,
dependency change, `main` edit or PR occurred. Toolchain: Go
`go1.27.3 linux/amd64`.

### Acceptance by criterion

| Criterion | Result | Evidence |
| --- | --- | --- |
| Linux filesystem UDS | PASS | `hostagent.NewServer` refuses any network other than `unix` and any abstract-namespace path; `Listen` binds `net.ListenUnix` on an absolute path. `TestAgentRefusesTCPListener`, `TestAgentRefusesAbstractNamespaceSocket`, `TestAgentSocketPermissions`. |
| SO_PEERCRED UID/GID verification | PASS | `peer_linux.go` reads `SO_PEERCRED` from the accepted fd; `serveConn` compares uid **and** gid. `TestAgentRejectsUnapprovedPeer` configures a different uid and gets `peer-rejected` plus a denial audit carrying the kernel-reported uid; `TestAgentServesApprovedPeerAndAllowList` proves the approved peer is served. Non-Linux builds refuse to serve (`peer_other.go`). |
| Bounded versioned JSON frames | PASS | 4-byte big-endian length + JSON with `version: "1"`; the length is checked against the cap before the body is read. `TestAgentRefusesOversizedFrameWithoutReadingBody` sends only a header above the cap and receives `frame-too-large` with no executor call. `TestAgentRefusesUnknownProtocolVersion` gets `unknown-version` and no executor call. |
| Timeouts | PASS | `ReadTimeout`/`WriteTimeout` per connection (10 s default). `TestAgentReadTimeoutClosesIdleConnection` sets 250 ms and asserts the agent ends the exchange between 200 ms and 4 s. |
| Fixed installation path and group | PASS | `--socket`/`--socket-gid` flags, absolute-path requirement, directory `0750` (tightened when owned, refused otherwise), socket `0660`, group set when configured. `TestAgentSocketPermissions`, `TestAgentRefusesSocketWithWrongMode`, `TestAgentRefusesToReplaceNonSocketFile`, `TestAgentRemovesItsSocketOnClose`. |
| Allow-list and fake executor | PASS | `runtimecontract.AllowedKinds` is the single allow-list; `Server.dispatch` refuses anything else. `FakeExecutor` records calls and reports `executor: "fake"`. `TestAgentRefusesEveryExplicitDenial` asserts 23 denial names (exec/shell/attach, raw Docker, image pull/tag/push/prune, network/volume creation, privileged/host-namespace, Swarm/Kubernetes, compose up, plugin install, daemon reconfigure, env/fs read, empty) are refused with `operation-not-allowed` and each produces a denial audit. `TestUnavailableExecutorRefusesEveryOperation` proves the default executor never claims success. |
| Additional self-validation | PASS | `TestAgentVerifiesConfigDigest` (digest-mismatch), `TestAgentRefusesUnpinnedImageAndOverBudget` (image-not-allowed, budget-exceeded), `TestAgentRefusesMutatingOperationWithoutGeneration` (invalid-request), `TestAgentBoundsLogRequests` (tail/bytes/follow clamped). `TestAgentAuditNeverContainsSecrets` asserts the audit file holds neither the resolved secret sentinel nor configuration bytes, and is owner-only. |

### Verification commands (executed this session)

- `cd backend && gofmt -l .` → no output.
- `cd backend && go vet ./... && go build ./... && go test ./...` → exit 0.
- `cd backend && go test ./internal/hostagent/ -v` → all agent tests pass.
- `cd backend && go mod tidy && git diff --exit-code -- backend/go.mod backend/go.sum` → exit 0 (no dependency change; `syscall` only).

### Limitations

- No Docker access and no container exists yet: the default executor refuses
  every container operation. P5-004 supplies the Docker executor.
- Peer-credential refusal is exercised with a mismatched uid on the same
  account. A cross-account peer requires two service accounts and is deferred to
  the P5-011 isolated synthetic host run, where the API and agent run as
  distinct uids.
- The socket path `/run/telegraf-toolkit/agent.sock` and group
  `telegraf-toolkit` are documented installation choices, not yet exercised on
  a production host.
- No rate limiting beyond the 16-connection concurrency cap.

# P5-007 — Monitoring and isolation

**STATE:** AUTHORIZED
**BRANCH:** phase-5/runtime-manager-full
**ORDER:** 6 of 10
**DEPENDS:** P5-006.md

## Objective and acceptance
Runtime contract §8–9,16.
Bounded logs/stats, stale labels, truncation and follow cancellation, CPU/memory/PID/file/log budgets, capacity admission refusal, no device passthrough. Prove restart isolation and enforced limits with synthetic containers.

## Allowed surfaces
backend/internal/runtime*/, backend/internal/hostagent/, testing/runtime/; directly related tests, relevant docs/ICC and CWAL evidence/pointers.

## Verification and checkpoint
Human authorization: consolidated Phase 5, 2026-11-30. Read AGENTS.md, operation cwal.md, BLACK_SHEEP_WALL.md, accepted ADRs and relevant runtime contract. Only CURRENT executable. Allowed paths below are proposed bounded surfaces; inspect actual layout and use existing equivalents, no unrelated changes. No production operations, real credentials, historian reads/writes, arbitrary Docker access, dependency upgrades, force push, main edits or agent PR creation/approval/merge. Docker only on verified disposable isolated synthetic host; no privilege escalation or shared/production daemon. Required image allow-list/digests must be verified, never invented; human-reviewed installation allow-list remains required. If unavailable, stop TASK_BLOCKED. Acceptance matrix first; record commands, exit codes, versions, results, limitations; required checks cannot be skipped. Archive task, synchronize pointers, commit/push and verify remote SHA/tree before automatic next. Stop only on genuine blocker or final WORK_PACKAGE_READY; no per-task human approval.

---

## Acceptance evidence (executed 2026-11-30)

**Outcome: PASS.** Live synthetic Docker acceptance ran on the disposable isolated
synthetic host (its own Docker Engine, pinned `telegraf:1.40.1` image present
locally, no production daemon, no external network dependency in the tests).

Toolchain: Go `go1.27.3 linux/amd64`, Docker Engine `29.10.0` on Debian 13
(trixie), 4 CPUs / 16 GiB, image
`docker.io/library/telegraf@sha256:e91237482edcb054c81571923c6b7cf64f06ed6087a2f9cf0bd3bc2cd8c0ed61`.

### Acceptance by criterion

| Criterion | Result | Evidence |
| --- | --- | --- |
| Bounded log tail (lines and bytes) | PASS | `TestLogsHonourSinceAndTruncateAtTheByteCap` (fake daemon, exact byte cap) and `TestDockerExecutorBoundsLogs` (live container: 3-line request returns at most 3 lines, 64-byte cap returns at most 64 bytes and sets `truncated`). |
| `since` filtering | PASS | `LogRequest.SinceUnix` is passed to the daemon as `since=`, so filtering precedes the cap; the test asserts the query carries `since=1764500000` and does not set `follow`. |
| Truncation is never silent | PASS | Every bound that stops a response sets `truncated`: byte cap, line cap and follow duration (`TestFollowIsBoundedByDuration`, `TestDockerExecutorFollowIsBoundedOnALiveRuntime`). |
| Follow cancellation | PASS | A follow stream runs under `context.WithTimeout` (default 10s, hard maximum 60s). The unit test returns in ~1s against a daemon that would hold the stream 30s; the live test returns within its 2s bound and is marked `truncated`. |
| Stale stats labelled | PASS | `TestStatsLabelsAStaleSample` (sample read at 10:00, executor clock 12:00 → `stale=true`, `sampled_at` is the daemon's own read time) and the live lifecycle assertion that a fresh sample is not stale. |
| CPU / memory / PID / file budgets enforced | PASS | `TestDockerExecutorEnforcesBudgetsAndRefusesOverCapacity` creates a runtime at 0.25 CPU / 96 MiB / 48 PIDs / 256 nofile and asserts the live `docker inspect` reports `NanoCpus`, `Memory`, `MemoryReservation`, `PidsLimit`, and `Ulimits[nofile]=256/256`, with the collector `running` under them. |
| Log budget applied and proven | PASS | The `local` driver is created with `max-size`/`max-file` from the log budget and the same values are recorded in container labels; `observe` reports `failed`/`log-budget-exceeded` when the measured volume passes `max-size × max-file` (`logBudgetCeiling` + `TestLogBudgetBreachIsReportedAsFailure`). The live test asserts the running runtime is within its budget. |
| Capacity admission refusal | PASS | `admit` reads `/info` (CPUs, memory), sums the other running managed runtimes' reservations from their own `HostConfig` (excluding the runtime being replaced) and refuses with `budget-exceeded`. Unit tests cover memory share, CPU count, other-runtime accounting and self-exclusion; `TestApplyRefusesBeforeAnyContainerIsCreated` proves no `POST /containers/create` happens; the live test refuses a 1 PiB request and finds no container afterwards. |
| No device passthrough | PASS | The create body type has no field for devices, device requests, device cgroup rules or host namespaces; `TestNoDevicePassthroughIsEverConfigured` decodes the real create body and asserts none of those keys is present, `Privileged=false`, `ReadonlyRootfs=true`, exactly one `:ro` bind, and no rendered configuration embedded. |
| Restart isolation | PASS | `TestDockerExecutorRestartDoesNotDisturbAnotherRuntime` (live): restarting runtime A leaves runtime B running with an unchanged `StartedAt` and `RestartCount`, while A's own `StartedAt` advances. |
| Cross-runtime configuration isolation | PASS | `TestDockerExecutorKeepsRuntimeConfigurationsIsolated` (P5-006, re-run here): distinct `0700` directories, `0400` files, one read-only bind each, no cross content. |

### Commands (executed this session)

- `go vet ./...` → 0; `go build ./...` → 0; `gofmt -l` → no output.
- `go test ./...` → all packages pass; Docker-gated tests skip without the gate.
- `sudo -E env PATH=... TELEGRAF_TOOLKIT_DOCKER_TESTS=1 go test ./internal/hostagent/ -count=1` → `ok ... 22.522s` (all Docker and non-Docker host agent tests).
- `sudo -E env ... TELEGRAF_TOOLKIT_DOCKER_TESTS=1 go test ./internal/hostagent/ -run 'TestDockerExecutorEnforcesBudgetsAndRefusesOverCapacity|TestDockerExecutorRestartDoesNotDisturbAnotherRuntime|TestDockerExecutorFollowIsBoundedOnALiveRuntime' -v` → PASS.
- `sudo docker ps -a -q --filter label=io.telegraf-toolkit.managed=true | wc -l` → `0` (no container left behind).
- `make check` → backend tests, frontend (300 passed, 1 skipped), `policy-check: PASS`.

### Limitations

- Admission uses requested budgets, not live usage: a runtime that exceeds its
  own limit is contained by the kernel (OOM kill / CPU quota) and surfaces as a
  failed observation, but it is not evicted by admission.
- The memory share (`CapacityFraction`, default 0.9) is a static headroom
  choice, not a measurement of the daemon's own overhead.
- `stats` is one on-demand sample per request; there is no sampler or history in
  the agent, so staleness is judged from the daemon's `read` timestamp.
- Follow streams return what they read up to the duration bound; a caller that
  wants continuous tailing must re-request.
- Log-budget breach detection depends on the agent being able to read the
  container's log path; when it cannot, the volume reads as zero and no breach
  is claimed (it never guesses).

# P5-004 — Docker executor

**STATE:** AUTHORIZED
**BRANCH:** phase-5/runtime-manager-full
**ORDER:** 3 of 10
**DEPENDS:** P5-003.md

## Objective and acceptance
Agent-only Docker access, ownership verification, official 1.40.1 verified digest allow-list, isolated create/replace/start/stop/restart/remove/inspect. Test unmanaged container untouched, digest refusal, no arbitrary mounts/commands or privileged mode. Synthetic disposable host only.

## Allowed surfaces
backend/internal/hostagent/, backend/cmd/hostagent/, testing/runtime/; directly related tests, relevant docs/ICC and CWAL evidence/pointers.

## Verification and checkpoint
Human authorization: consolidated Phase 5, 2026-11-30. Read AGENTS.md, operation cwal.md, BLACK_SHEEP_WALL.md, accepted ADRs and relevant runtime contract. Only CURRENT executable. Allowed paths below are proposed bounded surfaces; inspect actual layout and use existing equivalents, no unrelated changes. No production operations, real credentials, historian reads/writes, arbitrary Docker access, dependency upgrades, force push, main edits or agent PR creation/approval/merge. Docker only on verified disposable isolated synthetic host; no privilege escalation or shared/production daemon. Required image allow-list/digests must be verified, never invented; human-reviewed installation allow-list remains required. If unavailable, stop TASK_BLOCKED. Acceptance matrix first; record commands, exit codes, versions, results, limitations. Archive task, synchronize pointers, commit/push and verify remote SHA/tree before automatic next. Stop only on genuine blocker or final WORK_PACKAGE_READY; no per-task human approval.

---

## Acceptance evidence (executed 2026-11-30)

**Outcome: PASS.** The Docker executor is implemented and exercised against a
disposable isolated synthetic Docker host in this container. No production
system, real credential, historian or `main` branch was touched, no dependency
was added, and no PR was created.

Toolchain: Go `go1.27.3 linux/amd64`, Docker Engine `29.10.0`,
`docker.io/library/telegraf:1.40.1` (`linux/amd64`).

### Verified image digest

`docker.io/library/telegraf@sha256:e91237482edcb054c81571923c6b7cf64f06ed6087a2f9cf0bd3bc2cd8c0ed61`

Evidence: a local `docker pull telegraf:1.40.1` reported exactly this
`RepoDigest`; `docker manifest inspect <reference>` resolves it as a schema-2
OCI image index; `TestAllowListMatchesLocalImage` re-asserts the match on every
acceptance run, so an invented or stale digest fails the suite. Recorded in
`testing/runtime/image-allowlist.json` with provenance and date. The digest was
obtained from the registry, not guessed.

### Acceptance by criterion

| Criterion | Result | Evidence |
| --- | --- | --- |
| Agent-only Docker access | PASS | Only `hostagent.DockerExecutor` talks to the socket; the client exposes image inspect, container create/start/stop/restart/remove/inspect/list, logs and stats, with no generic request method. The API and browser have no Docker configuration. |
| Ownership verification | PASS | Containers carry `io.telegraf-toolkit.managed/runtime-id/agent-id/generation/config-digest`; every lookup filters on `runtime-id` and every mutation re-checks the managed label. `TestDockerExecutorIgnoresUnmanagedContainers` creates a container with the Toolkit naming pattern and no labels: `Inspect` reports `unknown`/unmanaged, and start/stop/restart/remove/logs/stats all answer `not-found`, with the container still present afterwards. |
| Official 1.40.1 verified digest allow-list | PASS | `ImageAllowList` validation rejects a tag reference, a non-Telegraf repository, a version other than 1.40.1, a digest that disagrees with its reference, and a missing provenance; `TestLoadImageAllowList*` cover each. `DockerExecutor` refuses an unpinned reference, an unapproved digest, an image absent locally (never pulls) and a local image whose `RepoDigests` lack the approved digest (`TestDockerExecutorRefusesImageOutsideAllowList`, `TestDockerExecutorRefusesLocalDigestMismatch`). |
| Isolated create/replace/start/stop/restart/remove/inspect | PASS | `TestDockerExecutorLifecycle` exercises all seven and asserts `Privileged=false`, `CapDrop=[ALL]`, `CapAdd=[]`, `ReadonlyRootfs=true`, `Devices=[]`, `NetworkMode=bridge`, exactly one `:ro` config mount, `local` log driver with `max-size`/`max-file`, memory and pids limits, no added environment, config `0400` owned by the runtime account in a `0700` directory, and the collector logs containing `Starting Telegraf 1.40.1`. |
| No arbitrary mounts, commands or privileged mode | PASS | The create body type has no field for devices, extra mounts, links, port bindings, host namespaces, entrypoint, command, extra capabilities or environment; the only bind is the managed configuration. A non-tmpfs configuration root and `host`/`container` network modes are refused at construction (`TestDockerExecutorRefusesNonTmpfsConfigRoot`, `TestDockerExecutorRefusesHostNetwork`). |
| Replace and rollback | PASS | `TestDockerExecutorReplaceKeepsOldOnFailure`: a replacement whose collector exits on an invalid configuration fails, the generation-1 container is still the observed running runtime, and a later good replacement removes the old container. Convergence requires the desired configuration digest, image digest and a settle window, so a container that starts and immediately exits is not accepted. `TestDockerExecutorRefusesStaleGeneration` proves a stale request changes nothing. |
| Bounded logs and stats | PASS | `TestDockerExecutorBoundsLogs`: a 3-line request returns at most 3 lines; a 64-byte cap returns at most 64 bytes and is marked `truncated`. `TestDockerExecutorRedactsResolvedSecrets` proves the exact resolved value and protected references are redacted and that forgetting the runtime stops redaction. `TestDockerExecutorLifecycle` asserts a live stats sample with pids and that a fresh sample is not stale. |
| Synthetic disposable host only | PASS | All Docker tests are gated on `TELEGRAF_TOOLKIT_DOCKER_TESTS=1` and skip otherwise; they ran in this disposable container against its own Docker Engine, on `/dev/shm` tmpfs, and removed every container they created. |

### Verification commands (executed this session)

- `sudo -E env ... TELEGRAF_TOOLKIT_DOCKER_TESTS=1 go test ./internal/hostagent/ -count=1` → `ok ... 12.371s` (all Docker and non-Docker tests).
- `go test ./internal/hostagent/` (without the gate) → `ok`, Docker tests skipped.
- `gofmt -l .` → no output; `go vet ./...` → 0; `go build ./...` → 0.
- `go mod tidy` → no `go.mod`/`go.sum` change (the Docker client uses `net/http`; no new dependency).
- Manual confirmation that the pinned image's entrypoint drops privileges with `setpriv`, which is why the collector runs as `999:999` with all capabilities dropped rather than as root.

### Limitations

- The executor has no Docker network, volume or image-pull operation at all, by
  design; a deployment that needs a non-`bridge` network must configure it at
  installation.
- `remove` zeroizes the rendered configuration best-effort before unlinking it;
  on tmpfs this is not a guarantee.
- Log volume is computed from the Docker log path and its rotations, best effort;
  a container whose log files are unreadable reports `0`.
- The agent must run as root (or with the ability to `chown` the rendered
  configuration to the runtime account). A deployment that runs the agent
  unprivileged in the `docker` group cannot assign the configuration to
  `999:999`; this is recorded as an installation constraint for P5-010.
- Only `linux/amd64` was exercised. The allow-list records one platform.
- The API cannot yet call the executor: the runtime service is P5-005.

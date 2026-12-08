# Runtime and host-agent contract

Status: **Accepted 2026-11-30 and partially implemented.** The contract below is
normative. Implementation progress is tracked in the table at the end of this
section; a section is only "implemented" when code and tests exist, and only
"verified" when the isolated synthetic acceptance in §16 has exercised it.

Task: P5-001 (Phase 5 architecture gate) produced this contract. The human
consolidated authorization of 2026-11-30 promotes P5-002 through P5-011; see
[`docs/decisions/phase-5-full-execution.md`](../decisions/phase-5-full-execution.md).

Scope: the contract between the Toolkit Go API, the restricted host agent and
the isolated official Telegraf collector containers on a **single host**.

## Implementation status

| Contract section | State | Where |
| --- | --- | --- |
| §2 terms and identities | Implemented | `backend/internal/runtimecontract` |
| §4 approved revision and mapping pins (metadata) | Implemented | `runtime_desired_state`, `runtime_mapping_pins` (migration 11) |
| §5 desired/observed state (metadata) | Implemented | migrations 11–12, `metadatastore.RuntimeRepository` |
| §6 operations, idempotency, fencing, recovery (metadata) | Implemented | migration 13, `RuntimeRepository.CreateRuntime/ReplaceRuntime/TransitionOperation/RecoverInFlightOperations` |
| §7 rollback (metadata preconditions) | Implemented | generation CAS in `ReplaceRuntime` |
| §10 audit stream (storage) | Implemented | migration 14, `RuntimeRepository.RecordAudit` |
| §11 restricted UDS, peer auth, frame bounds | Implemented | `backend/internal/hostagent` (`server.go`, `protocol.go`, `peer_linux.go`), `backend/cmd/hostagent`; decisions in [`HOST_AGENT.md`](../HOST_AGENT.md) |
| §12 operation allow-list | Implemented | `runtimecontract.AllowedKinds`, `hostagent.Server.dispatch` |
| §13 explicit denials | Implemented (allow-list refusal + audit) | `hostagent` tests assert every listed denial is refused and audited |
| §4–§7 (executor, create/replace/rollback) | Implemented | `hostagent.DockerExecutor`: blue/green replace, generation fencing, ownership labels |
| §8 bounded logs and stats | Implemented | `DockerExecutor.Logs` (clamped, redacted, truncated), `DockerExecutor.Stats` (stale-labelled) |
| §9 resource budgets | Implemented (enforced in the container) | `DockerExecutor.createContainer` |
| §14 rendered configuration handling | Implemented (tmpfs, 0700/0400, read-only mount, best-effort zeroization) | `DockerExecutor.writeRuntimeConfig`/`removeRuntimeConfig` |
| §15.1 image allow-list and digest verification | Implemented | `hostagent.ImageAllowList`, `testing/runtime/image-allowlist.json` |
| §4–§7 (runtime service: revision and pin validation, deploy, rollback, fencing, idempotency, report-only drift, recovery) | Implemented | `backend/internal/runtimeservice`; decisions in [`RUNTIME_SERVICE.md`](../RUNTIME_SERVICE.md) |
| §4–§7 (HTTP API) | Not yet implemented | P5-008 |
| §8–§9 (bounded logs/stats, budgets, admission, isolation) | Implemented | `hostagent` log/follow bounds, `logBudgetCeiling`, `admission`; `docker_bounds_test.go` |
| §14 (protected secret delivery and revocation) | Implemented | `runtimeservice.EnvelopeSecrets`, `bindSecrets`, `Service.stalePlan`; leakage tests in `secret_test.go` |
| §15 (API/UI, packaging, full acceptance) | Not yet implemented | P5-008 onward |

Bounded defaults adopted from the 2026-11-30 authorization and used by the code
above: report-only drift reconciliation (§5), enforced resource budgets with
admission refusal (§9), bounded local log drivers only (§8), digest-pinned image
references with no tag accepted (§15.1), and least-privilege runtime permissions
(§10). Choices that the contract still marks as requiring human review are
listed in §17 and are not silently decided by this implementation.

## Authority

- Product scope and invariants: [`IDENTITY.md`](../../IDENTITY.md).
- Version and digest policy:
  [`docs/adr/0001-official-telegraf-and-version-pinning.md`](../adr/0001-official-telegraf-and-version-pinning.md).
- Privilege boundary: [`docs/adr/0004-host-agent-privilege-boundary.md`](../adr/0004-host-agent-privilege-boundary.md)
  (Option B accepted by the human on 2026-11-30).
- Packaging: [`docs/adr/0005-initial-production-packaging.md`](../adr/0005-initial-production-packaging.md)
  (Option B accepted by the human on 2026-11-30).
- Gate record: [`docs/decisions/phase-5-architecture-gate.md`](../decisions/phase-5-architecture-gate.md).
- Configuration artifacts: [`docs/contracts/pipeline.md`](pipeline.md).
- Component design: [`docs/ARCHITECTURE.md`](../ARCHITECTURE.md).

Where this contract and an accepted ADR or `IDENTITY.md` disagree, the ADR or
`IDENTITY.md` governs and the conflict is a stop condition.

## 1. Scope and non-goals

In scope:

- One host managed by one Toolkit deployment.
- One Telegraf runtime equals one container by default, using an official
  Telegraf **1.40.1** image pinned by digest.
- A narrow operation set for create, replace, start, stop, restart, remove,
  inspect, bounded logs and bounded stats.
- Desired/observed state, operation identity, idempotency, concurrency,
  recovery and rollback.
- Protected runtime secret delivery and revocation.
- RBAC, audit, resource limits and failure isolation.

Out of scope and **not authorized** by this contract:

- Multi-host scheduling, Docker Swarm, Kubernetes or cross-host placement.
- Building, forking or modifying Telegraf; changing the plugin catalog.
- Historical synchronization, historian reads or writes, and Phase 6 work.
- Production deployment, production credentials or production operations.
- Docker Compose generation for arbitrary user-supplied files.
- Any dependency upgrade or image tag change.

## 2. Terms and identities

| Term | Definition |
| --- | --- |
| Runtime | One independently managed collector failure domain, normally one container and one rendered Telegraf configuration. |
| `runtime_id` | Server-generated, stable, opaque identifier. Never derived from a container name or user input. |
| `agent_id` | Stable identifier of the host agent that owns a runtime on its host. |
| Pipeline revision | The immutable, approved Phase 4 configuration artifact (`revision_id` plus content hash) defined by [`docs/contracts/pipeline.md`](pipeline.md). |
| Mapping pin | The exact approved mapping-profile revision and canonical-schema revision resolved for a deployment, each with its identity and content hash. |
| `desired_generation` | Monotonic counter of accepted desired-state changes for one runtime. It is a fencing token, not a version label. |
| `observation` | State reported by the agent from the actual container. It is never inferred by the API. |
| `operation_id` | Server-generated identifier of one requested side effect. |
| `idempotency_key` | Caller-supplied key that makes a retried mutating request return the original operation instead of creating a second one. |
| `config_digest` | SHA-256 of the exact rendered TOML bytes delivered to a runtime. |

## 3. Ownership and privilege boundary

**Accepted (ADR-0004 Option B).**

- The Go API owns runtime metadata, authorization, desired state, operation
  records and audit. It never talks to the Docker daemon.
- The host agent is the **only** component with Docker access. It exposes a
  narrow operation set over a restricted Unix domain socket.
- The browser never receives Docker control, agent credentials or secret
  values. It talks only to the Go API.
- The API cannot act as a general Docker proxy. It may request only the
  operations in §12; the agent enforces the same allow-list independently.
- Collector containers own only their rendered configuration and runtime
  state. They hold no Toolkit credential, no API token and no Docker access.
- One writer per surface: the API is the sole writer of desired state; the
  agent is the sole writer of observations. A second writer is a blocker.
- Containers not created by this Toolkit (no Toolkit management labels) are
  **never** inspected for mutation, restarted, stopped, replaced or removed.

## 4. Approved immutable pipeline revision and mapping pins

**Proposed contract.**

1. A deployment request references one **approved, immutable** pipeline
   revision. A draft, superseded, rejected or missing revision is refused
   before any agent call.
2. The API compiles the TOML server-side from the approved revision. The agent
   receives only the rendered bytes and their digest. The agent cannot
   compile, re-resolve a mapping or fetch a schema.
3. A deployment records every mapping pin it used: mapping-profile revision
   identity and hash, and canonical-schema revision identity and hash. A pin
   that is unapproved, retired, missing or hash-mismatched fails the deployment
   closed. Re-resolving a pin to a newer revision at deploy time is forbidden.
4. `config_digest` is recorded in the desired state, the operation record and
   the observation. Convergence requires the observed digest to equal the
   desired digest.
5. Secrets appear in the revision only as protected references (§14). A
   rendered artifact containing a literal credential is refused.
6. This contract assumes **no** database write capability and **no** unsupported
   pipeline feature. A deployment carries only the already-validated Phase 4
   artifact; an output plugin or option outside the verified 1.40.1 catalog is
   refused upstream by the pipeline contract, not accepted here. A runtime that
   needs an unproven write protocol is not a valid Phase 5 deployment.

## 5. Desired and observed state

**Proposed contract.** Desired state is declarative; observation is reported.

Desired state fields: `runtime_id`, `agent_id`, `desired_generation`,
`revision_id`, `revision_hash`, `config_digest`, `image_reference` (tag and
digest), `resource_budget`, `restart_policy`, `log_budget`, `mapping_pins`,
`secret_plan`, `created_by`, `created_at`.

Observation fields: `runtime_id`, `agent_id`, `container_id`, `observed_at`,
`state`, `image_digest`, `config_digest`, `started_at`, `restart_count`,
`health`, `exit_code`, `last_error` (sanitized), `resource_sample`,
`log_volume_bytes`, `agent_sequence`.

| State | Meaning |
| --- | --- |
| `unknown` | No current observation, or the agent cannot report one. Never treated as healthy. |
| `pending` | Desired state accepted; no container action confirmed yet. |
| `applying` | An operation is in progress. |
| `running` | Container running **and** observed `config_digest` equals desired. |
| `degraded` | Container running but health, restart count or a resource condition is outside the accepted budget. |
| `failed` | Container exited or the agent reported a terminal failure. |
| `stopped` | Container intentionally stopped and observed so. |
| `drifted` | Observed image digest, config digest or ownership labels differ from desired. |

Convergence is asserted only when the agent observes `running` with matching
`config_digest`, `image_digest` and Toolkit ownership labels. An accepted
request, a successful Docker API call or a container that merely exists is not
convergence.

**Open decision:** whether the API may automatically reconcile drift, or only
report it until an operator acts. This contract assumes **report-only** until a
human decides.

## 6. Operations, identity, idempotency, concurrency and recovery

**Proposed contract.**

### 6.1 Operation record

`operation_id`, `runtime_id`, `desired_generation`, `kind`, `idempotency_key`,
`requested_by`, `requested_at`, `state`, `agent_operation_id`, `attempt`,
`result_summary`, `error_code` (sanitized), `audit_id`.

Operation states: `accepted`, `dispatched`, `in_progress`, `succeeded`,
`failed`, `unknown`, `cancelled`. `unknown` is a distinct outcome and is never
reported as success.

### 6.2 Idempotency

- Every mutating request carries a caller `idempotency_key`, unique per
  principal and runtime. A replay with the same key and identical request
  returns the original operation. A replay with the same key and a different
  request is refused as a conflict.
- The agent also records `agent_operation_id` and the requested
  `desired_generation`, so a duplicate delivery is not a duplicate side effect.
- Read operations (`inspect`, `logs`, `stats`) are safe to retry and create no
  operation record beyond an audit event.

### 6.3 Concurrency and fencing

- At most **one mutating operation per runtime** is in flight. A second
  request is either queued within a bounded queue or refused; it never runs
  concurrently against the same container.
- Every mutating agent call carries the expected `desired_generation`. If the
  runtime's current generation differs, the agent refuses with
  `stale-generation`. This prevents a late retry from overwriting newer work.
- The agent enforces a global concurrency limit and per-call timeouts. A busy
  or failed runtime must not block operations on unrelated runtimes.
- Read operations may run concurrently with a mutation but must not block it.

### 6.4 Recovery

- API restart: persisted operations and desired state are reloaded. Operations
  in `dispatched` or `in_progress` become `unknown` and are reconciled from a
  fresh observation; they are **not** re-executed blindly.
- Agent restart: the agent re-observes managed containers and publishes
  observations. In-flight agent operations are reported as `unknown`.
- Host reboot: observations determine reality. The agent does not start
  containers that desired state does not request.
- Partial create: a container created but not started is reconciled by
  `runtime_id` and ownership labels. Cleanup and adoption apply only to
  Toolkit-managed containers.
- Crash during replace: the old container is not removed until the new
  container's observation matches the desired digest, or an operator
  explicitly accepts the rollback path.

## 7. Rollback

**Proposed contract.**

- Rollback targets a previously **approved** revision. It creates a new
  `desired_generation`; it never edits history in place.
- Rollback preconditions: the target revision and its mapping pins still exist
  and are immutable; the runtime is observed; no mutating operation is in
  flight.
- Rollback of a first deployment (no previous revision) is not a revision
  rollback; it is an explicit stop and remove.
- A rollback whose target cannot be rendered, authorized or observed is
  refused with a sanitized error, and the current runtime is left unchanged.
- Rollback is audited as its own operation with the from/to generation and
  revision identities.

## 8. Bounded logs and stats

**Proposed contract.**

- `logs` requests a bounded tail: explicit `since` and either a maximum byte
  count or a maximum line count. A follow stream is bounded by duration and
  bytes and is cancelled server-side and agent-side.
- The agent enforces caps before sending; the API enforces a smaller or equal
  cap. Responses over the cap are marked `truncated`, never silently cut.
- Log lines are redacted for known secret patterns and for the exact secret
  values resolved for that runtime. A log response never contains a secret
  value.
- Per-runtime log volume is limited by the container log driver configuration
  and a Toolkit log budget. Disk exhaustion is treated as a runtime failure,
  not an accepted state.
- `stats` returns one on-demand sample (CPU, memory, process count, network and
  block I/O counters) plus the observation timestamp. Continuous high-frequency
  scraping is not part of this contract. Sample freshness is explicit; a stale
  sample is labeled stale.
- Logs and stats are read-only and create no container side effect.

## 9. Resource limits and isolation

**Proposed contract.**

- Each runtime declares CPU quota, memory limit and reservation, process (PID)
  limit, open-file limit, restart policy with backoff, and a log budget.
- Containers run **non-privileged**, without host PID, network or IPC
  namespaces, without added capabilities beyond the image default, and with a
  read-only root filesystem where the Telegraf image permits it. Writable
  paths are explicit tmpfs or named volumes.
- The rendered configuration is mounted **read-only**. No host path outside the
  runtime's restricted configuration directory is mounted.
- Device passthrough (for example serial devices for device-polling plugins) is
  **denied by default** and requires a separate explicit human authorization
  per runtime. It is not implied by "resource limits".
- Admission control must check available host capacity before create. The
  precise capacity policy is an **open decision**; the contract requires that
  an over-budget request is refused rather than silently overcommitted.
- Failure isolation: restarting, replacing, stopping or removing one runtime
  must not restart, recreate or interrupt any other runtime. Compose project
  and label scoping must make this testable.

## 10. RBAC and audit

**Proposed contract.** Authorization is server-side and authoritative; the UI
is not a security boundary. Permissions are additive and deny by default.

| Permission | Authorizes |
| --- | --- |
| `runtime.read` | List runtimes, read desired/observed state and operation records. |
| `runtime.logs` | Read bounded logs and stats for an authorized runtime. |
| `runtime.deploy` | Create a runtime and deploy or roll back an approved revision. |
| `runtime.control` | Start, stop and restart an existing runtime. |
| `runtime.remove` | Remove a stopped runtime and its managed container. |
| `runtime.secret.bind` | Approve the secret plan that a deployment resolves. |

Role assignment (which existing `viewer`/`operator`/`configurator`/
`administrator` role receives these permissions) is a **role-model change** and
is an **open decision**. This contract does not grant them to any role.

Audit events record: actor, permission, `runtime_id`, `operation_id`,
`desired_generation`, revision identity, mapping-pin identities, outcome,
sanitized error code and timestamp. Audit never records a secret value, a
credential value, a rendered credential-bearing line or a Docker socket path
that reveals host layout beyond the approved contract.

The agent does not trust a user identity from the API. It authenticates the API
process (§11) and enforces the operation allow-list (§12) independently.

## 11. Restricted Unix domain socket and peer authentication

**Accepted transport (human decision, 2026-11-30): restricted Unix domain
socket.** The details below are **Proposed contract**.

- One filesystem Unix domain socket per host agent. The socket path is fixed at
  installation from a human-reviewed configuration, not settable through the
  API or the browser.
- The socket directory is `0750`, owned by the agent service account and a
  dedicated group. The socket is `0660`, owned by the agent and group-writable
  only for that group. It is never world-readable or world-writable.
- **No TCP listener, no abstract-namespace socket and no socket proxy.** The
  agent refuses to start if configured to listen on TCP.
- **Peer authentication uses `SO_PEERCRED`** (Linux). The agent verifies the
  connecting process UID and GID against the approved API service account and
  group. A mismatch is refused and audited. A client-supplied identity field is
  never trusted.
- Request and response frames have a declared version, a maximum size and a
  timeout. Unknown versions and oversized frames are refused without reading
  unbounded data.
- The agent removes a stale socket on clean shutdown and refuses to reuse a
  socket it does not own. Startup refuses a socket file with unexpected
  ownership or mode.
- UDS transport is local and peer-credentialed; this contract does **not**
  introduce a network TLS layer for the agent. TLS at the API edge remains a
  deployment concern (ADR-0005).

**Open decisions:** exact socket path and group name, protocol encoding and
version-negotiation rules, and whether the agent runs as root or as a
non-root account with narrowly scoped Docker access.

## 12. Operation allow-list

**Proposed contract.** The agent accepts only these operations. Anything else
is refused as `operation-not-allowed`, audited, and never forwarded to Docker.

| Operation | Request | Side effect | Authorization |
| --- | --- | --- | --- |
| `agent.capabilities` | none | none | API peer only |
| `agent.health` | none | none | API peer only |
| `runtime.inspect` | `runtime_id` | none | `runtime.read` |
| `runtime.logs` | `runtime_id`, bounds | none | `runtime.logs` |
| `runtime.stats` | `runtime_id` | none | `runtime.logs` |
| `runtime.create` | `runtime_id`, generation, image reference with digest, rendered config bytes plus digest, resource budget, restart policy, log budget, secret plan reference | create and start one managed container | `runtime.deploy` + `runtime.secret.bind` |
| `runtime.replace` | as create, existing `runtime_id`, expected generation | replace the managed container's configuration | `runtime.deploy` |
| `runtime.start` | `runtime_id`, expected generation | start the managed container | `runtime.control` |
| `runtime.stop` | `runtime_id`, expected generation, bounded grace period | stop the managed container | `runtime.control` |
| `runtime.restart` | `runtime_id`, expected generation | restart the managed container | `runtime.control` |
| `runtime.remove` | `runtime_id`, expected generation, stopped precondition | remove the managed container and its managed config | `runtime.remove` |

Every mutating operation is idempotent under §6.2, fenced by
`desired_generation` and audited.

## 13. Explicit denials

**Proposed contract.** The agent refuses, with a sanitized error and an audit
event, at minimum:

- Arbitrary command execution, shell, `exec`, attach or interactive sessions
  inside any container.
- Arbitrary Docker API requests, raw Docker socket proxying, or a generic
  "compose up" of caller-supplied files.
- Creating, tagging, pushing, deleting or pruning images; pulling any image
  reference not on the installation allow-list; pulling by floating tag.
- Creating or attaching arbitrary networks, volumes, bind mounts, host paths,
  devices or capabilities.
- Privileged mode, host PID/network/IPC namespaces, added Linux capabilities or
  seccomp/AppArmor disabling.
- Operating on containers, images, volumes or networks that lack this
  Toolkit's management labels.
- Swarm, Kubernetes, plugin installation or daemon reconfiguration.
- Reading or returning environment variables, container filesystem contents or
  secret values.

## 14. Protected runtime secret delivery, revocation and leakage model

**Proposed contract.** Secret *values* exist only server-side and in the
runtime's restricted configuration file for as long as that runtime needs them.

### 14.1 Delivery design

1. A pipeline revision stores protected references only (`@{toolkit:...}` in
   the Phase 4 artifact model).
2. At deploy time the API resolves each reference through the existing
   envelope-encrypted secret store (ADR-0003) after `runtime.secret.bind`
   authorization.
3. The API renders the final TOML in memory and sends it to the agent over the
   peer-authenticated UDS. The secret is never written to the metadata store,
   an operation record, an audit event, an API response or a log.
4. The agent writes the rendered configuration to a per-runtime file with mode
   `0400`, owned by the runtime's user, inside a directory with mode `0700`.
   The file is bind-mounted read-only into the container.
5. On stop, remove or replace, the agent removes the previous file and
   overwrites it where the filesystem permits. Best-effort zeroization is
   stated as best-effort, not a guarantee.
6. Secrets are **not** placed in image layers, Compose files, container
   environment variables, command-line arguments or Docker labels. Environment
   variables are visible through `docker inspect` and are therefore rejected
   for credential delivery.

**Open decision:** whether a tmpfs-backed configuration directory is required
in addition to `0400` file permissions.

### 14.2 Revocation and rotation

- Revoking a credential reference marks every runtime whose secret plan uses it
  as `secret-stale`. The next deploy, replace, restart or rollback refuses
  until the reference is re-resolved or the plan is updated.
- Rotation requires a new deployment generation; this contract does **not**
  claim hot reload or in-place secret replacement.
- A revoked reference is never silently replaced by an anonymous or
  unauthenticated fallback.
- Revocation and rotation are audited by reference identity, never by value.

### 14.3 Leakage threat model

| Threat | Control | Residual risk |
| --- | --- | --- |
| Browser reads a secret | Browser never receives values; only references and sanitized states | A compromised browser session can act with its own token but cannot read stored values |
| API logs or error text leak a value | Structured logging with redaction; sanitized errors; no rendered TOML in logs | A future code path that logs raw bytes is a regression to test against |
| Agent logs or crash dump leak a value | Agent does not log config bytes; bounded logs; core dumps restricted by host policy | Root on the host can read process memory |
| Secret in Git or metadata store | Revision stores references only; ciphertext envelopes in the metadata store | A misconfigured export could include a literal; export validation refuses literals |
| `docker inspect` or container env exposes a secret | Secrets delivered by read-only file mount, not env, args or labels | A runtime compromise can read its own mounted secret |
| Another runtime reads the secret | Per-runtime `0700` directory and `0400` file; no shared volume | Root on the host can read any file |
| Backups capture the file | Configuration directory excluded from Toolkit backups; documented host requirement | Host-level backups outside Toolkit control may capture it |
| Agent compromise | Agent has Docker access by design; API and browser do not | Agent compromise is host-compromise-equivalent and must be treated as such |
| Malicious or substituted image | Digest allow-list and digest verification (§15) | A compromised registry or host root remains out of scope |

**Tests required:** a secret sentinel planted in a resolved value must not
appear in API responses, audit rows, operation records, agent logs, API logs,
`docker inspect` output, Compose files or exported artifacts; a runtime must
not be able to read another runtime's configuration directory.

## 15. Image digest verification and base-image procedure

**Proposed contract.**

### 15.1 Telegraf runtime images

- The only accepted baseline is the official Telegraf **1.40.1** image. No
  fork, no rebuild, no floating tag.
- A runtime image reference is `name@sha256:<digest>` recorded in an
  installation allow-list that is human-reviewed and changed outside the API.
  A tag without a digest is refused.
- Before create or replace, the agent verifies that the reference is on the
  allow-list and that the local image's digest matches. A mismatch is refused;
  the agent does not "repair" the image by pulling a different one.
- Pull policy is explicit per installation. An implicit pull of a floating tag
  is refused.
- The observed image digest is recorded and compared with desired state.

### 15.2 Toolkit API image (ADR-0005 Option B)

- One image contains the Go API and the built React SPA, built in a multi-stage
  build from base images pinned by digest.
- The final image runs as a non-root user with no Docker socket, no host
  network and no privileged mode.
- The build is reproducible from the committed lockfiles; the produced image
  digest is recorded.
- **Open decisions:** exact base images and their digests, signature/provenance
  verification tooling, SBOM format and registry mirror policy.

### 15.3 Digest verification procedure

1. Resolve the exact official image reference to its manifest digest from the
   authoritative registry.
2. Record the digest in a human-reviewed configuration file with its source and
   date.
3. Verify locally that `docker image inspect` reports the same digest before
   the image enters the allow-list.
4. Deploy only by digest; record the digest in desired state, operation and
   observation.
5. On upgrade, repeat steps 1-4 and roll back by returning to the previous
   digest.

## 16. Isolated synthetic acceptance plan

**Proposed plan.** All Phase 5 verification runs on a disposable single host
or VM with synthetic collectors. No production host, production credential,
real historian or customer data is involved.

| Area | Required check |
| --- | --- |
| Contract | Schema and state-machine unit tests; unknown is never success; convergence requires matching digests |
| Peer authentication | A different UID/GID is refused; a TCP listener configuration is refused; wrong socket mode is refused |
| Allow-list | Every denied operation in §13 is refused and audited; an unmanaged container is untouched |
| Idempotency | Duplicate `idempotency_key` returns one operation; conflicting replay is refused; duplicate agent delivery has one side effect |
| Concurrency | Two mutations on one runtime serialize or refuse; mutations on different runtimes do not block each other |
| Fencing | A stale `desired_generation` is refused; a late retry cannot overwrite newer state |
| Recovery | API restart, agent restart and host reboot reconcile to observed reality without blind re-execution; orphan create is adopted or cleaned only when managed |
| Rollback | Rollback to a previous approved revision succeeds; rollback with a missing pin or in-flight operation is refused and changes nothing |
| Failure isolation | Restarting one runtime does not restart or interrupt another; Compose scoping is proven |
| Resource limits | CPU, memory, PID and log budgets are enforced; an over-budget request is refused |
| Logs and stats | Caps and `truncated` are enforced; a follow stream terminates; stale stats are labeled stale |
| Digest policy | A non-allow-listed reference, a tag without digest and a digest mismatch are refused |
| Secret protection | The sentinel test in §14.3 passes; cross-runtime file read is denied |
| RBAC and audit | Every operation is authorized server-side; denied roles are refused; audit rows carry no secret and correlate the operation |
| Evidence | Commands, exit codes, tool versions, artifacts and explicit skips are recorded; mocked behavior is never described as live |

## 17. Open decisions and dependency gates

These are **not** decided by the human approval of 2026-11-30. A dependent
implementation task must not start until the relevant item is resolved.

| # | Open decision | Blocks |
| --- | --- | --- |
| 1 | Exact socket path, group name, protocol encoding and version negotiation | Agent transport implementation |
| 2 | Agent privilege model (root versus non-root with Docker access) and supervision | Agent packaging |
| 3 | Role-to-permission mapping for the runtime permissions in §10 | Runtime API and UI authorization |
| 4 | Whether the API auto-reconciles drift or reports only | Reconciliation behavior |
| 5 | Capacity/admission policy and host resource accounting | Runtime create admission |
| 6 | Device passthrough policy for device-polling plugins | Any device-backed runtime |
| 7 | Log driver, retention and per-runtime log budget defaults | Logs and failure isolation |
| 8 | Secret configuration directory: tmpfs requirement | Secret delivery |
| 9 | Base images, digests, signature/provenance and SBOM tooling | ADR-0005 implementation |
| 10 | Agent image packaging and upgrade/rollback of the agent itself | Deployment packaging |
| 11 | Multi-host scope (explicitly deferred) | Future phases only |

## 18. Explicit non-goals

This contract does not authorize application code, migrations, agent binaries,
Docker operations, Compose files, secret access, production deployment,
historian writes, dependency upgrades, image pulls, PR creation or merge. It
records a decision-ready boundary for human review.

## 19. Bounded overlap during replacement (OE-006)

**Accepted design concern.** The blue/green replacement strategy creates a bounded period where both the old and new collector containers exist simultaneously. This is a deliberate trade-off to preserve the old collector's actual bytes and digest during failed replacement (PM-006, §6.4).

### 19.1 Overlap window

- **Duration:** The overlap window is bounded by the time required to create, start and verify the new container. In normal operation this is seconds; in failure cases it may extend until the failed attempt is cleaned.
- **Resource accounting:** During overlap, both containers consume their declared CPU, memory, PID and log budgets. The admission check (§9) excludes the runtime being replaced from the capacity count, so a replacement does not refuse itself due to its own overlap.
- **Duplicate-poll risk:** Both collectors may poll the same endpoints during overlap. This can cause:
  - Duplicate measurements in the historian (if both are writing).
  - Increased load on polled endpoints.
  - Conflicting observations if the endpoints have side effects.
- **Duplicate-write risk:** If both collectors are configured to write to the same historian or output, duplicate writes occur. The contract does not prevent this; it is a deployment configuration concern.

### 19.2 Mitigation and operational guidance

- **Bounded overlap is accepted:** The contract does not switch to stop-first replacement without explicit human architectural approval, because stop-first cannot preserve the old collector's bytes and digest during a failed new-container start.
- **Deployment configuration:** Operators should configure collectors to avoid duplicate writes during planned replacements, or accept the duplicate-write risk as part of the replacement strategy.
- **Monitoring:** Operators should monitor for duplicate measurements or increased endpoint load during replacement windows.
- **Failure cleanup:** On failed replacement, the agent cleans only the owned failed attempt (the new container), preserving the old container and its configuration. The overlap window ends when the failed attempt is removed.

### 19.3 Residual risk

- **Historian integrity:** Duplicate writes during overlap are not prevented by the contract. Historian deduplication or idempotent writes are deployment concerns outside this contract's scope.
- **Endpoint load:** Duplicate polling during overlap may increase load on polled endpoints. Operators should ensure endpoints can tolerate brief duplicate requests.
- **Resource contention:** Both containers consume resources during overlap. The admission check ensures the host has capacity for the overlap, but operators should monitor for resource contention.

**This section documents the accepted design concern. It does not authorize a change to stop-first replacement, which requires explicit human architectural approval.**

## References

- [`IDENTITY.md`](../../IDENTITY.md)
- [`docs/ARCHITECTURE.md`](../ARCHITECTURE.md)
- [`docs/adr/0001-official-telegraf-and-version-pinning.md`](../adr/0001-official-telegraf-and-version-pinning.md)
- [`docs/adr/0003-secret-store-integration.md`](../adr/0003-secret-store-integration.md)
- [`docs/adr/0004-host-agent-privilege-boundary.md`](../adr/0004-host-agent-privilege-boundary.md)
- [`docs/adr/0005-initial-production-packaging.md`](../adr/0005-initial-production-packaging.md)
- [`docs/contracts/pipeline.md`](pipeline.md)
- [`docs/SECRET_STORE.md`](../SECRET_STORE.md)
- [`docs/decisions/phase-5-architecture-gate.md`](../decisions/phase-5-architecture-gate.md)

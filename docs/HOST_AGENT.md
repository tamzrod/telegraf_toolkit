# Restricted host agent

Status: **Implemented for the control skeleton (P5-003) and the Docker executor
(P5-004).** The runtime service and API wiring arrive in P5-005. This document
records the transport decisions that the runtime contract left open as bounded
implementation details, so the choices are reviewable rather than implicit.

Authority: [`docs/contracts/runtime.md`](contracts/runtime.md) §11–§13,
[`docs/adr/0004-host-agent-privilege-boundary.md`](adr/0004-host-agent-privilege-boundary.md)
(Accepted, Option B), and the consolidated human authorization of 2026-11-30
([`docs/decisions/phase-5-full-execution.md`](decisions/phase-5-full-execution.md)).

## What the agent is

The agent is the **only** component with container control. The Go API owns
metadata, authorization, desired state and audit, and reaches the agent only
through the restricted socket. The browser never reaches the agent. The agent
never receives a Toolkit user session or a metadata-store credential.

## Transport decisions (contract §17 item 1)

| Item | Decision | Rationale |
| --- | --- | --- |
| Transport | Filesystem Unix domain socket, never TCP, never an abstract-namespace socket | Contract §11. `NewServer` refuses any network other than `unix`, and refuses a path starting with `@`. |
| Default socket path | `/run/telegraf-toolkit/agent.sock` | Fixed at installation by configuration; `/run` is tmpfs on the target host, so the socket is not persisted. Not settable through the API. |
| Socket directory mode | `0750`; tightened from a looser mode when the agent owns it, refused otherwise | A world-accessible directory would expose the socket. |
| Socket mode | `0660`, owned by the agent service account and a dedicated group | Group-writable only for the approved group; never world-readable or world-writable. A pre-existing socket with another mode or another owner is refused, not taken over. |
| Dedicated group | `telegraf-toolkit` (installation-supplied via `--socket-gid`) | Contract §11. |
| Peer authentication | `SO_PEERCRED`; the agent compares the kernel-reported uid **and** gid with the approved API service account and group | A client-supplied identity is never trusted. A mismatch is refused and audited. Non-Linux builds refuse to serve. |
| Protocol encoding | One JSON object per frame, versioned (`version: "1"`) | Simple, inspectable and bounded. No generic RPC surface. |
| Framing | 4-byte big-endian length prefix, then the JSON body | The length is checked against the cap before the body is read, so an oversized frame cannot allocate unbounded memory. |
| Frame bounds | request ≤ 2 MiB, response ≤ 4 MiB | A rendered Telegraf TOML is small; a bounded log tail needs more room than a request. |
| Version negotiation | Exact match on `"1"`; any other value is refused with `unknown-version` before dispatch | No downgrade path, no partial support. |
| Timeouts | 10 s read, 10 s write, per connection | An idle or slow peer is closed rather than held open. |
| Concurrency | At most 16 concurrent connections; a saturated agent refuses rather than queueing without bound | Keeps one runtime's problem from consuming the agent. |
| Audit | Append-only JSON lines, `0600`, bounded at 4 MiB with one rotation | Every allowed, denied and failed operation is recorded, including a peer-credential mismatch. |

## Operation allow-list

Only the operations in runtime contract §12 are accepted. Any other operation
name is refused with `operation-not-allowed`, audited, and never forwarded to an
executor. The test suite asserts this for every explicit denial in §13
(`exec`, `attach`, `shell`, raw Docker requests, image pull/tag/push/prune,
network/volume creation, privileged or host-namespace modes, Swarm/Kubernetes,
`compose up`, plugin install, daemon reconfiguration, environment or filesystem
reads).

## What the agent validates itself

The agent does not trust the API to have validated a payload:

- the delivered configuration digest must equal the digest of the delivered
  bytes (`digest-mismatch` otherwise);
- the image reference must be digest-pinned (`image-not-allowed` otherwise);
- the resource budget, restart policy and log budget must be present and valid
  (`budget-exceeded` / `invalid-request` otherwise);
- a mutating operation must carry a positive desired generation;
- log requests are clamped to the agent's caps before any data is read;
- a stop grace period must be between 0 and 120 seconds.

## What the agent never does

It does not compile configuration, resolve a mapping pin, fetch a schema, read
the metadata store, accept a caller-supplied identity, log configuration bytes
or secret values, or serve a TCP listener. Those refusals are structural: the
protocol has no field that could carry them.

## Executors

| Executor | Use |
| --- | --- |
| `UnavailableExecutor` | Agent build without container control. Refuses every container operation with `unavailable`; the agent can still authenticate peers and enforce the allow-list. |
| `FakeExecutor` | Protocol-only agent build and tests. Records calls, never touches a container, and reports `executor: "fake"` in capabilities so a fake can never be mistaken for a live one. |
| `DockerExecutor` | The only component with Docker access (P5-004). See below. |

## Docker executor (P5-004)

`NewDockerExecutor` validates its configuration before the agent listens:

- the image allow-list must parse and every entry must be a digest-pinned
  `docker.io/library/telegraf` reference at version `1.40.1`;
- the configuration root must be on a tmpfs (a disk-backed root is refused, so a
  rendered configuration carrying a secret is never written to disk);
- the network mode must not be `host` or `container`.

The Docker client is a small HTTP client over the Docker socket. It has no
generic request method and exposes only image inspect, container
create/start/stop/restart/remove/inspect/list, logs and stats, so an
allow-listed operation cannot be widened into a raw Docker proxy.

### Ownership

Every created container carries
`io.telegraf-toolkit.managed=true`, `runtime-id`, `agent-id`, `generation` and
`config-digest`. Every lookup filters on `runtime-id`, and every mutation
re-checks the managed label and the runtime id. A container without the labels
is never adopted, started, stopped, replaced or removed: `Inspect` reports it as
`unknown` and unmanaged, and mutations answer `not-found`. A container with the
managed label but a different runtime id is likewise not "the" container.

### Isolation of a collector container

| Constraint | Value |
| --- | --- |
| User | the image's unprivileged `telegraf` account (999:999 by default, `--runtime-user`) |
| Root filesystem | read-only |
| Capabilities | all dropped, none added |
| Privilege escalation | `no-new-privileges:true` |
| Devices, extra mounts, links, port bindings, host namespaces | none; the request type has no field for them |
| Host mounts | exactly one: the rendered configuration, `:ro` |
| Writable paths | a bounded tmpfs at `/tmp` only |
| Environment | none added; a credential in the environment would be visible through `docker inspect` |
| Network | the installation's fixed mode (`bridge` by default) |
| Logs | `local` driver with `max-size` and `max-file` |
| Limits | memory, memory reservation, nano CPUs, pids limit, open-file ulimit |

### Images

The allow-list lives in `testing/runtime/image-allowlist.json` for the synthetic
acceptance and is installed to `/etc/telegraf-toolkit/image-allowlist.json`
(P5-010). Each entry records the reference, name, digest, version, platform,
provenance source and record date. The executor refuses, in order:

1. a reference that is not digest-pinned (`image-not-allowed`);
2. a reference not on the allow-list (`image-not-allowed`);
3. an approved reference that is not present locally (`image-not-allowed`; the
   agent never pulls);
4. a local image whose `RepoDigests` do not contain the approved digest
   (`digest-mismatch`).

The recorded baseline is
`docker.io/library/telegraf@sha256:e91237482edcb054c81571923c6b7cf64f06ed6087a2f9cf0bd3bc2cd8c0ed61`
for 1.40.1 on linux/amd64, cross-checked against a local pull and
`docker manifest inspect`. A test asserts the file still matches the local
image, so a stale or invented digest fails the suite.

### Create, replace and rollback

`create` writes the configuration to `<config-root>/<runtime>/telegraf.conf`
(directory `0700`, file `0400`, owned by the runtime account), creates the
container named `telegraf-toolkit-<runtime>-g<generation>`, starts it, and waits
for it to be running with the desired configuration digest and image digest and
to stay running for a settle window. A duplicate create delivery with the same
generation and digest returns the existing observation instead of a second
container; a different digest is a `conflict`.

`replace` follows blue/green: it creates and proves generation *n+1* before it
stops and removes generation *n*. If the new container exits, fails to converge,
or reports a different digest, the new container is removed and the previous one
is left untouched and running. A request whose generation is older than the
container's generation is refused with `stale-generation`.

`remove` refuses a running container (`not-stopped`), then removes the container
and best-effort zeroizes and deletes the rendered configuration. Zeroization is
best-effort on tmpfs, not a guarantee.

### Logs and stats

`logs` reads at most the requested tail, clamps the tail and byte budget to the
agent caps, demultiplexes the Docker log stream, redacts the exact secret values
resolved for that runtime plus protected references, and marks a capped response
`truncated`. A follow stream is bounded by `follow_seconds`. `stats` returns one
non-streaming sample (CPU nanoseconds, memory, pids, network and block I/O) and
labels a sample older than 30 seconds as `stale`.

## Running it

```text
hostagent \
  --socket /run/telegraf-toolkit/agent.sock \
  --agent-id agent-1 \
  --allowed-uid 995 --allowed-gid 994 \
  --socket-gid 993 \
  --audit-file /var/log/telegraf-toolkit/agent-audit.log \
  --executor unavailable
```

`--allowed-uid` and `--allowed-gid` are mandatory: there is no default identity
that would grant access.

For the Docker executor add:

```text
  --executor docker \
  --docker-socket /var/run/docker.sock \
  --image-allowlist /etc/telegraf-toolkit/image-allowlist.json \
  --config-root /run/telegraf-toolkit/runtimes \
  --network bridge \
  --runtime-user 999:999
```

## Verification

Protocol and allow-list (P5-003), `go test ./internal/hostagent/`: TCP refusal,
abstract-namespace refusal, unset peer identity refusal, socket and directory
modes, wrong-mode socket refusal, non-socket path refusal, unapproved peer
refusal with audit, approved peer health/capabilities/create dispatch, unknown
protocol version, oversized frame without body read, every §13 denial with
audit, mutating operation without a generation, configuration digest mismatch,
unpinned image, over-budget request, log request clamping, read timeout, socket
removal on clean shutdown, audit file containing neither secret values nor
configuration bytes, and the unavailable executor refusing every operation.

Docker executor (P5-004), `TELEGRAF_TOOLKIT_DOCKER_TESTS=1 go test
./internal/hostagent/` on a disposable isolated synthetic host: full lifecycle
(create, inspect constraints, logs showing `Starting Telegraf 1.40.1`, stats,
refusal to remove a running runtime, stop, start, restart, remove, unknown
afterwards); unmanaged container never adopted, started, stopped, restarted or
removed; tag, unapproved digest and unapproved repository refused; forged digest
refused; broken replacement leaves the old container running and the successful
replacement removes it; stale generation refused; log tail and byte caps with
`truncated`; allow-list digest matching the local image; per-runtime secret
redaction and forgetting.

Additional non-Docker tests: allow-list validation (tag, repository, version,
digest mismatch, missing provenance, empty set), non-tmpfs configuration root
refused, `host`/`container` network refused, unapproved digest refused.

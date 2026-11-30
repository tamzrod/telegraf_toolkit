# Restricted host agent

Status: **Implemented for the control skeleton (P5-003).** The Docker executor
arrives in P5-004. This document records the transport decisions that the
runtime contract left open as bounded implementation details, so the choices are
reviewable rather than implicit.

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
| `UnavailableExecutor` | Default until P5-004. Refuses every container operation with `unavailable`; the agent can still authenticate peers and enforce the allow-list. |
| `FakeExecutor` | Protocol-only agent build and tests. Records calls, never touches a container, and reports `executor: "fake"` in capabilities so a fake can never be mistaken for a live one. |
| Docker executor | P5-004. |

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

## Verification (P5-003)

`go test ./internal/hostagent/` covers: TCP refusal, abstract-namespace refusal,
unset peer identity refusal, socket and directory modes, wrong-mode socket
refusal, non-socket path refusal, unapproved peer refusal with audit, approved
peer health/capabilities/create dispatch, unknown protocol version, oversized
frame without body read, every §13 denial with audit, mutating operation without
a generation, configuration digest mismatch, unpinned image, over-budget
request, log request clamping, read timeout, socket removal on clean shutdown,
audit file containing neither secret values nor configuration bytes, and the
unavailable executor refusing every operation.

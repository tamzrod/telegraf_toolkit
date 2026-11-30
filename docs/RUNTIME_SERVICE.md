# Runtime service

Status: **Implemented (P5-005).** The HTTP API is P5-008 and the UI is P5-009.

Authority: [`docs/contracts/runtime.md`](contracts/runtime.md) §4–§7,
[`docs/adr/0004-host-agent-privilege-boundary.md`](adr/0004-host-agent-privilege-boundary.md)
(Accepted, Option B), and the consolidated human authorization of 2026-11-30.

The service is `backend/internal/runtimeservice`. It is the only component that
turns an approved revision into a desired state and asks the agent to act. It
never talks to Docker, never compiles a mapping into a runtime, and never holds a
secret value: it passes credential *references*, and the value is resolved later
by P5-006.

## Deploy pipeline

1. **Resolve the revision.** Only an `approved` pipeline revision is accepted.
   The resolver renders the exact configuration bytes and verifies every mapping
   pin it cites: the mapping profile revision must exist, be approved, match the
   cited content hash, and its canonical schema revision must exist. A missing
   pin is `pins-missing`; a changed pin is `pin-mismatch`. Nothing is written.
2. **Idempotency.** The operation record for `(actor, runtime, key)` is read
   first. A recorded key with the same request fingerprint is replayed with no
   second side effect; a recorded key with different inputs is `conflict`.
3. **Fence and record.** The new generation is `current + 1`. The desired state,
   its pins and the operation record commit in one transaction, with a
   compare-and-swap on the generation the caller read. A second mutating
   operation while one is in flight is refused.
4. **Dispatch once.** The agent receives the rendered bytes, their digest, the
   platform budget, restart policy, log budget and the secret plan.
5. **Record the outcome.** A converged observation is stored and the operation
   becomes `succeeded`. A refusal is `failed` with the agent's code. An agent
   that does not answer is `unknown`, never success.

## Rollback

Rollback is an explicit deploy of an earlier approved revision as a new
generation. The executor is blue/green, so the previous container keeps running
until the earlier revision is proven converged; a failed rollback leaves the
current container untouched and the difference is visible as drift.

## Reconciliation is report-only

`Reconcile` inspects every runtime and reports, per runtime, whether it is
converged, drifted or unknown. It never deploys, restarts or removes anything.
Drift requires an operator decision, which is the bounded default adopted on
2026-11-30.

## Recovery

`Recover` runs at start-up. An operation that was dispatched when the process
stopped may or may not have taken effect, so it becomes `unknown`. An operation
that was accepted but never dispatched becomes `cancelled`. Nothing is
re-executed: the operator inspects the runtime and decides.

## Lifecycle operations

Start, stop, restart and remove are recorded as operations with their own
idempotency key, dispatched once and audited. They do not change desired state,
so a runtime removed by an operator keeps its desired record for audit; a later
deploy is a new generation.

## Protected credential delivery (P5-006)

A pipeline revision stores `@{toolkit:<ref>}` references only. At deploy time:

1. The service extracts every reference the approved revision cites and requires
   the requested secret plan to name exactly that set. A cited reference with no
   value is `secret-unresolved` (never a marker or a blank), and a value the
   revision does not cite is `secret-plan-mismatch`. Both are refused before any
   write, so a runtime cannot bind another runtime's credential through a
   revision that does not use it.
2. Each reference is resolved through the Phase 3 envelope store
   (`secretstore.Store`). Any failure fails the whole plan: there is no partial
   resolution and no anonymous fallback.
3. Values are substituted into the rendered bytes in memory. The recorded
   `config_digest` identifies the *bound* configuration, so a rotation is a new
   generation by construction.
4. The agent receives the bound bytes and the value map, which it uses only to
   redact log lines; it writes the bytes to the per-runtime `0700` directory and
   `0400` file and mounts that file read-only.

Revocation deletes the stored envelope, which makes the reference unresolvable.
Every runtime whose plan uses it is `secret-stale`: the next deploy, rollback or
restart is refused until the reference is re-resolved or the plan is updated.
Rotation stores a new envelope and deploys as a new generation; there is no hot
reload.

Nothing outside the process memory and the runtime's own file ever holds a
value. The tests assert the metadata database, operation records, audit rows,
read models and the agent's audit log are free of a planted sentinel, and the
Docker acceptance asserts each container mounts only its own configuration file
while the two runtimes' directories are `0700` with `0400` files.

## Monitoring bounds and isolation (P5-007)

Logs are bounded by lines, bytes and — for a follow stream — duration. The
caller's `since` is passed to the daemon so filtering happens before the cap.
Whichever bound stops the response sets `truncated`; the agent never silently
cuts. A follow stream runs under a context deadline (`DefaultFollowSeconds`,
hard maximum `MaxFollowSeconds`), so the daemon's stream is cancelled when the
bound is reached rather than left open.

`stats` returns exactly one on-demand sample with the daemon's own read time.
`stale` is set when the sample is older than 30 seconds, so a stale sample is
labelled rather than presented as current.

A runtime whose log volume has grown past the budget recorded in its labels is
reported `failed` with `log-budget-exceeded`: disk exhaustion is a failure, not
an accepted state.

Admission runs before any container is created. The agent reads the host's CPU
count and memory from `/info`, sums what its other running managed runtimes
reserve (from their own `HostConfig`, excluding the runtime being replaced), and
refuses a request that would exceed the host CPU count or
`CapacityFraction` (default 0.9) of host memory with `budget-exceeded`. The
request is refused, never silently overcommitted.

Isolation is structural: the create body has no field for a device, a device
request or a host namespace, so passthrough cannot be expressed without a code
change and a separate human authorization. Containers run non-privileged, with
all capabilities dropped, `no-new-privileges`, a read-only root filesystem and
exactly one read-only configuration bind.

## Runtime API and RBAC (P5-008)

`internal/runtimeapi` exposes the lifecycle surface over HTTP. It is mounted only
when the API process is given a token file, a host-agent socket and a
human-reviewed runtime policy file; without all three, no runtime route exists
and a request answers 404. Authentication is a bearer token resolved to a
principal; authorization is one exact permission per route, checked on the
server.

| Route | Method | Permission |
| --- | --- | --- |
| `/api/v1/runtimes` | GET | `runtime.read` |
| `/api/v1/runtimes` | POST (create) | `runtime.deploy` |
| `/api/v1/runtimes/{id}` | GET | `runtime.read` |
| `/api/v1/runtimes/{id}` | DELETE | `runtime.remove` |
| `/api/v1/runtimes/{id}/deploy` | POST | `runtime.deploy` |
| `/api/v1/runtimes/{id}/rollback` | POST | `runtime.deploy` |
| `/api/v1/runtimes/{id}/{start,stop,restart}` | POST | `runtime.control` |
| `/api/v1/runtimes/{id}/logs` | GET | `runtime.logs` |
| `/api/v1/runtimes/{id}/stats` | GET | `runtime.logs` |
| `/api/v1/runtimes/{id}/audit` | GET | `audit.read` |

A deployment or rollback that names credential references additionally requires
`runtime.secret.bind`, which only the administrator role holds. A request that
binds a plan without it is refused before any reference is resolved.

Scope is the installation's own agent. A runtime recorded for another agent is
answered `runtime-not-found`, identical to a runtime that does not exist, so a
caller cannot probe outside its scope; the list route omits such runtimes.
`POST /api/v1/runtimes/{id}/deploy` on an unknown id is a 404 and never creates a
runtime, so the only way to create one is the collection route.

Every mutating route requires an `Idempotency-Key` header. A replay of the same
key by the same principal returns the original operation and performs no second
side effect; the same key with different inputs is a 409. Because a create mints
its runtime id on the server, the replay of a create is recognised by the key
alone and returns the runtime the first attempt created. A mutating request
carries `expected_generation`, so a caller working from stale state is refused
rather than overwriting a newer deployment.

Read models never carry rendered configuration or a credential value. An agent
error is answered with a stable code and a fixed message, never the agent's own
text, an internal error string or a host path. Every refusal is recorded in the
runtime audit trail with the actor, the permission and the error code, so a
refused attempt is as visible as a completed one.

## What the service deliberately does not do

- It does not choose an image: the image and the budgets are installation
  policy, not request input.
- It does not pull, build or push an image.
- It does not read or write a historian.
- It does not repair drift.
- It does not store rendered configuration or secret values in the metadata
  database. A test asserts the database file contains neither.

## Verification

`go test ./internal/runtimeservice/` runs the service against the real metadata
store and a real agent server over a real Unix domain socket (the executor inside
the agent is the protocol fake, which never claims a container). It covers:
create and observation recording, one side effect for a duplicate delivery, a
reused key with different inputs, an in-flight second mutation, stale
generation, missing pins, pin mismatch, unapproved revision, a failed
replacement preserving the observed revision followed by a successful explicit
rollback, an unreachable agent producing an `unknown` outcome, recovery marking
in-flight work unknown without re-execution, report-only reconciliation,
independent runtimes, lifecycle operations with audit correlation, bounded logs
and stats pass-through, and absence of rendered configuration in the metadata
database.

`go test ./internal/runtimeapi/` drives the real HTTP surface against a real
metadata store and a real agent server over a real Unix domain socket. It proves
that every route refuses an anonymous request without reaching the agent, that
each role is refused exactly the permissions it lacks and that each refusal is
audited, that a secret plan needs `runtime.secret.bind` and is never resolved
without it, that a runtime belonging to another agent is indistinguishable from
one that does not exist, that a create replay returns the original operation with
one side effect, that a mutation without an idempotency key is refused, that log
bounds are clamped and an out-of-range bound is refused, that an agent error is
sanitized, and that a deploy to an unknown id does not create a runtime.

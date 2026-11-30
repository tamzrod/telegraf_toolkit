# ADR-0004: Host-Agent Privilege Boundary and Control Interface

- **Status:** **Accepted — Option B (separate restricted host agent) on 2026-11-30.** Restricted Unix domain socket transport approved. Single-host scope.
- **Date:** 2026-10-20 (proposed); accepted 2026-11-30.
- **Scope:** How the Toolkit backend performs privileged host/runtime operations (Telegraf container lifecycle, config deployment) without exposing Docker control to the browser or the public API.
- **Deciders:** Human architecture owner (accepted 2026-11-30).

## Context

[`IDENTITY.md`](../../IDENTITY.md) requires managing many independent Telegraf runtimes (one container per runtime by default) via single-host Docker Compose, while explicitly forbidding browser access to the Docker daemon. [`docs/ARCHITECTURE.md`](../ARCHITECTURE.md) states that Docker operations belong in a separately authorized management service or restricted host agent, and that remote process control must not be assumed universally available.

This ADR defines the **privilege boundary** and a **control interface shape**; it does not select a concrete agent protocol or implementation.

## Constraints

- The browser must never receive Docker socket/daemon control.
- The management API must not expose unrestricted Docker access.
- Privileged operations (deploy, restart, rollback) must be authorized and audited server-side.
- One runtime equals one container by default; independent lifecycles; a failure must not require restarting unrelated runtimes.
- Runtime images must be pinned to exact versions; production images to verified digests (see [ADR-0001](0001-official-telegraf-and-version-pinning.md)).
- Must work on a single host with Docker Compose; no Kubernetes/Swarm requirement.
- Config containing secrets must be delivered to runtimes through a protected mechanism, never world-readable Compose/TOML.

## Considered options

| Option | Summary | Trade-offs |
| --- | --- | --- |
| A. Backend holds restricted Docker API access | Backend talks to a scoped Docker endpoint | Simplest on single host; must tightly scope and isolate credentials/permissions |
| B. Separate restricted host agent | A minimal local agent exposes a narrow, authorized operation set | Clean privilege boundary; extra component to build, secure and pin |
| C. Compose file generation only | Toolkit writes Compose/config; external process applies it | Strong isolation; weak interactive lifecycle control and status feedback |
| D. Full Docker socket passthrough to backend | Backend mounts the Docker socket directly | Maximum capability; largest blast radius if the backend is compromised |

## Trade-offs

- Option A is pragmatic for the single-host foundation but must not degrade into Option D; the Docker surface must be scoped and isolated from the public API path.
- Option B gives the best least-privilege boundary and a natural path to multi-host management later, at the cost of an additional component.
- Option C is the safest but sacrifices the interactive runtime management the product requires.

## Security implications

- Least privilege: the control path must expose only the operations required (create/start/stop/restart/inspect/logs), not arbitrary Docker or host commands.
- Authorization and audit are enforced in the backend, not the UI.
- Secret injection into runtime configs must use restricted delivery.
- The privileged control component must be unreachable from the browser and, where possible, from the general network.
- No privileged container mode or host filesystem access beyond what a runtime strictly needs.

## Validation criteria

- A test proves the browser/API cannot reach Docker directly and that only authorized, audited operations are possible.
- A failure-isolation test proves restarting one runtime does not restart unrelated runtimes.
- A secret-injection test proves runtime config secrets are delivered through the protected mechanism and are absent from logs and Git.
- The control interface is documented with an explicit operation allow-list.

## Recommendation (2026-10-20 — superseded by the accepted decision below)

**Proposed, not accepted.** Recommend Option B (a separate restricted host agent with a narrow, authorized operation set) as the target boundary, with Option A permitted only as a strictly scoped interim on the single-host foundation and Option D explicitly rejected. The concrete agent protocol is intentionally left unresolved. **Human acceptance is required** before implementation.

## Decision (accepted 2026-11-30)

**Option B is accepted: a separate restricted host agent.**

Accepted scope:

- A single host agent is the **only** component with Docker access. The Go API
  and the browser never receive Docker control. Option A is not accepted, even
  as an interim. Option D is rejected. Option C (Compose generation only) is not
  selected.
- The API-to-agent transport is a **restricted Unix domain socket** with peer
  authentication, not a network service and not a Docker proxy.
- The boundary is single-host. Multi-host management is deferred and is not
  authorized.
- The concrete operation allow-list, socket permissions, peer authentication,
  desired/observed state, idempotency, recovery, rollback, resource limits,
  secret delivery and denial rules are specified as a **decision-ready
  contract** in [`docs/contracts/runtime.md`](../contracts/runtime.md). That
  contract is not implemented and requires human review before a dependent
  implementation task starts.

Consequences:

- The Toolkit gains a second privileged component that must be built, packaged,
  pinned, supervised, upgraded and audited. Its compromise is
  host-compromise-equivalent and is modeled as such.
- The API gains no Docker dependency. The browser path is unchanged.
- Runtime operations can be denied, audited and bounded independently of the
  API process.

Accepted selections are recorded in
[`docs/decisions/phase-5-architecture-gate.md`](../decisions/phase-5-architecture-gate.md).
The original option analysis and recommendation above are preserved as history.

## Decisions requiring human acceptance

Status as of 2026-11-30:

- **Resolved:** the accepted boundary is **B (separate restricted host agent)**.
- **Resolved:** the transport is a restricted Unix domain socket.
- **Open:** the concrete operation allow-list and protocol details. A
  decision-ready allow-list is proposed in
  [`docs/contracts/runtime.md`](../contracts/runtime.md) §12 and requires human
  confirmation; the agent's privilege model, socket path/group and protocol
  encoding remain open (contract §17).
- **Open:** whether multi-host management is in scope for a later phase. It is
  deferred and not authorized.

## References

- [`docs/contracts/runtime.md`](../contracts/runtime.md) — runtime and host-agent contract (decision-ready)
- [`docs/decisions/phase-5-architecture-gate.md`](../decisions/phase-5-architecture-gate.md) — accepted decision record
- [`docs/contracts/README.md`](../contracts/README.md) — runtime revision contract and ADR-C candidate
- [`docs/ARCHITECTURE.md`](../ARCHITECTURE.md) — containerized runtime isolation and orchestration
- [`IDENTITY.md`](../../IDENTITY.md) — no browser Docker control
- [ADR-0001](0001-official-telegraf-and-version-pinning.md) — pinned runtime versions

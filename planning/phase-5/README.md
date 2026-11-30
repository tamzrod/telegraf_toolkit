# Phase 5 — Proposed microtask plan (NOT AUTHORIZED)

> **Proposal only.** Nothing in this file is promoted, authorized or executable.
> Operation CWAL executes only files in `workflow/active_work/`. An agent must
> not create, promote or start any task listed here. Human promotion, a
> designated work branch and acceptance of
> [`docs/contracts/runtime.md`](../../docs/contracts/runtime.md) are required
> first.

Context: [`docs/decisions/phase-5-architecture-gate.md`](../../docs/decisions/phase-5-architecture-gate.md)
records the accepted ADR-0004 Option B, ADR-0005 Option B and restricted Unix
domain socket transport. [`docs/contracts/runtime.md`](../../docs/contracts/runtime.md)
is the decision-ready contract. This plan proposes how Phase 5 could be built
without implementing it.

## Proposed sequence

| Order | Task | Outcome | Depends on |
| --- | --- | --- | --- |
| 1 | P5-002 runtime metadata model | Persisted runtime identity, desired state, generations and operation records in the ADR-0002 store | Contract accepted; no open decision |
| 2 | P5-003 agent control skeleton | Versioned UDS protocol, `SO_PEERCRED` peer authentication, socket permissions and allow-list refusal, with a fake executor and no Docker | Open decision 1 |
| 3 | P5-004 agent Docker executor | Allow-listed create/replace/start/stop/restart/remove/inspect against isolated synthetic containers | P5-003; open decision 2 |
| 4 | P5-005 reconciliation and recovery | Observation, convergence, drift report, idempotency, fencing, concurrency, restart/reboot recovery | P5-004; open decision 4 |
| 5 | P5-006 protected secret delivery | Server-side resolution, UDS delivery, `0400` per-runtime file, revocation and leakage tests | P5-004; open decision 8 |
| 6 | P5-007 logs, stats, limits and isolation | Bounded logs/stats, resource budgets, admission refusal and failure-isolation proof | P5-004; open decisions 5, 6, 7 |
| 7 | P5-008 runtime API and RBAC | Server-authorized runtime HTTP API, audit correlation and denial tests | P5-002, P5-005; open decision 3 |
| 8 | P5-009 runtime manager UI | Honest runtime list, status, logs, revision pins and explicit deploy/rollback confirmation | P5-008 |
| 9 | P5-010 integrated synthetic acceptance | End-to-end synthetic acceptance, evidence record and Phase 5 handoff | P5-002 through P5-009 |

Each task should follow `planning/microtask/TEMPLATE.md` when promoted, name its
exact allowed paths, and stop on an unresolved decision rather than guessing.

## P5-002 — Runtime metadata model

- **Intent:** Persist runtime identity, desired state, `desired_generation`,
  operation records and mapping pins in the ADR-0002 metadata store.
- **Starting state:** ADR-0002/0003 implemented; no runtime tables; runtime
  contract proposed.
- **Required result:** versioned migration, transactional generation
  increment, operation/idempotency uniqueness constraints, and tests that a
  stale generation cannot be written.
- **Non-goals:** Docker, agent, UI, deployment.
- **Acceptance:** migration and restart durability tests; idempotency-key
  conflict test; no secret value stored.
- **Stop:** any schema choice that contradicts the runtime contract.

## P5-003 — Agent control skeleton

- **Intent:** A minimal agent that speaks the versioned UDS protocol,
  authenticates the API peer with `SO_PEERCRED`, enforces socket mode and
  refuses every operation outside the allow-list.
- **Starting state:** P5-002 metadata; contract §11-§13.
- **Required result:** socket lifecycle, peer-credential rejection tests, TCP
  refusal, oversized/unknown-version frame refusal, allow-list denial audit,
  fake executor for protocol tests.
- **Non-goals:** Docker calls, container creation, secret delivery.
- **Acceptance:** different UID/GID refused; wrong mode refused; every §13
  denial tested; no real container started.
- **Stop:** socket path/group/protocol unresolved (open decision 1).

## P5-004 — Agent Docker executor

- **Intent:** Implement the allow-listed operations against Docker with
  Toolkit ownership labels and digest checks.
- **Starting state:** P5-003 skeleton; official Telegraf 1.40.1 image pinned by
  digest in an installation allow-list.
- **Required result:** create/replace/start/stop/restart/remove/inspect;
  bounded logs/stats; unmanaged containers untouched; digest mismatch refused;
  no privileged mode, host namespace, arbitrary mount or image pull.
- **Non-goals:** UI, RBAC surface, production host.
- **Acceptance:** isolated synthetic container lifecycle; digest refusal;
  unmanaged container untouched; no secret in `docker inspect`.
- **Stop:** agent privilege model unresolved (open decision 2).

## P5-005 — Reconciliation and recovery

- **Intent:** Make desired/observed state, idempotency, fencing, concurrency
  and recovery real and testable.
- **Starting state:** P5-004 executor; contract §5-§6.
- **Required result:** observation publication, convergence rule, drift report,
  duplicate-delivery safety, stale-generation refusal, one mutation per
  runtime, API/agent restart and host reboot reconciliation, managed-orphan
  adoption or cleanup.
- **Non-goals:** automatic drift repair unless separately approved.
- **Acceptance:** restart/reboot tests; duplicate replay has one side effect;
  stale generation refused; unknown never reported as success.
- **Stop:** report-only versus auto-reconcile unresolved (open decision 4).

## P5-006 — Protected secret delivery

- **Intent:** Deliver resolved runtime secrets over the authenticated UDS into
  a `0400` per-runtime file, and implement revocation.
- **Starting state:** ADR-0003 secret store; P5-004 executor; contract §14.
- **Required result:** server-side resolution under `runtime.secret.bind`,
  no secret in metadata/audit/logs/response/Compose/env, per-runtime `0700`
  directory, revocation to `secret-stale`, refusal without anonymous fallback.
- **Non-goals:** hot reload, master-key rotation UI, production credentials.
- **Acceptance:** sentinel leakage test across API, agent, audit, operation,
  logs, `docker inspect`, Compose and exports; cross-runtime read denied.
- **Stop:** tmpfs decision unresolved (open decision 8) or any secret exposure.

## P5-007 — Logs, stats, limits and isolation

- **Intent:** Bounded observability and enforced resource budgets with proven
  failure isolation.
- **Starting state:** P5-004 executor; contract §8-§9.
- **Required result:** tail caps with `truncated`, follow termination, stale
  stats labeling, CPU/memory/PID/log enforcement, admission refusal,
  restart-one-runtime isolation test.
- **Non-goals:** long-term metrics storage, alerting, dashboards.
- **Acceptance:** cap enforcement, budget enforcement, isolation test.
- **Stop:** capacity, device or log-driver decisions unresolved.

## P5-008 — Runtime API and RBAC

- **Intent:** Expose authorized runtime operations over the Go API with audit.
- **Starting state:** P5-002/P5-005; existing authz package; contract §10.
- **Required result:** runtime permissions, server-side denial, operation and
  audit correlation, idempotent HTTP semantics, sanitized errors.
- **Non-goals:** UI, deployment to production.
- **Acceptance:** role denial tests, audit completeness, no secret in response.
- **Stop:** role mapping unresolved (open decision 3).

## P5-009 — Runtime manager UI

- **Intent:** Show real runtime state and perform explicit deploy/rollback.
- **Starting state:** P5-008 API.
- **Required result:** runtime list, desired/observed state, drift and
  `unknown` shown honestly, bounded logs/stats, revision and mapping-pin
  display, confirmation for deploy/rollback, visible permission states.
- **Non-goals:** mock data presented as live, implicit deploy, bulk actions.
- **Acceptance:** UI tests for honest states and confirmation; no claim beyond
  observed state.
- **Stop:** API contract missing or ambiguous.

## P5-010 — Integrated synthetic acceptance

- **Intent:** Prove the Phase 5 exit criteria on an isolated synthetic host.
- **Starting state:** P5-002 through P5-009.
- **Required result:** deploy/restart/rollback, failure isolation, secret
  protection, digest refusal, recovery and bounded observability verified with
  recorded commands and evidence.
- **Non-goals:** production, historian writes, multi-host.
- **Acceptance:** the acceptance matrix in contract §16 passes; limitations
  recorded; no count-only or mock result described as live verification.
- **Stop:** required verification unavailable, or a production privilege is
  needed.

## Non-authorization statement

This plan does not authorize implementation, Docker operations, production
access, credential access, historian writes, dependency changes, PR creation or
merge. Only a human may promote a task, designate its branch and accept the
contract it depends on.

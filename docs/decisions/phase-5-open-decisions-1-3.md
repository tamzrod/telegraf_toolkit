# Phase 5 — Open Decisions 1–3: Accepted

**Status:** Accepted by human on 2026-12-07  
**Scope:** Resolves open decisions 1, 2 and 3 from [`docs/contracts/runtime.md`](../contracts/runtime.md) §17.  
**Authority:** Human decision. No implementation is authorized by this record.

---

## Decision 1 — Socket path, group name, protocol encoding and version negotiation

**Resolved.**

| Sub-decision | Accepted choice |
|---|---|
| Socket path | Configurable at installation from human-reviewed configuration; default `/run/telegraf-toolkit/agent.sock` |
| Group name | Configurable at installation; default `telegraf-toolkit-api` |
| Protocol encoding | Length-prefixed JSON frames |
| Version negotiation | Version field in every frame; agent refuses unknown version |
| Frame size limit | 16 MiB |

**Rationale:** Simplicity wins for a narrow operation set. JSON is debuggable, stdlib-supported in Go, and the payload is small. Configurable path/group matches the contract's "fixed at installation from human-reviewed configuration" language. Single-version refusal matches the contract's "unknown versions refused" requirement without handshake complexity.

---

## Decision 2 — Agent privilege model and supervision

**Resolved.**

| Sub-decision | Accepted choice |
|---|---|
| Agent user | Dedicated non-root user (`telegraf-toolkit-agent`) in `docker` group |
| Docker access | Direct mount of `/var/run/docker.sock` into the agent |
| Supervision | systemd service unit |
| Compromise scope | Acknowledged as host-compromise-equivalent (per contract §14.3); no additional seccomp/AppArmor mitigation required for Phase 5 |

**Rationale:** Non-root with `docker` group is the standard pattern; Docker group access is already root-equivalent so root adds nothing. The agent enforces the allow-list independently per contract, so a proxy adds a component without adding security. systemd provides restart, logging and resource limits as a well-understood daemon supervisor.

---

## Decision 3 — Role-to-permission mapping for runtime permissions

**Resolved.**

| Permission | Granted to |
|---|---|
| `runtime.read` | `viewer`, `operator`, `configurator`, `administrator` |
| `runtime.logs` | `operator`, `configurator`, `administrator` |
| `runtime.deploy` | `configurator`, `administrator` |
| `runtime.control` | `operator`, `configurator`, `administrator` |
| `runtime.remove` | `administrator` |
| `runtime.secret.bind` | `administrator` |

**Rationale:** Follows the existing role model pattern:
- `viewer` = read-only visibility (can see runtime status)
- `operator` = operational control (probe, read, control existing runtimes)
- `configurator` = configuration changes (write, deploy)
- `administrator` = destructive/sensitive (remove, secret bind, credential management)

Consistent with `credential.attach` being admin-only and `pipeline.write` being configurator+.

---

## Effect on Phase 5 Task Sequence

| Task | Previously blocked by | Now unblocked |
|---|---|---|
| P5-002 (runtime metadata model) | Nothing | Already unblocked |
| P5-003 (agent control skeleton) | Decision 1 | ✅ Unblocked |
| P5-004 (agent Docker executor) | Decision 2 | ✅ Unblocked |
| P5-008 (runtime API and RBAC) | Decision 3 | ✅ Unblocked |
| P5-005 (reconciliation) | Decision 4 | Still blocked |
| P5-006 (secret delivery) | Decision 8 | Still blocked |
| P5-007 (logs/stats/limits) | Decisions 5, 6, 7 | Still blocked |

---

## Non-authorization Statement

This decision record does not authorize implementation, Docker operations, production access, credential access, historian writes, dependency changes, PR creation or merge. Only a human may promote a task, designate its branch and authorize execution.
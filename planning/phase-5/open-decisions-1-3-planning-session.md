# Phase 5 — Planning Session: Resolve Open Decisions 1–3

**Status:** DRAFT — planning only, no implementation authorized  
**CWAL Version:** V2  
**Purpose:** Resolve the three open decisions that block P5-003 (agent control skeleton), P5-004 (Docker executor) and P5-008 (runtime API/RBAC). P5-002 (runtime metadata model) is unblocked and does not depend on these.

---

## Decision 1 — Socket path, group name, protocol encoding and version negotiation

**Blocks:** P5-003 (agent control skeleton)  
**Contract reference:** §11 (restricted Unix domain socket and peer authentication)

### Context

The contract already establishes:
- One filesystem UDS per host agent, path fixed at installation
- Socket directory `0750`, owned by agent service account + dedicated group
- Socket `0660`, group-writable only for that group
- No TCP, no abstract-namespace socket, no proxy
- `SO_PEERCRED` for peer authentication (UID/GID verification)
- Frames have declared version, maximum size, timeout
- Unknown versions and oversized frames refused

### What needs deciding

| Sub-decision | Options | Considerations |
|---|---|---|
| **Socket path** | A: `/run/telegraf-toolkit/agent.sock` | A: FHS-compliant runtime dir, tmpfs on most distros, cleaned on reboot |
| | B: `/var/run/telegraf-toolkit/agent.sock` | B: Symlink to /run on modern systems; legacy compat |
| | C: Configurable at install, default `/run/telegraf-toolkit/agent.sock` | C: Most flexible; contract says "fixed at installation from human-reviewed configuration" |
| **Group name** | A: `telegraf-toolkit-api` | A: Descriptive, matches the API service account purpose |
| | B: `ttk-agent` | B: Shorter, less collision risk |
| | C: Configurable at install | C: Matches path flexibility |
| **Protocol encoding** | A: Length-prefixed JSON frames | A: Simple, debuggable, human-readable; slightly larger |
| | B: Length-prefixed protobuf | B: Compact, schema-enforced; requires .proto toolchain |
| | C: Length-prefixed CBOR | C: Binary JSON alternative; no schema tooling needed |
| | D: Length-prefixed msgpack | D: Compact, no schema, good Go support |
| **Version negotiation** | A: Single version field in every frame; agent refuses unknown version | A: Simplest; matches contract "unknown versions refused" |
| | B: Handshake frame with version list; negotiate down | B: More complex; allows forward compat |
| | C: Version in frame header; agent accepts only its known version | C: Middle ground; no handshake needed |
| **Frame size limit** | A: 16 MiB (covers rendered TOML + metadata) | A: Generous for config bytes; bounded |
| | B: 4 MiB | B: Tighter; may be insufficient for large configs |
| | C: Configurable at install | C: Most flexible |

### Recommendation

| Sub-decision | Recommended | Rationale |
|---|---|---|
| Socket path | **C** (configurable, default `/run/telegraf-toolkit/agent.sock`) | Contract says "fixed at installation from human-reviewed configuration"; this matches |
| Group name | **C** (configurable, default `telegraf-toolkit-api`) | Same rationale; avoids hardcoding a name that may conflict |
| Protocol encoding | **A** (length-prefixed JSON) | Simplicity wins for a narrow operation set; debuggable; Go `encoding/json` is stdlib; the payload is small (operation requests/responses, not bulk data) |
| Version negotiation | **A** (version field in every frame, refuse unknown) | Matches contract exactly; no handshake complexity; agent and API are deployed together |
| Frame size limit | **A** (16 MiB) | Covers rendered TOML with generous headroom; still bounded |

### Human decision required

- [ ] Confirm or override socket path default
- [ ] Confirm or override group name default
- [ ] Confirm protocol encoding (JSON vs alternatives)
- [ ] Confirm version negotiation approach
- [ ] Confirm frame size limit

---

## Decision 2 — Agent privilege model (root vs non-root with Docker access) and supervision

**Blocks:** P5-004 (agent Docker executor)  
**Contract reference:** §3 (ownership and privilege boundary), §11 (peer authentication), §13 (explicit denials)

### Context

The contract establishes:
- The agent is the **only** component with Docker access
- It exposes a narrow operation set over UDS
- It enforces the allow-list independently
- Containers run non-privileged, no host namespaces, no added capabilities
- The agent authenticates the API peer via `SO_PEERCRED`

ADR-0004 Option B was accepted but the privilege model detail was left open.

### What needs deciding

| Sub-decision | Options | Considerations |
|---|---|---|
| **Agent user** | A: Runs as `root` | A: Simplest Docker access; but agent compromise = full host compromise (already acknowledged in §14.3) |
| | B: Runs as dedicated `telegraf-toolkit-agent` user in `docker` group | B: Non-root; Docker group access is effectively root-equivalent but slightly narrower; standard pattern |
| | C: Runs as dedicated user with rootless Docker | C: Most isolated; but rootless Docker has limitations (no privileged containers, port restrictions, cgroup v2 requirements) |
| **Docker access method** | A: Mount `/var/run/docker.sock` into agent | A: Standard; agent needs the socket path |
| | B: Docker socket proxied through a restricted proxy (e.g. `docker-socket-proxy`) | B: Adds a component; limits which Docker API calls are possible; but contract says agent enforces allow-list independently |
| **Supervision** | A: systemd service unit | A: Standard on Linux; restart policy, logging, resource limits via systemd |
| | B: Docker container (agent itself containerized) | B: Adds complexity; agent needs Docker access so it would need the socket mounted; chicken-and-egg |
| | C: Bare process with external supervisor | C: Flexible; but less standard |
| **Agent compromise scope** | A: Acknowledge as host-compromise-equivalent (contract §14.3 already states this) | A: Honest; no additional mitigation beyond the allow-list |
| | B: Add seccomp/AppArmor profile to restrict agent syscalls | B: Defense in depth; but agent needs broad Docker API access |

### Recommendation

| Sub-decision | Recommended | Rationale |
|---|---|---|
| Agent user | **B** (dedicated user in `docker` group) | Non-root is better hygiene; `docker` group is the standard pattern; root adds nothing since Docker group access is already root-equivalent |
| Docker access | **A** (mount `/var/run/docker.sock`) | The agent enforces the allow-list independently per contract; a proxy adds a component without adding security the agent doesn't already provide |
| Supervision | **A** (systemd service unit) | Standard, well-understood, provides restart/logging/resource limits; the agent is a long-running daemon |
| Compromise scope | **A** (acknowledge as host-equivalent) | Contract §14.3 already states this honestly; additional mitigation (seccomp) is defense-in-depth but not a Phase 5 requirement |

### Human decision required

- [ ] Confirm agent runs as non-root user in `docker` group (or override)
- [ ] Confirm Docker socket mount approach (or override)
- [ ] Confirm systemd supervision (or override)
- [ ] Confirm compromise acknowledgment (or require additional mitigation)

---

## Decision 3 — Role-to-permission mapping for runtime permissions

**Blocks:** P5-008 (runtime API and RBAC)  
**Contract reference:** §10 (RBAC and audit)

### Context

The contract defines six runtime permissions:

| Permission | Authorizes |
|---|---|
| `runtime.read` | List runtimes, read desired/observed state and operation records |
| `runtime.logs` | Read bounded logs and stats |
| `runtime.deploy` | Create a runtime and deploy or roll back an approved revision |
| `runtime.control` | Start, stop and restart an existing runtime |
| `runtime.remove` | Remove a stopped runtime and its managed container |
| `runtime.secret.bind` | Approve the secret plan that a deployment resolves |

The existing role model (from `backend/internal/authz/authz.go`):

| Role | Current permissions |
|---|---|
| `viewer` | `profile.read`, `pipeline.read` |
| `operator` | `profile.read`, `profile.probe`, `schema.read`, `credential.read`, `pipeline.read` |
| `configurator` | viewer + `profile.write`, `pipeline.write` |
| `administrator` | All existing permissions including `credential.write`, `credential.attach`, `canonical.*`, `mapping.*`, `pipeline.approve` |

### What needs deciding

The question is: which existing role receives each runtime permission?

| Permission | Proposed assignment | Rationale |
|---|---|---|
| `runtime.read` | `viewer`, `operator`, `configurator`, `administrator` | Read-only observation; least privilege; any authenticated user should see runtime status |
| `runtime.logs` | `operator`, `configurator`, `administrator` | Logs may contain sensitive operational data; viewer doesn't need them |
| `runtime.deploy` | `configurator`, `administrator` | Deploying is a configuration action; operator shouldn't deploy |
| `runtime.control` | `operator`, `configurator`, `administrator` | Start/stop/restart is operational; operator should be able to control existing runtimes |
| `runtime.remove` | `administrator` | Destructive; requires highest privilege |
| `runtime.secret.bind` | `administrator` | Secret approval is sensitive; matches existing `credential.attach` being admin-only |

### Alternative: More restrictive

| Permission | Alternative | Rationale |
|---|---|---|
| `runtime.read` | `operator`, `configurator`, `administrator` | Exclude viewer entirely from runtime visibility |
| `runtime.control` | `configurator`, `administrator` | Only configurator+ can control; operator is read-only |

### Alternative: More permissive

| Permission | Alternative | Rationale |
|---|---|---|
| `runtime.deploy` | `operator`, `configurator`, `administrator` | Operators can deploy too |
| `runtime.remove` | `configurator`, `administrator` | Configurator can remove |

### Recommendation

The **proposed assignment** (first table) follows the existing pattern:
- `viewer` = read-only visibility
- `operator` = operational control (probe, read, control)
- `configurator` = configuration changes (write, deploy)
- `administrator` = destructive/sensitive (remove, secret bind, credential management)

This is consistent with how `credential.attach` is admin-only and `pipeline.write` is configurator+.

### Human decision required

- [ ] Confirm or override the proposed role-to-permission mapping
- [ ] Decide whether `viewer` should see runtime status at all
- [ ] Decide whether `operator` should be able to deploy
- [ ] Decide whether `configurator` should be able to remove

---

## Resolution Process

1. Human reviews each decision and records choices (inline above or in a follow-up prompt)
2. Choices are recorded in `docs/decisions/phase-5-open-decisions-1-3.md` as an accepted decision record
3. `docs/contracts/runtime.md` §17 is updated to mark decisions 1–3 as resolved
4. P5-003, P5-004 and P5-008 become unblocked for authorization
5. P5-002 remains independently authorizable now

## Dependencies After Resolution

| Task | Blocked by | Unblocked after |
|---|---|---|
| P5-002 (metadata model) | Nothing | Immediately |
| P5-003 (agent skeleton) | Decision 1 | This session |
| P5-004 (Docker executor) | Decision 2 | This session |
| P5-005 (reconciliation) | Decision 4 | Future session |
| P5-006 (secret delivery) | Decision 8 | Future session |
| P5-007 (logs/stats/limits) | Decisions 5, 6, 7 | Future session |
| P5-008 (runtime API/RBAC) | Decision 3 | This session |
| P5-009 (UI) | P5-008 | After P5-008 |
| P5-010 (acceptance) | All above | After all |

---

## Non-authorization Statement

This planning session does not authorize implementation, Docker operations, production access, credential access, historian writes, dependency changes, PR creation or merge. Only a human may promote a task, designate its branch and accept the decisions recorded here.
# Phase 5 architecture gate

Status: **DECIDED — human decisions recorded 2026-11-30. Documentation and
contracts only; nothing is implemented.**
Task: P5-001 (Phase 5 architecture gate and Phase 4 integration reconciliation).
Branch: `phase-5/runtime-manager`.
Recorded: 2026-11-30.
Related: [`docs/contracts/runtime.md`](../contracts/runtime.md),
[`docs/adr/0004-host-agent-privilege-boundary.md`](../adr/0004-host-agent-privilege-boundary.md),
[`docs/adr/0005-initial-production-packaging.md`](../adr/0005-initial-production-packaging.md),
[`docs/ROADMAP.md`](../ROADMAP.md).

> This record captures a human decision and the resulting decision-ready
> contracts. It creates no application code, agent binary, Docker operation,
> production deployment, credential access or historian write. It does not
> authorize P5-002 through P5-010.

## 1. Why this gate exists

Phase 5 (Isolated Telegraf Runtime Manager) requires privileged host control:
creating, replacing, starting, stopping and removing Telegraf containers. Two
ADRs were still **Proposed** and blocked any dependent implementation:
ADR-0004 (host-agent privilege boundary) and ADR-0005 (initial production
packaging). The Phase 4 integration also left status documents describing
P4-008 as unmerged after it had been merged. P5-001 records the human decisions,
defines the runtime and agent contracts, reconciles the stale documentation and
re-verifies the remote facts. It implements nothing.

## 2. Human decisions recorded 2026-11-30

| Decision | Selection | Explicit scope |
| --- | --- | --- |
| ADR-0004 privilege boundary | **Option B — separate restricted host agent** | Single host only. The agent is the only component with Docker access. Option A is not accepted as an interim; Option D remains rejected. |
| ADR-0005 initial packaging | **Option B — single Go API image serving the built React SPA** | Agent and collector runtimes are separate deploy units. Single-host Docker Compose target. |
| Agent transport | **Restricted Unix domain socket** | Local filesystem socket with peer authentication. No TCP listener and no Docker proxy. |
| Work authorization | **P5-001 only** | P5-002 through P5-010 remain planning and are not promoted. |
| Operations | **None** | No production operations, implementation, Docker operations or historian writes are authorized. |

## 3. Accepted architecture

```text
Browser (SPA)
   |
   | HTTPS (deployment edge; ADR-0005)
   v
Go API + embedded SPA  ---->  SQLite metadata store (ADR-0002)
   |                          Envelope-encrypted secret store (ADR-0003)
   |
   | restricted Unix domain socket, peer-authenticated (SO_PEERCRED)
   v
Restricted host agent (only Docker client)
   |
   | narrow allow-list: create/replace/start/stop/restart/remove/
   |                     inspect/bounded logs/bounded stats
   v
Official Telegraf 1.40.1 containers (one runtime per container, pinned digest)
```

The browser never reaches the agent or Docker. The API never receives Docker
control. The agent never receives a Toolkit credential or a user session. Each
collector container receives only its rendered configuration and its own
resource budget.

## 4. Accepted selections versus unresolved details

Accepted:

- The privilege boundary is a separate restricted host agent (ADR-0004
  Option B).
- The initial Toolkit packaging is one Go image serving the built SPA, with
  agent and collectors separate (ADR-0005 Option B).
- The API-to-agent transport is a restricted Unix domain socket.
- The scope is a single host; multi-host management is deferred.

Not accepted and deliberately unresolved:

- Exact socket path, group, protocol encoding and version negotiation.
- Whether the agent runs as root or non-root with Docker access.
- The runtime permission-to-role mapping (a role-model change).
- Automatic drift reconciliation versus report-only.
- Capacity admission policy.
- Device passthrough policy.
- Log driver and retention defaults.
- tmpfs requirement for the secret configuration directory.
- Base images and digests, signature/provenance and SBOM tooling.
- Agent packaging, upgrade and rollback.
- Multi-host scope.

Each unresolved item is listed with its blocking effect in
[`docs/contracts/runtime.md`](../contracts/runtime.md) §17.

## 5. Contract deliverables

[`docs/contracts/runtime.md`](../contracts/runtime.md) is the decision-ready
contract. Its sections cover the required gate items:

| Gate item | Contract section |
| --- | --- |
| Runtime ownership and privilege boundary | §3 |
| Approved immutable pipeline revision and mapping pins | §4 |
| Desired and observed state | §5 |
| Operation IDs, idempotency, concurrency, recovery | §6 |
| Rollback | §7 |
| Bounded logs and stats | §8 |
| Resource limits and failure isolation | §9 |
| RBAC and audit | §10 |
| Socket peer authentication and permissions | §11 |
| Allow-listed operations | §12 |
| Denial of arbitrary commands, mounts, images, unmanaged containers | §13 |
| Protected runtime secret delivery, revocation, leakage model | §14 |
| Digest verification and base-image procedure | §15 |
| Isolated synthetic acceptance plan | §16 |
| Open decisions and dependency gates | §17 |

## 6. Phase 4 integration reconciliation (remote facts re-verified)

The planning note said "no separate merge-SHA CI run was returned at planning
review". That is now resolved: a push-event CI run exists for the merge commit
and passed.

| Fact | Verified value | Source |
| --- | --- | --- |
| Pull request | #11 "Phase 4/post merge stabilization" | GitHub REST API `pulls/11` |
| State | closed, merged = true | GitHub REST API `pulls/11` |
| Merged at | 2026-11-29T23:15:56Z | GitHub REST API `pulls/11` |
| Base / head | `main` / `phase-4/post-merge-stabilization` at `8946b19179f6657d8f6c678e06436e81e8a9af26` | GitHub REST API `pulls/11` |
| Merge commit | `680e8bc285409787e2c321781833e1abd573a534` | GitHub REST API `pulls/11`, `commits/680e8bc` |
| Merge parents | `c25b5124c80fa46964dd212a8b50fa613cff3b50`, `8946b19179f6657d8f6c678e06436e81e8a9af26` | GitHub REST API `commits/680e8bc` |
| Branch containing merge | `main` at `680e8bc` | GitHub REST API `commits/680e8bc/branches-where-head` |
| PR CI run | #291, id `46321559937`, event `pull_request`, head `8946b19`, conclusion `success` | GitHub REST API `actions/runs/46321559937` |
| PR CI jobs | backend (format, vet, build, test), policy (floating versions, secrets, action pins), frontend (lint, build, test) — all `success` | GitHub REST API `actions/runs/46321559937/jobs` |
| Merge-SHA CI run | #292, id `46322366400`, event `push`, branch `main`, head `680e8bc`, conclusion `success`; the same three jobs `success` | GitHub REST API `actions/runs/46322366400` |
| Branch CI at base | #293, id `46326930084`, event `push`, branch `phase-5/runtime-manager`, head `680e8bc`, conclusion `success` | GitHub REST API `actions/runs` |
| Branch CI at promotion commit | #294, id `46326972902`, event `push`, branch `phase-5/runtime-manager`, head `c4f71d0`, conclusion `success` | GitHub REST API `actions/runs` |
| Ancestry | compare `680e8bc...c4f71d0` = `ahead`, ahead_by 1, behind_by 0, merge base `680e8bc`; the one commit is "Promote human-authorized P5-001 architecture gate" and changes 3 files | GitHub REST API `compare/680e8bc...c4f71d0` |

Limitations: CI proves the configured format/vet/build/test/policy checks
passed for those commits. It does not prove runtime behavior on a real host, a
production deployment, or any Phase 5 capability. The CI job list is the
configured workflow; no additional deployment or security job exists.

## 7. Documentation reconciliation performed

Status documents were reconciled with the merged Phase 4 state and the accepted
ADRs without deleting historical evidence:

- `README.md`, `IDENTITY.md`, `docs/ARCHITECTURE.md`, `docs/ROADMAP.md` and
  `docs/contracts/README.md` now record P4-008 as merged by PR #11 at
  `680e8bc`, and ADR-0004/ADR-0005 as accepted with their scope.
- `ICC/context/project.md` and `ICC/INDEX.md` were refreshed and route to the
  new Phase 5 contract and gate.
- Secondary pointers that asserted the old state were corrected:
  `docs/DEVELOPMENT.md`, `docs/DATABASE_REGISTRY.md`, `docs/LIVE_UI.md`,
  `docs/REGISTRY_API.md`, `docs/contracts/registry.md`,
  `docs/contracts/canonical-mapper.md` and `testing/influxdb/README.md`.
- Documents that stated "ADR-0004/0005 remain Proposed" as a *current* fact
  received a dated, clearly marked status update. Their original dated
  evidence, tables and decisions were left intact
  (`docs/decisions/phase-2-architecture-gate.md`,
  `docs/decisions/phase-2-integration-handoff.md`,
  `docs/decisions/phase-3-schema-discovery-gate.md`).
- `archive/active-work/` was not rewritten.

## 8. Proposed Phase 5 plan (not authorized)

A proposed P5-002 through P5-010 sequence is recorded outside Active Work in
[`planning/phase-5/README.md`](../../planning/phase-5/README.md). It is a
proposal for human review. It is not promoted, not authorized and must not be
executed by an agent. No task may start until the human promotes it and, for
items depending on §4, confirms the relevant open decision.

## 9. Dependency gates before implementation

1. Human review and acceptance of [`docs/contracts/runtime.md`](../contracts/runtime.md).
2. Resolution of the open decisions that block each task (§4 above and
   contract §17).
3. Human promotion of each microtask into `workflow/active_work/` with a
   designated work branch.
4. Separate explicit authorization for any production operation, device
   passthrough, credential access or historian interaction.

## 10. Explicitly not decided here

- Any concrete runtime, agent or UI implementation.
- Any Docker Compose file, agent binary, API route, database migration or
  test harness change.
- Any production deployment, credential access or historian write.
- Any change to the Phase 4 pipeline artifact model or plugin catalog.
- Any multi-host, Swarm or Kubernetes design.
- Any dependency upgrade or Telegraf version change.
- Any PR creation, approval or merge.

## 11. P5-001 verification evidence

Executed on the designated branch with the pinned toolchain. Exact commands,
exit codes and limitations are recorded below and repeated in the archived task
record.

Toolchain: Go `go1.27.3 linux/amd64` and Node `v24.21.0` (npm `11.19.0`),
downloaded from the official release endpoints and verified against their
published SHA-256 checksums before use, matching `.github/workflows/ci.yml`.

| Command | Exit | Result |
| --- | --- | --- |
| `make check` (root) | 0 | backend `gofmt -l`, `go vet ./...`, `go build ./...`, `go test ./...` pass (14 packages `ok`, 2 without tests); UI `npm ci`, `npm run lint`, `npm run build`, `npm test` pass (28 files / 300 tests passed, 1 file / 1 test skipped); `scripts/policy-check.sh` PASS |
| `go mod tidy` + `git diff --exit-code go.mod go.sum` | 0 | module graph already tidy; no dependency or lockfile change |
| `gofmt -l .` | 0 | no unformatted Go file |
| `go test -race -count=1 ./...` | 0 | all packages `ok` under the race detector |
| documentation relative-link check | 0 | 292 relative links across tracked Markdown resolve to existing paths |

Limitations:

- No Docker daemon operation, container start, Telegraf execution or production
  interaction was performed.
- No runtime, host agent, API route, migration or UI code was added; the
  runtime contract is unverified design.
- No live InfluxDB instance was contacted.
- The UI build emits a pre-existing chunk-size warning and `npm ci` reports 9
  moderate advisories in existing dev dependencies; neither is introduced by
  this documentation change.
- One UI test file is skipped, as before this task.
- The link check validates path resolution only; it does not validate heading
  anchors or external URLs.

## 12. Approval and execution state

The architecture decisions are accepted. P5-001 itself is documentation work on
`phase-5/runtime-manager`. It is checkpointed only after the acceptance matrix
passes, the task is archived, both pointers are synchronized, and the remote
branch commit and tree are verified. P5-002 through P5-010 remain unauthorized.

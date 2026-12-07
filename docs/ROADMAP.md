# Telegraf Toolkit — Development Roadmap

**Status:** Phase 0 engineering foundation and Phase 1 shell merged via PRs #2/#3; Phase 2 mock/interface Registry merged via PR #4. Real isolated InfluxDB 2 OSS / InfluxDB 3 Core testing and repeatability verification merged via PR #5 (TEST-001/TEST-002). The operational Phase 2 Registry **backend** merged via PR #6 on 2026-10-21 (P2L-001–P2L-007): persistent SQLite metadata store, envelope-encrypted credential store, server-authorized API, read-only live probing with pinned-peer/SSRF controls, administrator-only credential binding, and a **partial** browser UI (live listing and read-only probing). Browser profile create/delete and the administrator-only credential lifecycle are delivered (P2C-004–P2C-008); a full evidence-based per-capability matrix and InfluxDB 1.x coverage remain outstanding. The Phase 2 completion workstream P2C-001–P2C-008 was merged into `main` by PR #7. Phase 3 (P3-001–P3-010) is implemented and merged into `main` by PR #8: authorized measurement-level metadata read, read-only Canonical Mapper schema browser, local mapping drafts/validation, and versioned canonical schemas and mapping profiles with approval/history/rollback and safe export. InfluxDB 1.x coverage remains outstanding. Phase 4 (P4-001–P4-007) merged into `main` by PR #9 at `c25b5124c80fa46964dd212a8b50fa613cff3b50` on 2026-10-29; post-merge stabilization P4-008 is **merged by PR #11** at `680e8bc285409787e2c321781833e1abd573a534` on 2026-11-29. PR CI #291 and merge-SHA CI #292 both passed backend/frontend/policy. The Phase 5 architecture gate (P5-001, 2026-11-30) accepted ADR-0004 Option B, ADR-0005 Option B and a restricted Unix domain socket, and records the decision-ready [`docs/contracts/runtime.md`](contracts/runtime.md); **no runtime or agent is implemented** and P5-002–P5-010 are not authorized.
**Authority:** [IDENTITY.md](../IDENTITY.md) defines product scope, architecture invariants and initial delivery order. This roadmap tracks delivery, not execution authorization.

A checked item reflects repository evidence, not intent. Proposed features and mock workflows are never presented as working connections, deployed runtimes or verified historian reconciliation.

## Delivery sequence

| Phase | Outcome | Status |
| --- | --- | --- |
| 0 | Repository and engineering foundation | Engineering scaffold merged; ADR-0002/0003 accepted for single-host Registry on 2026-10-21; ADR-0004/0005 accepted (Option B each) on 2026-11-30 |
| 1 | Application shell and labeled mock workflows | Integrated into `main` via PR #3 |
| 2 | Database Registry and credential references | Mock/interface scope merged in PR #4; isolated InfluxDB 2/3 tests merged in PR #5; operational live Registry backend merged in PR #6 (P2L-001–P2L-007); completion workstream merged in PR #7 (P2C-001–P2C-008, including browser profile and credential writes); per-capability evidence matrix and InfluxDB 1.x coverage remain |
| 3 | Dual-database Canonical Registry / Taglist Mapper | Complete and merged via PR #8 (P3-001–P3-010): authorized measurement-level GET metadata read verified on the pinned InfluxDB 2 OSS / 3 Core containers (P3-002), read-only dual-profile schema browser (P3-003), mapping drafts/validation (P3-004), and versioned canonical schemas and mapping profiles with approval/history/rollback and safe export (P3-005); integrated acceptance P3-006; InfluxDB 1.x coverage remains outstanding |
| 4 | Visual Pipeline Designer and TOML validation | Merged into `main` via PR #9 (P4-001–P4-007, merge `c25b5124`, 2026-10-29); post-merge stabilization P4-008 merged by PR #11 at `680e8bc285409787e2c321781833e1abd573a534` on 2026-11-29 (CI #291 and merge-SHA CI #292 passed) |
| 5 | Isolated Telegraf Runtime Manager | Architecture gate accepted 2026-11-30 (P5-001): ADR-0004 Option B, ADR-0005 Option B, restricted Unix domain socket, decision-ready runtime contract. **No runtime or agent implemented**; P5-002–P5-010 not authorized |
| 6 | Independent historian synchronizer and block explorer | Not started |
| 7 | Production security, interoperability and packaging validation | Not started |
| 8 (proposed) | Device intelligence and community profile library | **Proposal only**; not authorized or implemented |

Phases identify primary delivery order, not permission to postpone baseline authentication, input validation, secret protection or tests until Phase 7. Work on an enabling shared contract may occur earlier when required by the currently authorized task.

## Phase 0 — Repository and engineering foundation

### Established
- [x] Define project identity, product scope, core architecture and initial delivery order.
- [x] Accept official upstream Telegraf baseline **1.40.1** and immutable dependency policy ([ADR-0001](adr/0001-official-telegraf-and-version-pinning.md)).
- [x] Select React + TypeScript, Vite, Tailwind CSS/shadcn/ui, React Flow, dnd-kit, Monaco and TanStack Query as frontend direction.
- [x] Select Go API/background workers as backend direction.
- [x] Establish OpenHands agent router, Operation CWAL, BLACK SHEEP WALL, lightweight ICC, Active Work ledger and handoff.
- [x] Document initialization-only direct-`main` exception and normal branch/pull-request development policy.

### Remaining
- [x] Define versioned API/domain contracts for connections, credential references, capability probes, canonical schemas, mapping profiles, runtime/revisions, sync jobs/blocks and audit events. ([`docs/contracts/README.md`](contracts/README.md))
- [x] Prepare decision-ready **Proposed** ADRs for the outstanding architectural choices (metadata store, secret-store integration, host-agent privilege boundary, initial packaging): [`docs/adr/0002`](adr/0002-metadata-store-selection.md)–[`0005`](adr/0005-initial-production-packaging.md). ADR-0002 and ADR-0003 were human-accepted on 2026-10-21 for single-host SQLite and backend-only envelope encryption with separate key custody/rotation. ADR-0004 (Option B, separate restricted host agent) and ADR-0005 (Option B, single Go image serving the SPA) were human-accepted on 2026-11-30; implementation remains outstanding.
- [x] Select and pin exact application/toolchain dependency versions; commit lockfiles and checksums as applicable. (Go 1.27.3; `ui/package-lock.json`; see [`docs/DEVELOPMENT.md`](DEVELOPMENT.md))
- [x] Establish CI checks (format, lint, build, tests, version-policy and secret safety). ([`.github/workflows/ci.yml`](../.github/workflows/ci.yml))
- [x] Establish local mock data, test fixtures and isolated development environments without real historian writes. ([`docs/DEVELOPER_SETUP.md`](DEVELOPER_SETUP.md))
- [x] Document developer setup, verification commands and task acceptance/evidence template. ([`docs/DEVELOPER_SETUP.md`](DEVELOPER_SETUP.md))

**Exit criteria:** foundational contracts are reviewable; reproducible builds/tests and CI exist for the created scaffold; missing architectural decisions needed for the next phase are resolved explicitly. No live deployment is implied.

> **Architecture update (2026-10-21):** ADR-0002 (SQLite single-host metadata) and ADR-0003 (backend-only envelope encryption with separate key custody and rotation) are Accepted. Host-agent privilege boundary ADR-0004 and production packaging ADR-0005 remain Proposed; do not imply they are resolved.

> **Architecture update (2026-11-30):** ADR-0004 (Option B, separate restricted host agent) and ADR-0005 (Option B, single Go API image serving the built SPA) are now **Accepted**, with a restricted Unix domain socket transport. The decision-ready runtime and agent contract is [`docs/contracts/runtime.md`](contracts/runtime.md). Neither ADR is implemented, and P5-002–P5-010 are not authorized.

## Phase 1 — Application shell and mock workflows

- [x] Scaffold one React/TypeScript SPA with Vite, shared routing, layout, theme and responsive navigation.
- [x] Implement feature entry points for Overview, Runtimes, Pipelines, Databases, Credentials, Canonical Mapper, Synchronizer and Audit/Settings.
- [x] Add clearly labeled mock/empty/loading/error/permission states, including simulated authorization without claims of backend enforcement.
- [x] Establish typed API client boundary, query-state patterns and feature-local component/testing conventions.
- [x] Add smoke, accessibility and navigation tests.

**Exit criteria:** the SPA builds and runs locally; each module is navigable; all sample data is visibly labeled; no mock action performs deployment, credential mutation or historian writes.

> **Integrated status (PR #3):** P1-001–P1-005 were verified and merged into `main` at `938845f1b2e121e0e36929359574b9b7ee679522`. Responsive visual and screen-reader behavior still require real-browser checks. Mock permission states do not enforce authorization. ADR-0002 and ADR-0003 were accepted later, on 2026-10-21; ADR-0004 and ADR-0005 were accepted on 2026-11-30 (see the Phase 5 gate record).

## Phase 2 — Database Registry and credential references

- [x] Define interface-only Registry contracts (profile identity/scope, probed capabilities, credential references, sanitized errors, audit semantics) with a fixed/interface/open separation. ([`docs/contracts/registry.md`](contracts/registry.md))
- [x] Provide a human decision checklist for the outstanding metadata-store and secret-store decisions. ([`docs/decisions/phase-2-architecture-gate.md`](decisions/phase-2-architecture-gate.md))
- [x] Implement typed validation, in-memory mock adapters and an edition-keyed capability fixture matrix with tests. (`backend/internal/registrycontract/`)
- [x] Implement the credential-reference boundary, redaction, a deny-by-default endpoint threat model and rotation ordering with tests. (`backend/internal/registrycontract/security.go`)
- [x] Implement a typed browser Registry contract and a clearly labeled Databases mock workflow with explicit source/destination selection. (`ui/src/api/registry.ts`, `ui/src/features/databases/`)
- [x] Implement reusable source/destination InfluxDB connection profiles with explicit database/bucket/retention scope. **Persistent storage delivered (P2L-001):** profiles, scopes, credential *references* and audit events persist in the ADR-0002 SQLite metadata store with versioned migrations, restart durability, concurrency and backup/restore tests ([`docs/METADATA_STORE.md`](METADATA_STORE.md)). Server-authorized profile serving is P2L-003.
- [ ] Probe actual query/write/schema capabilities for InfluxDB 1.x, 2.x and 3.x by edition/deployment rather than assuming version-wide parity. **Partially delivered (P2L-004, P2C-003):** a read-only, SSRF-protected live prober identifies the running edition from real responses and decides every capability from a **recorded observation** (the check that was attempted, the status the endpoint answered, the resulting outcome), verified against the pinned InfluxDB 2 OSS v2.9.1 and 3 Core v3.12.1 test containers ([`docs/LIVE_PROBING.md`](LIVE_PROBING.md)). **A GET-only probe could not prove a query dialect from the original catalogue**, so both dialects stayed `unknown`; **P3-001 corrected the premise** (2026-10-26) and **P3-002 implemented the approved catalogue correction**: the pinned 3 Core observes `influxql` and `sql` as `supported` through the corrected GET routes, while 2 OSS keeps both `unknown` because its API query route refuses GET. The write protocol stays `unknown` until an authorized synthetic write check exists. **InfluxDB 1.x is unverified** (no isolated 1.x instance); a full compatibility matrix is ADR-E, not yet proposed.
- [x] Establish protected server-side secret references and scoped read/write permissions; no plaintext secrets in browser responses, logs, exports or Git. **Delivered (P2L-002):** an envelope-encrypted secret store (AES-256-GCM, externally provisioned key file, server-only resolver, rotation with recovery) stores values as ciphertext envelopes in the metadata DB while keys stay outside it ([`docs/SECRET_STORE.md`](SECRET_STORE.md)). Server-authorized HTTP routes are P2L-003.
- [x] Implement backend-authorized test connection, sanitized errors, TLS policy and SSRF-aware endpoint validation. **Delivered (P2L-003/P2L-004):** sanitized errors, TLS policy, a server-authorized API with RBAC and denial tests ([`docs/REGISTRY_API.md`](REGISTRY_API.md)), a server-side credential resolver (P2L-002), and a read-only capability prober with DNS-resolved peer checks, redirect refusal and deny-by-default SSRF policy ([`docs/LIVE_PROBING.md`](LIVE_PROBING.md)).
- [x] Expose profile health, capabilities, usage/dependencies and credential rotation/revocation workflow with audit. **Delivered (P2L-001–P2L-007):** persistent profile/reference/audit store, envelope-encrypted credential store with rotation, authorized API, read-only live capability probing, live UI listing, the P2L-006 pinned-peer/SSRF hardening and the P2L-007 administrator-only credential attachment binding ([`docs/LIVE_UI.md`](LIVE_UI.md), [`docs/REGISTRY_API.md`](REGISTRY_API.md)). **Delivered (P2C-004):** the browser creates and deletes **unbound** profiles through the authorized API, with confirmation, validation and visible permission/error states. **Delivered (P2C-005, hardened by P2C-007):** administrator-only write-only credential enrolment, stage → validate → swap → revoke replacement and safe revocation, with the value never returned, logged or persisted in the browser. A replacement now requires a **protected, read-only authorization proof** (an anonymous request refused, the candidate accepted), stages under collision-resistant per-attempt references and swaps through a compare-and-swap, so an unauthorized candidate never replaces a working credential and a racing replacement never overwrites the winner; revocation refuses while any binding or profile still references the credential and erases the secret only after the metadata transition commits. **Still outstanding:** master-key rotation in the browser, runtime secret delivery, and usage/dependency inspection.

> **Integrated status (PRs #4/#5/#6):** Phase 2 mock Registry was merged by PR #4. TEST-001/TEST-002 delivered a real InfluxDB 2 OSS v2.9.1 and InfluxDB 3 Core v3.12.1 isolated test harness by PR #5, with 16/16 direct DB checks passing twice on retained state. The operational live Registry was then implemented through authorized CWAL tasks P2L-001–P2L-007 on `phase-2/live-registry-implementation` and **merged into `main` by PR #6 on 2026-10-21** (merge commit `0ba4827`): persistent SQLite metadata store with versioned migrations, envelope-encrypted credential store with rotation, server-authorized Registry API with RBAC, read-only live capability probing with pinned-peer/SSRF controls (P2L-006) and administrator-only credential attachment with an approved binding that is re-verified at probe time (P2L-007).

> **Phase 2 completion (P2C-001–P2C-008, branch `phase-2/registry-completion`):** the documentation was reconciled with the merged code (P2C-001), the Registry writes became transactional with binding referential integrity (P2C-002), the capability prober became observation-based and was measured against the real containers (P2C-003), the browser gained create/delete of unbound profiles (P2C-004) and the write-only credential lifecycle (P2C-005), the integrated acceptance was run against the real isolated InfluxDB 2 OSS and 3 Core containers (P2C-006), and the pre-PR security audit's three credential-lifecycle findings were remediated (P2C-007): replacement validation now requires a protected, read-only authorization proof; staging references are collision-resistant and per attempt, with a compare-and-swap swap; revocation refuses while anything references the credential and erases the secret only after the metadata transition commits. The browser now ships live listing, read-only probing, profile create/delete and the administrator-only credential lifecycle. P2C-008 then fenced replacement, enrollment and revocation through one SQLite lifecycle transaction, so a concurrent revocation, rebinding, profile deletion or enrollment fails a replacement closed and revocation cleanup is guarded and retryable. The workstream (P2C-001–P2C-008) was **merged into `main` by PR #7** (merge `bba5a676`). No InfluxDB 1.x deployment was validated, the Registry still reports the query dialects and the write protocol as **unknown**, and usage/dependency inspection, master-key rotation in the browser and runtime secret delivery remain future work.

**Exit criteria:** registered profiles are reusable across approved modules; permissions and secret isolation are tested; supported capabilities and unsupported cases are explicitly reported.

**Exit criteria status (after the P2C workstream):** permissions and secret isolation are tested server-side, profiles persist, bind credentials and probe live, and the browser manages unbound profiles and credentials within the role model. Two parts of the criterion are **not** met yet: no downstream module consumes registered profiles (no Phase 3–6 module exists; Phase 3 has only started documentation reconciliation), and the query dialects and the write protocol are **unknown** in the capability model rather than proven - the GET-only probe cannot establish them as currently catalogued. The Phase 3 entry contract records what the mapper may rely on today ([`docs/contracts/canonical-mapper.md`](contracts/canonical-mapper.md)).

P3-001 added a correction to the "POST-only query" premise: a read-only GET survey of the pinned containers found that both editions answer fixed **GET** metadata statements, and that the probe catalogue checked different v3 paths. P3-002 implemented the approved correction: the probe now observes 3 Core InfluxQL and SQL as `supported` through the corrected GET routes, while 2 OSS query dialects remain `unknown`; the authorized measurement-level schema read is also implemented ([`docs/decisions/phase-3-schema-discovery-gate.md`](decisions/phase-3-schema-discovery-gate.md)). P3-003 added the browser consumer: explicit dual-profile selection and typed schema browsing with honest states and cache cancellation, without a mapping draft or write.

### Phase 2 acceptance evidence by exercised edition (P2C-006)

| Exercised edition | Exercised | Not exercised |
| --- | --- | --- |
| InfluxDB 2 OSS v2.9.1 (isolated, synthetic) | profile create/list/delete, administrator-only credential enrolment and approval, denied roles, live probe with recorded observations, restart durability, deletion with its approval | query dialects (**unknown**: a GET-only probe cannot prove them), write protocol (**unknown**), measurement-level schema listing (**unknown**: only a namespace listing is observable) |
| InfluxDB 3 Core v3.12.1 (isolated, synthetic) | the same journey against the 3.x edition | the same unknowns |
| InfluxDB 1.x | nothing | **unverified** - no isolated 1.x instance exists and none is authorized |

> **P3-002 update (2026-10-26):** the measurement-level read is no longer
> unknown: the authorized `schema.read` routes read measurements, field keys and
> tag keys from the pinned 2 OSS and 3 Core containers, and the 3 Core
> InfluxQL/SQL observations were corrected to `supported`. The historical table
> above is preserved. **P3-003 update:** the read-only schema browser now consumes
> that read. InfluxDB 1.x remains unverified, the write protocol remains unknown,
> and no mapping draft or canonical artifact exists.

### Real database test infrastructure (merged PR #5)

- [x] Pin and deploy isolated InfluxDB 2 OSS v2.9.1 and InfluxDB 3 Core v3.12.1 containers with synthetic-only data and test credentials.
- [x] Verify direct authentication, supported read/write query APIs, persistence across restart and rejection of invalid tokens (16/16 DB checks in TEST-001).
- [x] Verify repeatable runs with retained state and safe credential-reuse failure modes (TEST-002).
- [x] Connect the Toolkit Registry backend and UI to these live test instances. **Delivered (P2L-003–P2L-007, P2C-003–P2C-006):** the authenticated Registry API, the read-only live capability probe, the browser live view and the browser write flows run against the pinned 2 OSS and 3 Core containers in the isolated harness (end-to-end harness evidence: 8 checks for P2L-005, 8 checks for P2L-006, 10 checks for P2L-007, and the 32-check integrated acceptance of P2C-006). Still outstanding: any InfluxDB 1.x instance, and a write-capability check.

## Phase 3 — Dual-database Canonical Registry / Taglist Mapper

- [x] Require explicit **Source Database** and **Destination Database** selection, including scope, before schema browsing. **P3-003:** both sides are native selects; the same profile is refused; an ID that disappears is reported.
- [x] Browse actual source and destination measurements, field keys and tag keys as distinct types, with cache invalidation on connection/scope changes. **P3-003:** live reads use the P3-002 fixed GET routes under `schema.read`; loading/empty/permission/unknown/unsupported/truncated/stale are distinct; query keys include connection + canonical scope (and measurement) and a selection/token/mode change cancels and drops the affected answers. Mock mode is labeled and never a live fallback.
- [x] Create editable drag-and-drop mapping drafts for measurement/field/tag names, tag values, filters and explicit unit transforms. **P3-004:** local, in-memory draft over one source and one destination measurement, with controlled drag/drop and keyboard alternatives; persisted and versioned by P3-005.
- [x] Validate types, destination collisions and canonical contracts with sample-point previews. **P3-004:** deterministic validation and a text-only mapping-plan preview; no sample-point query is made because the query dialect remains unproven.
- [x] Version and import/export canonical schemas separately from source-specific mapping profiles; exclude secrets. **P3-005:** separate versioned resources, immutable approved revisions, transactional SQLite store with RBAC/audit, and deterministic JSON import/export that excludes credentials, tokens, references and endpoints.
- [x] Save profiles without deploying pipelines or starting historical synchronization. **P3-005:** saves metadata and audit rows only; no deployment, Telegraf process, historian write or sync.

**Exit criteria:** source/destination switching, drafts, validation, save/rollback and portable artifacts pass tests. Shared mapping semantics are specified for both live data and backfill.

> **Status (P3-001, 2026-10-26):** the roadmap and the Phase 3 entry contract were reconciled with PR #7, and no mapper feature is implemented. The measurement-level read path is **approved** (Option A1): a backend-authorized, GET-only, fixed-`SHOW` metadata read under a dedicated `schema.read` permission, with no passthrough, POST query, `SELECT ... INTO`, DDL or writes. Implementation is P3-002. See [`docs/decisions/phase-3-schema-discovery-gate.md`](decisions/phase-3-schema-discovery-gate.md) §11. P3-002–P3-006 are queued.
>
> **Status (P3-001–P3-006, 2026-10-28):** Phase 3 complete on `phase-3/canonical-mapper`. P3-002 implemented authorized read path; P3-003 read-only schema browser; P3-004 mapping drafts/validation; P3-005 portable versioned canonical schemas/mapping profiles with approval/history/rollback and safe JSON import/export (transactional SQLite, RBAC/audit); P3-006 integrated acceptance complete. No historian writes, deployment, Telegraf generation or sync. InfluxDB 1.x unverified.

## Phase 4 — Visual Pipeline Designer and TOML validation

- [x] Build input → processor → output graph editing, keyboard alternatives and plugin configuration panels.
- [x] Discover and validate version-specific official Telegraf plugin settings, starting with 1.40.1.
- [x] Generate/review native TOML, diffs and revisions without leaking secrets.
- [x] Support draft, validation and approved apply/rollback semantics without silently changing a live runtime.
- [x] Verify mapping compilation behavior against Phase 3 contracts.

**Exit criteria:** representative plugin configurations produce tested TOML; invalid configurations are rejected; saving remains distinct from deployment.

> **Status (P4-001–P4-008, 2026-11-29):** Phase 4 P4-001–P4-007 is merged into
> `main` via PR #9 at `c25b5124c80fa46964dd212a8b50fa613cff3b50` on 2026-10-29.
> The checked items cover the verified plugin subset and configuration-artifact
> lifecycle only: catalog editing, deterministic read-only TOML preview,
> draft/approval/history and graph↔manual snapshot transitions, plus fail-closed
> compilation of approved Phase 3 mapping references. Post-merge stabilization
> P4-008 is **merged by PR #11** at
> `680e8bc285409787e2c321781833e1abd573a534` on 2026-11-29: the authorized
> schema-read concurrency failure in CI run 40967725899 was reproduced as a
> read-side profile/binding race and corrected so a concurrently deleted profile
> returns 404 `profile-not-found` instead of 403 `credential-not-bound`, with
> regression and race tests. PR CI #291 and merge-SHA CI #292 passed
> backend/frontend/policy. The pipeline page does not edit a mapping pin, and
> unit scaling and tag filters remain unsupported. No phase deploys a runtime,
> restarts Telegraf or writes a historian; those remain Phase 5/6 work.

## Phase 5 — Isolated Telegraf Runtime Manager

- [ ] Implement restricted backend/host-agent runtime control with explicit permissions and audit.
- [ ] Manage separately isolated official Telegraf runtimes through single-host Docker Compose; one runtime/container by default, grouping plugins only within a shared failure domain.
- [ ] Monitor status, logs, restarts, health and resource use; expose configuration revisions and selective restart/rollback.
- [ ] Enforce explicit version pins (production verified image digests), resource budgets and failure isolation.
- [ ] Validate authorized deployment previews and ensure unrelated collectors remain uninterrupted.

**Exit criteria:** independent runtime deploy/restart/rollback and failure isolation are verified in a non-production environment.

> **Status (P5-001, 2026-11-30): architecture gate accepted; no implementation.**
> The human accepted ADR-0004 Option B (separate restricted host agent),
> ADR-0005 Option B (single Go API image serving the built SPA) and a restricted
> Unix domain socket transport. [`docs/contracts/runtime.md`](contracts/runtime.md)
> records the decision-ready contract for runtime ownership, immutable revision
> and mapping pins, desired/observed state, operation identity and idempotency,
> concurrency and recovery, rollback, bounded logs/stats, resource limits,
> RBAC/audit, socket peer authentication, the operation allow-list, explicit
> denials, protected secret delivery, the leakage model, digest verification and
> an isolated synthetic acceptance plan. No agent, runtime route, container
> operation or UI exists. The proposed P5-002–P5-010 sequence is recorded in
> [`planning/phase-5/README.md`](../planning/phase-5/README.md) and is **not
> authorized**; the open decisions in contract §17 must be resolved first.

## Phase 6 — Historian synchronizer and time-block explorer

- [ ] Implement independent sync controller, workers, persistent job/block index and source/destination selection.
- [ ] Compare per-measurement counts in UTC half-open time blocks; label count matches distinctly from verified equivalence.
- [ ] Support capability-aware InfluxDB 1.x/2.x/3.x queries/writes, selectable fields and shared canonical mappings.
- [ ] Add explicitly reviewed selective backfill, idempotent retries, checkpoints, resume and bounded throughput.
- [ ] Define and test collision/conflict policies, timestamp/tag/field-type preservation and deeper point-level verification.
- [ ] Expose block status, errors, repair evidence and unresolved conflicts without disrupting live collection.

**Exit criteria:** missing, changed, extra, partially copied and actively written time-block scenarios pass isolated integration tests; no count-only result is mislabeled verified.

## Phase 7 — Production validation, security and release

- [ ] Complete authorization/RBAC, audit, credentials/rotation, TLS and secret-handling threat tests across all modules.
- [ ] Test InfluxDB version/edition/query/write compatibility against an explicit matrix.
- [ ] Validate workload capacity, failure injection, backup/restore and recovery for runtime and sync paths.
- [ ] Verify accessibility, operational observability, least privilege and deployment isolation.
- [ ] Produce pinned/digest-verified packaging, install/upgrade/rollback documentation and release checks.

**Exit criteria:** supported environments and limits are documented with reproducible evidence; security and operational gates pass before production release.

## Proposed Phase 8 — Device intelligence and community library

**Status:** Concept proposal only. This phase is not an active or authorized CWAL package; scope, sequencing and architecture require future human review.

- [ ] Establish portable, versioned device profiles distinct from device instances (no stored or shared network addresses, site identifiers or secrets).
- [ ] Develop permissioned, read-only, bounded protocol explorers for SNMP OIDs and OPC UA nodes; add device point selection and mapping into supported Telegraf configurations.
- [ ] Define manufacturer/model/firmware-specific Modbus register maps and standards-based SunSpec model discovery, with provenance, compatibility and no control-register writes by default.
- [ ] Provide offline import/export and GitHub-first community contribution, license/provenance review, security redaction and evidence-based profile trust labels.
- [ ] Evaluate broader plugin-specific discovery recipes only after representative workflows and verified Telegraf support.

**Proposed exit criteria:** users can load or discover tested device points, select and map telemetry, produce compatible reviewed Telegraf configurations, and share sanitized portable profiles without a mandatory hosted service.

## Development and CWAL execution policy

- This roadmap is **planning only**. It does not authorize OpenHands implementation.
- Humans define and promote bounded tasks to `workflow/active_work/`; Operation CWAL executes only the current authorized task, checks relevant ICC/source and records actual verification.
- During **repository initialization**, explicitly approved governance/setup/documentation changes may use direct `main` commits. **Application scaffolding and all regular software development** use dedicated branches, checks, human-reviewed PRs and confirmed merges, regardless of whether initialization remains open.
- Completion is durable only after the relevant checkpoint is confirmed on `origin/main`; unmerged branch archive moves are provisional.
- Accepted architecture changes require explicit review/ADR; never silently overrule `IDENTITY.md`.

## Scope boundaries and outstanding decisions

Telegraf Toolkit manages official Telegraf runtimes, mapping and historian reconciliation; it does not replace Telegraf or InfluxDB. Live collection and historical repair have independent lifecycles; schema/mapping save actions never imply deployment or repair. Actual support is determined by probed capabilities, not optimistic version labels.

Accepted for the initial single-host Registry: SQLite metadata and envelope-encrypted secret storage (ADR-0002/0003). Accepted on 2026-11-30: the host-agent privilege boundary is Option B (separate restricted host agent) and initial packaging is Option B (single Go image serving the SPA), with a restricted Unix domain socket. Open decisions: agent protocol details and privilege model, runtime role mapping, capacity/device/log policy, base images and production digests, and later adapters/multi-host support. Exact dependency versions must be chosen and pinned when scaffolding, not invented in documentation.

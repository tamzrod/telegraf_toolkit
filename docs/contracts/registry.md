# Registry contract refinement (Phase 2)

Status: **Implemented for the Registry slice — interface contracts, persistence, secret store, authorized API, live probing and administrator-only credential binding (merged via PR #6).**
Task: P2-001 (Architecture decision gate and Registry contract inventory); persistence added by P2L-001, secret store by P2L-002, authorized API by P2L-003, live probing by P2L-004, probe hardening by P2L-006, credential binding by P2L-007.

This document narrows the Database Registry slice of the parent inventory into interface-level contracts. It does not define a wire format, REST route or authentication mechanism. [ADR-0002](../adr/0002-metadata-store-selection.md) (metadata store) and [ADR-0003](../adr/0003-secret-store-integration.md) (secret store) were **accepted by the human on 2026-10-21** and are now implemented: ADR-0002 persistence in `backend/internal/metadatastore` ([`docs/METADATA_STORE.md`](../METADATA_STORE.md)) and ADR-0003 envelope encryption in `backend/internal/secretstore` ([`docs/SECRET_STORE.md`](../SECRET_STORE.md)). The contracts are served by the authorized Registry API (`backend/internal/registryapi`, [`docs/REGISTRY_API.md`](../REGISTRY_API.md)), read-only live probing (`backend/internal/liveprobe`, [`docs/LIVE_PROBING.md`](../LIVE_PROBING.md)) and an administrator-only credential attachment binding. Current truthfulness notes: authentication is **static file-provisioned bearer tokens** (no issuance, expiry, rotation or OIDC/OAuth); capability outcomes are **projected from the detected edition**, not observed per capability, and write capability is not proven by a write; **InfluxDB 1.x is unverified**. ADR-0004 Option B and ADR-0005 Option B were **accepted on 2026-11-30** and are **not implemented**; see [`docs/contracts/runtime.md`](runtime.md).

Coverage in this refinement: **profile identity and scope**, **probed capabilities**, **credential references**, **sanitized errors** and **audit semantics**. Each section states what is fixed now (an invariant) versus what stays open until a decision is accepted.

## Status vocabulary

| Label | Meaning |
| --- | --- |
| **Fixed** | An invariant already established by `IDENTITY.md`, an accepted ADR or a cited design doc. Implementations must not contradict it. |
| **Interface** | A shape that may be declared and mocked now, but is explicitly provisional and not a frozen wire format. |
| **Open** | Blocked on an unaccepted decision; must not be frozen or persisted yet. |

## 1. Profile identity and scope

**Fixed invariants**

- A profile has a stable `connection_id` that is unique within the registry and never reused after deletion.
- A profile is **direction-neutral**: it may act as source, destination or both. Direction is assigned by the job or mapping that references it, never stored on the profile.
- A profile stores a **credential reference**, never a plaintext credential.
- Every profile carries a `mock` discriminator so synthetic entries can never be mistaken for a live registration.

**Interface shape (provisional)**

```text
ConnectionProfile
  connection_id      stable string identity
  display_name       human label; mock entries are prefixed "MOCK"
  family             product family (e.g. influxdb)
  major_version      integer major version label (a hint, not a capability claim)
  scope              LogicalScope
  capabilities       ProbedCapabilities
  credential_ref_id  opaque reference into a secret store
  health             SanitizedHealth
  mock               boolean discriminator
```

```text
LogicalScope (exactly one kind is set)
  kind = database-retention-policy   1.x: database + retention_policy
       | organization-bucket         2.x: organization + bucket
       | database                    3.x: database
```

**Open**

- Final field names, types and required/optional set.
- Whether a profile may hold multiple scopes.
- Site/plant grouping cardinality.
- Where the profile is persisted ([ADR-0002](../adr/0002-metadata-store-selection.md)).

**Rules**

- `major_version` is a **label only**. Capability decisions must read `capabilities`, never the version.
- The canonical scope string form is `<database>/<retention_policy>`, `<organization>/<bucket>` or `<database>`. It is a stable identity for comparison, not a display format.

## 2. Probed capabilities

**Fixed invariants**

- Capabilities are **probed per connection**, never inferred from `major_version`.
- Capabilities are evaluated **per side**: read/query capabilities for the source, write capabilities for the destination. A job is offered only when both sides satisfy their requirement.
- Probing performs **no writes** and uses scoped credentials.

**Interface shape (provisional)**

```text
ProbedCapabilities
  query_dialects    set of {influxql, flux, sql}
  write_protocols   set of {line-protocol, ...}
  schema_discovery  boolean
```

**Open**

- Capability matrix schema and the version/edition support matrix (ADR-E, not yet proposed).
- Probe result freshness/TTL and re-probe triggers (storage depends on ADR-0002).
- Final persistence/representation of `unsupported` versus `unknown` (storage depends on ADR-0002).
- Per-capability evidence: the live prober identifies the edition from real
  responses and then **projects** the capability vocabulary from that edition
  (see [`docs/LIVE_PROBING.md`](../LIVE_PROBING.md)). Observations that would
  justify each capability individually, and any proof of a write protocol, are
  not implemented.

**Probe outcome vocabulary (interface)**

A probe returns one of three outcomes per capability: `supported`, `unsupported` or `unknown`. `unknown` is deliberately distinct from `unsupported`: a probe that could not complete must never be recorded as a capability absence, and `unknown` is never treated as support.

**Edition variance (interface)**

Capability expectations are keyed by **edition**, not major version, so same-version editions may differ (for example a 2.x OSS versus a 2.x Cloud fixture, or a 3.x Core versus a 3.x Serverless fixture). The isolated fixture matrix lives in `backend/internal/registrycontract/probe.go`; every entry is a test expectation, not a live probe result.

**Rules**

- A capability gap is reported as an explicit, typed error (see [section 4](#4-sanitized-errors)), never as a silent fallback or a version assumption.
- Mock capability sets are labeled mock and must not be presented as live probe results.

## 3. Credential references

**Fixed invariants**

- A profile and any job store a credential **reference**, never a secret value.
- Secret values are write-only from the UI and resolved only server-side or in an authorized agent/worker.
- No secret value may appear in API responses, logs, exports, TOML revisions, URLs, browser storage or Git.
- A reference carries a role: `read`, `write` or `admin`. Source reads prefer `read`; destination writes use a restricted `write` reference.

**Interface shape (provisional)**

```text
CredentialRef
  credential_ref_id  opaque stable identifier
  alias              human label
  role               read | write | admin
  fingerprint        non-reversible verification token (algorithm Open)
  last_rotated       timestamp metadata
  expires_at         optional timestamp metadata
  mock               boolean discriminator
```

**Open**

- Secret-store integration and encryption-key management ([ADR-0003](../adr/0003-secret-store-integration.md)).
- Fingerprint/verification algorithm.
- Rotation/expiry semantics and in-flight job handling.
- Dependency-inspection query shape.

**Rules**

- A `CredentialRef` never contains a value field. Any adapter that would return a value is out of contract. ADR-0003 is accepted and implemented by the envelope-encrypted secret store (`backend/internal/secretstore`, see [`docs/SECRET_STORE.md`](../SECRET_STORE.md)); the store resolves values server-side only and never returns one across the API boundary.
- Mock references are clearly labeled and point to no real store.
- `SecretResolver`/`SecretWriter` are implemented by the real store. `BlockedSecretResolver`/`BlockedSecretWriter` remain the fail-closed default when no master key is provisioned, so a backend without a key cannot store or resolve a value.
- A `Redactor` removes credential-bearing URLs and known literals from text bound for logs, exports or API responses. It is a defensive layer, not a licence to handle a value.
- Credential rotation follows add → validate → reassign → revoke. The old reference must never be revoked before the new one is validated, and unrelated dependents must not be reassigned.

## 4. Sanitized errors

**Fixed invariants**

- Errors surfaced to the browser or logs are **sanitized**: no secret values, tokens, passwords or credential-bearing URLs.
- A failed TLS validation is visible and is never silently bypassed.
- Endpoint validation is SSRF-aware.

**Interface shape (provisional)**

```text
SanitizedError
  code       stable machine code (e.g. unsupported-capability, tls-validation-failed)
  message    human-readable, secret-free
  detail     optional non-secret context
```

**Error codes (provisional)**

| Code | Meaning |
| --- | --- |
| `unsupported-capability` | The connection lacks a required dialect or write protocol |
| `source-destination-not-distinct` | Source and destination resolve to the same connection and scope |
| `selection-incomplete` | A required side was not selected |
| `tls-validation-failed` | TLS verification failed and was not bypassed |
| `endpoint-rejected` | The endpoint failed SSRF-aware validation |
| `profile-not-found` | No profile (or mock capability set) matches the requested identity |
| `credential-reference-not-found` | No credential reference matches the requested identity |
| `duplicate-profile` | A profile with the same `connection_id` already exists |
| `invalid-profile` | A profile is missing a required identity, family or reference |
| `scope-incomplete` | A logical scope is missing the fields its kind requires |
| `credential-role-mismatch` | A reference role is incompatible with the requested direction |
| `secret-material-rejected` | A serialized contract carried secret-like material |

**Open**

- Final code set and stability guarantees.
- Where errors are persisted, if at all (depends on ADR-0002).

**Rules**

- Sanitization is enforced server-side. UI visibility is not an authorization boundary.
- An error must never embed the rejected credential, even partially.

## 5. Audit semantics

**Fixed invariants**

- Audit records **who** did **what** to **which reference**, with an outcome and timestamp, and never records a secret value.
- Audit events reference other entities by ID (profile, credential reference, job, mapping, runtime).
- Backend authorization is authoritative; the UI does not enforce it.

**Interface shape (provisional)**

```text
AuditEvent
  actor          identity reference (identity source Open)
  action         verb (e.g. profile.create, credential.rotate, job.run)
  target_kind    profile | credential_ref | job | mapping | runtime
  target_id      reference ID
  outcome        succeeded | failed | denied
  at             timestamp
  correlation_id optional cross-module correlation token
```

**Open**

- Event schema, retention and immutability mechanism (depends on ADR-0002).
- Actor identity source (depends on the authentication mechanism, not yet decided).
- Correlation/ID conventions across modules.

**Rules**

- A credential-related audit event records the **reference**, never the value, in any field including `detail`.
- Mock audit events are labeled mock and are not evidence of a real action.

## Cross-cutting rules

- **Invariants are fixed; shapes are provisional.** Nothing in the "Interface shape" blocks is a frozen wire format, Go type, REST route or database schema.
- **Source and destination are always explicit and distinct.** No default or hard-coded side.
- **No secrets anywhere.** No contract, example or export in this document contains a credential value, token or credential-bearing URL.
- **Mock is labeled.** Every synthetic profile, capability set, reference and audit event carries `mock: true` and is visibly labeled.
- **`COUNT_MATCH` ≠ `VERIFIED`** remains governed by [`docs/SYNCHRONIZATION.md`](../SYNCHRONIZATION.md) and is unaffected by this refinement.

## Verification evidence

- Coverage: profile identity/scope, probed capabilities, credential references, sanitized errors and audit semantics are each fixed/interface/open separated.
- ADR-0002 (SQLite metadata store) is **Accepted and implemented** for profile, credential-reference and audit persistence; see [`docs/METADATA_STORE.md`](../METADATA_STORE.md) and the P2L-001 evidence. ADR-0003 (secret store) is **Accepted and implemented** by the envelope-encrypted secret store (`backend/internal/secretstore`, P2L-002); values are stored and resolved server-side only, and the browser never receives one. The authorized API (P2L-003/P2L-007), live probing (P2L-004/P2L-006) and the browser live view (P2L-005) were merged via PR #6 on 2026-10-21.
- No credentials, tokens or secret values appear in this document.
- Runtime tests: interface-level tests accompany the backend declarations; persistence tests accompany `backend/internal/metadatastore`; see the archived task evidence.

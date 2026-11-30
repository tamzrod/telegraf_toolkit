# Telegraf Toolkit Context Index

ICC is a lightweight context cache. Start with `ICC/context/project.md`; follow its source references only as necessary. Do not construct deep nodes before implementation creates real boundaries.

## Initial semantic routes
- Project and architecture — `IDENTITY.md`, `docs/ARCHITECTURE.md`
- Database registry/security — `docs/DATABASE_REGISTRY.md`
- Persistent control-plane metadata store (ADR-0002) — `docs/METADATA_STORE.md`, `backend/internal/metadatastore/`
- Envelope-encrypted credential secret store (ADR-0003) — `docs/SECRET_STORE.md`, `backend/internal/secretstore/`
- Authorized Registry HTTP API (credential-to-profile binding enforced) — `docs/REGISTRY_API.md`, `backend/internal/registryapi/`, `backend/internal/authz/`
- Live capability probing (read-only, SSRF-protected, DNS-pinned) — `docs/LIVE_PROBING.md`, `backend/internal/liveprobe/`
- Live Registry UI integration — `docs/LIVE_UI.md`, `ui/src/features/databases/`, `ui/src/hooks/useLiveRegistry.ts`
- Phase 2 registry interface contracts and decision gate — `docs/contracts/registry.md`, `docs/decisions/phase-2-architecture-gate.md`, `docs/decisions/phase-2-integration-handoff.md`
- Phase 3 Canonical Mapper entry contract — `docs/contracts/canonical-mapper.md`
- Phase 3 schema-discovery architecture gate (open, human decision) — `docs/decisions/phase-3-schema-discovery-gate.md`
- Dual-database canonical mapping — `docs/CANONICAL_MAPPING.md`
- Telegraf runtimes and configuration — `docs/FRONTEND_ARCHITECTURE.md`, `docs/adr/0001-official-telegraf-and-version-pinning.md`, `docs/contracts/pipeline.md`
- Phase 5 runtime/agent boundary (accepted, partially implemented) — `docs/contracts/runtime.md`, `docs/decisions/phase-5-architecture-gate.md`, `docs/adr/0004-host-agent-privilege-boundary.md`, `docs/adr/0005-initial-production-packaging.md`
- Restricted host agent transport and allow-list — `docs/HOST_AGENT.md`, `backend/internal/hostagent/`, `backend/cmd/hostagent/`
- Historical reconciliation — `docs/SYNCHRONIZATION.md`
- UI and delivery — `docs/UI_DESIGN.md`, `docs/ROADMAP.md`

Each future node must cite its supporting source paths and audited commit. Changed HEAD alone does not invalidate unrelated nodes.

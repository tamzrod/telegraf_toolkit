# P5-FU-001 Acceptance Matrix

**Task:** P5-FU-001-runtime-security-integrity.md  
**Branch:** phase-5/corrective-integration  
**Baseline:** 01acb5de9b58e96b5ab0c299bda0a5435215cddf  
**Date:** 2026-12-08

## Acceptance Criteria

| # | Criterion | Source | Current State | Required Action |
|---|-----------|--------|---------------|-----------------|
| 1 | Enforce managed marker + runtime ID + exact installation agent ID at lookup | PM-006, runtime.md §3 | `isManaged()` checks managed label + runtime ID but NOT agent ID | Add agent ID verification to `isManaged()` |
| 2 | Refuse ambiguity and stale generations at lookup and before side effects | PM-006, runtime.md §6.3 | `requireManaged()` checks generation fencing; `findRuntimeContainer()` selects highest generation | Verify agent ID is checked before generation fencing |
| 3 | Use immutable per-generation protected tmpfs configuration paths | PM-007, runtime.md §14.1 | `writeRuntimeConfig()` writes to `{ConfigRoot}/{runtimeID}/telegraf.conf` — NOT per-generation | Change to `{ConfigRoot}/{runtimeID}/g{generation}/telegraf.conf` |
| 4 | Observe the actual mounted generation and verify image/config/ownership identity | PM-007, runtime.md §5 | `observeContainerID()` reads config digest from `{ConfigRoot}/{runtimeID}/telegraf.conf` | Update to read from per-generation path |
| 5 | Failed create/start/convergence must preserve the old collector, its actual bytes and digest | PM-006, runtime.md §6.4 | `apply()` removes failed new container but preserves old container | Verify old container config is not touched during failed replacement |
| 6 | Clean only owned failed attempts | PM-006, runtime.md §6.4 | `apply()` calls `removeContainer()` on failed new container | Verify cleanup only removes the failed attempt, not the old container |
| 7 | Test failed replacement, restart, duplicate generation and foreign-agent/ambiguous ownership | PM-006 | Tests exist in `docker_test.go` | Add tests for agent ID mismatch, per-generation config paths |
| 8 | Document bounded overlap, resource accounting and duplicate-poll/write risk (OE-006) | OE-006 | Not documented | Add documentation to runtime.md or a new doc |
| 9 | Protect logs during initial startup, failed replacement, rotation and agent restart | PM-008, runtime.md §8 | `Logs()` redacts secrets; `redact()` uses in-memory secrets map | Verify redaction covers all log paths |
| 10 | Use exact-value coverage where safe and fail closed when unknown | PM-008, runtime.md §8 | `redact()` replaces exact secret values; `Sanitize()` redacts references | Verify fail-closed behavior when secret is unknown |
| 11 | Never persist plaintext secrets for redaction | PM-008, runtime.md §14 | Secrets stored in-memory only (`e.secrets` map) | Verify no persistence |
| 12 | Use structured sanitized error codes | PM-009, runtime.md §6.1 | `NewError()` uses `Sanitize()`; error codes defined in runtimecontract | Verify all error paths use sanitized codes |
| 13 | Include daemon failures, observations, audit and operation records | PM-009, runtime.md §10 | Audit exists in `audit.go`; observations in `observeContainerID()` | Verify all paths are audited |
| 14 | Sentinel tests for all boundaries and cross-runtime isolation | PM-009, runtime.md §9 | `docker_bounds_test.go` exists | Verify isolation tests exist |
| 15 | Verify independent runtime admission/concurrency/fencing with focused tests | PM-009, runtime.md §6.3, §9 | `admit()` checks capacity; fencing in `requireManaged()` | Add focused tests for admission and fencing |
| 16 | Retain the narrow Docker client; no general Docker proxy or SDK replacement (OE-002) | OE-002 | `docker_client.go` is narrow | Verify no broad refactor |
| 17 | Move fake-only helpers to test files only if usage confirms safe and directly related (OE-003) | OE-003 | Helpers in `docker.go` | Verify no fake-only helpers in production code |

## Implementation Plan

1. **Criterion 1-2:** Add agent ID check to `isManaged()` and verify it's checked before generation fencing
2. **Criterion 3-4:** Change config path to per-generation: `{ConfigRoot}/{runtimeID}/g{generation}/telegraf.conf`
3. **Criterion 5-6:** Verify failed replacement preserves old container; add tests
4. **Criterion 7:** Add tests for agent ID mismatch, per-generation config
5. **Criterion 8:** Document overlap risk (OE-006)
6. **Criterion 9-11:** Verify log redaction and secret handling
7. **Criterion 12-13:** Verify error sanitization and audit coverage
8. **Criterion 14-15:** Add focused tests for admission, fencing, isolation
9. **Criterion 16-17:** Verify no broad refactor or fake helpers in production

## Verification Commands

```bash
# Run hostagent tests
cd backend && go test ./internal/hostagent/... -v

# Run with Docker tests enabled (if Docker available)
TELEGRAF_TOOLKIT_DOCKER_TESTS=1 go test ./internal/hostagent/... -v

# Check for race conditions
go test -race ./internal/hostagent/...

# Verify build
go build ./cmd/hostagent/...
```

# P5-FU-002 Acceptance Matrix

**Task:** P5-FU-002-operational-backend.md  
**Branch:** phase-5/corrective-integration  
**Baseline:** 01acb5de9b58e96b5ab0c299bda0a5435215cddf  
**Date:** 2026-12-08

## Acceptance Criteria

| # | Criterion | Source | Current State | Required Action |
|---|-----------|--------|---------------|-----------------|
| 1 | Wire existing protected envelope secret resolver into actual API startup | PM-014, runtime.md §14 | `attachSecretStore()` exists in main.go but only attaches to registry service, NOT to runtime service | Wire secret store to runtime service in `openRuntimeAPI()` |
| 2 | Missing prerequisites fail closed; no new secret store | PM-014, runtime.md §14 | `attachSecretStore()` fails closed when key unavailable | Verify runtime service also fails closed |
| 3 | Verify real wiring with synthetic sentinel references | PM-014 | Tests exist in `secret_test.go` | Add integration test for API startup wiring |
| 4 | Verify revocation/rotation, stale plan, exact binding and no leakage | PM-014, runtime.md §14.2-14.3 | `stalePlan()` exists; `bindSecrets()` enforces exact binding | Verify tests cover all scenarios |
| 5 | Wire startup recovery of persisted in-flight operations | PM-015, runtime.md §6.5 | `Recover()` exists in service but NOT called at startup | Call `Recover()` in API startup |
| 6 | Fresh bounded agent inspection and report-only reconciliation | PM-015, runtime.md §5 | `Reconcile()` exists but NOT called at startup | Call `Reconcile()` at startup (report-only) |
| 7 | Mark unavailable or stale observations unknown/nonhealthy | PM-015, runtime.md §5 | Need to verify observation freshness handling | Verify observation staleness is marked |
| 8 | Ensure agent restart/sequence handling does not reject all fresh observations | PM-015, runtime.md §6.5 | Need to verify sequence handling | Verify agent restart handling |
| 9 | Use simplest existing service paths; on-demand bounded inspection | PM-015 | `Reconcile()` is on-demand | Verify no background orchestration added |
| 10 | No event bus, new scheduler, auto-repair or implicit runtime start | PM-015 | Need to verify | Verify no new infrastructure added |
| 11 | Test startup recovery, observation refresh after restart/outage, no replay | PM-015 | Tests exist in `service_test.go` | Add tests for startup recovery |
| 12 | Test RBAC and unaffected runtimes | PM-015 | Tests exist | Verify RBAC tests cover recovery |
| 13 | Retain existing SQLite and separate audit storage unless necessary fix demonstrated | OE-007 | SQLite exists | Verify no storage changes |

## Implementation Plan

1. **Criterion 1-2:** Wire secret store to runtime service in `openRuntimeAPI()`
   - Add `SetSecrets()` call after service creation
   - Verify fail-closed behavior when key unavailable

2. **Criterion 3-4:** Add integration test for secret resolver wiring
   - Test synthetic sentinel references
   - Test revocation/rotation scenarios
   - Test stale plan detection
   - Test exact binding enforcement
   - Test no leakage

3. **Criterion 5-6:** Wire startup recovery and reconciliation
   - Call `Recover()` after service creation in `openRuntimeAPI()`
   - Call `Reconcile()` at startup (report-only, no auto-repair)
   - Log recovery results

4. **Criterion 7-8:** Verify observation freshness and agent restart handling
   - Check observation staleness marking
   - Verify agent sequence handling doesn't reject fresh observations

5. **Criterion 9-10:** Verify no new infrastructure
   - Confirm on-demand inspection only
   - Confirm no event bus, scheduler, auto-repair or implicit start

6. **Criterion 11-12:** Add tests for startup recovery
   - Test recovery after API restart
   - Test observation refresh after outage
   - Test no replay of mutations
   - Test RBAC during recovery
   - Test unaffected runtimes

7. **Criterion 13:** Verify no storage changes
   - Confirm SQLite and audit storage unchanged

## Verification Commands

```bash
# Run runtimeservice tests
cd backend && go test ./internal/runtimeservice/... -v

# Run with race detector
go test -race ./internal/runtimeservice/...

# Run API tests
go test ./cmd/api/... -v

# Verify build
go build ./cmd/api/...

# Check for new dependencies
go list -m all | grep -v "github.com/tamzrod/telegraf_toolkit"
```

## Current Source Validation

### Secret Resolver Wiring (Criterion 1-2)

**Current state:**
- `attachSecretStore()` in main.go:130 attaches secret store to registry service only
- `openRuntimeAPI()` in main.go:161 creates runtime service but does NOT attach secret store
- `runtimeservice.Service.SetSecrets()` exists at service.go:150 but is never called from main.go

**Required change:**
- Add secret store attachment to runtime service in `openRuntimeAPI()`
- Fail closed if key unavailable (same as registry service)

### Startup Recovery (Criterion 5-6)

**Current state:**
- `runtimeservice.Service.Recover()` exists at service.go:548
- `runtimeservice.Service.Reconcile()` exists at service.go:441
- Neither is called from `openRuntimeAPI()` or main.go

**Required change:**
- Call `Recover()` after service creation
- Call `Reconcile()` at startup (report-only)
- Log results for operational visibility

### Observation Freshness (Criterion 7-8)

**Need to verify:**
- How observations are marked stale/unavailable
- How agent restart affects observation sequence
- Whether fresh observations are correctly accepted after agent restart

### No New Infrastructure (Criterion 9-10)

**Need to verify:**
- No event bus added
- No new scheduler added
- No auto-repair logic added
- No implicit runtime start added

## Risks and Limitations

1. **Secret resolver wiring:** Must ensure runtime service fails closed when secret store unavailable, matching registry service behavior.

2. **Startup recovery:** Must ensure recovery does not replay mutations or cause duplicate side effects.

3. **Reconciliation:** Must ensure reconciliation is report-only and does not auto-repair or implicitly start runtimes.

4. **Agent restart:** Must ensure agent restart does not cause all fresh observations to be rejected.

5. **Testing:** Integration tests require careful setup to avoid false positives or negatives.

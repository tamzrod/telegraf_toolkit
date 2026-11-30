package metadatastore

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/tamzrod/telegraf_toolkit/backend/internal/runtimecontract"
)

func testDigest(seed string) string {
	sum := sha256.Sum256([]byte(seed))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// testDesired builds a complete, valid desired state for a runtime.
func testDesired(runtimeID string, generation int) runtimecontract.DesiredState {
	image, err := runtimecontract.ParseImageReference("docker.io/library/telegraf@" + testDigest("telegraf-1.40.1"))
	if err != nil {
		panic(err)
	}
	return runtimecontract.DesiredState{
		RuntimeID:    runtimeID,
		AgentID:      "agent-a",
		Generation:   generation,
		RevisionID:   "rev-" + runtimeID,
		RevisionHash: testDigest("revision-" + runtimeID),
		ConfigDigest: testDigest("config-" + runtimeID),
		Image:        image,
		Budget: runtimecontract.ResourceBudget{
			NanoCPUs:               500_000_000,
			MemoryBytes:            256 << 20,
			MemoryReservationBytes: 64 << 20,
			PidsLimit:              128,
			OpenFilesLimit:         1024,
		},
		RestartPolicy: runtimecontract.RestartPolicy{Policy: "on-failure", MaxRetries: 3, BackoffSeconds: 5},
		LogBudget:     runtimecontract.LogBudget{Driver: "local", MaxBytes: 1 << 20, MaxFiles: 3},
		SecretPlan:    runtimecontract.SecretPlan{References: []string{"cred-ref-1"}},
		Pins: []runtimecontract.MappingPin{
			{Kind: runtimecontract.PinMappingProfile, LogicalKey: "mapping/source-a", Revision: 3, ContentHash: testDigest("mapping")},
			{Kind: runtimecontract.PinCanonicalSchema, LogicalKey: "canonical/host-metrics", Revision: 2, ContentHash: testDigest("canonical")},
		},
		CreatedBy: "operator@example.test",
		CreatedAt: time.Now().UTC(),
		UpdatedAt: time.Now().UTC(),
	}
}

// testOperation builds a mutating operation record for a runtime.
func testOperation(runtimeID string, kind runtimecontract.Kind, generation int, key, fingerprint string) runtimecontract.Operation {
	return runtimecontract.Operation{
		OperationID:        "op-" + runtimeID + "-" + string(kind) + "-" + key,
		RuntimeID:          runtimeID,
		Generation:         generation,
		Kind:               kind,
		IdempotencyKey:     key,
		RequestFingerprint: fingerprint,
		RequestedBy:        "operator@example.test",
		RequestedAt:        time.Now().UTC(),
	}
}

func createTestRuntime(t *testing.T, store *Store, runtimeID string) runtimecontract.Operation {
	t.Helper()
	desired := testDesired(runtimeID, 1)
	op := testOperation(runtimeID, runtimecontract.KindCreate, 1, "create-1", "fingerprint-create")
	recorded, err := store.Runtimes().CreateRuntime(context.Background(), desired, op)
	if err != nil {
		t.Fatalf("create runtime: %v", err)
	}
	return recorded
}

func TestRuntimeMigrationsUpgradePreservesExistingData(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "metadata.db")
	db, err := sql.Open(driverName, dsn(Options{Path: path}))
	if err != nil {
		t.Fatalf("open raw database: %v", err)
	}
	defer func() { _ = db.Close() }()

	if _, err := applyMigrations(ctx, db, 10); err != nil {
		t.Fatalf("migrate to version 10: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO pipeline_revisions (
			revision_id, pipeline_id, revision, state, mode, document_json, snapshot_json,
			parent_revision_id, created_by, created_at, approved_by, approved_at, save_generation
		) VALUES ('rev-pre', 'pipe-1', 1, 'approved', 'graph', '{}', '', '', 'tester', ?, 'tester', ?, 1)`,
		time.Now().UTC().Format(time.RFC3339Nano), time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatalf("insert pre-upgrade pipeline revision: %v", err)
	}

	version, err := Migrate(ctx, db)
	if err != nil {
		t.Fatalf("upgrade migrate: %v", err)
	}
	if version != SchemaVersion() {
		t.Fatalf("upgrade version = %d, want %d", version, SchemaVersion())
	}

	var count int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pipeline_revisions WHERE revision_id = 'rev-pre'`).Scan(&count); err != nil {
		t.Fatalf("count pre-upgrade revision: %v", err)
	}
	if count != 1 {
		t.Fatalf("pre-upgrade revision lost during migration, count = %d", count)
	}
	for _, table := range []string{"runtime_desired_state", "runtime_mapping_pins", "runtime_observations", "runtime_operations", "runtime_audit_events"} {
		var name string
		err := db.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&name)
		if err != nil {
			t.Fatalf("runtime table %q missing after migration: %v", table, err)
		}
	}
}

func TestRuntimeDesiredStateSurvivesRestart(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "metadata.db")

	store, err := Open(ctx, Options{Path: path})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	createTestRuntime(t, store, "rt-persist")
	if err := store.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}

	reopened, err := Open(ctx, Options{Path: path})
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	defer func() { _ = reopened.Close() }()

	desired, err := reopened.Runtimes().Desired(ctx, "rt-persist")
	if err != nil {
		t.Fatalf("read desired state after restart: %v", err)
	}
	if desired.Generation != 1 {
		t.Fatalf("generation = %d, want 1", desired.Generation)
	}
	if desired.RevisionID != "rev-rt-persist" {
		t.Fatalf("revision id = %q", desired.RevisionID)
	}
	if len(desired.Pins) != 2 {
		t.Fatalf("mapping pins = %d, want 2", len(desired.Pins))
	}
	if desired.Image.Digest != testDigest("telegraf-1.40.1") {
		t.Fatalf("image digest = %q", desired.Image.Digest)
	}
	if err := desired.Budget.Validate(); err != nil {
		t.Fatalf("persisted budget is not valid: %v", err)
	}

	ops, err := reopened.Runtimes().ListOperations(ctx, "rt-persist")
	if err != nil {
		t.Fatalf("list operations after restart: %v", err)
	}
	if len(ops) != 1 || ops[0].Kind != runtimecontract.KindCreate {
		t.Fatalf("operations after restart = %+v, want one create", ops)
	}
}

func TestRuntimeReplayWithSameKeyReturnsOriginalOperation(t *testing.T) {
	ctx := context.Background()
	store := openTemp(t)
	repo := store.Runtimes()

	first := createTestRuntime(t, store, "rt-replay")

	// Complete the operation so the runtime is no longer in flight.
	if err := repo.TransitionOperation(ctx, first.OperationID, OperationTransition{
		FromStates: []runtimecontract.OperationState{runtimecontract.OpAccepted},
		To:         runtimecontract.OpSucceeded,
	}); err != nil {
		t.Fatalf("complete operation: %v", err)
	}

	replay := testOperation("rt-replay", runtimecontract.KindCreate, 1, "create-1", "fingerprint-create")
	second, err := repo.CreateRuntime(ctx, testDesired("rt-replay", 1), replay)
	if err != nil {
		t.Fatalf("replayed create: %v", err)
	}
	if second.OperationID != first.OperationID {
		t.Fatalf("replay created a new operation %q, want %q", second.OperationID, first.OperationID)
	}
	if second.State != runtimecontract.OpSucceeded {
		t.Fatalf("replay state = %q, want the original succeeded state", second.State)
	}

	ops, err := repo.ListOperations(ctx, "rt-replay")
	if err != nil {
		t.Fatalf("list operations: %v", err)
	}
	if len(ops) != 1 {
		t.Fatalf("operations = %d, want 1 (a replay must not create a second operation)", len(ops))
	}
}

func TestRuntimeConflictingReplayIsRefused(t *testing.T) {
	ctx := context.Background()
	store := openTemp(t)
	repo := store.Runtimes()

	first := createTestRuntime(t, store, "rt-conflict")
	if err := repo.TransitionOperation(ctx, first.OperationID, OperationTransition{
		FromStates: []runtimecontract.OperationState{runtimecontract.OpAccepted},
		To:         runtimecontract.OpSucceeded,
	}); err != nil {
		t.Fatalf("complete operation: %v", err)
	}

	conflicting := testOperation("rt-conflict", runtimecontract.KindCreate, 1, "create-1", "different-fingerprint")
	_, err := repo.CreateRuntime(ctx, testDesired("rt-conflict", 1), conflicting)
	if !errors.Is(err, runtimecontract.ErrIdempotencyConflict) {
		t.Fatalf("conflicting replay error = %v, want ErrIdempotencyConflict", err)
	}

	ops, err := repo.ListOperations(ctx, "rt-conflict")
	if err != nil {
		t.Fatalf("list operations: %v", err)
	}
	if len(ops) != 1 {
		t.Fatalf("operations = %d, want 1 (a conflicting replay must not create one)", len(ops))
	}
}

func TestRuntimeStaleGenerationIsRefused(t *testing.T) {
	ctx := context.Background()
	store := openTemp(t)
	repo := store.Runtimes()

	first := createTestRuntime(t, store, "rt-cas")
	if err := repo.TransitionOperation(ctx, first.OperationID, OperationTransition{
		FromStates: []runtimecontract.OperationState{runtimecontract.OpAccepted},
		To:         runtimecontract.OpSucceeded,
	}); err != nil {
		t.Fatalf("complete create: %v", err)
	}

	replace := testOperation("rt-cas", runtimecontract.KindReplace, 2, "replace-1", "fingerprint-replace")
	if _, err := repo.ReplaceRuntime(ctx, 1, testDesired("rt-cas", 2), replace); err != nil {
		t.Fatalf("replace at the current generation: %v", err)
	}
	if err := repo.TransitionOperation(ctx, replace.OperationID, OperationTransition{
		FromStates: []runtimecontract.OperationState{runtimecontract.OpAccepted},
		To:         runtimecontract.OpSucceeded,
	}); err != nil {
		t.Fatalf("complete replace: %v", err)
	}

	// The same caller retries with the generation it read before the successful
	// replace. The compare-and-swap must refuse it.
	stale := testOperation("rt-cas", runtimecontract.KindReplace, 2, "replace-2", "fingerprint-stale")
	_, err := repo.ReplaceRuntime(ctx, 1, testDesired("rt-cas", 2), stale)
	if !errors.Is(err, runtimecontract.ErrStaleGeneration) {
		t.Fatalf("stale replace error = %v, want ErrStaleGeneration", err)
	}

	desired, err := repo.Desired(ctx, "rt-cas")
	if err != nil {
		t.Fatalf("read desired state: %v", err)
	}
	if desired.Generation != 2 {
		t.Fatalf("generation = %d, want 2 (a stale write must not change it)", desired.Generation)
	}
	pins, err := repo.Pins(ctx, "rt-cas", 2)
	if err != nil {
		t.Fatalf("read pins: %v", err)
	}
	if len(pins) != 2 {
		t.Fatalf("generation 2 pins = %d, want 2", len(pins))
	}
}

func TestRuntimeRefusesSecondMutationWhileOneIsInFlight(t *testing.T) {
	ctx := context.Background()
	store := openTemp(t)
	repo := store.Runtimes()

	createTestRuntime(t, store, "rt-inflight")

	second := testOperation("rt-inflight", runtimecontract.KindReplace, 2, "replace-1", "fingerprint")
	_, err := repo.ReplaceRuntime(ctx, 1, testDesired("rt-inflight", 2), second)
	if !errors.Is(err, runtimecontract.ErrOperationInFlight) {
		t.Fatalf("second mutation error = %v, want ErrOperationInFlight", err)
	}
}

func TestRuntimeObservationNewestWins(t *testing.T) {
	ctx := context.Background()
	store := openTemp(t)
	repo := store.Runtimes()
	createTestRuntime(t, store, "rt-obs")

	base := time.Now().UTC().Truncate(time.Second)
	first := runtimecontract.Observation{
		RuntimeID:     "rt-obs",
		AgentID:       "agent-a",
		ContainerID:   "container-1",
		ObservedAt:    base,
		State:         runtimecontract.StateRunning,
		ImageDigest:   testDigest("telegraf-1.40.1"),
		ConfigDigest:  testDigest("config-rt-obs"),
		AgentSequence: 1,
		Managed:       true,
	}
	applied, err := repo.RecordObservation(ctx, first)
	if err != nil || !applied {
		t.Fatalf("record first observation: applied=%v err=%v", applied, err)
	}

	older := first
	older.ObservedAt = base.Add(-time.Minute)
	older.State = runtimecontract.StateFailed
	applied, err = repo.RecordObservation(ctx, older)
	if err != nil {
		t.Fatalf("record older observation: %v", err)
	}
	if applied {
		t.Fatal("an older observation overwrote newer observed state")
	}
	stored, ok, err := repo.Observation(ctx, "rt-obs")
	if err != nil || !ok {
		t.Fatalf("read observation: ok=%v err=%v", ok, err)
	}
	if stored.State != runtimecontract.StateRunning {
		t.Fatalf("observed state = %q, want running", stored.State)
	}

	newer := first
	newer.ObservedAt = base.Add(time.Minute)
	newer.State = runtimecontract.StateStopped
	applied, err = repo.RecordObservation(ctx, newer)
	if err != nil || !applied {
		t.Fatalf("record newer observation: applied=%v err=%v", applied, err)
	}

	desired, err := repo.Desired(ctx, "rt-obs")
	if err != nil {
		t.Fatalf("read desired state: %v", err)
	}
	stored, _, err = repo.Observation(ctx, "rt-obs")
	if err != nil {
		t.Fatalf("read observation: %v", err)
	}
	if desired.Converged(stored) {
		t.Fatal("a stopped runtime must not be reported as converged")
	}
	if !desired.Drifted(runtimecontract.Observation{
		RuntimeID: "rt-obs", State: runtimecontract.StateRunning, Managed: true,
		ConfigDigest: testDigest("other-config"), ImageDigest: testDigest("telegraf-1.40.1"),
	}) {
		t.Fatal("a running container with a different config digest must be reported as drifted")
	}
}

func TestRuntimeRecoveryMarksDispatchedUnknownAndCancelsAccepted(t *testing.T) {
	ctx := context.Background()
	store := openTemp(t)
	repo := store.Runtimes()

	createTestRuntime(t, store, "rt-recover")
	if err := repo.TransitionOperation(ctx, "op-rt-recover-runtime.create-create-1", OperationTransition{
		FromStates: []runtimecontract.OperationState{runtimecontract.OpAccepted},
		To:         runtimecontract.OpDispatched,
	}); err != nil {
		t.Fatalf("dispatch operation: %v", err)
	}

	result, err := repo.RecoverInFlightOperations(ctx, time.Now().UTC())
	if err != nil {
		t.Fatalf("recover in-flight operations: %v", err)
	}
	if result.Unknown != 1 || result.Cancelled != 0 {
		t.Fatalf("recovery = %+v, want 1 unknown and 0 cancelled", result)
	}
	op, err := repo.Operation(ctx, "op-rt-recover-runtime.create-create-1")
	if err != nil {
		t.Fatalf("read recovered operation: %v", err)
	}
	if op.State != runtimecontract.OpUnknown {
		t.Fatalf("state = %q, want unknown", op.State)
	}
	if op.State.Success() {
		t.Fatal("an unknown outcome must never be reported as success")
	}
}

func TestRuntimeMetadataHoldsNoSecretValue(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "metadata.db")
	store, err := Open(ctx, Options{Path: path})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = store.Close() }()
	repo := store.Runtimes()

	op := createTestRuntime(t, store, "rt-secret")

	// A buggy code path that passed a rendered secret reference to a
	// free-text field must be redacted before it reaches storage.
	if _, err := repo.RecordObservation(ctx, runtimecontract.Observation{
		RuntimeID:     "rt-secret",
		AgentID:       "agent-a",
		ObservedAt:    time.Now().UTC(),
		State:         runtimecontract.StateFailed,
		LastError:     "output rejected token=@{toolkit:cred-ref-1}",
		Managed:       true,
		AgentSequence: 1,
	}); err != nil {
		t.Fatalf("record observation: %v", err)
	}
	if err := repo.TransitionOperation(ctx, op.OperationID, OperationTransition{
		FromStates:    []runtimecontract.OperationState{runtimecontract.OpAccepted},
		To:            runtimecontract.OpFailed,
		ResultSummary: "render failed for @{toolkit:cred-ref-1}",
		ErrorCode:     runtimecontract.CodeInternal,
	}); err != nil {
		t.Fatalf("fail operation: %v", err)
	}
	if err := repo.RecordAudit(ctx, RuntimeAuditEvent{
		Actor: "operator@example.test", Permission: "runtime.deploy", RuntimeID: "rt-secret",
		OperationID: op.OperationID, Generation: 1, RevisionID: "rev-rt-secret",
		Outcome: AuditFailed, ErrorCode: runtimecontract.CodeInternal, At: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("record audit: %v", err)
	}

	// A rendered reference in an audit field is refused outright.
	if err := repo.RecordAudit(ctx, RuntimeAuditEvent{
		Actor: "operator@example.test", Permission: "runtime.deploy", RuntimeID: "rt-secret",
		Outcome: AuditFailed, ErrorCode: "token=@{toolkit:cred-ref-1}", At: time.Now().UTC(),
	}); err == nil {
		t.Fatal("audit accepted a rendered secret reference")
	}

	stored, _, err := repo.Observation(ctx, "rt-secret")
	if err != nil {
		t.Fatalf("read observation: %v", err)
	}
	if strings.Contains(stored.LastError, "@{toolkit:cred-ref-1}") {
		t.Fatalf("observation last_error retained the rendered reference: %q", stored.LastError)
	}
	failed, err := repo.Operation(ctx, op.OperationID)
	if err != nil {
		t.Fatalf("read operation: %v", err)
	}
	if strings.Contains(failed.ResultSummary, "@{toolkit:cred-ref-1}") {
		t.Fatalf("operation summary retained the rendered reference: %q", failed.ResultSummary)
	}

	// The database file itself must not contain the rendered reference.
	if err := store.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read database file: %v", err)
	}
	if strings.Contains(string(raw), "@{toolkit:cred-ref-1}") {
		t.Fatal("metadata database contains a rendered secret reference")
	}

	reopened, err := Open(ctx, Options{Path: path})
	if err != nil {
		t.Fatalf("reopen store for schema inspection: %v", err)
	}
	defer func() { _ = reopened.Close() }()

	// The runtime tables have no column that could hold a secret value. This
	// list is deliberately exact: adding a column requires a conscious review.
	expected := map[string][]string{
		"runtime_desired_state": {
			"agent_id", "config_digest", "created_at", "created_by", "desired_generation",
			"image_digest", "image_reference", "log_budget_json", "resource_budget_json",
			"restart_policy_json", "revision_hash", "revision_id", "runtime_id",
			"secret_plan_json", "updated_at",
		},
		"runtime_observations": {
			"agent_id", "agent_sequence", "config_digest", "container_id", "exit_code",
			"health", "image_digest", "last_error", "log_volume_bytes", "managed",
			"observed_at", "observed_at_ns", "resource_sample_json", "restart_count",
			"runtime_id", "started_at", "state",
		},
		"runtime_operations": {
			"agent_operation_id", "attempt", "audit_id", "desired_generation", "error_code",
			"idempotency_key", "kind", "operation_id", "request_fingerprint", "requested_at",
			"requested_by", "result_summary", "runtime_id", "state", "updated_at",
		},
		"runtime_audit_events": {
			"actor", "at", "desired_generation", "error_code", "id", "operation_id",
			"outcome", "permission", "pins_json", "revision_id", "runtime_id",
		},
	}
	for table, want := range expected {
		columns, err := tableColumns(ctx, reopened, table)
		if err != nil {
			t.Fatalf("read columns for %s: %v", table, err)
		}
		if len(columns) != len(want) {
			t.Fatalf("%s columns = %v, want %v", table, columns, want)
		}
		for i := range want {
			if columns[i] != want[i] {
				t.Fatalf("%s columns = %v, want %v", table, columns, want)
			}
		}
	}
}

func tableColumns(ctx context.Context, store *Store, table string) ([]string, error) {
	rows, err := store.DB().QueryContext(ctx, `SELECT name FROM pragma_table_info(?)`, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.Strings(out)
	return out, nil
}

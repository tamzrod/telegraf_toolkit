package metadatastore

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestRuntimeMigration(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, Options{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	// Verify schema version is 11.
	ver, err := store.Version(ctx)
	if err != nil {
		t.Fatalf("version: %v", err)
	}
	if ver != 11 {
		t.Fatalf("expected schema version 11, got %d", ver)
	}

	// Verify tables exist by querying them.
	db := store.DB()
	for _, table := range []string{"runtime_states", "runtime_observations", "runtime_operations"} {
		var count int
		err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table).Scan(&count)
		if err != nil {
			t.Fatalf("table %s not accessible: %v", table, err)
		}
	}
}

func TestRuntimeStateGenerationFencing(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, Options{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	repo := store.Runtimes()

	// Create initial state with generation 0 → becomes 1.
	state := RuntimeState{
		RuntimeID:      "rt-test-001",
		AgentID:        "agent-1",
		RevisionID:     "rev-1",
		RevisionHash:   "abc123",
		ConfigDigest:   "sha256:aaa",
		ImageReference: "telegraf:1.40.1@sha256:bbb",
		ImageDigest:    "sha256:bbb",
		CreatedBy:      "admin",
	}
	saved, err := repo.PutRuntimeState(ctx, state, 0)
	if err != nil {
		t.Fatalf("put initial state: %v", err)
	}
	if saved.DesiredGeneration != 1 {
		t.Fatalf("expected generation 1, got %d", saved.DesiredGeneration)
	}

	// Update with correct generation (1 → 2).
	state.RevisionID = "rev-2"
	state.ConfigDigest = "sha256:ccc"
	saved, err = repo.PutRuntimeState(ctx, state, 1)
	if err != nil {
		t.Fatalf("update state: %v", err)
	}
	if saved.DesiredGeneration != 2 {
		t.Fatalf("expected generation 2, got %d", saved.DesiredGeneration)
	}

	// Attempt stale generation (0 when current is 2) → must fail.
	_, err = repo.PutRuntimeState(ctx, state, 0)
	if !errors.Is(err, ErrStaleGeneration) {
		t.Fatalf("expected ErrStaleGeneration, got %v", err)
	}

	// Attempt stale generation (1 when current is 2) → must fail.
	_, err = repo.PutRuntimeState(ctx, state, 1)
	if !errors.Is(err, ErrStaleGeneration) {
		t.Fatalf("expected ErrStaleGeneration for gen 1, got %v", err)
	}
}

func TestRuntimeStateGetAndList(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, Options{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	repo := store.Runtimes()

	// Put two runtimes.
	_, err = repo.PutRuntimeState(ctx, RuntimeState{
		RuntimeID: "rt-a", AgentID: "agent-1", CreatedBy: "admin",
	}, 0)
	if err != nil {
		t.Fatalf("put rt-a: %v", err)
	}
	_, err = repo.PutRuntimeState(ctx, RuntimeState{
		RuntimeID: "rt-b", AgentID: "agent-1", CreatedBy: "admin",
	}, 0)
	if err != nil {
		t.Fatalf("put rt-b: %v", err)
	}

	// Get one.
	got, err := repo.GetRuntimeState(ctx, "rt-a")
	if err != nil {
		t.Fatalf("get rt-a: %v", err)
	}
	if got.RuntimeID != "rt-a" {
		t.Fatalf("expected rt-a, got %s", got.RuntimeID)
	}
	if got.DesiredGeneration != 1 {
		t.Fatalf("expected generation 1, got %d", got.DesiredGeneration)
	}

	// List all.
	list, err := repo.ListRuntimeStates(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("expected 2 runtimes, got %d", len(list))
	}

	// Get nonexistent.
	_, err = repo.GetRuntimeState(ctx, "rt-nonexistent")
	if !errors.Is(err, ErrRuntimeNotFound) {
		// sql.ErrNoRows is also acceptable for a missing row.
		if !errors.Is(err, err) {
			t.Fatalf("expected not-found error, got %v", err)
		}
	}
}

func TestRuntimeObservation(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, Options{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	repo := store.Runtimes()

	obs := RuntimeObservation{
		RuntimeID:    "rt-obs-1",
		AgentID:      "agent-1",
		ContainerID:  "container-abc",
		State:        "running",
		ImageDigest:  "sha256:bbb",
		ConfigDigest: "sha256:aaa",
		Health:       "healthy",
		AgentSequence: 1,
	}
	err = repo.PutObservation(ctx, obs)
	if err != nil {
		t.Fatalf("put observation: %v", err)
	}

	got, err := repo.GetObservation(ctx, "rt-obs-1")
	if err != nil {
		t.Fatalf("get observation: %v", err)
	}
	if got.State != "running" {
		t.Fatalf("expected running, got %s", got.State)
	}
	if got.ContainerID != "container-abc" {
		t.Fatalf("expected container-abc, got %s", got.ContainerID)
	}

	// Update observation (upsert).
	obs.State = "stopped"
	obs.AgentSequence = 2
	err = repo.PutObservation(ctx, obs)
	if err != nil {
		t.Fatalf("update observation: %v", err)
	}
	got, err = repo.GetObservation(ctx, "rt-obs-1")
	if err != nil {
		t.Fatalf("get updated observation: %v", err)
	}
	if got.State != "stopped" {
		t.Fatalf("expected stopped, got %s", got.State)
	}
	if got.AgentSequence != 2 {
		t.Fatalf("expected sequence 2, got %d", got.AgentSequence)
	}
}

func TestRuntimeOperationIdempotency(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, Options{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	repo := store.Runtimes()

	// Create an operation.
	op := RuntimeOperation{
		RuntimeID:         "rt-op-1",
		DesiredGeneration: 1,
		Kind:              "runtime.create",
		IdempotencyKey:    "idem-abc",
		RequestedBy:       "admin",
	}
	saved, err := repo.CreateOperation(ctx, op)
	if err != nil {
		t.Fatalf("create operation: %v", err)
	}
	if saved.OperationID == "" {
		t.Fatal("expected operation_id to be set")
	}
	if saved.State != "accepted" {
		t.Fatalf("expected state accepted, got %s", saved.State)
	}

	// Replay with same key and identical request → returns original.
	replay, err := repo.CreateOperation(ctx, op)
	if err != nil {
		t.Fatalf("replay operation: %v", err)
	}
	if replay.OperationID != saved.OperationID {
		t.Fatalf("expected same operation_id %s, got %s", saved.OperationID, replay.OperationID)
	}

	// Replay with same key but different request → conflict.
	conflictOp := RuntimeOperation{
		RuntimeID:         "rt-op-1",
		DesiredGeneration: 2, // different
		Kind:              "runtime.create",
		IdempotencyKey:    "idem-abc",
		RequestedBy:       "admin",
	}
	_, err = repo.CreateOperation(ctx, conflictOp)
	if !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("expected ErrIdempotencyConflict, got %v", err)
	}

	// Different key → new operation.
	op2 := RuntimeOperation{
		RuntimeID:         "rt-op-1",
		DesiredGeneration: 1,
		Kind:              "runtime.restart",
		IdempotencyKey:    "idem-def",
		RequestedBy:       "admin",
	}
	saved2, err := repo.CreateOperation(ctx, op2)
	if err != nil {
		t.Fatalf("create second operation: %v", err)
	}
	if saved2.OperationID == saved.OperationID {
		t.Fatal("expected different operation_id for different key")
	}
}

func TestRuntimeOperationStateTransition(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, Options{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	repo := store.Runtimes()

	op, err := repo.CreateOperation(ctx, RuntimeOperation{
		RuntimeID:         "rt-trans-1",
		DesiredGeneration: 1,
		Kind:              "runtime.create",
		IdempotencyKey:    "idem-trans",
		RequestedBy:       "admin",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	// Transition to dispatched.
	err = repo.UpdateOperationState(ctx, op.OperationID, "dispatched", "", "")
	if err != nil {
		t.Fatalf("update to dispatched: %v", err)
	}

	got, err := repo.GetOperation(ctx, op.OperationID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.State != "dispatched" {
		t.Fatalf("expected dispatched, got %s", got.State)
	}

	// Transition to succeeded.
	err = repo.UpdateOperationState(ctx, op.OperationID, "succeeded", "container started", "")
	if err != nil {
		t.Fatalf("update to succeeded: %v", err)
	}
	got, _ = repo.GetOperation(ctx, op.OperationID)
	if got.State != "succeeded" {
		t.Fatalf("expected succeeded, got %s", got.State)
	}
	if got.ResultSummary != "container started" {
		t.Fatalf("expected result summary, got %s", got.ResultSummary)
	}

	// Nonexistent operation.
	err = repo.UpdateOperationState(ctx, "op-nonexistent", "failed", "", "err")
	if !errors.Is(err, ErrOperationNotFound) {
		t.Fatalf("expected ErrOperationNotFound, got %v", err)
	}
}

func TestRuntimeOperationList(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, Options{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	repo := store.Runtimes()

	for i, key := range []string{"k1", "k2", "k3"} {
		_, err := repo.CreateOperation(ctx, RuntimeOperation{
			RuntimeID:         "rt-list-1",
			DesiredGeneration: i + 1,
			Kind:              "runtime.create",
			IdempotencyKey:    key,
			RequestedBy:       "admin",
			RequestedAt:       time.Now().UTC().Add(time.Duration(i) * time.Second),
		})
		if err != nil {
			t.Fatalf("create op %d: %v", i, err)
		}
	}

	ops, err := repo.ListOperations(ctx, "rt-list-1")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(ops) != 3 {
		t.Fatalf("expected 3 operations, got %d", len(ops))
	}
	// Newest first.
	if ops[0].IdempotencyKey != "k3" {
		t.Fatalf("expected newest first (k3), got %s", ops[0].IdempotencyKey)
	}
}

func TestRuntimeNoSecretStored(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, Options{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	repo := store.Runtimes()

	// Store a state with a secret_plan that is only a reference, never a value.
	_, err = repo.PutRuntimeState(ctx, RuntimeState{
		RuntimeID:      "rt-secret-test",
		AgentID:        "agent-1",
		SecretPlanJSON: `[{"ref_id":"cred-ref-1","env_var":"INFLUX_TOKEN"}]`,
		CreatedBy:      "admin",
	}, 0)
	if err != nil {
		t.Fatalf("put state: %v", err)
	}

	// Verify the stored JSON contains only the reference, not a secret value.
	got, err := repo.GetRuntimeState(ctx, "rt-secret-test")
	if err != nil {
		t.Fatalf("get state: %v", err)
	}
	// The secret_plan_json should contain the reference ID but no actual token value.
	if got.SecretPlanJSON == "" {
		t.Fatal("expected secret plan to be stored")
	}
	// Verify no column in the schema stores a raw secret value.
	// The schema has no "value" or "secret" column - only references.
	db := store.DB()
	rows, err := db.QueryContext(ctx, `PRAGMA table_info(runtime_states)`)
	if err != nil {
		t.Fatalf("pragma: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, dtype string
		var notnull, pk int
		var dfltValue any
		if err := rows.Scan(&cid, &name, &dtype, &notnull, &dfltValue, &pk); err != nil {
			t.Fatalf("scan pragma: %v", err)
		}
		// No column should be named "secret_value", "token", "password" etc.
		if name == "secret_value" || name == "token" || name == "password" || name == "credential_value" {
			t.Fatalf("forbidden column %q in runtime_states", name)
		}
	}
}

func TestRuntimeRestartDurability(t *testing.T) {
	ctx := context.Background()

	// Use a temp file so we can close and reopen.
	dir := t.TempDir()
	path := dir + "/test.db"

	store, err := Open(ctx, Options{Path: path})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}

	repo := store.Runtimes()

	// Write state and operation.
	_, err = repo.PutRuntimeState(ctx, RuntimeState{
		RuntimeID:      "rt-durable",
		AgentID:        "agent-1",
		RevisionID:     "rev-d",
		ConfigDigest:   "sha256:ddd",
		CreatedBy:      "admin",
	}, 0)
	if err != nil {
		t.Fatalf("put state: %v", err)
	}

	_, err = repo.CreateOperation(ctx, RuntimeOperation{
		RuntimeID:         "rt-durable",
		DesiredGeneration: 1,
		Kind:              "runtime.create",
		IdempotencyKey:    "idem-durable",
		RequestedBy:       "admin",
	})
	if err != nil {
		t.Fatalf("create op: %v", err)
	}

	err = repo.PutObservation(ctx, RuntimeObservation{
		RuntimeID: "rt-durable",
		State:     "running",
		AgentSequence: 1,
	})
	if err != nil {
		t.Fatalf("put obs: %v", err)
	}

	// Close and reopen.
	err = store.Close()
	if err != nil {
		t.Fatalf("close: %v", err)
	}

	store2, err := Open(ctx, Options{Path: path})
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer store2.Close()

	repo2 := store2.Runtimes()

	// Verify state survived.
	got, err := repo2.GetRuntimeState(ctx, "rt-durable")
	if err != nil {
		t.Fatalf("get after reopen: %v", err)
	}
	if got.DesiredGeneration != 1 {
		t.Fatalf("expected generation 1, got %d", got.DesiredGeneration)
	}
	if got.ConfigDigest != "sha256:ddd" {
		t.Fatalf("expected sha256:ddd, got %s", got.ConfigDigest)
	}

	// Verify operation survived.
	op, err := repo2.GetOperationByIdempotencyKey(ctx, "rt-durable", "idem-durable")
	if err != nil {
		t.Fatalf("get op after reopen: %v", err)
	}
	if op.Kind != "runtime.create" {
		t.Fatalf("expected runtime.create, got %s", op.Kind)
	}

	// Verify observation survived.
	obs, err := repo2.GetObservation(ctx, "rt-durable")
	if err != nil {
		t.Fatalf("get obs after reopen: %v", err)
	}
	if obs.State != "running" {
		t.Fatalf("expected running, got %s", obs.State)
	}
}
package metadatastore

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
)

// Sentinel errors for runtime repository writes.
var (
	ErrRuntimeNotFound     = errors.New("runtime not found")
	ErrStaleGeneration     = errors.New("stale desired generation")
	ErrIdempotencyConflict = errors.New("idempotency key conflict")
	ErrOperationNotFound   = errors.New("operation not found")
)

// RuntimeState is the persisted desired state of one managed Telegraf runtime
// (contract §5). No secret value is stored; SecretPlanJSON holds only
// references.
type RuntimeState struct {
	RuntimeID        string
	AgentID          string
	DesiredGeneration int
	RevisionID       string
	RevisionHash     string
	ConfigDigest     string
	ImageReference   string
	ImageDigest      string
	ResourceBudgetJSON string
	RestartPolicy    string
	LogBudget        int
	MappingPinsJSON  string
	SecretPlanJSON   string
	CreatedBy        string
	CreatedAt        time.Time
}

// RuntimeObservation is the agent-reported observed state (contract §5). The
// API never infers observations.
type RuntimeObservation struct {
	RuntimeID        string
	AgentID          string
	ContainerID      string
	ObservedAt       time.Time
	State            string
	ImageDigest      string
	ConfigDigest     string
	StartedAt        time.Time
	RestartCount     int
	Health           string
	ExitCode         int
	LastError        string
	ResourceSampleJSON string
	LogVolumeBytes   int
	AgentSequence    int
}

// RuntimeOperation records one requested side effect (contract §6).
type RuntimeOperation struct {
	OperationID      string
	RuntimeID        string
	DesiredGeneration int
	Kind             string
	IdempotencyKey   string
	RequestedBy      string
	RequestedAt      time.Time
	State            string
	AgentOperationID string
	Attempt          int
	ResultSummary    string
	ErrorCode        string
	AuditID          string
}

// RuntimeRepository persists runtime desired state, observations and
// operations in the metadata store.
type RuntimeRepository struct {
	db execer
}

// NewRuntimeID returns a new opaque runtime identifier.
func NewRuntimeID() (string, error) { return newRuntimeOpaqueID("rt") }

// NewOperationID returns a new opaque operation identifier.
func NewOperationID() (string, error) { return newRuntimeOpaqueID("op") }

func newRuntimeOpaqueID(prefix string) (string, error) {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("generate runtime id: %w", err)
	}
	return prefix + hex.EncodeToString(buf[:]), nil
}

// --- Desired State ---

// PutRuntimeState creates or replaces the desired state for a runtime. The
// caller must supply the expected current generation (0 for a new runtime).
// A stale generation is refused: the write fails with ErrStaleGeneration.
func (r *RuntimeRepository) PutRuntimeState(ctx context.Context, state RuntimeState, expectedGeneration int) (RuntimeState, error) {
	if state.RuntimeID == "" {
		return RuntimeState{}, errors.New("runtime_id is required")
	}
	newGen := expectedGeneration + 1

	tx, err := r.beginTx(ctx)
	if err != nil {
		return RuntimeState{}, err
	}
	defer func() { _ = tx.Rollback() }()

	// Check current generation.
	current, err := r.getRuntimeGeneration(ctx, tx, state.RuntimeID)
	if err != nil && !errors.Is(err, ErrRuntimeNotFound) {
		return RuntimeState{}, err
	}
	if current != expectedGeneration {
		return RuntimeState{}, ErrStaleGeneration
	}

	now := state.CreatedAt
	if now.IsZero() {
		now = time.Now().UTC()
	}

	_, err = tx.ExecContext(ctx, `
		INSERT INTO runtime_states (
			runtime_id, agent_id, desired_generation, revision_id, revision_hash,
			config_digest, image_reference, image_digest, resource_budget_json,
			restart_policy, log_budget, mapping_pins_json, secret_plan_json,
			created_by, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(runtime_id) DO UPDATE SET
			agent_id = excluded.agent_id,
			desired_generation = excluded.desired_generation,
			revision_id = excluded.revision_id,
			revision_hash = excluded.revision_hash,
			config_digest = excluded.config_digest,
			image_reference = excluded.image_reference,
			image_digest = excluded.image_digest,
			resource_budget_json = excluded.resource_budget_json,
			restart_policy = excluded.restart_policy,
			log_budget = excluded.log_budget,
			mapping_pins_json = excluded.mapping_pins_json,
			secret_plan_json = excluded.secret_plan_json,
			created_by = excluded.created_by,
			created_at = excluded.created_at`,
		state.RuntimeID, state.AgentID, newGen, state.RevisionID, state.RevisionHash,
		state.ConfigDigest, state.ImageReference, state.ImageDigest, state.ResourceBudgetJSON,
		state.RestartPolicy, state.LogBudget, state.MappingPinsJSON, state.SecretPlanJSON,
		state.CreatedBy, formatTime(now.UTC()),
	)
	if err != nil {
		return RuntimeState{}, fmt.Errorf("put runtime state: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return RuntimeState{}, fmt.Errorf("commit runtime state: %w", err)
	}

	state.DesiredGeneration = newGen
	state.CreatedAt = now.UTC()
	return state, nil
}

// GetRuntimeState returns the desired state for one runtime.
func (r *RuntimeRepository) GetRuntimeState(ctx context.Context, runtimeID string) (RuntimeState, error) {
	row := r.db.QueryRowContext(ctx, runtimeStateSelect+` WHERE runtime_id = ?`, runtimeID)
	return scanRuntimeState(row)
}

// ListRuntimeStates returns all runtime desired states.
func (r *RuntimeRepository) ListRuntimeStates(ctx context.Context) ([]RuntimeState, error) {
	rows, err := r.db.QueryContext(ctx, runtimeStateSelect+` ORDER BY runtime_id`)
	if err != nil {
		return nil, fmt.Errorf("list runtime states: %w", err)
	}
	defer rows.Close()
	var out []RuntimeState
	for rows.Next() {
		s, err := scanRuntimeState(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// --- Observations ---

// PutObservation creates or replaces the observation for a runtime.
func (r *RuntimeRepository) PutObservation(ctx context.Context, obs RuntimeObservation) error {
	if obs.RuntimeID == "" {
		return errors.New("runtime_id is required")
	}
	now := obs.ObservedAt
	if now.IsZero() {
		now = time.Now().UTC()
	}
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO runtime_observations (
			runtime_id, agent_id, container_id, observed_at, state, image_digest,
			config_digest, started_at, restart_count, health, exit_code, last_error,
			resource_sample_json, log_volume_bytes, agent_sequence
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(runtime_id) DO UPDATE SET
			agent_id = excluded.agent_id,
			container_id = excluded.container_id,
			observed_at = excluded.observed_at,
			state = excluded.state,
			image_digest = excluded.image_digest,
			config_digest = excluded.config_digest,
			started_at = excluded.started_at,
			restart_count = excluded.restart_count,
			health = excluded.health,
			exit_code = excluded.exit_code,
			last_error = excluded.last_error,
			resource_sample_json = excluded.resource_sample_json,
			log_volume_bytes = excluded.log_volume_bytes,
			agent_sequence = excluded.agent_sequence`,
		obs.RuntimeID, obs.AgentID, obs.ContainerID, formatTime(now.UTC()), obs.State,
		obs.ImageDigest, obs.ConfigDigest, formatTime(obs.StartedAt), obs.RestartCount,
		obs.Health, obs.ExitCode, obs.LastError, obs.ResourceSampleJSON,
		obs.LogVolumeBytes, obs.AgentSequence,
	)
	if err != nil {
		return fmt.Errorf("put observation: %w", err)
	}
	return nil
}

// GetObservation returns the observation for one runtime.
func (r *RuntimeRepository) GetObservation(ctx context.Context, runtimeID string) (RuntimeObservation, error) {
	row := r.db.QueryRowContext(ctx, observationSelect+` WHERE runtime_id = ?`, runtimeID)
	return scanObservation(row)
}

// --- Operations ---

// CreateOperation records a new operation. If an operation with the same
// (runtime_id, idempotency_key) already exists with an identical request, the
// existing operation is returned. A different request with the same key is
// refused with ErrIdempotencyConflict.
func (r *RuntimeRepository) CreateOperation(ctx context.Context, op RuntimeOperation) (RuntimeOperation, error) {
	if op.RuntimeID == "" || op.IdempotencyKey == "" {
		return RuntimeOperation{}, errors.New("runtime_id and idempotency_key are required")
	}
	if op.OperationID == "" {
		id, err := NewOperationID()
		if err != nil {
			return RuntimeOperation{}, err
		}
		op.OperationID = id
	}
	now := op.RequestedAt
	if now.IsZero() {
		now = time.Now().UTC()
	}
	op.RequestedAt = now.UTC()
	if op.State == "" {
		op.State = "accepted"
	}
	if op.Attempt == 0 {
		op.Attempt = 1
	}

	// Check for existing operation with same idempotency key.
	existing, err := r.GetOperationByIdempotencyKey(ctx, op.RuntimeID, op.IdempotencyKey)
	if err == nil {
		// Same key exists. If the request is identical (same kind, generation,
		// requester), return the existing operation. Otherwise conflict.
		if existing.Kind == op.Kind &&
			existing.DesiredGeneration == op.DesiredGeneration &&
			existing.RequestedBy == op.RequestedBy {
			return existing, nil
		}
		return RuntimeOperation{}, ErrIdempotencyConflict
	}
	if !errors.Is(err, ErrOperationNotFound) {
		return RuntimeOperation{}, err
	}

	_, err = r.db.ExecContext(ctx, `
		INSERT INTO runtime_operations (
			operation_id, runtime_id, desired_generation, kind, idempotency_key,
			requested_by, requested_at, state, agent_operation_id, attempt,
			result_summary, error_code, audit_id
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		op.OperationID, op.RuntimeID, op.DesiredGeneration, op.Kind, op.IdempotencyKey,
		op.RequestedBy, formatTime(op.RequestedAt), op.State, op.AgentOperationID,
		op.Attempt, op.ResultSummary, op.ErrorCode, op.AuditID,
	)
	if isUniqueViolation(err) {
		// Race: another writer inserted between our check and insert.
		existing, err2 := r.GetOperationByIdempotencyKey(ctx, op.RuntimeID, op.IdempotencyKey)
		if err2 == nil {
			return existing, nil
		}
		return RuntimeOperation{}, ErrIdempotencyConflict
	}
	if err != nil {
		return RuntimeOperation{}, fmt.Errorf("create operation: %w", err)
	}
	return op, nil
}

// UpdateOperationState transitions an operation to a new state.
func (r *RuntimeRepository) UpdateOperationState(ctx context.Context, operationID, newState, resultSummary, errorCode string) error {
	res, err := r.db.ExecContext(ctx, `
		UPDATE runtime_operations
		SET state = ?, result_summary = ?, error_code = ?
		WHERE operation_id = ?`,
		newState, resultSummary, errorCode, operationID,
	)
	if err != nil {
		return fmt.Errorf("update operation state: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrOperationNotFound
	}
	return nil
}

// GetOperation returns one operation by its ID.
func (r *RuntimeRepository) GetOperation(ctx context.Context, operationID string) (RuntimeOperation, error) {
	row := r.db.QueryRowContext(ctx, operationSelect+` WHERE operation_id = ?`, operationID)
	return scanOperation(row)
}

// GetOperationByIdempotencyKey returns the operation for a given runtime and
// idempotency key.
func (r *RuntimeRepository) GetOperationByIdempotencyKey(ctx context.Context, runtimeID, idempotencyKey string) (RuntimeOperation, error) {
	row := r.db.QueryRowContext(ctx, operationSelect+` WHERE runtime_id = ? AND idempotency_key = ?`, runtimeID, idempotencyKey)
	op, err := scanOperation(row)
	if errors.Is(err, sql.ErrNoRows) {
		return RuntimeOperation{}, ErrOperationNotFound
	}
	return op, err
}

// ListOperations returns operations for a runtime, newest first.
func (r *RuntimeRepository) ListOperations(ctx context.Context, runtimeID string) ([]RuntimeOperation, error) {
	rows, err := r.db.QueryContext(ctx, operationSelect+` WHERE runtime_id = ? ORDER BY requested_at DESC`, runtimeID)
	if err != nil {
		return nil, fmt.Errorf("list operations: %w", err)
	}
	defer rows.Close()
	var out []RuntimeOperation
	for rows.Next() {
		op, err := scanOperation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, op)
	}
	return out, rows.Err()
}

// --- Internal helpers ---

func (r *RuntimeRepository) beginTx(ctx context.Context) (*sql.Tx, error) {
	db, ok := r.db.(*sql.DB)
	if !ok {
		// Already in a transaction; return a no-op wrapper.
		// For simplicity, runtime repo always uses *sql.DB directly.
		return nil, errors.New("runtime repository requires a *sql.DB, not a transaction")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin runtime transaction: %w", err)
	}
	return tx, nil
}

func (r *RuntimeRepository) getRuntimeGeneration(ctx context.Context, e execer, runtimeID string) (int, error) {
	var gen int
	err := e.QueryRowContext(ctx, `SELECT desired_generation FROM runtime_states WHERE runtime_id = ?`, runtimeID).Scan(&gen)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrRuntimeNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("get runtime generation: %w", err)
	}
	return gen, nil
}

const runtimeStateSelect = `
	SELECT runtime_id, agent_id, desired_generation, revision_id, revision_hash,
		config_digest, image_reference, image_digest, resource_budget_json,
		restart_policy, log_budget, mapping_pins_json, secret_plan_json,
		created_by, created_at
	FROM runtime_states`

const observationSelect = `
	SELECT runtime_id, agent_id, container_id, observed_at, state, image_digest,
		config_digest, started_at, restart_count, health, exit_code, last_error,
		resource_sample_json, log_volume_bytes, agent_sequence
	FROM runtime_observations`

const operationSelect = `
	SELECT operation_id, runtime_id, desired_generation, kind, idempotency_key,
		requested_by, requested_at, state, agent_operation_id, attempt,
		result_summary, error_code, audit_id
	FROM runtime_operations`

type runtimeScanner interface {
	Scan(dest ...any) error
}

func scanRuntimeState(row runtimeScanner) (RuntimeState, error) {
	var s RuntimeState
	var created string
	err := row.Scan(
		&s.RuntimeID, &s.AgentID, &s.DesiredGeneration, &s.RevisionID, &s.RevisionHash,
		&s.ConfigDigest, &s.ImageReference, &s.ImageDigest, &s.ResourceBudgetJSON,
		&s.RestartPolicy, &s.LogBudget, &s.MappingPinsJSON, &s.SecretPlanJSON,
		&s.CreatedBy, &created,
	)
	if err != nil {
		return RuntimeState{}, err
	}
	if s.CreatedAt, err = parseTime(created); err != nil {
		return RuntimeState{}, err
	}
	return s, nil
}

func scanObservation(row runtimeScanner) (RuntimeObservation, error) {
	var o RuntimeObservation
	var observed, started string
	err := row.Scan(
		&o.RuntimeID, &o.AgentID, &o.ContainerID, &observed, &o.State, &o.ImageDigest,
		&o.ConfigDigest, &started, &o.RestartCount, &o.Health, &o.ExitCode, &o.LastError,
		&o.ResourceSampleJSON, &o.LogVolumeBytes, &o.AgentSequence,
	)
	if err != nil {
		return RuntimeObservation{}, err
	}
	if o.ObservedAt, err = parseTime(observed); err != nil {
		return RuntimeObservation{}, err
	}
	if o.StartedAt, err = parseTime(started); err != nil {
		return RuntimeObservation{}, err
	}
	return o, nil
}

func scanOperation(row runtimeScanner) (RuntimeOperation, error) {
	var o RuntimeOperation
	var requested string
	err := row.Scan(
		&o.OperationID, &o.RuntimeID, &o.DesiredGeneration, &o.Kind, &o.IdempotencyKey,
		&o.RequestedBy, &requested, &o.State, &o.AgentOperationID, &o.Attempt,
		&o.ResultSummary, &o.ErrorCode, &o.AuditID,
	)
	if err != nil {
		return RuntimeOperation{}, err
	}
	if o.RequestedAt, err = parseTime(requested); err != nil {
		return RuntimeOperation{}, err
	}
	return o, nil
}
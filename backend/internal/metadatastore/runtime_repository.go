package metadatastore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/tamzrod/telegraf_toolkit/backend/internal/runtimecontract"
)

// RuntimeRepository persists the Phase 5 runtime control-plane state: desired
// state with its mapping pins, agent observations, operation records and the
// runtime audit stream (docs/contracts/runtime.md sections 4-7, 10).
//
// It stores identities, digests and sanitized summaries. It has no column for a
// rendered configuration or a secret value, so a metadata backup cannot
// reconstruct a credential.
type RuntimeRepository struct {
	db *sql.DB
}

const runtimeDesiredSelect = `
	SELECT runtime_id, agent_id, desired_generation, revision_id, revision_hash,
	       config_digest, image_reference, image_digest, resource_budget_json,
	       restart_policy_json, log_budget_json, secret_plan_json,
	       created_by, created_at, updated_at
	FROM runtime_desired_state`

const runtimeOperationSelect = `
	SELECT operation_id, runtime_id, desired_generation, kind, idempotency_key,
	       request_fingerprint, requested_by, requested_at, updated_at, state,
	       agent_operation_id, attempt, result_summary, error_code, audit_id
	FROM runtime_operations`

// CreateRuntime records a first deployment: the desired state, its mapping
// pins and the operation record commit together or not at all.
//
// A replayed idempotency key with an identical request fingerprint returns the
// original operation and performs no second write. A replayed key with a
// different fingerprint is refused as a conflict. A second mutating operation
// for the same runtime while one is in flight is refused.
func (r *RuntimeRepository) CreateRuntime(ctx context.Context, desired runtimecontract.DesiredState, op runtimecontract.Operation) (runtimecontract.Operation, error) {
	if err := desired.Validate(); err != nil {
		return runtimecontract.Operation{}, err
	}
	if op.Kind != runtimecontract.KindCreate {
		return runtimecontract.Operation{}, fmt.Errorf("create requires kind %q, got %q", runtimecontract.KindCreate, op.Kind)
	}
	if op.Generation != desired.Generation {
		return runtimecontract.Operation{}, fmt.Errorf("operation generation %d does not match desired generation %d", op.Generation, desired.Generation)
	}
	op.State = runtimecontract.OpAccepted
	if err := op.Validate(); err != nil {
		return runtimecontract.Operation{}, err
	}

	var result runtimecontract.Operation
	err := r.inTx(ctx, func(tx *sql.Tx) error {
		replayed, ok, err := replayOperation(ctx, tx, op)
		if err != nil {
			return err
		}
		if ok {
			result = replayed
			return nil
		}
		if err := assertNoInFlight(ctx, tx, op.RuntimeID); err != nil {
			return err
		}
		if err := insertDesiredState(ctx, tx, desired); err != nil {
			return err
		}
		if err := insertPins(ctx, tx, desired.RuntimeID, desired.Generation, desired.Pins); err != nil {
			return err
		}
		if err := insertOperation(ctx, tx, op); err != nil {
			return err
		}
		result = op
		return nil
	})
	return result, err
}

// ReplaceRuntime records a new desired generation for an existing runtime. The
// write is a compare-and-swap on expectedGeneration: a caller that read an
// older generation is refused rather than allowed to overwrite newer work.
func (r *RuntimeRepository) ReplaceRuntime(ctx context.Context, expectedGeneration int, desired runtimecontract.DesiredState, op runtimecontract.Operation) (runtimecontract.Operation, error) {
	if err := desired.Validate(); err != nil {
		return runtimecontract.Operation{}, err
	}
	switch op.Kind {
	case runtimecontract.KindReplace, runtimecontract.KindCreate:
	default:
		return runtimecontract.Operation{}, fmt.Errorf("replace requires kind %q, got %q", runtimecontract.KindReplace, op.Kind)
	}
	if op.Generation != desired.Generation {
		return runtimecontract.Operation{}, fmt.Errorf("operation generation %d does not match desired generation %d", op.Generation, desired.Generation)
	}
	if desired.Generation != expectedGeneration+1 {
		return runtimecontract.Operation{}, fmt.Errorf("desired generation %d must be the next generation after %d", desired.Generation, expectedGeneration)
	}
	op.State = runtimecontract.OpAccepted
	if err := op.Validate(); err != nil {
		return runtimecontract.Operation{}, err
	}

	var result runtimecontract.Operation
	err := r.inTx(ctx, func(tx *sql.Tx) error {
		replayed, ok, err := replayOperation(ctx, tx, op)
		if err != nil {
			return err
		}
		if ok {
			result = replayed
			return nil
		}
		if err := assertNoInFlight(ctx, tx, op.RuntimeID); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `
			UPDATE runtime_desired_state SET
				agent_id = ?, desired_generation = ?, revision_id = ?, revision_hash = ?,
				config_digest = ?, image_reference = ?, image_digest = ?,
				resource_budget_json = ?, restart_policy_json = ?, log_budget_json = ?,
				secret_plan_json = ?, updated_at = ?
			WHERE runtime_id = ? AND desired_generation = ?`,
			desired.AgentID, desired.Generation, desired.RevisionID, desired.RevisionHash,
			desired.ConfigDigest, desired.Image.String(), desired.Image.Digest,
			mustJSON(desired.Budget), mustJSON(desired.RestartPolicy), mustJSON(desired.LogBudget),
			mustJSON(desired.SecretPlan), formatTime(desired.UpdatedAt),
			desired.RuntimeID, expectedGeneration,
		)
		if err != nil {
			return fmt.Errorf("update runtime desired state: %w", err)
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("update runtime desired state: %w", err)
		}
		if affected == 0 {
			var current int
			err := tx.QueryRowContext(ctx, `SELECT desired_generation FROM runtime_desired_state WHERE runtime_id = ?`, desired.RuntimeID).Scan(&current)
			if errors.Is(err, sql.ErrNoRows) {
				return runtimecontract.ErrNotFound
			}
			if err != nil {
				return fmt.Errorf("read runtime generation: %w", err)
			}
			return runtimecontract.ErrStaleGeneration
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM runtime_mapping_pins WHERE runtime_id = ? AND generation = ?`, desired.RuntimeID, desired.Generation); err != nil {
			return fmt.Errorf("reset runtime mapping pins: %w", err)
		}
		if err := insertPins(ctx, tx, desired.RuntimeID, desired.Generation, desired.Pins); err != nil {
			return err
		}
		if err := insertOperation(ctx, tx, op); err != nil {
			return err
		}
		result = op
		return nil
	})
	return result, err
}

// Desired returns one runtime's desired state.
func (r *RuntimeRepository) Desired(ctx context.Context, runtimeID string) (runtimecontract.DesiredState, error) {
	row := r.db.QueryRowContext(ctx, runtimeDesiredSelect+` WHERE runtime_id = ?`, runtimeID)
	desired, err := scanDesired(row)
	if errors.Is(err, sql.ErrNoRows) {
		return runtimecontract.DesiredState{}, runtimecontract.ErrNotFound
	}
	if err != nil {
		return runtimecontract.DesiredState{}, err
	}
	pins, err := r.Pins(ctx, runtimeID, desired.Generation)
	if err != nil {
		return runtimecontract.DesiredState{}, err
	}
	desired.Pins = pins
	return desired, nil
}

// ListDesired returns every runtime's desired state in stable order.
func (r *RuntimeRepository) ListDesired(ctx context.Context) ([]runtimecontract.DesiredState, error) {
	rows, err := r.db.QueryContext(ctx, runtimeDesiredSelect+` ORDER BY runtime_id`)
	if err != nil {
		return nil, fmt.Errorf("list runtime desired state: %w", err)
	}
	defer rows.Close()

	out := make([]runtimecontract.DesiredState, 0)
	for rows.Next() {
		desired, err := scanDesired(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, desired)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate runtime desired state: %w", err)
	}
	for i := range out {
		pins, err := r.Pins(ctx, out[i].RuntimeID, out[i].Generation)
		if err != nil {
			return nil, err
		}
		out[i].Pins = pins
	}
	return out, nil
}

// Pins returns the mapping pins recorded for one generation.
func (r *RuntimeRepository) Pins(ctx context.Context, runtimeID string, generation int) ([]runtimecontract.MappingPin, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT pin_kind, logical_key, revision, content_hash
		FROM runtime_mapping_pins
		WHERE runtime_id = ? AND generation = ?
		ORDER BY pin_kind, logical_key`, runtimeID, generation)
	if err != nil {
		return nil, fmt.Errorf("list runtime mapping pins: %w", err)
	}
	defer rows.Close()

	out := make([]runtimecontract.MappingPin, 0)
	for rows.Next() {
		var pin runtimecontract.MappingPin
		if err := rows.Scan(&pin.Kind, &pin.LogicalKey, &pin.Revision, &pin.ContentHash); err != nil {
			return nil, fmt.Errorf("scan runtime mapping pin: %w", err)
		}
		out = append(out, pin)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate runtime mapping pins: %w", err)
	}
	return out, nil
}

// DeleteRuntime removes a runtime's desired state and pins. It is called only
// after a successful remove operation and is a compare-and-swap on the
// generation that was removed.
func (r *RuntimeRepository) DeleteRuntime(ctx context.Context, runtimeID string, expectedGeneration int) error {
	return r.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM runtime_desired_state WHERE runtime_id = ? AND desired_generation = ?`, runtimeID, expectedGeneration)
		if err != nil {
			return fmt.Errorf("delete runtime desired state: %w", err)
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("delete runtime desired state: %w", err)
		}
		if affected == 0 {
			var current int
			err := tx.QueryRowContext(ctx, `SELECT desired_generation FROM runtime_desired_state WHERE runtime_id = ?`, runtimeID).Scan(&current)
			if errors.Is(err, sql.ErrNoRows) {
				return runtimecontract.ErrNotFound
			}
			if err != nil {
				return fmt.Errorf("read runtime generation: %w", err)
			}
			return runtimecontract.ErrStaleGeneration
		}
		return nil
	})
}

// RecordObservation stores an agent observation. A report older than the
// stored one is ignored, so a late duplicate cannot move observed state
// backwards. The returned bool reports whether the observation was applied.
func (r *RuntimeRepository) RecordObservation(ctx context.Context, obs runtimecontract.Observation) (bool, error) {
	if err := obs.Validate(); err != nil {
		return false, err
	}
	if obs.ObservedAt.IsZero() {
		obs.ObservedAt = time.Now().UTC()
	}
	res, err := r.db.ExecContext(ctx, `
		INSERT INTO runtime_observations (
			runtime_id, agent_id, container_id, observed_at, observed_at_ns, state,
			image_digest, config_digest, started_at, restart_count, health, exit_code,
			last_error, resource_sample_json, log_volume_bytes, agent_sequence, managed
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (runtime_id) DO UPDATE SET
			agent_id = excluded.agent_id,
			container_id = excluded.container_id,
			observed_at = excluded.observed_at,
			observed_at_ns = excluded.observed_at_ns,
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
			agent_sequence = excluded.agent_sequence,
			managed = excluded.managed
		WHERE excluded.observed_at_ns > runtime_observations.observed_at_ns`,
		obs.RuntimeID, obs.AgentID, obs.ContainerID, formatTime(obs.ObservedAt), obs.ObservedAt.UTC().UnixNano(),
		string(obs.State), obs.ImageDigest, obs.ConfigDigest, formatTime(obs.StartedAt),
		obs.RestartCount, obs.Health, obs.ExitCode, runtimecontract.Sanitize(obs.LastError),
		mustJSON(obs.ResourceSample), obs.LogVolumeBytes, obs.AgentSequence, boolToInt(obs.Managed),
	)
	if err != nil {
		return false, fmt.Errorf("record runtime observation: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("record runtime observation: %w", err)
	}
	return affected > 0, nil
}

// Observation returns the stored observation for a runtime.
func (r *RuntimeRepository) Observation(ctx context.Context, runtimeID string) (runtimecontract.Observation, bool, error) {
	var (
		obs        runtimecontract.Observation
		observedAt string
		startedAt  string
		state      string
		sampleJSON string
		managed    int
	)
	row := r.db.QueryRowContext(ctx, `
		SELECT runtime_id, agent_id, container_id, observed_at, state, image_digest,
		       config_digest, started_at, restart_count, health, exit_code, last_error,
		       resource_sample_json, log_volume_bytes, agent_sequence, managed
		FROM runtime_observations WHERE runtime_id = ?`, runtimeID)
	err := row.Scan(&obs.RuntimeID, &obs.AgentID, &obs.ContainerID, &observedAt, &state,
		&obs.ImageDigest, &obs.ConfigDigest, &startedAt, &obs.RestartCount, &obs.Health,
		&obs.ExitCode, &obs.LastError, &sampleJSON, &obs.LogVolumeBytes, &obs.AgentSequence, &managed)
	if errors.Is(err, sql.ErrNoRows) {
		return runtimecontract.Observation{}, false, nil
	}
	if err != nil {
		return runtimecontract.Observation{}, false, fmt.Errorf("read runtime observation: %w", err)
	}
	obs.State = runtimecontract.State(state)
	obs.Managed = managed != 0
	if obs.ObservedAt, err = parseTime(observedAt); err != nil {
		return runtimecontract.Observation{}, false, fmt.Errorf("parse observation timestamp: %w", err)
	}
	if obs.StartedAt, err = parseTime(startedAt); err != nil {
		return runtimecontract.Observation{}, false, fmt.Errorf("parse observation start timestamp: %w", err)
	}
	if strings.TrimSpace(sampleJSON) != "" {
		if err := json.Unmarshal([]byte(sampleJSON), &obs.ResourceSample); err != nil {
			return runtimecontract.Observation{}, false, fmt.Errorf("parse observation resource sample: %w", err)
		}
	}
	return obs, true, nil
}

// Operation returns one operation record.
func (r *RuntimeRepository) Operation(ctx context.Context, operationID string) (runtimecontract.Operation, error) {
	row := r.db.QueryRowContext(ctx, runtimeOperationSelect+` WHERE operation_id = ?`, operationID)
	op, err := scanOperation(row)
	if errors.Is(err, sql.ErrNoRows) {
		return runtimecontract.Operation{}, runtimecontract.ErrNotFound
	}
	if err != nil {
		return runtimecontract.Operation{}, err
	}
	return op, nil
}

// OperationByIdempotencyKey returns the operation recorded for a
// (principal, runtime, key) triple.
func (r *RuntimeRepository) OperationByIdempotencyKey(ctx context.Context, requestedBy, runtimeID, key string) (runtimecontract.Operation, bool, error) {
	row := r.db.QueryRowContext(ctx, runtimeOperationSelect+`
		WHERE requested_by = ? AND runtime_id = ? AND idempotency_key = ?`, requestedBy, runtimeID, key)
	op, err := scanOperation(row)
	if errors.Is(err, sql.ErrNoRows) {
		return runtimecontract.Operation{}, false, nil
	}
	if err != nil {
		return runtimecontract.Operation{}, false, err
	}
	return op, true, nil
}

// OperationByRequestKey returns the operation a principal already recorded for
// an idempotency key, across runtimes. A create mints its runtime id on the
// server, so the replay of a create is only recognisable by the key alone.
func (r *RuntimeRepository) OperationByRequestKey(ctx context.Context, requestedBy, key string) (runtimecontract.Operation, bool, error) {
	row := r.db.QueryRowContext(ctx, runtimeOperationSelect+`
		WHERE requested_by = ? AND idempotency_key = ?
		ORDER BY requested_at DESC, operation_id LIMIT 1`, requestedBy, key)
	op, err := scanOperation(row)
	if errors.Is(err, sql.ErrNoRows) {
		return runtimecontract.Operation{}, false, nil
	}
	if err != nil {
		return runtimecontract.Operation{}, false, err
	}
	return op, true, nil
}

// ListOperations returns a runtime's operations newest first.
func (r *RuntimeRepository) ListOperations(ctx context.Context, runtimeID string) ([]runtimecontract.Operation, error) {
	rows, err := r.db.QueryContext(ctx, runtimeOperationSelect+`
		WHERE runtime_id = ? ORDER BY requested_at DESC, operation_id`, runtimeID)
	if err != nil {
		return nil, fmt.Errorf("list runtime operations: %w", err)
	}
	defer rows.Close()

	out := make([]runtimecontract.Operation, 0)
	for rows.Next() {
		op, err := scanOperation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, op)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate runtime operations: %w", err)
	}
	return out, nil
}

// InsertOperation records a lifecycle operation that does not change desired
// state (start, stop, restart, remove). It applies the same idempotency and
// single-in-flight rules as a desired-state write: a replayed key with the same
// fingerprint returns the original operation, and a second mutating operation
// while one is in flight is refused.
func (r *RuntimeRepository) InsertOperation(ctx context.Context, op runtimecontract.Operation) (runtimecontract.Operation, error) {
	if !op.Kind.Mutating() {
		return runtimecontract.Operation{}, fmt.Errorf("operation kind %q is not a mutating lifecycle operation", op.Kind)
	}
	if op.State == "" {
		op.State = runtimecontract.OpAccepted
	}
	if err := op.Validate(); err != nil {
		return runtimecontract.Operation{}, err
	}
	var result runtimecontract.Operation
	err := r.inTx(ctx, func(tx *sql.Tx) error {
		replayed, ok, err := replayOperation(ctx, tx, op)
		if err != nil {
			return err
		}
		if ok {
			result = replayed
			return nil
		}
		if err := assertNoInFlight(ctx, tx, op.RuntimeID); err != nil {
			return err
		}
		if err := insertOperation(ctx, tx, op); err != nil {
			return err
		}
		result = op
		return nil
	})
	return result, err
}

// OperationTransition is one state change of an operation record.
type OperationTransition struct {
	// FromStates constrains the transition. An operation not in one of these
	// states is not changed, so a duplicate completion cannot overwrite a
	// terminal outcome.
	FromStates []runtimecontract.OperationState
	To         runtimecontract.OperationState
	// AgentOperationID, when set, is recorded as the agent-side identifier.
	AgentOperationID string
	// ResultSummary is sanitized before it is stored.
	ResultSummary string
	ErrorCode     string
	// IncrementAttempt records a further delivery attempt.
	IncrementAttempt bool
	// AuditID correlates the operation with its audit event.
	AuditID string
}

// TransitionOperation moves an operation record to a new state under a
// compare-and-swap on its current state.
func (r *RuntimeRepository) TransitionOperation(ctx context.Context, operationID string, tr OperationTransition) error {
	if !tr.To.Valid() {
		return fmt.Errorf("operation state %q is not defined", tr.To)
	}
	if len(tr.FromStates) == 0 {
		return errors.New("an operation transition requires at least one source state")
	}
	placeholders := make([]string, 0, len(tr.FromStates))
	for _, state := range tr.FromStates {
		if !state.Valid() {
			return fmt.Errorf("operation state %q is not defined", state)
		}
		placeholders = append(placeholders, "?")
	}
	attemptDelta := 0
	if tr.IncrementAttempt {
		attemptDelta = 1
	}
	args := []any{
		string(tr.To),
		tr.AgentOperationID,
		runtimecontract.Sanitize(tr.ResultSummary),
		runtimecontract.Sanitize(tr.ErrorCode),
		tr.AuditID,
		attemptDelta,
		formatTime(time.Now().UTC()),
		operationID,
	}
	for _, state := range tr.FromStates {
		args = append(args, string(state))
	}
	res, err := r.db.ExecContext(ctx, `
		UPDATE runtime_operations SET
			state = ?, agent_operation_id = ?, result_summary = ?, error_code = ?,
			audit_id = ?, attempt = attempt + ?, updated_at = ?
		WHERE operation_id = ? AND state IN (`+strings.Join(placeholders, ", ")+`)`, args...)
	if err != nil {
		return fmt.Errorf("transition runtime operation: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("transition runtime operation: %w", err)
	}
	if affected == 0 {
		return runtimecontract.ErrOperationState
	}
	return nil
}

// RecoveryResult reports what a restart reconciliation changed.
type RecoveryResult struct {
	// Unknown counts operations that had been dispatched (or were in progress)
	// when the process stopped. Their side effect may or may not have happened,
	// so they are recorded as unknown and are never reported as success.
	Unknown int64
	// Cancelled counts accepted operations that had not been dispatched. No
	// side effect was requested for them.
	Cancelled int64
}

// RecoverInFlightOperations reconciles operation records after an API restart.
// Dispatched and in-progress operations become unknown; accepted operations
// that were never dispatched are cancelled. Nothing is re-executed.
func (r *RuntimeRepository) RecoverInFlightOperations(ctx context.Context, now time.Time) (RecoveryResult, error) {
	var result RecoveryResult
	err := r.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `
			UPDATE runtime_operations SET state = 'unknown', updated_at = ?
			WHERE state IN ('dispatched', 'in_progress')`, formatTime(now))
		if err != nil {
			return fmt.Errorf("mark in-flight operations unknown: %w", err)
		}
		if result.Unknown, err = res.RowsAffected(); err != nil {
			return fmt.Errorf("mark in-flight operations unknown: %w", err)
		}
		res, err = tx.ExecContext(ctx, `
			UPDATE runtime_operations SET state = 'cancelled', updated_at = ?
			WHERE state = 'accepted'`, formatTime(now))
		if err != nil {
			return fmt.Errorf("cancel undispatched operations: %w", err)
		}
		if result.Cancelled, err = res.RowsAffected(); err != nil {
			return fmt.Errorf("cancel undispatched operations: %w", err)
		}
		return nil
	})
	return result, err
}

// RuntimeAuditEvent is one append-only runtime audit record (section 10).
type RuntimeAuditEvent struct {
	Actor       string
	Permission  string
	RuntimeID   string
	OperationID string
	Generation  int
	RevisionID  string
	Pins        []runtimecontract.MappingPin
	Outcome     string
	ErrorCode   string
	At          time.Time
}

// Runtime audit outcomes.
const (
	AuditAllowed   = "allowed"
	AuditDenied    = "denied"
	AuditSucceeded = "succeeded"
	AuditFailed    = "failed"
	AuditUnknown   = "unknown"
)

// RecordAudit appends a runtime audit event. It refuses an event that carries a
// rendered secret reference, so a code path that passed the wrong value fails
// loudly instead of writing it.
func (r *RuntimeRepository) RecordAudit(ctx context.Context, event RuntimeAuditEvent) error {
	if strings.TrimSpace(event.Actor) == "" {
		return errors.New("runtime audit event requires an actor")
	}
	if strings.TrimSpace(event.RuntimeID) == "" {
		return errors.New("runtime audit event requires a runtime id")
	}
	switch event.Outcome {
	case AuditAllowed, AuditDenied, AuditSucceeded, AuditFailed, AuditUnknown:
	default:
		return fmt.Errorf("runtime audit outcome %q is not recognised", event.Outcome)
	}
	for _, field := range []string{event.Actor, event.Permission, event.OperationID, event.RevisionID, event.ErrorCode} {
		if strings.Contains(field, "@{toolkit:") {
			return errors.New("runtime audit event must not carry a rendered secret reference")
		}
	}
	if event.At.IsZero() {
		event.At = time.Now().UTC()
	}
	pinsJSON, err := json.Marshal(event.Pins)
	if err != nil {
		return fmt.Errorf("encode runtime audit pins: %w", err)
	}
	_, err = r.db.ExecContext(ctx, `
		INSERT INTO runtime_audit_events (
			actor, permission, runtime_id, operation_id, desired_generation,
			revision_id, pins_json, outcome, error_code, at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		runtimecontract.Sanitize(event.Actor), runtimecontract.Sanitize(event.Permission),
		event.RuntimeID, event.OperationID, event.Generation, event.RevisionID,
		string(pinsJSON), event.Outcome, runtimecontract.Sanitize(event.ErrorCode),
		formatTime(event.At),
	)
	if err != nil {
		return fmt.Errorf("insert runtime audit event: %w", err)
	}
	return nil
}

// ListAudit returns a runtime's audit events in insertion order.
func (r *RuntimeRepository) ListAudit(ctx context.Context, runtimeID string) ([]RuntimeAuditEvent, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT actor, permission, runtime_id, operation_id, desired_generation,
		       revision_id, pins_json, outcome, error_code, at
		FROM runtime_audit_events WHERE runtime_id = ? ORDER BY id`, runtimeID)
	if err != nil {
		return nil, fmt.Errorf("list runtime audit events: %w", err)
	}
	defer rows.Close()

	out := make([]RuntimeAuditEvent, 0)
	for rows.Next() {
		var (
			event    RuntimeAuditEvent
			pinsJSON string
			at       string
		)
		if err := rows.Scan(&event.Actor, &event.Permission, &event.RuntimeID, &event.OperationID,
			&event.Generation, &event.RevisionID, &pinsJSON, &event.Outcome, &event.ErrorCode, &at); err != nil {
			return nil, fmt.Errorf("scan runtime audit event: %w", err)
		}
		if strings.TrimSpace(pinsJSON) != "" {
			if err := json.Unmarshal([]byte(pinsJSON), &event.Pins); err != nil {
				return nil, fmt.Errorf("parse runtime audit pins: %w", err)
			}
		}
		parsed, err := parseTime(at)
		if err != nil {
			return nil, fmt.Errorf("parse runtime audit timestamp: %w", err)
		}
		event.At = parsed
		out = append(out, event)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate runtime audit events: %w", err)
	}
	return out, nil
}

func (r *RuntimeRepository) inTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin runtime transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit runtime transaction: %w", err)
	}
	return nil
}

// replayOperation returns the recorded operation when the idempotency key was
// already used, refusing a different request under the same key.
func replayOperation(ctx context.Context, tx *sql.Tx, op runtimecontract.Operation) (runtimecontract.Operation, bool, error) {
	row := tx.QueryRowContext(ctx, runtimeOperationSelect+`
		WHERE requested_by = ? AND runtime_id = ? AND idempotency_key = ?`,
		op.RequestedBy, op.RuntimeID, op.IdempotencyKey)
	existing, err := scanOperation(row)
	if errors.Is(err, sql.ErrNoRows) {
		return runtimecontract.Operation{}, false, nil
	}
	if err != nil {
		return runtimecontract.Operation{}, false, err
	}
	if existing.RequestFingerprint != op.RequestFingerprint {
		return runtimecontract.Operation{}, false, runtimecontract.ErrIdempotencyConflict
	}
	return existing, true, nil
}

// assertNoInFlight refuses a second mutating operation for a runtime.
func assertNoInFlight(ctx context.Context, tx *sql.Tx, runtimeID string) error {
	var count int
	err := tx.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM runtime_operations
		WHERE runtime_id = ? AND state IN ('accepted', 'dispatched', 'in_progress')`, runtimeID).Scan(&count)
	if err != nil {
		return fmt.Errorf("count in-flight runtime operations: %w", err)
	}
	if count > 0 {
		return runtimecontract.ErrOperationInFlight
	}
	return nil
}

func insertDesiredState(ctx context.Context, tx *sql.Tx, desired runtimecontract.DesiredState) error {
	createdAt := desired.CreatedAt
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}
	updatedAt := desired.UpdatedAt
	if updatedAt.IsZero() {
		updatedAt = createdAt
	}
	_, err := tx.ExecContext(ctx, `
		INSERT INTO runtime_desired_state (
			runtime_id, agent_id, desired_generation, revision_id, revision_hash,
			config_digest, image_reference, image_digest, resource_budget_json,
			restart_policy_json, log_budget_json, secret_plan_json,
			created_by, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		desired.RuntimeID, desired.AgentID, desired.Generation, desired.RevisionID,
		desired.RevisionHash, desired.ConfigDigest, desired.Image.String(), desired.Image.Digest,
		mustJSON(desired.Budget), mustJSON(desired.RestartPolicy), mustJSON(desired.LogBudget),
		mustJSON(desired.SecretPlan), desired.CreatedBy, formatTime(createdAt), formatTime(updatedAt),
	)
	if isUniqueViolation(err) {
		return runtimecontract.ErrExists
	}
	if err != nil {
		return fmt.Errorf("insert runtime desired state: %w", err)
	}
	return nil
}

func insertPins(ctx context.Context, tx *sql.Tx, runtimeID string, generation int, pins []runtimecontract.MappingPin) error {
	for _, pin := range pins {
		if err := pin.Validate(); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO runtime_mapping_pins (runtime_id, generation, pin_kind, logical_key, revision, content_hash)
			VALUES (?, ?, ?, ?, ?, ?)`,
			runtimeID, generation, pin.Kind, pin.LogicalKey, pin.Revision, pin.ContentHash,
		); err != nil {
			return fmt.Errorf("insert runtime mapping pin: %w", err)
		}
	}
	return nil
}

func insertOperation(ctx context.Context, tx *sql.Tx, op runtimecontract.Operation) error {
	requestedAt := op.RequestedAt
	if requestedAt.IsZero() {
		requestedAt = time.Now().UTC()
	}
	attempt := op.Attempt
	if attempt < 1 {
		attempt = 1
	}
	_, err := tx.ExecContext(ctx, `
		INSERT INTO runtime_operations (
			operation_id, runtime_id, desired_generation, kind, idempotency_key,
			request_fingerprint, requested_by, requested_at, updated_at, state,
			agent_operation_id, attempt, result_summary, error_code, audit_id
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		op.OperationID, op.RuntimeID, op.Generation, string(op.Kind), op.IdempotencyKey,
		op.RequestFingerprint, op.RequestedBy, formatTime(requestedAt), formatTime(requestedAt),
		string(op.State), op.AgentOperationID, attempt, op.ResultSummary, op.ErrorCode, op.AuditID,
	)
	if isUniqueViolation(err) {
		// The per-runtime in-flight index is the only remaining unique
		// constraint: a concurrent mutation won the slot.
		return runtimecontract.ErrOperationInFlight
	}
	if err != nil {
		return fmt.Errorf("insert runtime operation: %w", err)
	}
	return nil
}

func scanDesired(row interface {
	Scan(dest ...any) error
}) (runtimecontract.DesiredState, error) {
	var (
		desired                                      runtimecontract.DesiredState
		imageReference, imageDigest                  string
		budgetJSON, restartJSON, logJSON, secretJSON string
		createdAt, updatedAt                         string
	)
	if err := row.Scan(&desired.RuntimeID, &desired.AgentID, &desired.Generation,
		&desired.RevisionID, &desired.RevisionHash, &desired.ConfigDigest,
		&imageReference, &imageDigest, &budgetJSON, &restartJSON, &logJSON,
		&secretJSON, &desired.CreatedBy, &createdAt, &updatedAt); err != nil {
		return runtimecontract.DesiredState{}, err
	}
	image, err := runtimecontract.ParseImageReference(imageReference)
	if err != nil {
		return runtimecontract.DesiredState{}, fmt.Errorf("stored image reference is invalid: %w", err)
	}
	desired.Image = image
	if image.Digest != imageDigest {
		return runtimecontract.DesiredState{}, errors.New("stored image digest does not match the stored image reference")
	}
	if err := json.Unmarshal([]byte(budgetJSON), &desired.Budget); err != nil {
		return runtimecontract.DesiredState{}, fmt.Errorf("parse stored resource budget: %w", err)
	}
	if err := json.Unmarshal([]byte(restartJSON), &desired.RestartPolicy); err != nil {
		return runtimecontract.DesiredState{}, fmt.Errorf("parse stored restart policy: %w", err)
	}
	if err := json.Unmarshal([]byte(logJSON), &desired.LogBudget); err != nil {
		return runtimecontract.DesiredState{}, fmt.Errorf("parse stored log budget: %w", err)
	}
	if err := json.Unmarshal([]byte(secretJSON), &desired.SecretPlan); err != nil {
		return runtimecontract.DesiredState{}, fmt.Errorf("parse stored secret plan: %w", err)
	}
	if desired.CreatedAt, err = parseTime(createdAt); err != nil {
		return runtimecontract.DesiredState{}, fmt.Errorf("parse desired state creation timestamp: %w", err)
	}
	if desired.UpdatedAt, err = parseTime(updatedAt); err != nil {
		return runtimecontract.DesiredState{}, fmt.Errorf("parse desired state update timestamp: %w", err)
	}
	return desired, nil
}

func scanOperation(row interface {
	Scan(dest ...any) error
}) (runtimecontract.Operation, error) {
	var (
		op                     runtimecontract.Operation
		kind, state            string
		requestedAt, updatedAt string
	)
	if err := row.Scan(&op.OperationID, &op.RuntimeID, &op.Generation, &kind,
		&op.IdempotencyKey, &op.RequestFingerprint, &op.RequestedBy, &requestedAt,
		&updatedAt, &state, &op.AgentOperationID, &op.Attempt, &op.ResultSummary,
		&op.ErrorCode, &op.AuditID); err != nil {
		return runtimecontract.Operation{}, err
	}
	op.Kind = runtimecontract.Kind(kind)
	op.State = runtimecontract.OperationState(state)
	var err error
	if op.RequestedAt, err = parseTime(requestedAt); err != nil {
		return runtimecontract.Operation{}, fmt.Errorf("parse operation requested timestamp: %w", err)
	}
	if op.UpdatedAt, err = parseTime(updatedAt); err != nil {
		return runtimecontract.Operation{}, fmt.Errorf("parse operation update timestamp: %w", err)
	}
	return op, nil
}

func mustJSON(value any) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		// The values encoded here are plain structs of strings and integers, so
		// encoding cannot fail; an empty object keeps a corrupt row readable.
		return "{}"
	}
	return string(encoded)
}

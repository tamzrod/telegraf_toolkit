// Package runtimeservice is the API-side runtime lifecycle: it validates an
// approved revision and its pins, records desired state and the operation that
// carries out the change, dispatches one mutation to the restricted host agent,
// and records what the agent observed. It never talks to Docker and never holds
// a secret value (docs/contracts/runtime.md sections 4-7).
package runtimeservice

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/tamzrod/telegraf_toolkit/backend/internal/hostagent"
	"github.com/tamzrod/telegraf_toolkit/backend/internal/metadatastore"
	"github.com/tamzrod/telegraf_toolkit/backend/internal/pipelinecontract"
	"github.com/tamzrod/telegraf_toolkit/backend/internal/registrycontract"
	"github.com/tamzrod/telegraf_toolkit/backend/internal/runtimecontract"
)

// Error is a sanitized runtime failure with a stable code.
type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// Stable service error codes. They are the codes the HTTP layer maps to
// responses in P5-008.
const (
	CodeInvalid               = "invalid"
	CodeRevisionNotFound      = "revision-not-found"
	CodeRevisionNotApproved   = "revision-not-approved"
	CodeRevisionNotRenderable = "revision-not-renderable"
	CodePinsMissing           = "pins-missing"
	CodePinMismatch           = "pin-mismatch"
	CodeRuntimeNotFound       = "runtime-not-found"
	CodeStaleGeneration       = "stale-generation"
	CodeConflict              = "conflict"
	CodeInFlight              = "operation-in-flight"
	CodeAgentUnavailable      = "agent-unavailable"
	CodeAgentRefused          = "agent-refused"
	CodeUnknownOutcome        = "unknown-outcome"
)

// Compiler resolves a mapping pin into processors. It is satisfied by
// pipelineservice.Service; the service never writes mapping rows.
type Compiler interface {
	PrepareGraph(ctx context.Context, doc pipelinecontract.Document) (pipelinecontract.Document, error)
}

// Revision is an approved revision ready to deploy: its identity, the hash of
// its document, the exact rendered configuration bytes and the mapping pins it
// resolved.
type Revision struct {
	RevisionID   string
	RevisionHash string
	Config       []byte
	Pins         []runtimecontract.MappingPin
	// Secrets holds the values bound into Config. It is populated by the
	// service, never by the resolver, and never leaves the process except for
	// the agent request that needs them for log redaction.
	Secrets map[string]string
	// Plan is the sorted credential references the deployment binds.
	Plan []string
}

// RevisionResolver resolves and renders an approved revision.
type RevisionResolver interface {
	Resolve(ctx context.Context, pipelineID string, number int) (Revision, error)
}

// Agent is the API-side agent boundary. *hostagent.Client satisfies it.
type Agent interface {
	Call(ctx context.Context, req hostagent.Request) (hostagent.Response, error)
}

// Platform is the installation's fixed runtime policy. A caller never chooses
// the image or the budgets (sections 9 and 15.1).
type Platform struct {
	Image         runtimecontract.ImageReference
	Budget        runtimecontract.ResourceBudget
	RestartPolicy runtimecontract.RestartPolicy
	LogBudget     runtimecontract.LogBudget
}

// DeployRequest asks for one deployment of an approved revision.
type DeployRequest struct {
	RuntimeID      string
	AgentID        string
	PipelineID     string
	RevisionNumber int
	// SecretRefs names credential references only; a value never reaches the
	// service (section 14, P5-006).
	SecretRefs []string
	Actor      string
	// IdempotencyKey makes a retried request produce no second side effect.
	IdempotencyKey string
	// ExpectedGeneration, when non-zero, fences the write against a caller that
	// read an older generation.
	ExpectedGeneration int
}

// Result is one completed or attempted operation.
type Result struct {
	Operation   runtimecontract.Operation
	Observation *runtimecontract.Observation
	// Drifted reports that the observation shows a difference from desired
	// state. Reconciliation is report-only, so nothing is repaired here.
	Drifted bool
}

// Service is the runtime lifecycle.
type Service struct {
	revisions RevisionResolver
	runtimes  *metadatastore.RuntimeRepository
	agent     Agent
	secrets   SecretResolver
	platform  Platform
	now       func() time.Time
}

// New returns a service. Every dependency is required.
func New(revisions RevisionResolver, runtimes *metadatastore.RuntimeRepository, agent Agent, platform Platform) (*Service, error) {
	if revisions == nil {
		return nil, errors.New("runtime service requires a revision resolver")
	}
	if runtimes == nil {
		return nil, errors.New("runtime service requires a runtime repository")
	}
	if agent == nil {
		return nil, errors.New("runtime service requires an agent client")
	}
	if err := platform.validate(); err != nil {
		return nil, err
	}
	return &Service{revisions: revisions, runtimes: runtimes, agent: agent, platform: platform,
		now: func() time.Time { return time.Now().UTC() }}, nil
}

// SetSecrets attaches the credential resolver. Without one, a revision that
// cites a credential is refused rather than deployed with a marker in place of
// the value.
func (s *Service) SetSecrets(resolver SecretResolver) { s.secrets = resolver }

func (p Platform) validate() error {
	if !p.Image.Valid() {
		return fmt.Errorf("platform image %q is not digest pinned", p.Image.String())
	}
	if err := p.Budget.Validate(); err != nil {
		return fmt.Errorf("platform resource budget: %w", err)
	}
	if err := p.RestartPolicy.Validate(); err != nil {
		return fmt.Errorf("platform restart policy: %w", err)
	}
	if err := p.LogBudget.Validate(); err != nil {
		return fmt.Errorf("platform log budget: %w", err)
	}
	return nil
}

// Deploy creates a runtime or replaces its configuration with a new generation.
// The desired state and the operation commit before any side effect, so a crash
// leaves a recoverable record rather than an untracked container.
func (s *Service) Deploy(ctx context.Context, req DeployRequest) (Result, error) {
	if err := validateRequest(req); err != nil {
		return Result{}, err
	}
	revision, err := s.revisions.Resolve(ctx, req.PipelineID, req.RevisionNumber)
	if err != nil {
		return Result{}, err
	}
	if err := verifyPins(revision.Pins); err != nil {
		return Result{}, err
	}
	if err := s.resolvePlan(ctx, &revision, req.SecretRefs); err != nil {
		return Result{}, err
	}
	// A retried delivery is answered from the recorded operation before any new
	// generation is computed, so a duplicate request has exactly one side effect.
	// The same key with different inputs is a conflict, not a replay.
	requestFingerprint := fingerprint(req, revision, s.platform.Image)
	recorded, found, err := s.runtimes.OperationByIdempotencyKey(ctx, req.Actor, req.RuntimeID, req.IdempotencyKey)
	if err != nil {
		return Result{}, err
	}
	if found {
		if recorded.RequestFingerprint != requestFingerprint {
			return Result{}, &Error{Code: CodeConflict, Message: "This idempotency key was used for a different request."}
		}
		return s.replay(ctx, recorded)
	}

	existing, err := s.runtimes.Desired(ctx, req.RuntimeID)
	switch {
	case errors.Is(err, runtimecontract.ErrNotFound):
		return s.apply(ctx, req, revision, 0, runtimecontract.KindCreate)
	case err != nil:
		return Result{}, err
	}
	if req.ExpectedGeneration != 0 && req.ExpectedGeneration != existing.Generation {
		return Result{}, &Error{Code: CodeStaleGeneration,
			Message: "The runtime changed since you read it. Reload before deploying."}
	}
	return s.apply(ctx, req, revision, existing.Generation, runtimecontract.KindReplace)
}

// Rollback redeploys an earlier approved revision as a new generation. It is a
// deploy with an explicit revision, never an implicit rewind: the previous
// container is only replaced once the earlier revision is running.
func (s *Service) Rollback(ctx context.Context, req DeployRequest) (Result, error) {
	if req.RevisionNumber < 1 {
		return Result{}, &Error{Code: CodeInvalid, Message: "A rollback requires the revision number to restore."}
	}
	return s.Deploy(ctx, req)
}

func (s *Service) apply(ctx context.Context, req DeployRequest, revision Revision, expectedGeneration int, kind runtimecontract.Kind) (Result, error) {
	now := s.now()
	desired := runtimecontract.DesiredState{
		RuntimeID:     req.RuntimeID,
		AgentID:       req.AgentID,
		Generation:    expectedGeneration + 1,
		RevisionID:    revision.RevisionID,
		RevisionHash:  revision.RevisionHash,
		ConfigDigest:  runtimecontract.ConfigDigest(revision.Config),
		Image:         s.platform.Image,
		Budget:        s.platform.Budget,
		RestartPolicy: s.platform.RestartPolicy,
		LogBudget:     s.platform.LogBudget,
		SecretPlan:    runtimecontract.SecretPlan{References: revision.Plan},
		Pins:          revision.Pins,
		CreatedBy:     req.Actor,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	if err := desired.Validate(); err != nil {
		return Result{}, &Error{Code: CodeInvalid, Message: runtimecontract.Sanitize(err.Error())}
	}
	operation := runtimecontract.Operation{
		OperationID:        newOperationID(),
		RuntimeID:          desired.RuntimeID,
		Generation:         desired.Generation,
		Kind:               kind,
		IdempotencyKey:     req.IdempotencyKey,
		RequestFingerprint: fingerprint(req, revision, s.platform.Image),
		RequestedBy:        req.Actor,
		RequestedAt:        now,
		UpdatedAt:          now,
		State:              runtimecontract.OpAccepted,
	}

	var stored runtimecontract.Operation
	var err error
	if kind == runtimecontract.KindCreate {
		stored, err = s.runtimes.CreateRuntime(ctx, desired, operation)
	} else {
		stored, err = s.runtimes.ReplaceRuntime(ctx, expectedGeneration, desired, operation)
	}
	if err != nil {
		return Result{}, mapStoreError(err)
	}
	if stored.OperationID != operation.OperationID {
		// A replayed idempotency key: the original operation already owns the
		// side effect, so this request must not dispatch a second one.
		return s.replay(ctx, stored)
	}
	return s.dispatch(ctx, desired, stored, revision)
}

// replay returns the recorded outcome of a replayed request without a second
// side effect.
func (s *Service) replay(ctx context.Context, stored runtimecontract.Operation) (Result, error) {
	result := Result{Operation: stored}
	observation, found, err := s.runtimes.Observation(ctx, stored.RuntimeID)
	if err != nil {
		return result, err
	}
	if found {
		result.Observation = &observation
		desired, err := s.runtimes.Desired(ctx, stored.RuntimeID)
		if err == nil {
			result.Drifted = desired.Drifted(observation)
		}
	}
	return result, nil
}

// dispatch sends the single mutation to the agent and records the outcome.
func (s *Service) dispatch(ctx context.Context, desired runtimecontract.DesiredState, operation runtimecontract.Operation, revision Revision) (Result, error) {
	if err := s.runtimes.TransitionOperation(ctx, operation.OperationID, metadatastore.OperationTransition{
		FromStates: []runtimecontract.OperationState{runtimecontract.OpAccepted},
		To:         runtimecontract.OpDispatched,
	}); err != nil && !errors.Is(err, runtimecontract.ErrOperationState) {
		return Result{}, err
	}

	response, err := s.agent.Call(ctx, hostagent.Request{
		Operation:     string(operation.Kind),
		RequestID:     operation.OperationID,
		RuntimeID:     desired.RuntimeID,
		Generation:    desired.Generation,
		Image:         desired.Image.String(),
		Config:        revision.Config,
		Secrets:       revision.Secrets,
		ConfigDigest:  desired.ConfigDigest,
		Budget:        &desired.Budget,
		RestartPolicy: &desired.RestartPolicy,
		LogBudget:     &desired.LogBudget,
		SecretPlan:    &desired.SecretPlan,
	})
	if err != nil {
		return s.recordAgentFailure(ctx, desired, operation, err)
	}

	observation, obsErr := s.recordResponse(ctx, desired, response)
	if obsErr != nil {
		return Result{}, obsErr
	}
	_ = s.runtimes.TransitionOperation(ctx, operation.OperationID, metadatastore.OperationTransition{
		FromStates:       []runtimecontract.OperationState{runtimecontract.OpDispatched},
		To:               runtimecontract.OpSucceeded,
		AgentOperationID: response.OperationID,
		ResultSummary:    "the agent reported the runtime converged",
	})
	_ = s.runtimes.RecordAudit(ctx, metadatastore.RuntimeAuditEvent{
		Actor: operation.RequestedBy, Permission: operation.Kind.Permission(),
		RuntimeID: desired.RuntimeID, OperationID: operation.OperationID,
		Generation: desired.Generation, RevisionID: desired.RevisionID, Pins: desired.Pins,
		Outcome: metadatastore.AuditSucceeded, At: s.now(),
	})
	stored, err := s.runtimes.Operation(ctx, operation.OperationID)
	if err != nil {
		stored = operation
	}
	return Result{Operation: stored, Observation: observation}, nil
}

// recordAgentFailure distinguishes a refusal (a known failure) from an
// unreachable agent (an unknown outcome that must never be reported as
// success).
func (s *Service) recordAgentFailure(ctx context.Context, desired runtimecontract.DesiredState, operation runtimecontract.Operation, callErr error) (Result, error) {
	code := runtimecontract.CodeUnavailable
	state := runtimecontract.OpUnknown
	outcome := metadatastore.AuditUnknown
	message := "The host agent did not answer, so the outcome is unknown."
	var protocolErr *hostagent.Error
	if errors.As(callErr, &protocolErr) {
		code = protocolErr.Code
		state = runtimecontract.OpFailed
		outcome = metadatastore.AuditFailed
		message = runtimecontract.Sanitize(protocolErr.Message)
	}
	_ = s.runtimes.TransitionOperation(ctx, operation.OperationID, metadatastore.OperationTransition{
		FromStates:    []runtimecontract.OperationState{runtimecontract.OpDispatched},
		To:            state,
		ResultSummary: message,
		ErrorCode:     code,
	})
	_ = s.runtimes.RecordAudit(ctx, metadatastore.RuntimeAuditEvent{
		Actor: operation.RequestedBy, Permission: operation.Kind.Permission(),
		RuntimeID: desired.RuntimeID, OperationID: operation.OperationID,
		Generation: desired.Generation, RevisionID: desired.RevisionID, Pins: desired.Pins,
		Outcome: outcome, ErrorCode: code, At: s.now(),
	})
	stored, err := s.runtimes.Operation(ctx, operation.OperationID)
	if err != nil {
		stored = operation
	}
	if state == runtimecontract.OpUnknown {
		return Result{Operation: stored}, &Error{Code: CodeUnknownOutcome, Message: message}
	}
	return Result{Operation: stored}, &Error{Code: CodeAgentRefused, Message: message}
}

func (s *Service) recordResponse(ctx context.Context, desired runtimecontract.DesiredState, response hostagent.Response) (*runtimecontract.Observation, error) {
	if response.Observation == nil {
		return nil, &Error{Code: CodeAgentRefused, Message: "The agent reported success without an observation."}
	}
	observation := response.Observation.ToContract()
	if err := observation.Validate(); err != nil {
		return nil, &Error{Code: CodeAgentRefused, Message: "The agent reported an unusable observation."}
	}
	if observation.RuntimeID != desired.RuntimeID {
		return nil, &Error{Code: CodeAgentRefused, Message: "The agent answered for a different runtime."}
	}
	if _, err := s.runtimes.RecordObservation(ctx, observation); err != nil {
		return nil, err
	}
	return &observation, nil
}

// Observe asks the agent for the actual state and records it. A report-only
// reconciliation calls it; nothing is repaired.
func (s *Service) Observe(ctx context.Context, runtimeID string) (Result, error) {
	desired, err := s.runtimes.Desired(ctx, runtimeID)
	if err != nil {
		return Result{}, mapStoreError(err)
	}
	response, err := s.agent.Call(ctx, hostagent.Request{
		Operation:  string(runtimecontract.KindInspect),
		RequestID:  newOperationID(),
		RuntimeID:  runtimeID,
		Generation: desired.Generation,
	})
	if err != nil {
		var protocolErr *hostagent.Error
		if errors.As(err, &protocolErr) {
			return Result{}, &Error{Code: CodeAgentRefused, Message: runtimecontract.Sanitize(protocolErr.Message)}
		}
		return Result{}, &Error{Code: CodeAgentUnavailable, Message: "The host agent is unreachable."}
	}
	observation, err := s.recordResponse(ctx, desired, response)
	if err != nil {
		return Result{}, err
	}
	return Result{Observation: observation, Drifted: desired.Drifted(*observation)}, nil
}

// DriftReport is one report-only reconciliation result.
type DriftReport struct {
	RuntimeID  string
	Generation int
	RevisionID string
	State      runtimecontract.State
	Drifted    bool
	Converged  bool
	Unknown    bool
	LastError  string
	ObservedAt time.Time
}

// Reconcile inspects every runtime and reports drift. It never deploys,
// restarts or removes anything: the contract's reconciliation is report-only.
func (s *Service) Reconcile(ctx context.Context) ([]DriftReport, error) {
	desired, err := s.runtimes.ListDesired(ctx)
	if err != nil {
		return nil, err
	}
	reports := make([]DriftReport, 0, len(desired))
	for _, item := range desired {
		report := DriftReport{RuntimeID: item.RuntimeID, Generation: item.Generation, RevisionID: item.RevisionID}
		observation, found, err := s.runtimes.Observation(ctx, item.RuntimeID)
		if err != nil {
			return nil, err
		}
		if found {
			report.State = observation.State
			report.ObservedAt = observation.ObservedAt
			report.LastError = observation.LastError
			report.Converged = item.Converged(observation)
			report.Drifted = item.Drifted(observation)
		} else {
			report.Unknown = true
			report.State = runtimecontract.StateUnknown
		}
		reports = append(reports, report)
	}
	return reports, nil
}

// Snapshot is one runtime's read model: its accepted desired state, the last
// observation the agent reported (if any) and its operation records.
type Snapshot struct {
	Desired     runtimecontract.DesiredState
	Observation *runtimecontract.Observation
	Operations  []runtimecontract.Operation
}

// Snapshot returns one runtime's read model. An unknown runtime is a
// runtime-not-found error; it never reports an empty or invented state.
func (s *Service) Snapshot(ctx context.Context, runtimeID string) (Snapshot, error) {
	desired, err := s.runtimes.Desired(ctx, runtimeID)
	if err != nil {
		return Snapshot{}, mapStoreError(err)
	}
	snapshot := Snapshot{Desired: desired}
	observation, found, err := s.runtimes.Observation(ctx, runtimeID)
	if err != nil {
		return Snapshot{}, err
	}
	if found {
		snapshot.Observation = &observation
	}
	operations, err := s.runtimes.ListOperations(ctx, runtimeID)
	if err != nil {
		return Snapshot{}, err
	}
	snapshot.Operations = operations
	return snapshot, nil
}

// List returns every runtime this installation knows, ordered by runtime id.
func (s *Service) List(ctx context.Context) ([]Snapshot, error) {
	desired, err := s.runtimes.ListDesired(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Snapshot, 0, len(desired))
	for _, item := range desired {
		snapshot := Snapshot{Desired: item}
		observation, found, err := s.runtimes.Observation(ctx, item.RuntimeID)
		if err != nil {
			return nil, err
		}
		if found {
			snapshot.Observation = &observation
		}
		out = append(out, snapshot)
	}
	return out, nil
}

// Audit returns the recorded audit events for one runtime.
func (s *Service) Audit(ctx context.Context, runtimeID string) ([]metadatastore.RuntimeAuditEvent, error) {
	if _, err := s.runtimes.Desired(ctx, runtimeID); err != nil {
		return nil, mapStoreError(err)
	}
	return s.runtimes.ListAudit(ctx, runtimeID)
}

// RecordDenial records a refused request. The API calls it for every permission
// or scope denial so a refused attempt is as visible as a completed one; a
// failure to record never turns a denial into an allow.
func (s *Service) RecordDenial(ctx context.Context, actor, permission, runtimeID, operationID, errorCode string) {
	_ = s.runtimes.RecordAudit(ctx, metadatastore.RuntimeAuditEvent{
		Actor: actor, Permission: permission, RuntimeID: runtimeID, OperationID: operationID,
		Outcome: metadatastore.AuditDenied, ErrorCode: errorCode, At: s.now(),
	})
}

// PriorOperation returns the operation a principal already recorded for an
// idempotency key, whichever runtime it belongs to. A create mints its runtime
// id on the server, so a retried create is recognised by the key alone.
func (s *Service) PriorOperation(ctx context.Context, actor, key string) (runtimecontract.Operation, bool, error) {
	return s.runtimes.OperationByRequestKey(ctx, actor, key)
}

// Recover reconciles operation records after an API restart or reboot. Nothing
// is re-executed: an interrupted side effect becomes unknown, and an
// undispatched one is cancelled.
func (s *Service) Recover(ctx context.Context) (metadatastore.RecoveryResult, error) {
	return s.runtimes.RecoverInFlightOperations(ctx, s.now())
}

// LifecycleRequest is one non-deploying lifecycle operation.
type LifecycleRequest struct {
	RuntimeID      string
	Actor          string
	Generation     int
	IdempotencyKey string
	// TimeoutSeconds bounds a graceful stop.
	TimeoutSeconds int
}

// Stop, Start, Restart and Remove dispatch one operation each. Every one is
// recorded before it is dispatched and audited after it completes.
func (s *Service) Stop(ctx context.Context, req LifecycleRequest) (Result, error) {
	return s.lifecycle(ctx, req, runtimecontract.KindStop)
}

func (s *Service) Start(ctx context.Context, req LifecycleRequest) (Result, error) {
	return s.lifecycle(ctx, req, runtimecontract.KindStart)
}

func (s *Service) Restart(ctx context.Context, req LifecycleRequest) (Result, error) {
	return s.lifecycle(ctx, req, runtimecontract.KindRestart)
}

func (s *Service) Remove(ctx context.Context, req LifecycleRequest) (Result, error) {
	return s.lifecycle(ctx, req, runtimecontract.KindRemove)
}

func (s *Service) lifecycle(ctx context.Context, req LifecycleRequest, kind runtimecontract.Kind) (Result, error) {
	if strings.TrimSpace(req.Actor) == "" {
		return Result{}, &Error{Code: CodeInvalid, Message: "An operator identity is required."}
	}
	if req.IdempotencyKey == "" {
		return Result{}, &Error{Code: CodeInvalid, Message: "An idempotency key is required."}
	}
	desired, err := s.runtimes.Desired(ctx, req.RuntimeID)
	if err != nil {
		return Result{}, mapStoreError(err)
	}
	if req.Generation != 0 && req.Generation != desired.Generation {
		return Result{}, &Error{Code: CodeStaleGeneration,
			Message: "The runtime changed since you read it. Reload before acting."}
	}
	// Restarting a runtime whose credential was revoked would bring it back with
	// an unusable secret plan, so it is refused until the plan is updated.
	if kind == runtimecontract.KindRestart {
		if err := s.stalePlan(ctx, desired.SecretPlan); err != nil {
			return Result{}, err
		}
	}
	now := s.now()
	operation := runtimecontract.Operation{
		OperationID:        newOperationID(),
		RuntimeID:          desired.RuntimeID,
		Generation:         desired.Generation,
		Kind:               kind,
		IdempotencyKey:     req.IdempotencyKey,
		RequestFingerprint: runtimecontract.ContentHash([]byte(string(kind) + "\x00" + req.RuntimeID)),
		RequestedBy:        req.Actor,
		RequestedAt:        now,
		UpdatedAt:          now,
		State:              runtimecontract.OpAccepted,
	}
	// Lifecycle operations do not change desired state, so the record is
	// inserted directly rather than through a desired-state write.
	stored, err := s.runtimes.InsertOperation(ctx, operation)
	if err != nil {
		return Result{}, mapStoreError(err)
	}
	if stored.OperationID != operation.OperationID {
		return s.replay(ctx, stored)
	}

	request := hostagent.Request{
		Operation:  string(kind),
		RequestID:  operation.OperationID,
		RuntimeID:  desired.RuntimeID,
		Generation: desired.Generation,
	}
	if kind == runtimecontract.KindStop && req.TimeoutSeconds > 0 {
		request.GracePeriodSeconds = req.TimeoutSeconds
	}
	return s.dispatchLifecycle(ctx, desired, operation, request)
}

func (s *Service) dispatchLifecycle(ctx context.Context, desired runtimecontract.DesiredState, operation runtimecontract.Operation, request hostagent.Request) (Result, error) {
	if err := s.runtimes.TransitionOperation(ctx, operation.OperationID, metadatastore.OperationTransition{
		FromStates: []runtimecontract.OperationState{runtimecontract.OpAccepted},
		To:         runtimecontract.OpDispatched,
	}); err != nil && !errors.Is(err, runtimecontract.ErrOperationState) {
		return Result{}, err
	}
	response, err := s.agent.Call(ctx, request)
	if err != nil {
		return s.recordAgentFailure(ctx, desired, operation, err)
	}
	observation, err := s.recordResponse(ctx, desired, response)
	if err != nil {
		return Result{}, err
	}
	_ = s.runtimes.TransitionOperation(ctx, operation.OperationID, metadatastore.OperationTransition{
		FromStates:       []runtimecontract.OperationState{runtimecontract.OpDispatched},
		To:               runtimecontract.OpSucceeded,
		AgentOperationID: response.OperationID,
		ResultSummary:    "the agent reported the operation completed",
	})
	_ = s.runtimes.RecordAudit(ctx, metadatastore.RuntimeAuditEvent{
		Actor: operation.RequestedBy, Permission: operation.Kind.Permission(),
		RuntimeID: desired.RuntimeID, OperationID: operation.OperationID,
		Generation: desired.Generation, RevisionID: desired.RevisionID, Pins: desired.Pins,
		Outcome: metadatastore.AuditSucceeded, At: s.now(),
	})
	stored, err := s.runtimes.Operation(ctx, operation.OperationID)
	if err != nil {
		stored = operation
	}
	return Result{Operation: stored, Observation: observation}, nil
}

// Logs returns a bounded, redacted log tail from the agent.
func (s *Service) Logs(ctx context.Context, runtimeID string, request hostagent.LogRequest) (hostagent.LogResponse, error) {
	if _, err := s.runtimes.Desired(ctx, runtimeID); err != nil {
		return hostagent.LogResponse{}, mapStoreError(err)
	}
	response, err := s.agent.Call(ctx, hostagent.Request{
		Operation:  string(runtimecontract.KindLogs),
		RequestID:  newOperationID(),
		RuntimeID:  runtimeID,
		LogRequest: &request,
	})
	if err != nil {
		return hostagent.LogResponse{}, agentError(err)
	}
	if response.Logs == nil {
		return hostagent.LogResponse{}, &Error{Code: CodeAgentRefused, Message: "The agent returned no logs."}
	}
	return *response.Logs, nil
}

// Stats returns one on-demand resource sample from the agent.
func (s *Service) Stats(ctx context.Context, runtimeID string) (hostagent.StatsResponse, error) {
	if _, err := s.runtimes.Desired(ctx, runtimeID); err != nil {
		return hostagent.StatsResponse{}, mapStoreError(err)
	}
	response, err := s.agent.Call(ctx, hostagent.Request{
		Operation: string(runtimecontract.KindStats),
		RequestID: newOperationID(),
		RuntimeID: runtimeID,
	})
	if err != nil {
		return hostagent.StatsResponse{}, agentError(err)
	}
	if response.Stats == nil {
		return hostagent.StatsResponse{}, &Error{Code: CodeAgentRefused, Message: "The agent returned no stats."}
	}
	return *response.Stats, nil
}

func agentError(err error) error {
	var protocolErr *hostagent.Error
	if errors.As(err, &protocolErr) {
		return &Error{Code: CodeAgentRefused, Message: runtimecontract.Sanitize(protocolErr.Message)}
	}
	return &Error{Code: CodeAgentUnavailable, Message: "The host agent is unreachable."}
}

func validateRequest(req DeployRequest) error {
	if strings.TrimSpace(req.RuntimeID) == "" {
		return &Error{Code: CodeInvalid, Message: "A runtime id is required."}
	}
	if strings.TrimSpace(req.AgentID) == "" {
		return &Error{Code: CodeInvalid, Message: "An agent id is required."}
	}
	if strings.TrimSpace(req.PipelineID) == "" {
		return &Error{Code: CodeInvalid, Message: "A pipeline id is required."}
	}
	if req.RevisionNumber < 1 {
		return &Error{Code: CodeInvalid, Message: "A revision number is required."}
	}
	if strings.TrimSpace(req.Actor) == "" {
		return &Error{Code: CodeInvalid, Message: "An operator identity is required."}
	}
	if req.IdempotencyKey == "" {
		return &Error{Code: CodeInvalid, Message: "An idempotency key is required."}
	}
	return nil
}

// verifyPins refuses a deployment whose mapping pins are incomplete, so a
// runtime never runs against an unrecorded mapping revision.
func verifyPins(pins []runtimecontract.MappingPin) error {
	for _, pin := range pins {
		if err := pin.Validate(); err != nil {
			return &Error{Code: CodePinMismatch, Message: runtimecontract.Sanitize(err.Error())}
		}
	}
	return nil
}

// fingerprint identifies the request's inputs, not the generation it produces,
// so a retried delivery of the same request is recognised and a reused key with
// different inputs is refused.
func fingerprint(req DeployRequest, revision Revision, image runtimecontract.ImageReference) string {
	refs := append([]string(nil), req.SecretRefs...)
	sort.Strings(refs)
	payload := strings.Join([]string{
		req.RuntimeID, req.AgentID, req.PipelineID, fmt.Sprint(req.RevisionNumber),
		revision.RevisionID, revision.RevisionHash, runtimecontract.ConfigDigest(revision.Config),
		image.String(), strings.Join(refs, ","),
	}, "\x00")
	return runtimecontract.ContentHash([]byte(payload))
}

func mapStoreError(err error) error {
	switch {
	case errors.Is(err, runtimecontract.ErrNotFound), errors.Is(err, metadatastore.ErrPipelineNotFound):
		return &Error{Code: CodeRuntimeNotFound, Message: "The runtime does not exist."}
	case errors.Is(err, runtimecontract.ErrStaleGeneration):
		return &Error{Code: CodeStaleGeneration, Message: "The runtime changed since you read it. Reload before acting."}
	case errors.Is(err, runtimecontract.ErrOperationInFlight):
		return &Error{Code: CodeInFlight, Message: "Another operation for this runtime is still in progress."}
	case errors.Is(err, runtimecontract.ErrIdempotencyConflict):
		return &Error{Code: CodeConflict, Message: "This idempotency key was used for a different request."}
	case errors.Is(err, runtimecontract.ErrOperationState):
		return &Error{Code: CodeConflict, Message: "The operation is no longer in the state this request expected."}
	}
	return err
}

func newOperationID() string {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		panic("runtime service: crypto/rand is unavailable")
	}
	return "op-" + hex.EncodeToString(buf[:])
}

// RevisionResolver over the metadata store.

// StoreResolver resolves approved pipeline revisions from the metadata store,
// renders them and records the mapping pins they resolved.
type StoreResolver struct {
	Pipelines *metadatastore.PipelineRepository
	Mappings  *metadatastore.MappingProfileRepository
	Schemas   *metadatastore.CanonicalSchemaRepository
	// Compiler is optional; it is required only for a graph revision that cites
	// a mapping.
	Compiler Compiler
}

// Resolve returns an approved revision ready to deploy.
func (r StoreResolver) Resolve(ctx context.Context, pipelineID string, number int) (Revision, error) {
	if r.Pipelines == nil {
		return Revision{}, errors.New("runtime service: no pipeline repository configured")
	}
	revision, err := r.Pipelines.Get(ctx, pipelineID, number)
	if err != nil {
		if errors.Is(err, metadatastore.ErrPipelineNotFound) {
			return Revision{}, &Error{Code: CodeRevisionNotFound, Message: "The requested pipeline revision does not exist."}
		}
		return Revision{}, err
	}
	if revision.State != "approved" {
		return Revision{}, &Error{Code: CodeRevisionNotApproved,
			Message: "Only an approved pipeline revision can be deployed."}
	}
	var doc pipelinecontract.Document
	if err := json.Unmarshal([]byte(revision.DocumentJSON), &doc); err != nil {
		return Revision{}, &Error{Code: CodeRevisionNotRenderable, Message: "The approved revision could not be read."}
	}
	pins, err := r.pins(ctx, doc)
	if err != nil {
		return Revision{}, err
	}
	rendered, err := r.render(ctx, doc)
	if err != nil {
		return Revision{}, err
	}
	return Revision{
		RevisionID:   revision.RevisionID,
		RevisionHash: runtimecontract.ContentHash([]byte(revision.DocumentJSON)),
		Config:       []byte(rendered),
		Pins:         pins,
	}, nil
}

func (r StoreResolver) render(ctx context.Context, doc pipelinecontract.Document) (string, error) {
	switch doc.Mode {
	case pipelinecontract.ModeManual:
		if doc.Manual == nil {
			return "", &Error{Code: CodeRevisionNotRenderable, Message: "The approved revision has no configuration body."}
		}
		return doc.Manual.TOML, nil
	case pipelinecontract.ModeGraph:
		prepared := doc
		if doc.Graph != nil && doc.Graph.Mapping != nil {
			if r.Compiler == nil {
				return "", &Error{Code: CodePinsMissing,
					Message: "The approved revision cites a mapping that is not compiled in this installation."}
			}
			compiled, err := r.Compiler.PrepareGraph(ctx, doc)
			if err != nil {
				return "", &Error{Code: CodeRevisionNotRenderable,
					Message: "The mapping pin could not be compiled into the approved revision."}
			}
			prepared = compiled
		}
		toml, err := pipelinecontract.Generate(prepared)
		if err != nil {
			return "", &Error{Code: CodeRevisionNotRenderable,
				Message: "The approved revision cannot be rendered without dropping configuration."}
		}
		return toml, nil
	default:
		return "", &Error{Code: CodeRevisionNotRenderable, Message: "The revision mode is not supported."}
	}
}

// pins verifies every mapping revision the document cites against the store and
// returns the pins to record.
func (r StoreResolver) pins(ctx context.Context, doc pipelinecontract.Document) ([]runtimecontract.MappingPin, error) {
	if doc.Graph == nil || doc.Graph.Mapping == nil {
		return nil, nil
	}
	ref := doc.Graph.Mapping
	if r.Mappings == nil || r.Schemas == nil {
		return nil, &Error{Code: CodePinsMissing, Message: "The installation cannot verify mapping pins."}
	}
	profile, found, err := r.Mappings.Get(ref.ProfileID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, &Error{Code: CodePinsMissing, Message: "The mapping profile revision the pipeline cites does not exist."}
	}
	if profile.Revision != ref.Revision {
		return nil, &Error{Code: CodePinMismatch, Message: "The pipeline cites a different mapping profile revision than the store holds."}
	}
	if profile.State != registrycontract.CanonicalStateApproved {
		return nil, &Error{Code: CodePinMismatch, Message: "The mapping profile revision the pipeline cites is not approved."}
	}
	if profile.ContentHash != ref.ContentHash {
		return nil, &Error{Code: CodePinMismatch, Message: "The mapping profile changed since the pipeline was approved."}
	}
	pins := []runtimecontract.MappingPin{{
		Kind:        runtimecontract.PinMappingProfile,
		LogicalKey:  profile.LogicalKey,
		Revision:    profile.Revision,
		ContentHash: profile.ContentHash,
	}}
	if profile.CanonicalLogicalKey != "" {
		schema, found, err := r.Schemas.GetByLogical(profile.CanonicalLogicalKey, profile.CanonicalRevision)
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, &Error{Code: CodePinsMissing, Message: "The canonical schema revision the mapping cites does not exist."}
		}
		pins = append(pins, runtimecontract.MappingPin{
			Kind:        runtimecontract.PinCanonicalSchema,
			LogicalKey:  schema.LogicalKey,
			Revision:    schema.Revision,
			ContentHash: schema.ContentHash,
		})
	}
	return pins, nil
}

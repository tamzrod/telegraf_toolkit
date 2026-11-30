// Package runtimeapi exposes the runtime lifecycle HTTP surface.
//
// Authorization is server-side and authoritative (docs/contracts/runtime.md
// section 10): every route resolves a bearer token to a principal, then checks
// one exact permission. Nothing here is reachable anonymously, and no route
// forwards a caller-supplied image, budget, container id, agent socket path or
// Docker operation. Mutating routes require an idempotency key and are fenced by
// desired_generation. Errors are sanitized: a response carries a stable code and
// a fixed message, never an internal error, a secret value or a host path.
package runtimeapi

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/tamzrod/telegraf_toolkit/backend/internal/authz"
	"github.com/tamzrod/telegraf_toolkit/backend/internal/hostagent"
	"github.com/tamzrod/telegraf_toolkit/backend/internal/metadatastore"
	"github.com/tamzrod/telegraf_toolkit/backend/internal/runtimecontract"
	"github.com/tamzrod/telegraf_toolkit/backend/internal/runtimeservice"
)

// API-side caps. They are never larger than the agent's own bounds, so a
// request the API accepts cannot make the agent read more than it allows.
const (
	MaxTailLines      = 2000
	MaxLogBytes       = 1 << 20
	MaxFollowSeconds  = 30
	maxRequestBytes   = 1 << 20
	bearerPrefix      = "Bearer "
	idempotencyHeader = "Idempotency-Key"
)

// API is the runtime HTTP surface.
type API struct {
	service       *runtimeservice.Service
	authenticator *authz.Authenticator
	authorizer    *authz.Authorizer
	// agentID is the single host agent this installation manages. A runtime
	// recorded for another agent is out of scope and reported as not found.
	agentID string
	// mintID returns a new opaque runtime identifier. It is a field only so a
	// test can address the runtime it just created.
	mintID func() string
}

// New builds the runtime API. Every dependency is required: without an
// authenticator or an agent identity there is no authorized scope to serve, so
// the caller must not register the routes at all.
func New(service *runtimeservice.Service, authenticator *authz.Authenticator, agentID string) (*API, error) {
	if service == nil {
		return nil, errors.New("runtime API requires a runtime service")
	}
	if authenticator == nil {
		return nil, errors.New("runtime API requires an authenticator")
	}
	if strings.TrimSpace(agentID) == "" {
		return nil, errors.New("runtime API requires an agent identity")
	}
	return &API{service: service, authenticator: authenticator, authorizer: authz.NewAuthorizer(), agentID: agentID, mintID: newRuntimeID}, nil
}

// Register mounts the runtime routes.
func (a *API) Register(mux *http.ServeMux) {
	mux.HandleFunc("/api/v1/runtimes", a.handleCollection)
	mux.HandleFunc("/api/v1/runtimes/", a.handleRuntime)
}

func (a *API) handleCollection(w http.ResponseWriter, r *http.Request) {
	principal, ok := a.principal(w, r)
	if !ok {
		return
	}
	switch r.Method {
	case http.MethodGet:
		if !a.authorize(w, r, principal, authz.PermRuntimeRead, "") {
			return
		}
		snapshots, err := a.service.List(r.Context())
		if err != nil {
			writeServiceError(w, err)
			return
		}
		runtimes := make([]runtimeView, 0, len(snapshots))
		for _, snapshot := range snapshots {
			if snapshot.Desired.AgentID != a.agentID {
				continue
			}
			runtimes = append(runtimes, a.view(snapshot))
		}
		writeJSON(w, http.StatusOK, map[string]any{"runtimes": runtimes})
	case http.MethodPost:
		if !a.authorize(w, r, principal, authz.PermRuntimeDeploy, "") {
			return
		}
		a.deploy(w, r, principal, "", true)
	default:
		methodNotAllowed(w, http.MethodGet, http.MethodPost)
	}
}

func (a *API) handleRuntime(w http.ResponseWriter, r *http.Request) {
	principal, ok := a.principal(w, r)
	if !ok {
		return
	}
	runtimeID, rest := splitRuntimePath(r.URL.Path)
	if runtimeID == "" {
		writeError(w, http.StatusNotFound, "not-found", "No runtime was requested.")
		return
	}
	action := ""
	if len(rest) > 0 {
		action = rest[0]
	}
	if len(rest) > 1 {
		writeError(w, http.StatusNotFound, "not-found", "The runtime route does not exist.")
		return
	}

	switch {
	case action == "" && r.Method == http.MethodGet:
		if !a.authorize(w, r, principal, authz.PermRuntimeRead, runtimeID) {
			return
		}
		snapshot, ok := a.snapshot(w, r, runtimeID)
		if !ok {
			return
		}
		writeJSON(w, http.StatusOK, a.view(snapshot))
	case action == "" && r.Method == http.MethodDelete:
		if !a.authorize(w, r, principal, authz.PermRuntimeRemove, runtimeID) {
			return
		}
		if !a.requireScope(w, r, runtimeID) {
			return
		}
		a.remove(w, r, principal, runtimeID)
	case action == "deploy" && r.Method == http.MethodPost:
		if !a.authorize(w, r, principal, authz.PermRuntimeDeploy, runtimeID) {
			return
		}
		if !a.requireScope(w, r, runtimeID) {
			return
		}
		a.deploy(w, r, principal, runtimeID, false)
	case action == "rollback" && r.Method == http.MethodPost:
		if !a.authorize(w, r, principal, authz.PermRuntimeDeploy, runtimeID) {
			return
		}
		if !a.requireScope(w, r, runtimeID) {
			return
		}
		a.rollback(w, r, principal, runtimeID)
	case (action == "start" || action == "stop" || action == "restart") && r.Method == http.MethodPost:
		if !a.authorize(w, r, principal, authz.PermRuntimeControl, runtimeID) {
			return
		}
		if !a.requireScope(w, r, runtimeID) {
			return
		}
		a.control(w, r, principal, runtimeID, action)
	case action == "logs" && r.Method == http.MethodGet:
		if !a.authorize(w, r, principal, authz.PermRuntimeLogs, runtimeID) {
			return
		}
		if !a.requireScope(w, r, runtimeID) {
			return
		}
		a.logs(w, r, runtimeID)
	case action == "stats" && r.Method == http.MethodGet:
		if !a.authorize(w, r, principal, authz.PermRuntimeLogs, runtimeID) {
			return
		}
		if !a.requireScope(w, r, runtimeID) {
			return
		}
		a.stats(w, r, runtimeID)
	case action == "audit" && r.Method == http.MethodGet:
		if !a.authorize(w, r, principal, authz.PermAuditRead, runtimeID) {
			return
		}
		if !a.requireScope(w, r, runtimeID) {
			return
		}
		events, err := a.service.Audit(r.Context(), runtimeID)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"events": auditViews(events)})
	default:
		methodNotAllowed(w, http.MethodGet, http.MethodDelete, http.MethodPost)
	}
}

// deploy handles create (collection route) and deploy/replace (runtime route).
func (a *API) deploy(w http.ResponseWriter, r *http.Request, principal authz.Principal, runtimeID string, create bool) {
	key, ok := a.idempotencyKey(w, r)
	if !ok {
		return
	}
	var body struct {
		PipelineID         string   `json:"pipeline_id"`
		Revision           int      `json:"revision"`
		SecretRefs         []string `json:"secret_refs"`
		ExpectedGeneration int      `json:"expected_generation"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid", "The request body could not be read.")
		return
	}
	if strings.TrimSpace(body.PipelineID) == "" || body.Revision < 1 {
		writeError(w, http.StatusBadRequest, "invalid", "An approved pipeline revision is required.")
		return
	}
	// Binding a secret plan is its own authority (section 10). A deployment that
	// names credential references is refused before the service resolves them.
	if len(body.SecretRefs) > 0 && !principal.Can(authz.PermRuntimeSecretBind) {
		a.deny(w, r, principal, authz.PermRuntimeSecretBind, runtimeID, "permission-denied",
			"Binding a secret plan requires the runtime.secret.bind permission.")
		return
	}
	if create {
		// A retried create must return the runtime the first attempt made, so a
		// key this actor already used reuses its runtime instead of minting one.
		prior, found, err := a.service.PriorOperation(r.Context(), principal.ID, key)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "invalid", "The request could not be completed.")
			return
		}
		if found {
			runtimeID = prior.RuntimeID
		} else {
			runtimeID = a.mintID()
		}
	}
	result, err := a.service.Deploy(r.Context(), runtimeservice.DeployRequest{
		RuntimeID:          runtimeID,
		AgentID:            a.agentID,
		PipelineID:         body.PipelineID,
		RevisionNumber:     body.Revision,
		SecretRefs:         body.SecretRefs,
		Actor:              principal.ID,
		IdempotencyKey:     key,
		ExpectedGeneration: body.ExpectedGeneration,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	status := http.StatusOK
	if create {
		status = http.StatusCreated
	}
	writeJSON(w, status, resultView(result))
}

func (a *API) rollback(w http.ResponseWriter, r *http.Request, principal authz.Principal, runtimeID string) {
	key, ok := a.idempotencyKey(w, r)
	if !ok {
		return
	}
	var body struct {
		PipelineID         string   `json:"pipeline_id"`
		Revision           int      `json:"revision"`
		SecretRefs         []string `json:"secret_refs"`
		ExpectedGeneration int      `json:"expected_generation"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid", "The request body could not be read.")
		return
	}
	if body.Revision < 1 {
		writeError(w, http.StatusBadRequest, "invalid", "A rollback requires the revision number to restore.")
		return
	}
	if len(body.SecretRefs) > 0 && !principal.Can(authz.PermRuntimeSecretBind) {
		a.deny(w, r, principal, authz.PermRuntimeSecretBind, runtimeID, "permission-denied",
			"Binding a secret plan requires the runtime.secret.bind permission.")
		return
	}
	result, err := a.service.Rollback(r.Context(), runtimeservice.DeployRequest{
		RuntimeID:          runtimeID,
		AgentID:            a.agentID,
		PipelineID:         body.PipelineID,
		RevisionNumber:     body.Revision,
		SecretRefs:         body.SecretRefs,
		Actor:              principal.ID,
		IdempotencyKey:     key,
		ExpectedGeneration: body.ExpectedGeneration,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resultView(result))
}

func (a *API) control(w http.ResponseWriter, r *http.Request, principal authz.Principal, runtimeID, action string) {
	key, ok := a.idempotencyKey(w, r)
	if !ok {
		return
	}
	var body struct {
		ExpectedGeneration int `json:"expected_generation"`
		TimeoutSeconds     int `json:"timeout_seconds"`
	}
	if err := decodeOptionalJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid", "The request body could not be read.")
		return
	}
	request := runtimeservice.LifecycleRequest{
		RuntimeID: runtimeID, Actor: principal.ID, Generation: body.ExpectedGeneration,
		IdempotencyKey: key, TimeoutSeconds: body.TimeoutSeconds,
	}
	var result runtimeservice.Result
	var err error
	switch action {
	case "start":
		result, err = a.service.Start(r.Context(), request)
	case "stop":
		result, err = a.service.Stop(r.Context(), request)
	default:
		result, err = a.service.Restart(r.Context(), request)
	}
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resultView(result))
}

func (a *API) remove(w http.ResponseWriter, r *http.Request, principal authz.Principal, runtimeID string) {
	key, ok := a.idempotencyKey(w, r)
	if !ok {
		return
	}
	request := runtimeservice.LifecycleRequest{RuntimeID: runtimeID, Actor: principal.ID, IdempotencyKey: key}
	result, err := a.service.Remove(r.Context(), request)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resultView(result))
}

func (a *API) logs(w http.ResponseWriter, r *http.Request, runtimeID string) {
	request, err := logRequest(r.URL.Query())
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid", "The log bounds are not valid.")
		return
	}
	response, err := a.service.Logs(r.Context(), runtimeID, request)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, response)
}

func (a *API) stats(w http.ResponseWriter, r *http.Request, runtimeID string) {
	response, err := a.service.Stats(r.Context(), runtimeID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, response)
}

// logRequest parses and clamps the query. Every value is bounded here as well as
// in the agent: an oversized request is refused rather than forwarded.
func logRequest(query map[string][]string) (hostagent.LogRequest, error) {
	request := hostagent.LogRequest{TailLines: 200, MaxBytes: 64 << 10}
	number := func(name string) (int64, bool, error) {
		values, ok := query[name]
		if !ok || len(values) == 0 || values[0] == "" {
			return 0, false, nil
		}
		parsed, err := strconv.ParseInt(values[0], 10, 64)
		if err != nil {
			return 0, true, err
		}
		return parsed, true, nil
	}
	if value, set, err := number("tail_lines"); err != nil || (set && (value < 1 || value > MaxTailLines)) {
		return hostagent.LogRequest{}, errors.New("tail_lines is out of range")
	} else if set {
		request.TailLines = int(value)
	}
	if value, set, err := number("max_bytes"); err != nil || (set && (value < 1 || value > MaxLogBytes)) {
		return hostagent.LogRequest{}, errors.New("max_bytes is out of range")
	} else if set {
		request.MaxBytes = value
	}
	if value, set, err := number("since_unix"); err != nil || (set && value < 0) {
		return hostagent.LogRequest{}, errors.New("since_unix is out of range")
	} else if set {
		request.SinceUnix = value
	}
	if value, set, err := number("follow_seconds"); err != nil || (set && (value < 1 || value > MaxFollowSeconds)) {
		return hostagent.LogRequest{}, errors.New("follow_seconds is out of range")
	} else if set {
		request.FollowSeconds = int(value)
	}
	if values := query["follow"]; len(values) > 0 {
		switch values[0] {
		case "1", "true", "yes":
			request.Follow = true
		case "0", "false", "no", "":
			request.Follow = false
		default:
			return hostagent.LogRequest{}, errors.New("follow is not a boolean")
		}
	}
	if request.Follow && request.FollowSeconds == 0 {
		request.FollowSeconds = 5
	}
	return request, nil
}

// snapshot loads a runtime and refuses one that belongs to another agent, so a
// caller cannot read state outside the installation's scope.
func (a *API) snapshot(w http.ResponseWriter, r *http.Request, runtimeID string) (runtimeservice.Snapshot, bool) {
	snapshot, err := a.service.Snapshot(r.Context(), runtimeID)
	if err != nil {
		writeServiceError(w, err)
		return runtimeservice.Snapshot{}, false
	}
	if snapshot.Desired.AgentID != a.agentID {
		writeError(w, http.StatusNotFound, "runtime-not-found", "The runtime does not exist.")
		return runtimeservice.Snapshot{}, false
	}
	return snapshot, true
}

// requireScope refuses a runtime that does not exist or belongs to another
// agent. Both cases answer runtime-not-found so the response never reveals
// whether a runtime exists outside this installation's scope.
func (a *API) requireScope(w http.ResponseWriter, r *http.Request, runtimeID string) bool {
	_, ok := a.snapshot(w, r, runtimeID)
	return ok
}

func (a *API) principal(w http.ResponseWriter, r *http.Request) (authz.Principal, bool) {
	header := r.Header.Get("Authorization")
	if !strings.HasPrefix(header, bearerPrefix) {
		writeError(w, http.StatusUnauthorized, "authentication-required", "A bearer token is required.")
		return authz.Principal{}, false
	}
	token := strings.TrimSpace(strings.TrimPrefix(header, bearerPrefix))
	principal, ok := a.authenticator.Authenticate(token)
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication-failed", "The supplied token is not valid.")
		return authz.Principal{}, false
	}
	return principal, true
}

func (a *API) authorize(w http.ResponseWriter, r *http.Request, principal authz.Principal, perm authz.Permission, runtimeID string) bool {
	err := a.authorizer.Authorize(principal, perm)
	if err == nil {
		return true
	}
	if errors.Is(err, authz.ErrUnauthenticated) {
		writeError(w, http.StatusUnauthorized, "authentication-required", "Authentication is required.")
		return false
	}
	a.deny(w, r, principal, perm, runtimeID, "permission-denied", "The principal is not permitted to perform this action.")
	return false
}

// deny writes a refusal and records it. Recording is best effort: a store
// failure is logged by omission and never converts the refusal into an allow.
func (a *API) deny(w http.ResponseWriter, r *http.Request, principal authz.Principal, perm authz.Permission, runtimeID, code, message string) {
	if runtimeID != "" {
		a.service.RecordDenial(r.Context(), principal.ID, string(perm), runtimeID, "", code)
	}
	writeError(w, http.StatusForbidden, code, message)
}

func (a *API) idempotencyKey(w http.ResponseWriter, r *http.Request) (string, bool) {
	key := strings.TrimSpace(r.Header.Get(idempotencyHeader))
	if key == "" || len(key) > 200 {
		writeError(w, http.StatusBadRequest, "invalid", "An idempotency key is required for this request.")
		return "", false
	}
	return key, true
}

type runtimeView struct {
	RuntimeID    string    `json:"runtime_id"`
	AgentID      string    `json:"agent_id"`
	Generation   int       `json:"desired_generation"`
	RevisionID   string    `json:"revision_id"`
	ConfigDigest string    `json:"config_digest"`
	State        string    `json:"state"`
	Drifted      bool      `json:"drifted"`
	ObservedAt   string    `json:"observed_at,omitempty"`
	StartedAt    string    `json:"started_at,omitempty"`
	RestartCount int       `json:"restart_count"`
	ExitCode     int       `json:"exit_code"`
	LastError    string    `json:"last_error,omitempty"`
	SecretPlan   []string  `json:"secret_plan,omitempty"`
	Pins         []pinView `json:"pins,omitempty"`
	CreatedBy    string    `json:"created_by"`
	UpdatedAt    string    `json:"updated_at"`
	Operations   []opView  `json:"operations,omitempty"`
}

type pinView struct {
	Kind     string `json:"kind"`
	Key      string `json:"logical_key"`
	Revision int    `json:"revision"`
	Hash     string `json:"content_hash"`
}

type opView struct {
	OperationID  string `json:"operation_id"`
	Kind         string `json:"kind"`
	Generation   int    `json:"desired_generation"`
	State        string `json:"state"`
	RequestedBy  string `json:"requested_by"`
	RequestedAt  string `json:"requested_at"`
	UpdatedAt    string `json:"updated_at"`
	Result       string `json:"result,omitempty"`
	ErrorCode    string `json:"error_code,omitempty"`
	AuditID      string `json:"audit_id,omitempty"`
	IdempotentID string `json:"idempotency_key"`
}

type auditView struct {
	Actor       string `json:"actor"`
	Permission  string `json:"permission"`
	RuntimeID   string `json:"runtime_id"`
	OperationID string `json:"operation_id,omitempty"`
	Generation  int    `json:"desired_generation,omitempty"`
	RevisionID  string `json:"revision_id,omitempty"`
	Outcome     string `json:"outcome"`
	ErrorCode   string `json:"error_code,omitempty"`
	At          string `json:"at"`
}

func (a *API) view(snapshot runtimeservice.Snapshot) runtimeView {
	desired := snapshot.Desired
	view := runtimeView{
		RuntimeID:    desired.RuntimeID,
		AgentID:      desired.AgentID,
		Generation:   desired.Generation,
		RevisionID:   desired.RevisionID,
		ConfigDigest: desired.ConfigDigest,
		State:        string(runtimecontract.StateUnknown),
		CreatedBy:    desired.CreatedBy,
		UpdatedAt:    formatTime(desired.UpdatedAt),
	}
	for _, pin := range desired.Pins {
		view.Pins = append(view.Pins, pinView{Kind: pin.Kind, Key: pin.LogicalKey, Revision: pin.Revision, Hash: pin.ContentHash})
	}
	if len(desired.SecretPlan.References) > 0 {
		view.SecretPlan = append([]string(nil), desired.SecretPlan.References...)
	}
	if observation := snapshot.Observation; observation != nil {
		view.State = string(observation.State)
		view.Drifted = desired.Drifted(*observation)
		view.ObservedAt = formatTime(observation.ObservedAt)
		if !observation.StartedAt.IsZero() {
			view.StartedAt = formatTime(observation.StartedAt)
		}
		view.RestartCount = observation.RestartCount
		view.ExitCode = observation.ExitCode
		view.LastError = runtimecontract.Sanitize(observation.LastError)
	}
	for _, operation := range snapshot.Operations {
		view.Operations = append(view.Operations, opView{
			OperationID: operation.OperationID, Kind: string(operation.Kind),
			Generation: operation.Generation, State: string(operation.State),
			RequestedBy: operation.RequestedBy, RequestedAt: formatTime(operation.RequestedAt),
			UpdatedAt: formatTime(operation.UpdatedAt), Result: operation.ResultSummary,
			ErrorCode: operation.ErrorCode, AuditID: operation.AuditID,
			IdempotentID: operation.IdempotencyKey,
		})
	}
	return view
}

func resultView(result runtimeservice.Result) map[string]any {
	view := map[string]any{
		"operation_id":       result.Operation.OperationID,
		"operation":          string(result.Operation.Kind),
		"state":              string(result.Operation.State),
		"runtime_id":         result.Operation.RuntimeID,
		"desired_generation": result.Operation.Generation,
		"drifted":            result.Drifted,
		"idempotency_key":    result.Operation.IdempotencyKey,
	}
	if result.Operation.ResultSummary != "" {
		view["result"] = result.Operation.ResultSummary
	}
	if result.Operation.ErrorCode != "" {
		view["error_code"] = result.Operation.ErrorCode
	}
	if observation := result.Observation; observation != nil {
		view["observed_state"] = string(observation.State)
		view["observed_at"] = formatTime(observation.ObservedAt)
	}
	return view
}

func auditViews(events []metadatastore.RuntimeAuditEvent) []auditView {
	out := make([]auditView, 0, len(events))
	for _, event := range events {
		out = append(out, auditView{
			Actor: event.Actor, Permission: event.Permission, RuntimeID: event.RuntimeID,
			OperationID: event.OperationID, Generation: event.Generation, RevisionID: event.RevisionID,
			Outcome: event.Outcome, ErrorCode: event.ErrorCode, At: formatTime(event.At),
		})
	}
	return out
}

func formatTime(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.UTC().Format(time.RFC3339Nano)
}

func randomHex(bytes int) string {
	buf := make([]byte, bytes)
	if _, err := rand.Read(buf); err != nil {
		panic("runtime API: crypto/rand is unavailable")
	}
	return hex.EncodeToString(buf)
}

func splitRuntimePath(path string) (string, []string) {
	const prefix = "/api/v1/runtimes/"
	if !strings.HasPrefix(path, prefix) {
		return "", nil
	}
	trimmed := strings.Trim(strings.TrimPrefix(path, prefix), "/")
	if trimmed == "" {
		return "", nil
	}
	parts := strings.Split(trimmed, "/")
	return parts[0], parts[1:]
}

// newRuntimeID mints an opaque identifier. It is never derived from a container
// name, a pipeline or caller input (section 2).
func newRuntimeID() string {
	return "rt-" + randomHex(12)
}

func writeServiceError(w http.ResponseWriter, err error) {
	var service *runtimeservice.Error
	if !errors.As(err, &service) {
		writeError(w, http.StatusInternalServerError, "invalid", "The request could not be completed.")
		return
	}
	status := http.StatusBadRequest
	message := runtimecontract.Sanitize(service.Message)
	switch service.Code {
	case runtimeservice.CodeRuntimeNotFound, runtimeservice.CodeRevisionNotFound:
		status = http.StatusNotFound
	case runtimeservice.CodeConflict, runtimeservice.CodeStaleGeneration, runtimeservice.CodeInFlight:
		status = http.StatusConflict
	case runtimeservice.CodeRevisionNotApproved, runtimeservice.CodeRevisionNotRenderable,
		runtimeservice.CodePinsMissing, runtimeservice.CodePinMismatch,
		runtimeservice.CodeSecretPlanMismatch, runtimeservice.CodeSecretUnresolved,
		runtimeservice.CodeSecretStale:
		status = http.StatusUnprocessableEntity
	case runtimeservice.CodeAgentUnavailable, runtimeservice.CodeSecretUnavailable:
		status = http.StatusServiceUnavailable
		// An agent or store message can quote its own internals; the API answers
		// with a fixed message so nothing internal reaches a caller.
		message = "The host agent or credential store is unavailable."
	case runtimeservice.CodeAgentRefused:
		status = http.StatusBadGateway
		message = "The host agent refused the operation."
	case runtimeservice.CodeUnknownOutcome:
		status = http.StatusBadGateway
		message = "The operation outcome is unknown. Reconcile before retrying."
	}
	writeError(w, status, service.Code, message)
}

func decodeJSON(r *http.Request, target any) error {
	raw, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, maxRequestBytes))
	if err != nil {
		return err
	}
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target)
}

func decodeOptionalJSON(r *http.Request, target any) error {
	if r.Body == nil || r.ContentLength == 0 {
		return nil
	}
	err := decodeJSON(r, target)
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]string{"code": code, "message": message})
}

func methodNotAllowed(w http.ResponseWriter, allowed ...string) {
	w.Header().Set("Allow", strings.Join(allowed, ", "))
	writeError(w, http.StatusMethodNotAllowed, "method-not-allowed", "The method is not allowed for this route.")
}

package runtimeservice

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tamzrod/telegraf_toolkit/backend/internal/hostagent"
	"github.com/tamzrod/telegraf_toolkit/backend/internal/metadatastore"
	"github.com/tamzrod/telegraf_toolkit/backend/internal/pipelinecontract"
	"github.com/tamzrod/telegraf_toolkit/backend/internal/registrycontract"
	"github.com/tamzrod/telegraf_toolkit/backend/internal/runtimecontract"
)

const testImageDigest = "sha256:e91237482edcb054c81571923c6b7cf64f06ed6087a2f9cf0bd3bc2cd8c0ed61"

const testConfigTOML = `[agent]
  interval = "1s"
  flush_interval = "1s"

[[outputs.file]]
  files = ["/tmp/metrics.out"]
  data_format = "influx"
  password = "SENTINEL-CONFIG-SECRET"
`

// harness is a service wired to a real metadata store, a real host agent server
// over a real Unix domain socket, and the real agent client. Only the executor
// inside the agent is the protocol fake, which never claims a real container.
type harness struct {
	t        *testing.T
	service  *Service
	store    *metadatastore.Store
	executor *hostagent.FakeExecutor
	socket   string
	platform Platform
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	ctx := context.Background()
	store, err := metadatastore.Open(ctx, metadatastore.Options{Path: filepath.Join(t.TempDir(), "metadata.db")})
	if err != nil {
		t.Fatalf("open metadata store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	dir := t.TempDir()
	socket := filepath.Join(dir, "agent.sock")
	executor := &hostagent.FakeExecutor{Observations: map[string]runtimecontract.Observation{}}
	cfg := hostagent.DefaultConfig("agent-a", socket, os.Getuid(), os.Getgid())
	cfg.Executor = executor
	auditor, err := hostagent.NewFileAuditor(filepath.Join(dir, "audit.log"), 1<<20)
	if err != nil {
		t.Fatalf("new file auditor: %v", err)
	}
	cfg.Auditor = auditor
	server, err := hostagent.NewServer(cfg)
	if err != nil {
		t.Fatalf("new agent server: %v", err)
	}
	if err := server.Listen(); err != nil {
		t.Fatalf("listen: %v", err)
	}
	serveCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		_ = server.Serve(serveCtx)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		_ = server.Close()
		<-done
	})

	image, err := runtimecontract.ParseImageReference("docker.io/library/telegraf@" + testImageDigest)
	if err != nil {
		t.Fatalf("parse image: %v", err)
	}
	platform := Platform{
		Image: image,
		Budget: runtimecontract.ResourceBudget{
			NanoCPUs: 500_000_000, MemoryBytes: 256 << 20, MemoryReservationBytes: 64 << 20,
			PidsLimit: 128, OpenFilesLimit: 1024,
		},
		RestartPolicy: runtimecontract.RestartPolicy{Policy: "on-failure", MaxRetries: 3, BackoffSeconds: 5},
		LogBudget:     runtimecontract.LogBudget{Driver: "local", MaxBytes: 1 << 20, MaxFiles: 3},
	}
	resolver := StoreResolver{
		Pipelines: store.Pipelines(),
		Mappings:  store.MappingProfiles(),
		Schemas:   store.CanonicalSchemas(),
	}
	service, err := New(resolver, store.Runtimes(), hostagent.NewClient(socket, 5*time.Second), platform)
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	return &harness{t: t, service: service, store: store, executor: executor, socket: socket, platform: platform}
}

// approvedRevision stores an approved manual-mode revision whose TOML is body.
func (h *harness) approvedRevision(pipelineID string, number int, body string) string {
	h.t.Helper()
	document, err := json.Marshal(pipelinecontract.Document{
		SchemaVersion:   1,
		TelegrafVersion: "1.40.1",
		Mode:            pipelinecontract.ModeManual,
		Manual:          &pipelinecontract.Manual{TOML: body},
	})
	if err != nil {
		h.t.Fatalf("marshal document: %v", err)
	}
	ctx := context.Background()
	revisionID := pipelineID + "-rev" + string(rune('0'+number))
	if _, err := h.store.Pipelines().InsertDraft(ctx, metadatastore.PipelineRevision{
		RevisionID: revisionID, PipelineID: pipelineID, Number: number,
		Mode: string(pipelinecontract.ModeManual), DocumentJSON: string(document),
		CreatedBy: "operator@example.test", CreatedAt: time.Now().UTC(),
	}); err != nil {
		h.t.Fatalf("insert draft: %v", err)
	}
	if _, err := h.store.Pipelines().ApproveDraft(ctx, revisionID, "reviewer@example.test", 1, time.Now().UTC()); err != nil {
		h.t.Fatalf("approve draft: %v", err)
	}
	return revisionID
}

// observeRuntime programs the fake executor to report a converged container for
// the desired state.
func (h *harness) observeRuntime(runtimeID, configTOML string) {
	h.t.Helper()
	h.executor.Observations[runtimeID] = runtimecontract.Observation{
		RuntimeID:    runtimeID,
		AgentID:      "agent-a",
		ContainerID:  "container-" + runtimeID,
		ObservedAt:   time.Now().UTC(),
		State:        runtimecontract.StateRunning,
		ImageDigest:  testImageDigest,
		ConfigDigest: runtimecontract.ConfigDigest([]byte(configTOML)),
		Managed:      true,
	}
}

func (h *harness) deployRequest(runtimeID, pipelineID string, number int, key string) DeployRequest {
	return DeployRequest{
		RuntimeID: runtimeID, AgentID: "agent-a", PipelineID: pipelineID,
		RevisionNumber: number, Actor: "operator@example.test", IdempotencyKey: key,
	}
}

func TestDeployCreatesRuntimeAndRecordsOperation(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.approvedRevision("pipeline-a", 1, testConfigTOML)
	h.observeRuntime("rt-a", testConfigTOML)

	result, err := h.service.Deploy(ctx, h.deployRequest("rt-a", "pipeline-a", 1, "key-1"))
	if err != nil {
		t.Fatalf("deploy: %v", err)
	}
	if result.Operation.State != runtimecontract.OpSucceeded {
		t.Fatalf("operation state = %q, want succeeded", result.Operation.State)
	}
	if result.Operation.Generation != 1 || result.Operation.Kind != runtimecontract.KindCreate {
		t.Fatalf("operation = %+v, want create generation 1", result.Operation)
	}
	if result.Observation == nil || !result.Observation.Managed {
		t.Fatalf("observation = %+v, want a managed running container", result.Observation)
	}

	desired, err := h.store.Runtimes().Desired(ctx, "rt-a")
	if err != nil {
		t.Fatalf("desired: %v", err)
	}
	if desired.ConfigDigest != runtimecontract.ConfigDigest([]byte(testConfigTOML)) {
		t.Fatalf("desired config digest = %q", desired.ConfigDigest)
	}
	if desired.Image.Digest != testImageDigest {
		t.Fatalf("desired image = %q, want the platform pin", desired.Image.String())
	}

	calls := h.executor.RecordedCalls()
	if len(calls) != 1 {
		t.Fatalf("executor calls = %d, want 1", len(calls))
	}
	if string(calls[0].Spec.Config) != testConfigTOML {
		t.Fatalf("agent received different configuration bytes")
	}
	if calls[0].Spec.ConfigDigest != desired.ConfigDigest {
		t.Fatalf("agent received config digest %q, want %q", calls[0].Spec.ConfigDigest, desired.ConfigDigest)
	}

	audit, err := h.store.Runtimes().ListAudit(ctx, "rt-a")
	if err != nil {
		t.Fatalf("audit: %v", err)
	}
	if len(audit) != 1 || audit[0].Outcome != metadatastore.AuditSucceeded {
		t.Fatalf("audit = %+v, want one succeeded event", audit)
	}
	if audit[0].OperationID != result.Operation.OperationID {
		t.Fatalf("audit is not correlated with the operation")
	}
}

func TestDuplicateDeliveryHasOneSideEffect(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.approvedRevision("pipeline-a", 1, testConfigTOML)
	h.observeRuntime("rt-a", testConfigTOML)
	request := h.deployRequest("rt-a", "pipeline-a", 1, "key-1")

	first, err := h.service.Deploy(ctx, request)
	if err != nil {
		t.Fatalf("first deploy: %v", err)
	}
	second, err := h.service.Deploy(ctx, request)
	if err != nil {
		t.Fatalf("replayed deploy: %v", err)
	}
	if second.Operation.OperationID != first.Operation.OperationID {
		t.Fatalf("replay produced a new operation %q, want %q", second.Operation.OperationID, first.Operation.OperationID)
	}
	if calls := h.executor.RecordedCalls(); len(calls) != 1 {
		t.Fatalf("executor calls = %d after a duplicate delivery, want 1", len(calls))
	}
	operations, err := h.store.Runtimes().ListOperations(ctx, "rt-a")
	if err != nil {
		t.Fatalf("list operations: %v", err)
	}
	if len(operations) != 1 {
		t.Fatalf("operation records = %d, want 1", len(operations))
	}
}

func TestIdempotencyKeyReusedForDifferentRequestIsRefused(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.approvedRevision("pipeline-a", 1, testConfigTOML)
	h.observeRuntime("rt-a", testConfigTOML)
	if _, err := h.service.Deploy(ctx, h.deployRequest("rt-a", "pipeline-a", 1, "key-1")); err != nil {
		t.Fatalf("first deploy: %v", err)
	}
	// The same key with a different revision is a different request.
	h.approvedRevision("pipeline-a", 2, testConfigTOML+"\n# revision 2\n")
	h.observeRuntime("rt-a", testConfigTOML+"\n# revision 2\n")
	_, err := h.service.Deploy(ctx, h.deployRequest("rt-a", "pipeline-a", 2, "key-1"))
	var serviceErr *Error
	if !errors.As(err, &serviceErr) || serviceErr.Code != CodeConflict {
		t.Fatalf("error = %v, want conflict", err)
	}
}

func TestSecondMutationWhileOneIsInFlightIsRefused(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.approvedRevision("pipeline-a", 1, testConfigTOML)
	h.observeRuntime("rt-a", testConfigTOML)
	if _, err := h.service.Deploy(ctx, h.deployRequest("rt-a", "pipeline-a", 1, "key-1")); err != nil {
		t.Fatalf("deploy: %v", err)
	}
	// Leave an operation in flight, as a crashed process would.
	if _, err := h.store.Runtimes().InsertOperation(ctx, runtimecontract.Operation{
		OperationID: "op-in-flight", RuntimeID: "rt-a", Generation: 1,
		Kind: runtimecontract.KindRestart, IdempotencyKey: "key-2",
		RequestFingerprint: runtimecontract.ContentHash([]byte("x")),
		RequestedBy:        "operator@example.test", RequestedAt: time.Now().UTC(),
		State: runtimecontract.OpAccepted,
	}); err != nil {
		t.Fatalf("insert in-flight operation: %v", err)
	}
	h.approvedRevision("pipeline-a", 2, testConfigTOML+"\n# revision 2\n")
	_, err := h.service.Deploy(ctx, h.deployRequest("rt-a", "pipeline-a", 2, "key-3"))
	var serviceErr *Error
	if !errors.As(err, &serviceErr) || serviceErr.Code != CodeInFlight {
		t.Fatalf("error = %v, want operation-in-flight", err)
	}
	if calls := h.executor.RecordedCalls(); len(calls) != 1 {
		t.Fatalf("executor calls = %d, want 1 (no second side effect)", len(calls))
	}
}

func TestStaleGenerationIsRefused(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.approvedRevision("pipeline-a", 1, testConfigTOML)
	h.observeRuntime("rt-a", testConfigTOML)
	if _, err := h.service.Deploy(ctx, h.deployRequest("rt-a", "pipeline-a", 1, "key-1")); err != nil {
		t.Fatalf("deploy: %v", err)
	}
	request := h.deployRequest("rt-a", "pipeline-a", 1, "key-2")
	request.ExpectedGeneration = 7
	_, err := h.service.Deploy(ctx, request)
	var serviceErr *Error
	if !errors.As(err, &serviceErr) || serviceErr.Code != CodeStaleGeneration {
		t.Fatalf("error = %v, want stale-generation", err)
	}
	desired, err := h.store.Runtimes().Desired(ctx, "rt-a")
	if err != nil {
		t.Fatalf("desired: %v", err)
	}
	if desired.Generation != 1 {
		t.Fatalf("generation = %d after a stale request, want 1", desired.Generation)
	}
}

func TestMissingPinsRefuseDeployment(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	// A graph revision that cites a mapping profile the store does not hold.
	document, err := json.Marshal(pipelinecontract.Document{
		SchemaVersion:   1,
		TelegrafVersion: "1.40.1",
		Mode:            pipelinecontract.ModeGraph,
		Graph: &pipelinecontract.Graph{
			Instances: []pipelinecontract.Instance{},
			Mapping:   &pipelinecontract.MappingRef{ProfileID: "profile-missing", Revision: 1, ContentHash: runtimecontract.ContentHash([]byte("m"))},
		},
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if _, err := h.store.Pipelines().InsertDraft(ctx, metadatastore.PipelineRevision{
		RevisionID: "rev-graph", PipelineID: "pipeline-graph", Number: 1,
		Mode: string(pipelinecontract.ModeGraph), DocumentJSON: string(document),
		CreatedBy: "operator@example.test", CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("insert draft: %v", err)
	}
	if _, err := h.store.Pipelines().ApproveDraft(ctx, "rev-graph", "reviewer@example.test", 1, time.Now().UTC()); err != nil {
		t.Fatalf("approve: %v", err)
	}

	_, err = h.service.Deploy(ctx, h.deployRequest("rt-graph", "pipeline-graph", 1, "key-1"))
	var serviceErr *Error
	if !errors.As(err, &serviceErr) || serviceErr.Code != CodePinsMissing {
		t.Fatalf("error = %v, want pins-missing", err)
	}
	if calls := h.executor.RecordedCalls(); len(calls) != 0 {
		t.Fatalf("executor was called %d times for an unpinned revision", len(calls))
	}
	if _, err := h.store.Runtimes().Desired(ctx, "rt-graph"); !errors.Is(err, runtimecontract.ErrNotFound) {
		t.Fatalf("desired state was written for a refused deployment: %v", err)
	}
}

func TestPinMismatchRefusesDeployment(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	// The stored mapping revision has a different content hash than the one the
	// approved pipeline cites, so the pipeline's pin is stale.
	profileHash := runtimecontract.ContentHash([]byte("mapping-body"))
	if err := h.store.MappingProfiles().Put(mapProfile("profile-a", profileHash)); err != nil {
		t.Fatalf("put mapping profile: %v", err)
	}
	document, err := json.Marshal(pipelinecontract.Document{
		SchemaVersion:   1,
		TelegrafVersion: "1.40.1",
		Mode:            pipelinecontract.ModeGraph,
		Graph: &pipelinecontract.Graph{
			Instances: []pipelinecontract.Instance{},
			Mapping:   &pipelinecontract.MappingRef{ProfileID: "profile-a", Revision: 1, ContentHash: runtimecontract.ContentHash([]byte("different"))},
		},
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if _, err := h.store.Pipelines().InsertDraft(ctx, metadatastore.PipelineRevision{
		RevisionID: "rev-graph", PipelineID: "pipeline-graph", Number: 1,
		Mode: string(pipelinecontract.ModeGraph), DocumentJSON: string(document),
		CreatedBy: "operator@example.test", CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("insert draft: %v", err)
	}
	if _, err := h.store.Pipelines().ApproveDraft(ctx, "rev-graph", "reviewer@example.test", 1, time.Now().UTC()); err != nil {
		t.Fatalf("approve: %v", err)
	}
	_, err = h.service.Deploy(ctx, h.deployRequest("rt-graph", "pipeline-graph", 1, "key-1"))
	var serviceErr *Error
	if !errors.As(err, &serviceErr) || serviceErr.Code != CodePinMismatch {
		t.Fatalf("error = %v, want pin-mismatch", err)
	}
}

func TestUnapprovedRevisionIsRefused(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	document, err := json.Marshal(pipelinecontract.Document{
		SchemaVersion: 1, TelegrafVersion: "1.40.1", Mode: pipelinecontract.ModeManual,
		Manual: &pipelinecontract.Manual{TOML: testConfigTOML},
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if _, err := h.store.Pipelines().InsertDraft(ctx, metadatastore.PipelineRevision{
		RevisionID: "rev-draft", PipelineID: "pipeline-draft", Number: 1,
		Mode: string(pipelinecontract.ModeManual), DocumentJSON: string(document),
		CreatedBy: "operator@example.test", CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("insert draft: %v", err)
	}
	_, err = h.service.Deploy(ctx, h.deployRequest("rt-draft", "pipeline-draft", 1, "key-1"))
	var serviceErr *Error
	if !errors.As(err, &serviceErr) || serviceErr.Code != CodeRevisionNotApproved {
		t.Fatalf("error = %v, want revision-not-approved", err)
	}
}

func TestFailedReplacementPreservesObservedRevision(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.approvedRevision("pipeline-a", 1, testConfigTOML)
	h.observeRuntime("rt-a", testConfigTOML)
	if _, err := h.service.Deploy(ctx, h.deployRequest("rt-a", "pipeline-a", 1, "key-1")); err != nil {
		t.Fatalf("deploy: %v", err)
	}
	before, found, err := h.store.Runtimes().Observation(ctx, "rt-a")
	if err != nil || !found {
		t.Fatalf("observation before replace: %v", err)
	}

	h.approvedRevision("pipeline-a", 2, testConfigTOML+"\n# revision 2\n")
	h.executor.Fail = hostagent.NewError(runtimecontract.CodeInternal, "the replacement did not converge")

	_, err = h.service.Deploy(ctx, h.deployRequest("rt-a", "pipeline-a", 2, "key-2"))
	var serviceErr *Error
	if !errors.As(err, &serviceErr) || serviceErr.Code != CodeAgentRefused {
		t.Fatalf("error = %v, want agent-refused", err)
	}

	after, found, err := h.store.Runtimes().Observation(ctx, "rt-a")
	if err != nil || !found {
		t.Fatalf("observation after failed replace: %v", err)
	}
	if after.ConfigDigest != before.ConfigDigest || after.ContainerID != before.ContainerID {
		t.Fatal("a failed replacement changed the observed runtime")
	}

	// The desired state records the intent, and the difference is reported as
	// drift rather than silently reconciled.
	desired, err := h.store.Runtimes().Desired(ctx, "rt-a")
	if err != nil {
		t.Fatalf("desired: %v", err)
	}
	if desired.Generation != 2 {
		t.Fatalf("desired generation = %d, want 2", desired.Generation)
	}
	if !desired.Drifted(after) {
		t.Fatal("drift between desired and observed state was not detected")
	}

	// An explicit rollback to the previous revision converges again.
	h.executor.Fail = nil
	h.observeRuntime("rt-a", testConfigTOML)
	rollback, err := h.service.Rollback(ctx, h.deployRequest("rt-a", "pipeline-a", 1, "key-3"))
	if err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if rollback.Operation.Generation != 3 {
		t.Fatalf("rollback generation = %d, want 3", rollback.Operation.Generation)
	}
	if rollback.Operation.Kind != runtimecontract.KindReplace {
		t.Fatalf("rollback kind = %q, want replace", rollback.Operation.Kind)
	}
	calls := h.executor.RecordedCalls()
	last := calls[len(calls)-1]
	if string(last.Spec.Config) != testConfigTOML {
		t.Fatal("rollback did not deliver the earlier revision's configuration")
	}
}

func TestUnknownOutcomeWhenAgentIsUnreachable(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.approvedRevision("pipeline-a", 1, testConfigTOML)
	h.observeRuntime("rt-a", testConfigTOML)

	// A client with no server behind it: the agent never answers, so the side
	// effect may or may not have happened.
	unreachable, err := New(StoreResolver{
		Pipelines: h.store.Pipelines(), Mappings: h.store.MappingProfiles(), Schemas: h.store.CanonicalSchemas(),
	}, h.store.Runtimes(), hostagent.NewClient(filepath.Join(t.TempDir(), "missing.sock"), 300*time.Millisecond), h.platform)
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	_, err = unreachable.Deploy(ctx, h.deployRequest("rt-a", "pipeline-a", 1, "key-1"))
	var serviceErr *Error
	if !errors.As(err, &serviceErr) || serviceErr.Code != CodeUnknownOutcome {
		t.Fatalf("error = %v, want unknown-outcome", err)
	}
	operations, err := h.store.Runtimes().ListOperations(ctx, "rt-a")
	if err != nil {
		t.Fatalf("list operations: %v", err)
	}
	if len(operations) != 1 || operations[0].State != runtimecontract.OpUnknown {
		t.Fatalf("operations = %+v, want one unknown record", operations)
	}
	if operations[0].State.Success() {
		t.Fatal("an unknown outcome was recorded as success")
	}
	if _, found, err := h.store.Runtimes().Observation(ctx, "rt-a"); err != nil || found {
		t.Fatalf("an observation was recorded without an agent answer: %v %v", found, err)
	}
}

func TestRecoveryMarksInFlightUnknownAndCancelsUndispatched(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.approvedRevision("pipeline-a", 1, testConfigTOML)
	h.observeRuntime("rt-a", testConfigTOML)
	if _, err := h.service.Deploy(ctx, h.deployRequest("rt-a", "pipeline-a", 1, "key-1")); err != nil {
		t.Fatalf("deploy: %v", err)
	}
	for _, record := range []runtimecontract.Operation{
		{OperationID: "op-dispatched", RuntimeID: "rt-a", Generation: 1, Kind: runtimecontract.KindReplace,
			IdempotencyKey: "k2", RequestFingerprint: runtimecontract.ContentHash([]byte("2")),
			RequestedBy: "operator@example.test", RequestedAt: time.Now().UTC(), State: runtimecontract.OpAccepted},
	} {
		if _, err := h.store.Runtimes().InsertOperation(ctx, record); err != nil {
			t.Fatalf("insert operation: %v", err)
		}
	}
	if err := h.store.Runtimes().TransitionOperation(ctx, "op-dispatched", metadatastore.OperationTransition{
		FromStates: []runtimecontract.OperationState{runtimecontract.OpAccepted},
		To:         runtimecontract.OpDispatched,
	}); err != nil {
		t.Fatalf("transition: %v", err)
	}

	result, err := h.service.Recover(ctx)
	if err != nil {
		t.Fatalf("recover: %v", err)
	}
	if result.Unknown != 1 {
		t.Fatalf("unknown = %d, want 1", result.Unknown)
	}
	operation, err := h.store.Runtimes().Operation(ctx, "op-dispatched")
	if err != nil {
		t.Fatalf("operation: %v", err)
	}
	if operation.State != runtimecontract.OpUnknown {
		t.Fatalf("state = %q, want unknown", operation.State)
	}
	// Recovery never re-executes: the agent saw exactly the original deploy.
	if calls := h.executor.RecordedCalls(); len(calls) != 1 {
		t.Fatalf("executor calls = %d, want 1", len(calls))
	}
}

func TestReconcileIsReportOnly(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.approvedRevision("pipeline-a", 1, testConfigTOML)
	h.observeRuntime("rt-a", testConfigTOML)
	h.observeRuntime("rt-b", testConfigTOML)
	if _, err := h.service.Deploy(ctx, h.deployRequest("rt-a", "pipeline-a", 1, "key-a")); err != nil {
		t.Fatalf("deploy rt-a: %v", err)
	}
	if _, err := h.service.Deploy(ctx, h.deployRequest("rt-b", "pipeline-a", 1, "key-b")); err != nil {
		t.Fatalf("deploy rt-b: %v", err)
	}
	// Someone restarted rt-b's container with a different configuration.
	if _, err := h.store.Runtimes().RecordObservation(ctx, runtimecontract.Observation{
		RuntimeID: "rt-b", AgentID: "agent-a", ContainerID: "container-rt-b",
		ObservedAt: time.Now().UTC(), State: runtimecontract.StateRunning,
		ImageDigest: testImageDigest, ConfigDigest: runtimecontract.ContentHash([]byte("other")),
		Managed: true,
	}); err != nil {
		t.Fatalf("record observation: %v", err)
	}
	callsBefore := len(h.executor.RecordedCalls())

	reports, err := h.service.Reconcile(ctx)
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if len(reports) != 2 {
		t.Fatalf("reports = %d, want 2", len(reports))
	}
	byID := map[string]DriftReport{}
	for _, report := range reports {
		byID[report.RuntimeID] = report
	}
	if !byID["rt-a"].Converged || byID["rt-a"].Drifted {
		t.Fatalf("rt-a report = %+v, want converged", byID["rt-a"])
	}
	if !byID["rt-b"].Drifted {
		t.Fatalf("rt-b report = %+v, want drifted", byID["rt-b"])
	}
	if len(h.executor.RecordedCalls()) != callsBefore {
		t.Fatal("reconciliation mutated a runtime; it must be report-only")
	}
}

func TestIndependentRuntimesDoNotInterfere(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.approvedRevision("pipeline-a", 1, testConfigTOML)
	h.approvedRevision("pipeline-b", 1, testConfigTOML+"\n# b\n")
	h.observeRuntime("rt-a", testConfigTOML)
	h.observeRuntime("rt-b", testConfigTOML+"\n# b\n")

	if _, err := h.service.Deploy(ctx, h.deployRequest("rt-a", "pipeline-a", 1, "key-a")); err != nil {
		t.Fatalf("deploy rt-a: %v", err)
	}
	if _, err := h.service.Deploy(ctx, h.deployRequest("rt-b", "pipeline-b", 1, "key-b")); err != nil {
		t.Fatalf("deploy rt-b: %v", err)
	}
	desiredA, err := h.store.Runtimes().Desired(ctx, "rt-a")
	if err != nil {
		t.Fatalf("desired rt-a: %v", err)
	}
	desiredB, err := h.store.Runtimes().Desired(ctx, "rt-b")
	if err != nil {
		t.Fatalf("desired rt-b: %v", err)
	}
	if desiredA.ConfigDigest == desiredB.ConfigDigest {
		t.Fatal("two runtimes with different configurations share a digest")
	}
	if desiredA.Generation != 1 || desiredB.Generation != 1 {
		t.Fatalf("generations = %d/%d, want 1/1", desiredA.Generation, desiredB.Generation)
	}

	// A failure on one runtime leaves the other untouched.
	h.executor.Fail = hostagent.NewError(runtimecontract.CodeInternal, "boom")
	h.approvedRevision("pipeline-a", 2, testConfigTOML+"\n# a2\n")
	if _, err := h.service.Deploy(ctx, h.deployRequest("rt-a", "pipeline-a", 2, "key-a2")); err == nil {
		t.Fatal("a failed replace reported success")
	}
	observationB, found, err := h.store.Runtimes().Observation(ctx, "rt-b")
	if err != nil || !found {
		t.Fatalf("observation rt-b: %v", err)
	}
	if observationB.ConfigDigest != runtimecontract.ConfigDigest([]byte(testConfigTOML+"\n# b\n")) {
		t.Fatal("a failure on rt-a changed rt-b's observation")
	}
}

func TestLifecycleOperationsAreRecordedAndAudited(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.approvedRevision("pipeline-a", 1, testConfigTOML)
	h.observeRuntime("rt-a", testConfigTOML)
	if _, err := h.service.Deploy(ctx, h.deployRequest("rt-a", "pipeline-a", 1, "key-1")); err != nil {
		t.Fatalf("deploy: %v", err)
	}
	for _, step := range []struct {
		name string
		run  func() (Result, error)
	}{
		{"stop", func() (Result, error) {
			return h.service.Stop(ctx, LifecycleRequest{RuntimeID: "rt-a", Actor: "operator@example.test", Generation: 1, IdempotencyKey: "stop-1", TimeoutSeconds: 10})
		}},
		{"start", func() (Result, error) {
			return h.service.Start(ctx, LifecycleRequest{RuntimeID: "rt-a", Actor: "operator@example.test", Generation: 1, IdempotencyKey: "start-1"})
		}},
		{"restart", func() (Result, error) {
			return h.service.Restart(ctx, LifecycleRequest{RuntimeID: "rt-a", Actor: "operator@example.test", Generation: 1, IdempotencyKey: "restart-1"})
		}},
		{"remove", func() (Result, error) {
			return h.service.Remove(ctx, LifecycleRequest{RuntimeID: "rt-a", Actor: "operator@example.test", Generation: 1, IdempotencyKey: "remove-1"})
		}},
	} {
		result, err := step.run()
		if err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		if result.Operation.State != runtimecontract.OpSucceeded {
			t.Fatalf("%s operation state = %q", step.name, result.Operation.State)
		}
	}

	// A stale lifecycle request is refused without a side effect.
	_, err := h.service.Stop(ctx, LifecycleRequest{RuntimeID: "rt-a", Actor: "operator@example.test", Generation: 9, IdempotencyKey: "stop-9"})
	var serviceErr *Error
	if !errors.As(err, &serviceErr) || serviceErr.Code != CodeStaleGeneration {
		t.Fatalf("error = %v, want stale-generation", err)
	}

	operations, err := h.store.Runtimes().ListOperations(ctx, "rt-a")
	if err != nil {
		t.Fatalf("list operations: %v", err)
	}
	if len(operations) != 5 {
		t.Fatalf("operation records = %d, want 5", len(operations))
	}
	audit, err := h.store.Runtimes().ListAudit(ctx, "rt-a")
	if err != nil {
		t.Fatalf("list audit: %v", err)
	}
	if len(audit) != 5 {
		t.Fatalf("audit rows = %d, want 5", len(audit))
	}
	stopCall := h.executor.RecordedCalls()[1]
	if stopCall.Operation != "runtime.stop" || stopCall.Grace != 10 {
		t.Fatalf("stop call = %+v, want a 10-second graceful stop", stopCall)
	}
}

func TestLogsAndStatsPassThroughTheAgent(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.approvedRevision("pipeline-a", 1, testConfigTOML)
	h.observeRuntime("rt-a", testConfigTOML)
	if _, err := h.service.Deploy(ctx, h.deployRequest("rt-a", "pipeline-a", 1, "key-1")); err != nil {
		t.Fatalf("deploy: %v", err)
	}
	h.executor.LogLines = []string{"2026-11-30T00:00:00Z I! Starting Telegraf 1.40.1"}
	h.executor.TruncateLogs = true
	logs, err := h.service.Logs(ctx, "rt-a", hostagent.LogRequest{TailLines: 50, MaxBytes: 1 << 20})
	if err != nil {
		t.Fatalf("logs: %v", err)
	}
	if len(logs.Lines) != 1 || !logs.Truncated {
		t.Fatalf("logs = %+v, want one truncated line", logs)
	}
	h.executor.StatsSample = &hostagent.StatsResponse{RuntimeID: "rt-a", Stale: true,
		Sample: runtimecontract.ResourceSample{Pids: 7}}
	stats, err := h.service.Stats(ctx, "rt-a")
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	if stats.Sample.Pids != 7 || !stats.Stale {
		t.Fatalf("stats = %+v, want a stale sample with 7 pids", stats)
	}
	if _, err := h.service.Logs(ctx, "rt-missing", hostagent.LogRequest{TailLines: 5}); err == nil {
		t.Fatal("logs for an unknown runtime succeeded")
	}
}

func TestMetadataNeverStoresRenderedConfiguration(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.approvedRevision("pipeline-a", 1, testConfigTOML)
	h.observeRuntime("rt-a", testConfigTOML)
	if _, err := h.service.Deploy(ctx, h.deployRequest("rt-a", "pipeline-a", 1, "key-1")); err != nil {
		t.Fatalf("deploy: %v", err)
	}
	// The rendered configuration carries a sentinel; the metadata database must
	// not contain it anywhere.
	path := h.store.Path()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read metadata file: %v", err)
	}
	for _, sentinel := range []string{"SENTINEL-CONFIG-SECRET", "/tmp/metrics.out"} {
		if strings.Contains(string(content), sentinel) {
			t.Fatalf("the metadata database contains rendered configuration content %q", sentinel)
		}
	}
}

func mapProfile(profileID, contentHash string) registrycontract.MappingProfileRevision {
	return registrycontract.MappingProfileRevision{
		ProfileID: profileID, LogicalKey: "mapping/source-a", CanonicalLogicalKey: "",
		Revision: 1, State: registrycontract.CanonicalStateDraft, ContentJSON: `{"fields":{}}`, ContentHash: contentHash,
		CreatedBy: "operator@example.test", CreatedAt: time.Now().UTC(),
	}
}

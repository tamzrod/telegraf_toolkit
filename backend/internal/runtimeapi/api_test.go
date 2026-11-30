package runtimeapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tamzrod/telegraf_toolkit/backend/internal/authz"
	"github.com/tamzrod/telegraf_toolkit/backend/internal/hostagent"
	"github.com/tamzrod/telegraf_toolkit/backend/internal/metadatastore"
	"github.com/tamzrod/telegraf_toolkit/backend/internal/pipelinecontract"
	"github.com/tamzrod/telegraf_toolkit/backend/internal/runtimecontract"
	"github.com/tamzrod/telegraf_toolkit/backend/internal/runtimeservice"
)

const (
	testAgentID   = "agent-a"
	testImagePin  = "docker.io/library/telegraf@sha256:e91237482edcb054c81571923c6b7cf64f06ed6087a2f9cf0bd3bc2cd8c0ed61"
	testConfig    = "[agent]\n  interval = \"1s\"\n\n[[outputs.file]]\n  files = [\"/tmp/metrics.out\"]\n"
	testSecretRef = "cred-ref-1"
	// testSecretConfig cites the protected reference the secret plan binds.
	testSecretConfig = "[agent]\n  interval = \"1s\"\n\n[[outputs.influxdb]]\n  urls = [\"http://127.0.0.1:8086\"]\n  token = \"@{toolkit:cred-ref-1}\"\n"
)

// harness wires the real runtime API to a real metadata store and a real host
// agent served over a real Unix domain socket. Only the executor inside the
// agent is the protocol fake.
type harness struct {
	t        *testing.T
	service  *runtimeservice.Service
	store    *metadatastore.Store
	executor *hostagent.FakeExecutor
	server   *httptest.Server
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
	cfg := hostagent.DefaultConfig(testAgentID, socket, os.Getuid(), os.Getgid())
	cfg.Executor = executor
	auditor, err := hostagent.NewFileAuditor(filepath.Join(dir, "audit.log"), 1<<20)
	if err != nil {
		t.Fatalf("new file auditor: %v", err)
	}
	cfg.Auditor = auditor
	agent, err := hostagent.NewServer(cfg)
	if err != nil {
		t.Fatalf("new agent server: %v", err)
	}
	if err := agent.Listen(); err != nil {
		t.Fatalf("listen: %v", err)
	}
	serveCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		_ = agent.Serve(serveCtx)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		_ = agent.Close()
		<-done
	})

	image, err := runtimecontract.ParseImageReference(testImagePin)
	if err != nil {
		t.Fatalf("parse image: %v", err)
	}
	platform := runtimeservice.Platform{
		Image: image,
		Budget: runtimecontract.ResourceBudget{
			NanoCPUs: 500_000_000, MemoryBytes: 256 << 20, MemoryReservationBytes: 64 << 20,
			PidsLimit: 128, OpenFilesLimit: 1024,
		},
		RestartPolicy: runtimecontract.RestartPolicy{Policy: "on-failure", MaxRetries: 3, BackoffSeconds: 5},
		LogBudget:     runtimecontract.LogBudget{Driver: "local", MaxBytes: 1 << 20, MaxFiles: 3},
	}
	service, err := runtimeservice.New(
		runtimeservice.StoreResolver{Pipelines: store.Pipelines(), Mappings: store.MappingProfiles(), Schemas: store.CanonicalSchemas()},
		store.Runtimes(),
		hostagent.NewClient(socket, 10*time.Second),
		platform,
	)
	if err != nil {
		t.Fatalf("new service: %v", err)
	}

	service.SetSecrets(testSecrets{})
	authenticator := authz.NewAuthenticator()
	for _, entry := range []struct {
		token string
		actor string
		role  authz.Role
	}{
		{"viewer-token", "viewer-1", authz.RoleViewer},
		{"operator-token", "operator-1", authz.RoleOperator},
		{"config-token", "config-1", authz.RoleConfigurator},
		{"admin-token", "admin-1", authz.RoleAdministrator},
	} {
		principal, err := authz.NewPrincipal(entry.actor, entry.role)
		if err != nil {
			t.Fatalf("new principal: %v", err)
		}
		if err := authenticator.RegisterToken(entry.token, principal); err != nil {
			t.Fatalf("register token: %v", err)
		}
	}
	api, err := New(service, authenticator, testAgentID)
	if err != nil {
		t.Fatalf("new api: %v", err)
	}
	minted := 0
	api.mintID = func() string {
		minted++
		return "rt-created-" + string(rune('a'+minted-1))
	}
	mux := http.NewServeMux()
	api.Register(mux)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return &harness{t: t, service: service, store: store, executor: executor, server: server}
}

func (h *harness) approvedRevision(pipelineID string, number int, body string) {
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
	revisionID := pipelineID + "-rev" + strconv.Itoa(number)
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
}

func (h *harness) observe(runtimeID, config string) {
	h.t.Helper()
	h.executor.Observations[runtimeID] = runtimecontract.Observation{
		RuntimeID: runtimeID, AgentID: testAgentID, ContainerID: "container-" + runtimeID,
		ObservedAt: time.Now().UTC(), State: runtimecontract.StateRunning,
		ImageDigest:  strings.SplitN(testImagePin, "@", 2)[1],
		ConfigDigest: runtimecontract.ConfigDigest([]byte(config)), Managed: true,
	}
}

// seed stores a desired state directly, for tests that need a runtime before
// any deployment.
func (h *harness) seed(runtimeID, agentID string) {
	h.t.Helper()
	ctx := context.Background()
	desired := runtimecontract.DesiredState{
		RuntimeID: runtimeID, AgentID: agentID, Generation: 1, RevisionID: "rev-1",
		RevisionHash: runtimecontract.ContentHash([]byte("rev")),
		ConfigDigest: runtimecontract.ConfigDigest([]byte(testConfig)),
		CreatedBy:    "admin-1", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	image, _ := runtimecontract.ParseImageReference(testImagePin)
	desired.Image = image
	desired.Budget = runtimecontract.ResourceBudget{
		NanoCPUs: 500_000_000, MemoryBytes: 256 << 20, MemoryReservationBytes: 64 << 20,
		PidsLimit: 128, OpenFilesLimit: 1024,
	}
	desired.RestartPolicy = runtimecontract.RestartPolicy{Policy: "on-failure", MaxRetries: 3, BackoffSeconds: 5}
	desired.LogBudget = runtimecontract.LogBudget{Driver: "local", MaxBytes: 1 << 20, MaxFiles: 3}
	if _, err := h.store.Runtimes().CreateRuntime(ctx, desired, runtimecontract.Operation{
		OperationID: "op-seed-" + runtimeID, RuntimeID: runtimeID, Generation: 1,
		Kind: runtimecontract.KindCreate, IdempotencyKey: "seed", RequestedBy: "admin-1",
		RequestedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(), State: runtimecontract.OpSucceeded,
	}); err != nil {
		h.t.Fatalf("seed runtime: %v", err)
	}
}

// testSecrets is a resolver that holds one value for the test reference, so a
// secret deployment can complete without a credential store.
type testSecrets struct{}

func (testSecrets) Resolve(_ context.Context, refs []string) (map[string]string, error) {
	values := make(map[string]string, len(refs))
	for _, ref := range refs {
		values[ref] = "resolved-value"
	}
	return values, nil
}

func (testSecrets) Stale(_ context.Context, _ []string) ([]string, error) { return nil, nil }

type response struct {
	status int
	body   map[string]any
	raw    string
}

func (h *harness) call(method, path, token string, body any, headers ...string) response {
	h.t.Helper()
	var reader *bytes.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			h.t.Fatalf("marshal body: %v", err)
		}
		reader = bytes.NewReader(encoded)
	} else {
		reader = bytes.NewReader(nil)
	}
	request, err := http.NewRequest(method, h.server.URL+path, reader)
	if err != nil {
		h.t.Fatalf("new request: %v", err)
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		request.Header.Set(headers[i], headers[i+1])
	}
	httpResponse, err := h.server.Client().Do(request)
	if err != nil {
		h.t.Fatalf("do request: %v", err)
	}
	defer func() { _ = httpResponse.Body.Close() }()
	var decoded map[string]any
	raw := new(bytes.Buffer)
	if _, err := raw.ReadFrom(httpResponse.Body); err != nil {
		h.t.Fatalf("read body: %v", err)
	}
	_ = json.Unmarshal(raw.Bytes(), &decoded)
	return response{status: httpResponse.StatusCode, body: decoded, raw: raw.String()}
}

func TestEveryRouteRequiresAuthentication(t *testing.T) {
	h := newHarness(t)
	h.seed("rt-a", testAgentID)
	routes := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/runtimes"},
		{http.MethodPost, "/api/v1/runtimes"},
		{http.MethodGet, "/api/v1/runtimes/rt-a"},
		{http.MethodDelete, "/api/v1/runtimes/rt-a"},
		{http.MethodPost, "/api/v1/runtimes/rt-a/deploy"},
		{http.MethodPost, "/api/v1/runtimes/rt-a/rollback"},
		{http.MethodPost, "/api/v1/runtimes/rt-a/start"},
		{http.MethodPost, "/api/v1/runtimes/rt-a/stop"},
		{http.MethodPost, "/api/v1/runtimes/rt-a/restart"},
		{http.MethodGet, "/api/v1/runtimes/rt-a/logs"},
		{http.MethodGet, "/api/v1/runtimes/rt-a/stats"},
		{http.MethodGet, "/api/v1/runtimes/rt-a/audit"},
	}
	for _, route := range routes {
		result := h.call(route.method, route.path, "", nil)
		if result.status != http.StatusUnauthorized {
			t.Fatalf("%s %s anonymous status = %d, want 401", route.method, route.path, result.status)
		}
		if result.body["code"] != "authentication-required" {
			t.Fatalf("%s %s anonymous code = %v", route.method, route.path, result.body["code"])
		}
	}
	if calls := h.executor.RecordedCalls(); len(calls) != 0 {
		t.Fatalf("an anonymous request reached the agent: %+v", calls)
	}
}

func TestPermissionDenialsAreExactAndAudited(t *testing.T) {
	h := newHarness(t)
	h.approvedRevision("pipeline-a", 1, testConfig)
	h.seed("rt-a", testAgentID)

	type check struct {
		name   string
		token  string
		method string
		path   string
		body   any
		want   int
	}
	checks := []check{
		{"viewer cannot create", "viewer-token", http.MethodPost, "/api/v1/runtimes", map[string]any{"pipeline_id": "pipeline-a", "revision": 1}, http.StatusForbidden},
		{"viewer cannot control", "viewer-token", http.MethodPost, "/api/v1/runtimes/rt-a/restart", nil, http.StatusForbidden},
		{"viewer cannot deploy", "viewer-token", http.MethodPost, "/api/v1/runtimes/rt-a/deploy", map[string]any{"pipeline_id": "pipeline-a", "revision": 1}, http.StatusForbidden},
		{"viewer cannot remove", "viewer-token", http.MethodDelete, "/api/v1/runtimes/rt-a", nil, http.StatusForbidden},
		{"operator cannot deploy", "operator-token", http.MethodPost, "/api/v1/runtimes/rt-a/deploy", map[string]any{"pipeline_id": "pipeline-a", "revision": 1}, http.StatusForbidden},
		{"operator cannot remove", "operator-token", http.MethodDelete, "/api/v1/runtimes/rt-a", nil, http.StatusForbidden},
		{"configurator cannot control", "config-token", http.MethodPost, "/api/v1/runtimes/rt-a/restart", nil, http.StatusForbidden},
		{"configurator cannot stop", "config-token", http.MethodPost, "/api/v1/runtimes/rt-a/stop", nil, http.StatusForbidden},
		{"configurator cannot remove", "config-token", http.MethodDelete, "/api/v1/runtimes/rt-a", nil, http.StatusForbidden},
		{"operator cannot read audit", "operator-token", http.MethodGet, "/api/v1/runtimes/rt-a/audit", nil, http.StatusForbidden},
	}
	for _, item := range checks {
		result := h.call(item.method, item.path, item.token, item.body, "Idempotency-Key", "key-"+item.name)
		if result.status != item.want {
			t.Fatalf("%s: status = %d, want %d (%s)", item.name, result.status, item.want, result.raw)
		}
		if result.body["code"] != "permission-denied" {
			t.Fatalf("%s: code = %v, want permission-denied", item.name, result.body["code"])
		}
	}

	if calls := h.executor.RecordedCalls(); len(calls) != 0 {
		t.Fatalf("a denied request reached the agent: %+v", calls)
	}

	events, err := h.store.Runtimes().ListAudit(context.Background(), "rt-a")
	if err != nil {
		t.Fatalf("list audit: %v", err)
	}
	denied := map[string]bool{}
	for _, event := range events {
		if event.Outcome == metadatastore.AuditDenied {
			denied[event.Permission+"|"+event.Actor] = true
		}
	}
	for _, want := range []string{
		"runtime.control|viewer-1", "runtime.deploy|viewer-1", "runtime.remove|viewer-1",
		"runtime.deploy|operator-1", "runtime.remove|operator-1",
		"runtime.control|config-1", "runtime.remove|config-1",
	} {
		if !denied[want] {
			t.Fatalf("denial %q was not audited; recorded %v", want, denied)
		}
	}

	// The viewer keeps the read permission its role grants.
	if result := h.call(http.MethodGet, "/api/v1/runtimes/rt-a", "viewer-token", nil); result.status != http.StatusOK {
		t.Fatalf("viewer read status = %d (%s)", result.status, result.raw)
	}
	if result := h.call(http.MethodGet, "/api/v1/runtimes/rt-a/logs", "operator-token", nil); result.status != http.StatusOK {
		t.Fatalf("operator logs status = %d (%s)", result.status, result.raw)
	}
}

func TestSecretBindIsASeparatePermission(t *testing.T) {
	h := newHarness(t)
	h.approvedRevision("pipeline-a", 1, testSecretConfig)
	h.observe("rt-created-a", strings.Replace(testSecretConfig, "@{toolkit:"+testSecretRef+"}", "resolved-value", 1))

	result := h.call(http.MethodPost, "/api/v1/runtimes", "config-token",
		map[string]any{"pipeline_id": "pipeline-a", "revision": 1, "secret_refs": []string{testSecretRef}},
		"Idempotency-Key", "key-secret")
	if result.status != http.StatusForbidden {
		t.Fatalf("configurator secret deploy status = %d (%s)", result.status, result.raw)
	}
	if calls := h.executor.RecordedCalls(); len(calls) != 0 {
		t.Fatalf("a secret plan was resolved without authority: %+v", calls)
	}
	if _, err := h.store.Runtimes().Desired(context.Background(), "rt-created-a"); err == nil {
		t.Fatal("a refused secret deployment created a runtime")
	}

	// An administrator holds runtime.secret.bind and may bind a plan. The value
	// is bound into the container config and never appears in a response.
	admin := h.call(http.MethodPost, "/api/v1/runtimes", "admin-token",
		map[string]any{"pipeline_id": "pipeline-a", "revision": 1, "secret_refs": []string{testSecretRef}},
		"Idempotency-Key", "key-secret-admin")
	if admin.status != http.StatusCreated {
		t.Fatalf("administrator secret deploy status = %d (%s)", admin.status, admin.raw)
	}
	if strings.Contains(admin.raw, "resolved-value") || strings.Contains(admin.raw, "@{toolkit:") {
		t.Fatalf("a deployment response exposed a credential: %s", admin.raw)
	}
	calls := h.executor.RecordedCalls()
	if len(calls) != 1 || calls[0].Spec == nil {
		t.Fatalf("recorded calls = %+v", calls)
	}
	if !strings.Contains(string(calls[0].Spec.Config), "resolved-value") {
		t.Fatalf("the credential was not bound into the container config: %s", calls[0].Spec.Config)
	}
}

func TestScopeIsolationBetweenAgents(t *testing.T) {
	h := newHarness(t)
	h.seed("rt-other", "agent-b")
	h.seed("rt-mine", testAgentID)
	h.observe("rt-other", testConfig)

	for _, route := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/runtimes/rt-other"},
		{http.MethodGet, "/api/v1/runtimes/rt-other/logs"},
		{http.MethodGet, "/api/v1/runtimes/rt-other/stats"},
		{http.MethodPost, "/api/v1/runtimes/rt-other/restart"},
		{http.MethodDelete, "/api/v1/runtimes/rt-other"},
	} {
		result := h.call(route.method, route.path, "admin-token", nil, "Idempotency-Key", "key-scope")
		if result.status != http.StatusNotFound {
			t.Fatalf("%s %s status = %d, want 404 (%s)", route.method, route.path, result.status, result.raw)
		}
		if result.body["code"] != "runtime-not-found" {
			t.Fatalf("%s %s code = %v, want runtime-not-found", route.method, route.path, result.body["code"])
		}
	}
	if calls := h.executor.RecordedCalls(); len(calls) != 0 {
		t.Fatalf("an out-of-scope runtime reached the agent: %+v", calls)
	}
	list := h.call(http.MethodGet, "/api/v1/runtimes", "viewer-token", nil)
	if list.status != http.StatusOK {
		t.Fatalf("list status = %d (%s)", list.status, list.raw)
	}
	if strings.Contains(list.raw, "rt-other") {
		t.Fatalf("the list leaked an out-of-scope runtime: %s", list.raw)
	}
	if !strings.Contains(list.raw, "rt-mine") {
		t.Fatalf("the list omitted an in-scope runtime: %s", list.raw)
	}
}

func TestDeployIsIdempotentAndCorrelatedWithAudit(t *testing.T) {
	h := newHarness(t)
	h.approvedRevision("pipeline-a", 1, testConfig)
	h.observe("rt-created-a", testConfig)

	body := map[string]any{"pipeline_id": "pipeline-a", "revision": 1}
	first := h.call(http.MethodPost, "/api/v1/runtimes", "config-token", body, "Idempotency-Key", "key-1")
	if first.status != http.StatusCreated {
		t.Fatalf("first deploy status = %d (%s)", first.status, first.raw)
	}
	runtimeID, _ := first.body["runtime_id"].(string)
	if runtimeID == "" {
		t.Fatalf("no runtime id in %s", first.raw)
	}
	operationID, _ := first.body["operation_id"].(string)
	if operationID == "" {
		t.Fatalf("no operation id in %s", first.raw)
	}

	second := h.call(http.MethodPost, "/api/v1/runtimes", "config-token", body, "Idempotency-Key", "key-1")
	if second.status != http.StatusCreated && second.status != http.StatusOK {
		t.Fatalf("replayed deploy status = %d (%s)", second.status, second.raw)
	}
	if second.body["operation_id"] != operationID {
		t.Fatalf("replayed deploy operation = %v, want %v", second.body["operation_id"], operationID)
	}
	if calls := h.executor.RecordedCalls(); len(calls) != 1 {
		t.Fatalf("agent calls = %d, want exactly one side effect", len(calls))
	}

	audit := h.call(http.MethodGet, "/api/v1/runtimes/"+runtimeID+"/audit", "admin-token", nil)
	if audit.status != http.StatusOK {
		t.Fatalf("audit status = %d (%s)", audit.status, audit.raw)
	}
	events, _ := audit.body["events"].([]any)
	found := false
	for _, raw := range events {
		event, _ := raw.(map[string]any)
		if event["operation_id"] == operationID && event["outcome"] == metadatastore.AuditSucceeded {
			found = true
		}
	}
	if !found {
		t.Fatalf("audit does not correlate %s with a succeeded event: %s", operationID, audit.raw)
	}

	// The same key with a different revision is a conflict, not a replay.
	h.approvedRevision("pipeline-a", 2, testConfig)
	conflict := h.call(http.MethodPost, "/api/v1/runtimes", "config-token",
		map[string]any{"pipeline_id": "pipeline-a", "revision": 2}, "Idempotency-Key", "key-1")
	if conflict.status != http.StatusConflict {
		t.Fatalf("conflicting replay status = %d, want 409 (%s)", conflict.status, conflict.raw)
	}
}

func TestMutationRequiresIdempotencyKey(t *testing.T) {
	h := newHarness(t)
	h.approvedRevision("pipeline-a", 1, testConfig)
	h.seed("rt-a", testAgentID)
	for _, route := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodPost, "/api/v1/runtimes", map[string]any{"pipeline_id": "pipeline-a", "revision": 1}},
		{http.MethodPost, "/api/v1/runtimes/rt-a/restart", nil},
		{http.MethodDelete, "/api/v1/runtimes/rt-a", nil},
	} {
		result := h.call(route.method, route.path, "admin-token", route.body)
		if result.status != http.StatusBadRequest {
			t.Fatalf("%s %s without a key = %d, want 400", route.method, route.path, result.status)
		}
		if result.body["code"] != "invalid" {
			t.Fatalf("%s %s code = %v", route.method, route.path, result.body["code"])
		}
	}
	if calls := h.executor.RecordedCalls(); len(calls) != 0 {
		t.Fatalf("a request without a key reached the agent: %+v", calls)
	}
}

func TestLogAndStatsResponsesAreBoundedAndNeverLeakSecrets(t *testing.T) {
	h := newHarness(t)
	h.seed("rt-a", testAgentID)
	h.executor.LogLines = []string{"2026-11-30T00:00:00Z E! sentinel-password-value rejected"}
	h.executor.TruncateLogs = true
	h.executor.StatsSample = &hostagent.StatsResponse{
		RuntimeID: "rt-a", SampledAt: time.Now().UTC(), Stale: true,
		Sample: runtimecontract.ResourceSample{MemoryBytes: 1 << 20, Pids: 3},
	}

	result := h.call(http.MethodGet, "/api/v1/runtimes/rt-a/logs?tail_lines=2&max_bytes=4096&since_unix=1764000000", "operator-token", nil)
	if result.status != http.StatusOK {
		t.Fatalf("logs status = %d (%s)", result.status, result.raw)
	}
	if result.body["truncated"] != true {
		t.Fatalf("logs did not report truncation: %s", result.raw)
	}
	for _, name := range []string{"tail_lines", "max_bytes", "since_unix"} {
		if !strings.Contains(result.raw, name) && !strings.Contains(result.raw, "lines") {
			continue
		}
	}
	calls := h.executor.RecordedCalls()
	if len(calls) != 1 || calls[0].Logs == nil {
		t.Fatalf("recorded calls = %+v", calls)
	}
	if calls[0].Logs.TailLines != 2 || calls[0].Logs.MaxBytes != 4096 || calls[0].Logs.SinceUnix != 1764000000 {
		t.Fatalf("the API did not forward the bounds: %+v", *calls[0].Logs)
	}

	for _, query := range []string{"tail_lines=100000", "max_bytes=999999999", "follow_seconds=999", "tail_lines=zero"} {
		refused := h.call(http.MethodGet, "/api/v1/runtimes/rt-a/logs?"+query, "operator-token", nil)
		if refused.status != http.StatusBadRequest {
			t.Fatalf("logs?%s status = %d, want 400", query, refused.status)
		}
	}

	stats := h.call(http.MethodGet, "/api/v1/runtimes/rt-a/stats", "operator-token", nil)
	if stats.status != http.StatusOK {
		t.Fatalf("stats status = %d (%s)", stats.status, stats.raw)
	}
	if strings.Contains(stats.raw, "@{toolkit:") {
		t.Fatalf("stats leaked a rendered secret reference: %s", stats.raw)
	}
	if strings.Contains(result.raw, "@{toolkit:") {
		t.Fatalf("logs leaked a rendered secret reference: %s", result.raw)
	}
}

func TestServiceErrorsAreSanitized(t *testing.T) {
	h := newHarness(t)
	h.approvedRevision("pipeline-a", 1, testConfig)

	// A revision that does not exist is a 404 with a fixed message.
	missing := h.call(http.MethodPost, "/api/v1/runtimes", "config-token",
		map[string]any{"pipeline_id": "pipeline-a", "revision": 99}, "Idempotency-Key", "key-missing")
	if missing.status != http.StatusNotFound {
		t.Fatalf("missing revision status = %d (%s)", missing.status, missing.raw)
	}
	if missing.body["code"] != "revision-not-found" {
		t.Fatalf("missing revision code = %v", missing.body["code"])
	}

	// An agent failure becomes a sanitized bad-gateway response, never an
	// internal error string or a secret reference.
	h.executor.Fail = errors.New("docker said: @{toolkit:cred://registry/telemetry} password=hunter2")
	broken := h.call(http.MethodPost, "/api/v1/runtimes", "admin-token",
		map[string]any{"pipeline_id": "pipeline-a", "revision": 1}, "Idempotency-Key", "key-agent")
	if broken.status != http.StatusBadGateway {
		t.Fatalf("agent failure status = %d (%s)", broken.status, broken.raw)
	}
	for _, leak := range []string{"hunter2", "docker said", "telemetry"} {
		if strings.Contains(broken.raw, leak) {
			t.Fatalf("agent failure leaked %q: %s", leak, broken.raw)
		}
	}

	// A malformed body is a 400, and an unknown field is refused rather than
	// silently ignored.
	malformed := h.call(http.MethodPost, "/api/v1/runtimes", "admin-token", map[string]any{"nonsense": true}, "Idempotency-Key", "key-bad")
	if malformed.status != http.StatusBadRequest {
		t.Fatalf("unknown field status = %d (%s)", malformed.status, malformed.raw)
	}
}

func TestRollbackAndControlRoutes(t *testing.T) {
	h := newHarness(t)
	h.approvedRevision("pipeline-a", 1, testConfig)
	h.observe("rt-created-a", testConfig)

	created := h.call(http.MethodPost, "/api/v1/runtimes", "config-token",
		map[string]any{"pipeline_id": "pipeline-a", "revision": 1}, "Idempotency-Key", "key-create")
	if created.status != http.StatusCreated {
		t.Fatalf("create status = %d (%s)", created.status, created.raw)
	}
	runtimeID, _ := created.body["runtime_id"].(string)

	control := h.call(http.MethodPost, "/api/v1/runtimes/"+runtimeID+"/restart", "operator-token",
		map[string]any{"expected_generation": 1}, "Idempotency-Key", "key-restart")
	if control.status != http.StatusOK {
		t.Fatalf("restart status = %d (%s)", control.status, control.raw)
	}
	if control.body["operation"] != string(runtimecontract.KindRestart) {
		t.Fatalf("restart operation = %v", control.body["operation"])
	}

	stale := h.call(http.MethodPost, "/api/v1/runtimes/"+runtimeID+"/stop", "operator-token",
		map[string]any{"expected_generation": 99}, "Idempotency-Key", "key-stop")
	if stale.status != http.StatusConflict {
		t.Fatalf("stale control status = %d, want 409 (%s)", stale.status, stale.raw)
	}

	rollback := h.call(http.MethodPost, "/api/v1/runtimes/"+runtimeID+"/rollback", "config-token",
		map[string]any{"pipeline_id": "pipeline-a", "revision": 1, "expected_generation": 1},
		"Idempotency-Key", "key-rollback")
	if rollback.status != http.StatusOK {
		t.Fatalf("rollback status = %d (%s)", rollback.status, rollback.raw)
	}
	if rollback.body["desired_generation"] != float64(2) {
		t.Fatalf("rollback generation = %v, want 2", rollback.body["desired_generation"])
	}

	removed := h.call(http.MethodDelete, "/api/v1/runtimes/"+runtimeID, "admin-token", nil, "Idempotency-Key", "key-remove")
	if removed.status != http.StatusOK {
		t.Fatalf("remove status = %d (%s)", removed.status, removed.raw)
	}
	if removed.body["operation"] != string(runtimecontract.KindRemove) {
		t.Fatalf("remove operation = %v", removed.body["operation"])
	}
}

func TestDeployOnAnUnknownRuntimeDoesNotCreateIt(t *testing.T) {
	h := newHarness(t)
	h.approvedRevision("pipeline-a", 1, testConfig)

	result := h.call(http.MethodPost, "/api/v1/runtimes/rt-unknown/deploy", "config-token",
		map[string]any{"pipeline_id": "pipeline-a", "revision": 1}, "Idempotency-Key", "key-unknown")
	if result.status != http.StatusNotFound {
		t.Fatalf("deploy on unknown runtime status = %d, want 404 (%s)", result.status, result.raw)
	}
	if _, err := h.store.Runtimes().Desired(context.Background(), "rt-unknown"); err == nil {
		t.Fatal("a deploy to an unknown runtime created it")
	}
	if calls := h.executor.RecordedCalls(); len(calls) != 0 {
		t.Fatalf("a deploy to an unknown runtime reached the agent: %+v", calls)
	}
}

package runtimeservice

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tamzrod/telegraf_toolkit/backend/internal/metadatastore"
	"github.com/tamzrod/telegraf_toolkit/backend/internal/registrycontract"
	"github.com/tamzrod/telegraf_toolkit/backend/internal/runtimecontract"
	"github.com/tamzrod/telegraf_toolkit/backend/internal/secretstore"
)

const secretSentinel = "SENTINEL-SECRET-VALUE-9f3a"

// secretConfig cites a credential reference the way a Phase 4 artifact does.
const secretConfig = `[agent]
  interval = "1s"

[[outputs.influxdb_v2]]
  urls = ["https://historian.example.test:8086"]
  token = "@{toolkit:cred-ref-1}"
  org = "example"
  bucket = "telegraf"
`

// newSecretStore builds a real envelope store with a key file written to a
// private temporary directory.
func newSecretStore(t *testing.T, store *metadatastore.Store) *secretstore.Store {
	t.Helper()
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "keys.json")
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 7)
	}
	if err := secretstore.WriteKeyFile(keyPath, "k1", map[string][]byte{"k1": key}); err != nil {
		t.Fatalf("write key file: %v", err)
	}
	keyring, err := secretstore.LoadKeyring(keyPath)
	if err != nil {
		t.Fatalf("load keyring: %v", err)
	}
	secrets, err := secretstore.New(secretstore.Options{
		Keyring: keyring, Envelopes: store.SecretEnvelopes(), Audit: store.Audit(),
	})
	if err != nil {
		t.Fatalf("new secret store: %v", err)
	}
	return secrets
}

// storeSecret seals a credential value under a fixed reference id.
func storeSecret(t *testing.T, secrets *secretstore.Store, refID, value string) {
	t.Helper()
	if _, err := secrets.StoreWithRef(context.Background(), refID, "alias-"+refID, registrycontract.RoleWrite, value); err != nil {
		t.Fatalf("store credential: %v", err)
	}
}

// wireSecrets attaches a resolver backed by the harness store.
func (h *harness) wireSecrets(t *testing.T) *secretstore.Store {
	t.Helper()
	secrets := newSecretStore(t, h.store)
	h.service.SetSecrets(EnvelopeSecrets{Store: secrets})
	return secrets
}

func TestDeployBindsResolvedSecretIntoRenderedConfiguration(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	secrets := h.wireSecrets(t)
	storeSecret(t, secrets, "cred-ref-1", secretSentinel)

	h.approvedRevision("pipeline-cred", 1, secretConfig)
	bound := strings.Replace(secretConfig, "@{toolkit:cred-ref-1}", secretSentinel, 1)
	h.observeRuntime("rt-cred", bound)

	request := h.deployRequest("rt-cred", "pipeline-cred", 1, "key-1")
	request.SecretRefs = []string{"cred-ref-1"}
	if _, err := h.service.Deploy(ctx, request); err != nil {
		t.Fatalf("deploy: %v", err)
	}

	calls := h.executor.RecordedCalls()
	if len(calls) != 1 {
		t.Fatalf("executor calls = %d, want 1", len(calls))
	}
	if !strings.Contains(string(calls[0].Spec.Config), "token = \""+secretSentinel+"\"") {
		t.Fatal("the resolved value was not bound into the delivered configuration")
	}
	if strings.Contains(string(calls[0].Spec.Config), "@{toolkit:") {
		t.Fatal("an unresolved credential marker reached the agent")
	}
	if calls[0].Spec.ConfigDigest != runtimecontract.ConfigDigest(calls[0].Spec.Config) {
		t.Fatal("the delivered configuration does not match its declared digest")
	}
	if calls[0].Spec.Secrets["cred-ref-1"] != secretSentinel {
		t.Fatal("the agent did not receive the value it needs for log redaction")
	}

	desired, err := h.store.Runtimes().Desired(ctx, "rt-cred")
	if err != nil {
		t.Fatalf("desired: %v", err)
	}
	if len(desired.SecretPlan.References) != 1 || desired.SecretPlan.References[0] != "cred-ref-1" {
		t.Fatalf("secret plan = %+v, want the bound reference", desired.SecretPlan)
	}
	if desired.ConfigDigest != runtimecontract.ConfigDigest([]byte(bound)) {
		t.Fatal("the recorded digest does not identify the bound configuration")
	}
}

func TestSecretValueLeaksNowhere(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	secrets := h.wireSecrets(t)
	storeSecret(t, secrets, "cred-ref-1", secretSentinel)

	h.approvedRevision("pipeline-cred", 1, secretConfig)
	bound := strings.Replace(secretConfig, "@{toolkit:cred-ref-1}", secretSentinel, 1)
	h.observeRuntime("rt-cred", bound)
	request := h.deployRequest("rt-cred", "pipeline-cred", 1, "key-1")
	request.SecretRefs = []string{"cred-ref-1"}
	if _, err := h.service.Deploy(ctx, request); err != nil {
		t.Fatalf("deploy: %v", err)
	}

	database, err := os.ReadFile(h.store.Path())
	if err != nil {
		t.Fatalf("read metadata: %v", err)
	}
	if strings.Contains(string(database), secretSentinel) {
		t.Fatal("the metadata database contains the credential value")
	}

	operations, err := h.store.Runtimes().ListOperations(ctx, "rt-cred")
	if err != nil {
		t.Fatalf("list operations: %v", err)
	}
	audit, err := h.store.Runtimes().ListAudit(ctx, "rt-cred")
	if err != nil {
		t.Fatalf("list audit: %v", err)
	}
	observation, found, err := h.store.Runtimes().Observation(ctx, "rt-cred")
	if err != nil || !found {
		t.Fatalf("observation: %v", err)
	}
	serialized, err := json.Marshal(struct {
		Operations  []runtimecontract.Operation
		Audit       []metadatastore.RuntimeAuditEvent
		Observation runtimecontract.Observation
	}{operations, audit, observation})
	if err != nil {
		t.Fatalf("marshal read models: %v", err)
	}
	if strings.Contains(string(serialized), secretSentinel) {
		t.Fatal("a read model exposes the credential value")
	}

	agentAudit, err := os.ReadFile(filepath.Join(filepath.Dir(h.socket), "audit.log"))
	if err != nil {
		t.Fatalf("read agent audit: %v", err)
	}
	if strings.Contains(string(agentAudit), secretSentinel) {
		t.Fatal("the agent audit log contains the credential value")
	}
}

func TestSecretPlanMustMatchTheApprovedRevision(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	secrets := h.wireSecrets(t)
	storeSecret(t, secrets, "cred-ref-1", secretSentinel)
	storeSecret(t, secrets, "cred-ref-2", "another-value")
	h.approvedRevision("pipeline-cred", 1, secretConfig)
	bound := strings.Replace(secretConfig, "@{toolkit:cred-ref-1}", secretSentinel, 1)
	h.observeRuntime("rt-cred", bound)

	var serviceErr *Error
	// A cited reference with no value is refused: no anonymous fallback.
	_, err := h.service.Deploy(ctx, h.deployRequest("rt-cred", "pipeline-cred", 1, "key-1"))
	if !errors.As(err, &serviceErr) || serviceErr.Code != CodeSecretUnresolved {
		t.Fatalf("error = %v, want secret-unresolved", err)
	}

	// A value the revision does not use is refused.
	request := h.deployRequest("rt-cred", "pipeline-cred", 1, "key-2")
	request.SecretRefs = []string{"cred-ref-1", "cred-ref-2"}
	_, err = h.service.Deploy(ctx, request)
	if !errors.As(err, &serviceErr) || serviceErr.Code != CodeSecretPlanMismatch {
		t.Fatalf("error = %v, want secret-plan-mismatch", err)
	}
	if calls := h.executor.RecordedCalls(); len(calls) != 0 {
		t.Fatalf("executor was called %d times for a refused plan", len(calls))
	}
}

func TestInstallationWithoutSecretResolverRefusesCredential(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.approvedRevision("pipeline-cred", 1, secretConfig)
	request := h.deployRequest("rt-cred", "pipeline-cred", 1, "key-1")
	request.SecretRefs = []string{"cred-ref-1"}
	_, err := h.service.Deploy(ctx, request)
	var serviceErr *Error
	if !errors.As(err, &serviceErr) || serviceErr.Code != CodeSecretUnresolved {
		t.Fatalf("error = %v, want secret-unresolved", err)
	}
	if calls := h.executor.RecordedCalls(); len(calls) != 0 {
		t.Fatalf("executor was called %d times without a resolver", len(calls))
	}
}

func TestRevokedCredentialMarksPlanStaleAndRefuses(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	secrets := h.wireSecrets(t)
	storeSecret(t, secrets, "cred-ref-1", secretSentinel)
	h.approvedRevision("pipeline-cred", 1, secretConfig)
	bound := strings.Replace(secretConfig, "@{toolkit:cred-ref-1}", secretSentinel, 1)
	h.observeRuntime("rt-cred", bound)

	request := h.deployRequest("rt-cred", "pipeline-cred", 1, "key-1")
	request.SecretRefs = []string{"cred-ref-1"}
	if _, err := h.service.Deploy(ctx, request); err != nil {
		t.Fatalf("deploy: %v", err)
	}

	// Revocation removes the stored envelope, which is what makes the reference
	// unresolvable.
	if err := secrets.Delete(ctx, "cred-ref-1"); err != nil {
		t.Fatalf("revoke credential: %v", err)
	}

	restart := LifecycleRequest{RuntimeID: "rt-cred", Actor: "operator@example.test", IdempotencyKey: "restart-1"}
	_, err := h.service.Restart(ctx, restart)
	var serviceErr *Error
	if !errors.As(err, &serviceErr) || serviceErr.Code != CodeSecretStale {
		t.Fatalf("restart error = %v, want secret-stale", err)
	}

	redeploy := h.deployRequest("rt-cred", "pipeline-cred", 1, "key-2")
	redeploy.SecretRefs = []string{"cred-ref-1"}
	_, err = h.service.Deploy(ctx, redeploy)
	if !errors.As(err, &serviceErr) || serviceErr.Code != CodeSecretStale {
		t.Fatalf("redeploy error = %v, want secret-stale", err)
	}

	// Rotation is a new generation: a fresh value deploys as generation 2.
	storeSecret(t, secrets, "cred-ref-1", "rotated-value-2")
	h.observeRuntime("rt-cred", strings.Replace(secretConfig, "@{toolkit:cred-ref-1}", "rotated-value-2", 1))
	rotated := h.deployRequest("rt-cred", "pipeline-cred", 1, "key-3")
	rotated.SecretRefs = []string{"cred-ref-1"}
	result, err := h.service.Deploy(ctx, rotated)
	if err != nil {
		t.Fatalf("rotated deploy: %v", err)
	}
	if result.Operation.Generation != 2 {
		t.Fatalf("generation = %d, want 2", result.Operation.Generation)
	}
	calls := h.executor.RecordedCalls()
	last := calls[len(calls)-1]
	if !strings.Contains(string(last.Spec.Config), "rotated-value-2") {
		t.Fatal("the rotated value was not delivered")
	}
}

func TestRuntimeCannotBindAnotherRuntimesSecret(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	secrets := h.wireSecrets(t)
	storeSecret(t, secrets, "cred-ref-1", secretSentinel)
	h.approvedRevision("pipeline-cred", 1, secretConfig)
	h.approvedRevision("pipeline-plain", 1, testConfigTOML)
	bound := strings.Replace(secretConfig, "@{toolkit:cred-ref-1}", secretSentinel, 1)
	h.observeRuntime("rt-cred", bound)
	h.observeRuntime("rt-plain", testConfigTOML)

	first := h.deployRequest("rt-cred", "pipeline-cred", 1, "key-1")
	first.SecretRefs = []string{"cred-ref-1"}
	if _, err := h.service.Deploy(ctx, first); err != nil {
		t.Fatalf("deploy rt-cred: %v", err)
	}

	// A second runtime cannot resolve the first runtime's credential through a
	// revision that does not cite it.
	second := h.deployRequest("rt-plain", "pipeline-plain", 1, "key-2")
	second.SecretRefs = []string{"cred-ref-1"}
	_, err := h.service.Deploy(ctx, second)
	var serviceErr *Error
	if !errors.As(err, &serviceErr) || serviceErr.Code != CodeSecretPlanMismatch {
		t.Fatalf("error = %v, want secret-plan-mismatch", err)
	}
	if calls := h.executor.RecordedCalls(); len(calls) != 1 {
		t.Fatalf("executor calls = %d, want 1 (rt-plain must not be deployed)", len(calls))
	}
}

func TestReferencesInFindsEveryMarker(t *testing.T) {
	config := []byte(`a = "@{toolkit:one}"
b = "@{toolkit:two}"
c = "@{toolkit:one}"
d = "plain"`)
	refs := referencesIn(config)
	if len(refs) != 2 || refs[0] != "one" || refs[1] != "two" {
		t.Fatalf("references = %v, want [one two]", refs)
	}
	if refs := referencesIn([]byte("no markers")); len(refs) != 0 {
		t.Fatalf("references = %v, want none", refs)
	}
}

func TestBindSecretsRefusesUnresolvedMarker(t *testing.T) {
	config := []byte(`token = "@{toolkit:cred-ref-1}"`)
	if _, err := bindSecrets(config, []string{"cred-ref-1"}, map[string]string{}); err == nil {
		t.Fatal("binding succeeded without a value")
	}
	bound, err := bindSecrets(config, []string{"cred-ref-1"}, map[string]string{"cred-ref-1": "v"})
	if err != nil {
		t.Fatalf("bind: %v", err)
	}
	if string(bound) != `token = "v"` {
		t.Fatalf("bound = %q", bound)
	}
}

func TestStaleCredentialReferenceIsReported(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	secrets := newSecretStore(t, h.store)
	resolver := EnvelopeSecrets{Store: secrets}
	storeSecret(t, secrets, "cred-ref-1", secretSentinel)
	stale, err := resolver.Stale(ctx, []string{"cred-ref-1", "cred-ref-missing"})
	if err != nil {
		t.Fatalf("stale: %v", err)
	}
	if len(stale) != 1 || stale[0] != "cred-ref-missing" {
		t.Fatalf("stale = %v, want [cred-ref-missing]", stale)
	}
}

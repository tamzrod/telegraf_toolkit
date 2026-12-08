// Command api runs the Telegraf Toolkit backend.
//
// It serves the health endpoint and, when a metadata store path is configured,
// a read-only Registry status endpoint backed by the persistent SQLite
// control-plane metadata store selected by ADR-0002. It performs no database
// historian access, no Docker control and no Telegraf runtime management, and
// it never resolves a credential value.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/tamzrod/telegraf_toolkit/backend/internal/authz"
	"github.com/tamzrod/telegraf_toolkit/backend/internal/hostagent"
	"github.com/tamzrod/telegraf_toolkit/backend/internal/httpapi"
	"github.com/tamzrod/telegraf_toolkit/backend/internal/liveprobe"
	"github.com/tamzrod/telegraf_toolkit/backend/internal/mappingcompile"
	"github.com/tamzrod/telegraf_toolkit/backend/internal/metadatastore"
	"github.com/tamzrod/telegraf_toolkit/backend/internal/pipelineapi"
	"github.com/tamzrod/telegraf_toolkit/backend/internal/pipelineservice"
	"github.com/tamzrod/telegraf_toolkit/backend/internal/registryapi"
	"github.com/tamzrod/telegraf_toolkit/backend/internal/registryservice"
	"github.com/tamzrod/telegraf_toolkit/backend/internal/runtimeapi"
	"github.com/tamzrod/telegraf_toolkit/backend/internal/runtimecontract"
	"github.com/tamzrod/telegraf_toolkit/backend/internal/runtimeservice"
	"github.com/tamzrod/telegraf_toolkit/backend/internal/secretstore"
	"github.com/tamzrod/telegraf_toolkit/backend/internal/version"
)

// defaultStorePath is the metadata database location when none is supplied. It
// is a local file, never a network path, matching the single-host ADR-0002
// scope.
const defaultStorePath = "data/registry-metadata.db"

func main() {
	addr := flag.String("addr", ":8080", "listen address")
	storePath := flag.String("store", defaultStorePath, "SQLite metadata store path (ADR-0002)")
	keyPath := flag.String("key-file", "", "path to the externally provisioned master key file (ADR-0003)")
	tokenPath := flag.String("token-file", "", "path to the externally provisioned authentication token file")
	allowTestProbe := flag.Bool("allow-test-probe-policy", false, "allow the loopback/insecure-TLS capability-probe policy (isolated test harness only; never a production default)")
	agentSocket := flag.String("runtime-agent-socket", "", "path to the host agent Unix domain socket (runtime routes are disabled without it)")
	policyPath := flag.String("runtime-policy", "", "path to the human-reviewed runtime platform policy file (runtime routes are disabled without it)")
	flag.Parse()

	registry, store := openRegistry(*storePath, *keyPath)
	api := openRegistryAPI(registry, *tokenPath, *allowTestProbe)
	pipelines := openPipelineAPI(store, *tokenPath)
	runtimes := openRuntimeAPI(store, *tokenPath, *agentSocket, *policyPath, *keyPath)

	srv := &http.Server{
		Addr:              *addr,
		Handler:           httpapi.HandlerWithAPIs(registry, httpapi.APIs{Registry: api, Pipelines: pipelines, Runtimes: runtimes}),
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		log.Printf("telegraf-toolkit api %s listening on %s", version.Version, *addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("listen: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		log.Printf("shutdown: %v", err)
	}
}

// openRegistry opens the metadata store and builds the Registry service. A
// store that cannot be opened fails closed: the process logs the failure and
// serves without a registry rather than serving against an unverified schema.
//
// The secret store is attached only when a master key file is configured and
// loads successfully. Without a key the service still serves metadata but cannot
// store or resolve a credential value. The key is never read from an
// environment variable, a request or a command-line value (only its path is a
// flag), matching ADR-0003.
func openRegistry(storePath, keyPath string) (*registryservice.Service, *metadatastore.Store) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	store, err := metadatastore.Open(ctx, metadatastore.Options{Path: storePath})
	if err != nil {
		log.Printf("metadata store unavailable (%s): %v", storePath, err)
		return nil, nil
	}
	log.Printf("metadata store ready at %s (schema version %d)", storePath, metadatastore.SchemaVersion())

	service := registryservice.New(store.Profiles(), store.CredentialRefs(), store.Audit(), store).
		WithCredentialBindings(store.CredentialBindings()).
		WithCanonicalSchemas(store.CanonicalSchemas(), store.MappingProfiles(), store.RevisionHistory())
	attachSecretStore(service, store, keyPath)
	return service, store
}

func openPipelineAPI(store *metadatastore.Store, tokenPath string) *pipelineapi.API {
	if store == nil || tokenPath == "" {
		return nil
	}
	authenticator, err := authz.LoadTokenFile(tokenPath)
	if err != nil {
		log.Printf("pipeline routes disabled: authentication token file unavailable")
		return nil
	}
	log.Printf("pipeline revision routes ready")
	service := pipelineservice.New(store.Pipelines())
	service.SetMappingCompiler(mappingcompile.New(store.MappingProfiles(), store.CanonicalSchemas()))
	return pipelineapi.New(service, authenticator)
}

// attachSecretStore loads the master key and attaches the envelope-encrypted
// secret store. A missing or invalid key is logged and leaves the secret store
// unattached; it never falls back to a generated or default key.
func attachSecretStore(service *registryservice.Service, store *metadatastore.Store, keyPath string) {
	if keyPath == "" {
		log.Printf("no master key file configured; credential storage is unavailable")
		return
	}
	keyring, err := secretstore.LoadKeyring(keyPath)
	if err != nil {
		log.Printf("master key unavailable (%s): %v", keyPath, err)
		return
	}
	secrets, err := secretstore.New(secretstore.Options{
		Keyring:   keyring,
		Envelopes: store.SecretEnvelopes(),
		Audit:     store.Audit(),
	})
	if err != nil {
		log.Printf("secret store unavailable: %v", err)
		return
	}
	service.WithSecretStore(secrets)
	log.Printf("secret store ready (active key %s)", keyring.ActiveKeyID())
}

// openRuntimeAPI builds the authorized runtime API. It requires a metadata
// store, an authentication token file, a host-agent socket and a human-reviewed
// platform policy file; without all four it returns nil so no runtime route is
// registered and there is no anonymously reachable runtime surface.
//
// The platform policy fixes the image, budgets and log retention for the whole
// installation (section 9): a caller never chooses them and this process never
// invents them.
func openRuntimeAPI(store *metadatastore.Store, tokenPath, agentSocket, policyPath, keyPath string) *runtimeapi.API {
	if store == nil || tokenPath == "" || agentSocket == "" || policyPath == "" {
		if store != nil {
			log.Printf("runtime routes disabled: token file, agent socket and runtime policy are all required")
		}
		return nil
	}
	authenticator, err := authz.LoadTokenFile(tokenPath)
	if err != nil {
		log.Printf("runtime routes disabled: authentication token file unavailable")
		return nil
	}
	policy, err := loadRuntimePolicy(policyPath)
	if err != nil {
		log.Printf("runtime routes disabled: %v", err)
		return nil
	}
	revisions := runtimeservice.StoreResolver{
		Pipelines: store.Pipelines(),
		Mappings:  store.MappingProfiles(),
		Schemas:   store.CanonicalSchemas(),
	}
	if compiler := mappingcompile.New(store.MappingProfiles(), store.CanonicalSchemas()); compiler != nil {
		pipelines := pipelineservice.New(store.Pipelines())
		pipelines.SetMappingCompiler(compiler)
		revisions.Compiler = pipelines
	}
	service, err := runtimeservice.New(
		revisions,
		store.Runtimes(),
		hostagent.NewClient(agentSocket, 30*time.Second),
		policy.platform,
	)
	if err != nil {
		log.Printf("runtime routes disabled: %v", err)
		return nil
	}

	// Wire the protected envelope secret resolver into the runtime service (PM-014).
	// The secret store is attached only when a master key file is configured and loads
	// successfully. Without a key the runtime service still serves metadata but cannot
	// resolve credential references, so deployments with secrets fail closed.
	if keyPath != "" {
		keyring, err := secretstore.LoadKeyring(keyPath)
		if err != nil {
			log.Printf("runtime secret store unavailable (%s): %v", keyPath, err)
			// Fail closed: runtime routes are disabled when the secret store cannot be
			// loaded, because a deployment with secrets would fail anyway.
			return nil
		}
		secrets, err := secretstore.New(secretstore.Options{
			Keyring:   keyring,
			Envelopes: store.SecretEnvelopes(),
			Audit:     store.Audit(),
		})
		if err != nil {
			log.Printf("runtime secret store unavailable: %v", err)
			return nil
		}
		service.SetSecrets(runtimeservice.EnvelopeSecrets{Store: secrets})
		log.Printf("runtime secret store ready (active key %s)", keyring.ActiveKeyID())
	} else {
		log.Printf("no master key file configured; runtime credential resolution is unavailable")
	}

	// Wire startup recovery of persisted in-flight operations (PM-015).
	// This reconciles operation records after an API restart or reboot without
	// replaying mutations or causing duplicate side effects.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	recoveryResult, err := service.Recover(ctx)
	if err != nil {
		log.Printf("runtime startup recovery failed: %v", err)
		// Recovery failure is not fatal: the service can still serve requests,
		// but in-flight operations may need manual reconciliation.
	} else {
		log.Printf("runtime startup recovery complete: %d unknown, %d cancelled", recoveryResult.Unknown, recoveryResult.Cancelled)
	}

	// Wire startup reconciliation (report-only) (PM-015).
	// This inspects every runtime and reports drift without auto-repair or
	// implicit runtime start. Operators can review the drift report and decide
	// whether to deploy corrections.
	driftReports, err := service.Reconcile(ctx)
	if err != nil {
		log.Printf("runtime startup reconciliation failed: %v", err)
		// Reconciliation failure is not fatal: the service can still serve requests.
	} else if len(driftReports) > 0 {
		log.Printf("runtime startup reconciliation found %d drift reports (report-only, no auto-repair)", len(driftReports))
		for _, report := range driftReports {
			if report.Drifted {
				log.Printf("  drift: runtime %s: generation %d, state %s, last error: %s", report.RuntimeID, report.Generation, report.State, report.LastError)
			}
		}
	} else {
		log.Printf("runtime startup reconciliation found no drift")
	}

	api, err := runtimeapi.New(service, authenticator, policy.AgentID)
	if err != nil {
		log.Printf("runtime routes disabled: %v", err)
		return nil
	}
	log.Printf("runtime routes ready (agent %s)", policy.AgentID)
	return api
}

// runtimePolicy is the installation's fixed runtime policy, provisioned as a
// human-reviewed file (P5-010 packages it).
type runtimePolicy struct {
	AgentID       string                         `json:"agent_id"`
	Image         string                         `json:"image"`
	Budget        runtimecontract.ResourceBudget `json:"budget"`
	RestartPolicy runtimecontract.RestartPolicy  `json:"restart_policy"`
	LogBudget     runtimecontract.LogBudget      `json:"log_budget"`
	platform      runtimeservice.Platform
}

// loadRuntimePolicy reads and validates the policy file. Every value is checked
// by the service's own validation, so an incomplete or unsafe policy leaves the
// runtime routes off rather than serving with a partial policy.
func loadRuntimePolicy(path string) (runtimePolicy, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return runtimePolicy{}, fmt.Errorf("read runtime policy: %w", err)
	}
	var policy runtimePolicy
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&policy); err != nil {
		return runtimePolicy{}, fmt.Errorf("parse runtime policy: %w", err)
	}
	if strings.TrimSpace(policy.AgentID) == "" {
		return runtimePolicy{}, errors.New("runtime policy has no agent identity")
	}
	image, err := runtimecontract.ParseImageReference(policy.Image)
	if err != nil {
		return runtimePolicy{}, fmt.Errorf("runtime policy image: %w", err)
	}
	policy.platform = runtimeservice.Platform{
		Image: image, Budget: policy.Budget, RestartPolicy: policy.RestartPolicy, LogBudget: policy.LogBudget,
	}
	return policy, nil
}

// openRegistryAPI builds the authorized Registry API. It requires both a
// Registry service and a valid authentication token file; without either it
// returns nil so no data route is registered and there is no anonymously
// reachable registry surface.
//
// allowTestProbePolicy enables the explicit, documented loopback/insecure-TLS
// probe policy for the isolated testing/influxdb harness. It is never a
// production default and must be requested deliberately.
func openRegistryAPI(registry *registryservice.Service, tokenPath string, allowTestProbePolicy bool) *registryapi.API {
	if registry == nil {
		return nil
	}
	if tokenPath == "" {
		log.Printf("no authentication token file configured; registry data routes are disabled")
		return nil
	}
	authenticator, err := authz.LoadTokenFile(tokenPath)
	if err != nil {
		log.Printf("authentication token file unavailable (%s): %v", tokenPath, err)
		return nil
	}

	probePolicy := liveprobe.DefaultPolicy()
	if allowTestProbePolicy {
		probePolicy = liveprobe.TestPolicy()
		log.Printf("capability probing uses the TEST loopback/insecure-TLS policy (not for production)")
	}
	log.Printf("registry API ready (roles: %v)", authz.KnownRoles())
	return registryapi.NewWithOptions(registryapi.Options{
		Service:       registry,
		Authenticator: authenticator,
		Prober:        liveprobe.New(nil),
		ProbePolicy:   probePolicy,
	})
}

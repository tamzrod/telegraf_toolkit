package runtimeservice

import (
	"bytes"
	"context"

	"sort"

	"github.com/tamzrod/telegraf_toolkit/backend/internal/runtimecontract"
	"github.com/tamzrod/telegraf_toolkit/backend/internal/secretstore"
)

// Secret resolution error codes (contract section 14).
const (
	CodeSecretPlanMismatch = "secret-plan-mismatch"
	CodeSecretUnresolved   = "secret-unresolved"
	CodeSecretStale        = "secret-stale"
	CodeSecretUnavailable  = "secret-unavailable"
)

// secretMarker opens a protected credential reference in a rendered artifact.
const secretMarker = "@{toolkit:"

// SecretResolver resolves protected credential references to values. A value
// exists only in this process's memory and in the runtime's configuration file
// (ADR-0003; contract section 14.1).
type SecretResolver interface {
	// Resolve returns values keyed by reference identity.
	Resolve(ctx context.Context, refs []string) (map[string]string, error)
	// Stale reports references that are revoked, unknown or no longer hold a
	// stored value. A stale reference is never replaced by a fallback.
	Stale(ctx context.Context, refs []string) ([]string, error)
}

// EnvelopeSecrets resolves references through the Phase 3 envelope store. The
// stored envelope is the authority for resolvability: revocation deletes it, so
// a revoked reference cannot be resolved and is never replaced by a fallback.
type EnvelopeSecrets struct {
	Store *secretstore.Store
}

// Resolve returns one value per reference. Any failure fails the whole plan: a
// deployment never runs with a partially resolved secret set.
func (e EnvelopeSecrets) Resolve(ctx context.Context, refs []string) (map[string]string, error) {
	if e.Store == nil {
		return nil, &Error{Code: CodeSecretUnavailable, Message: "No credential store is configured for this installation."}
	}
	values := make(map[string]string, len(refs))
	for _, ref := range refs {
		value, err := e.Store.Resolve(ctx, ref)
		if err != nil {
			return nil, &Error{Code: CodeSecretStale, Message: "A credential reference in the secret plan can no longer be resolved."}
		}
		if value == "" {
			return nil, &Error{Code: CodeSecretStale, Message: "A credential reference in the secret plan resolved to an empty value."}
		}
		values[ref] = value
	}
	return values, nil
}

// Stale reports the references that are no longer usable.
func (e EnvelopeSecrets) Stale(ctx context.Context, refs []string) ([]string, error) {
	stale := make([]string, 0)
	for _, ref := range refs {
		if e.Store == nil {
			stale = append(stale, ref)
			continue
		}
		if _, err := e.Store.Resolve(ctx, ref); err != nil {
			stale = append(stale, ref)
		}
	}
	return stale, nil
}

// referencesIn returns the credential references a rendered configuration cites,
// in document order and without duplicates.
func referencesIn(config []byte) []string {
	var refs []string
	seen := map[string]bool{}
	rest := config
	for {
		start := bytes.Index(rest, []byte(secretMarker))
		if start < 0 {
			return refs
		}
		rest = rest[start+len(secretMarker):]
		end := bytes.IndexByte(rest, '}')
		if end < 0 {
			return refs
		}
		ref := string(rest[:end])
		rest = rest[end:]
		if ref != "" && !seen[ref] {
			seen[ref] = true
			refs = append(refs, ref)
		}
	}
}

// bindSecrets substitutes resolved values into the rendered configuration. The
// plan must name exactly the references the approved revision cites: an
// unreferenced value is refused, and a cited reference without a value is
// refused rather than left as a marker or blanked out.
func bindSecrets(config []byte, requested []string, values map[string]string) ([]byte, error) {
	cited := referencesIn(config)
	requestedSet := map[string]bool{}
	for _, ref := range requested {
		requestedSet[ref] = true
	}
	for _, ref := range cited {
		if !requestedSet[ref] {
			return nil, &Error{Code: CodeSecretUnresolved,
				Message: "The approved revision cites a credential the secret plan does not bind."}
		}
	}
	citedSet := map[string]bool{}
	for _, ref := range cited {
		citedSet[ref] = true
	}
	for _, ref := range requested {
		if !citedSet[ref] {
			return nil, &Error{Code: CodeSecretPlanMismatch,
				Message: "The secret plan binds a credential the approved revision does not use."}
		}
	}
	bound := make([]byte, 0, len(config))
	rest := config
	for {
		start := bytes.Index(rest, []byte(secretMarker))
		if start < 0 {
			bound = append(bound, rest...)
			return bound, nil
		}
		end := bytes.IndexByte(rest[start+len(secretMarker):], '}')
		if end < 0 {
			bound = append(bound, rest...)
			return bound, nil
		}
		ref := string(rest[start+len(secretMarker) : start+len(secretMarker)+end])
		value, ok := values[ref]
		if !ok || value == "" {
			return nil, &Error{Code: CodeSecretUnresolved,
				Message: "A credential reference in the approved revision has no resolved value."}
		}
		bound = append(bound, rest[:start]...)
		bound = append(bound, value...)
		rest = rest[start+len(secretMarker)+end+1:]
	}
}

// resolvePlan verifies and binds the secret plan for one revision. When neither
// the revision nor the request mentions a credential, nothing is resolved.
func (s *Service) resolvePlan(ctx context.Context, revision *Revision, requested []string) error {
	cited := referencesIn(revision.Config)
	if len(cited) == 0 && len(requested) == 0 {
		return nil
	}
	if s.secrets == nil {
		return &Error{Code: CodeSecretUnresolved, Message: "This installation cannot resolve credential references."}
	}
	sorted := append([]string(nil), requested...)
	sort.Strings(sorted)
	if stale, err := s.secrets.Stale(ctx, sorted); err != nil {
		return err
	} else if len(stale) > 0 {
		return &Error{Code: CodeSecretStale, Message: "A credential in the secret plan is revoked. Update the plan before deploying."}
	}
	values, err := s.secrets.Resolve(ctx, sorted)
	if err != nil {
		return err
	}
	bound, err := bindSecrets(revision.Config, sorted, values)
	if err != nil {
		return err
	}
	revision.Config = bound
	revision.Plan = sorted
	revision.Secrets = values
	return nil
}

// stalePlan reports whether a runtime's recorded secret plan can still be
// resolved. Restart and rollback refuse while it cannot.
func (s *Service) stalePlan(ctx context.Context, plan runtimecontract.SecretPlan) error {
	if len(plan.References) == 0 {
		return nil
	}
	if s.secrets == nil {
		return &Error{Code: CodeSecretStale, Message: "This installation cannot resolve the runtime's credential references."}
	}
	stale, err := s.secrets.Stale(ctx, plan.References)
	if err != nil {
		return err
	}
	if len(stale) > 0 {
		return &Error{Code: CodeSecretStale,
			Message: "A credential this runtime uses is revoked. Update the secret plan before restarting it."}
	}
	return nil
}

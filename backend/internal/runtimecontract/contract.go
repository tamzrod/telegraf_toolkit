// Package runtimecontract holds the shared vocabulary of the Phase 5 runtime
// contract (docs/contracts/runtime.md): runtime and operation states, the
// operation allow-list, immutable image references, resource and log budgets,
// mapping pins, and the sanitized error codes exchanged between the Go API and
// the restricted host agent.
//
// The package contains no I/O. It exists so the metadata store, the agent, the
// runtime service and the HTTP API validate the same rules instead of each
// re-deriving them.
package runtimecontract

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// State is an observed runtime state (contract section 5).
type State string

// Runtime states. Unknown is never healthy and never treated as success.
const (
	StateUnknown  State = "unknown"
	StatePending  State = "pending"
	StateApplying State = "applying"
	StateRunning  State = "running"
	StateDegraded State = "degraded"
	StateFailed   State = "failed"
	StateStopped  State = "stopped"
	StateDrifted  State = "drifted"
)

// Valid reports whether the state is one the contract defines.
func (s State) Valid() bool {
	switch s {
	case StateUnknown, StatePending, StateApplying, StateRunning,
		StateDegraded, StateFailed, StateStopped, StateDrifted:
		return true
	}
	return false
}

// Healthy reports whether the state is a healthy running state. Only `running`
// qualifies: `unknown` and `degraded` are deliberately not healthy.
func (s State) Healthy() bool { return s == StateRunning }

// Kind is one allow-listed agent operation (contract section 12).
type Kind string

// Allow-listed operations. Anything not listed here is refused by the agent.
const (
	KindCapabilities Kind = "agent.capabilities"
	KindAgentHealth  Kind = "agent.health"
	KindInspect      Kind = "runtime.inspect"
	KindLogs         Kind = "runtime.logs"
	KindStats        Kind = "runtime.stats"
	KindCreate       Kind = "runtime.create"
	KindReplace      Kind = "runtime.replace"
	KindStart        Kind = "runtime.start"
	KindStop         Kind = "runtime.stop"
	KindRestart      Kind = "runtime.restart"
	KindRemove       Kind = "runtime.remove"
)

// AllowedKinds is the complete operation allow-list, in contract order.
var AllowedKinds = []Kind{
	KindCapabilities,
	KindAgentHealth,
	KindInspect,
	KindLogs,
	KindStats,
	KindCreate,
	KindReplace,
	KindStart,
	KindStop,
	KindRestart,
	KindRemove,
}

// Valid reports whether the kind is on the allow-list.
func (k Kind) Valid() bool {
	for _, allowed := range AllowedKinds {
		if k == allowed {
			return true
		}
	}
	return false
}

// Mutating reports whether the kind changes container state. Mutating
// operations are fenced by desired_generation and create an operation record.
func (k Kind) Mutating() bool {
	switch k {
	case KindCreate, KindReplace, KindStart, KindStop, KindRestart, KindRemove:
		return true
	}
	return false
}

// Permission is the server-side permission a kind requires (contract section 10).
func (k Kind) Permission() string {
	switch k {
	case KindInspect:
		return "runtime.read"
	case KindLogs, KindStats:
		return "runtime.logs"
	case KindCreate, KindReplace:
		return "runtime.deploy"
	case KindStart, KindStop, KindRestart:
		return "runtime.control"
	case KindRemove:
		return "runtime.remove"
	case KindCapabilities, KindAgentHealth:
		return ""
	}
	return ""
}

// OperationState is the lifecycle state of one operation record (section 6.1).
type OperationState string

// Operation states. Unknown is a distinct outcome and never reported as
// success.
const (
	OpAccepted   OperationState = "accepted"
	OpDispatched OperationState = "dispatched"
	OpInProgress OperationState = "in_progress"
	OpSucceeded  OperationState = "succeeded"
	OpFailed     OperationState = "failed"
	OpUnknown    OperationState = "unknown"
	OpCancelled  OperationState = "cancelled"
)

// Valid reports whether the state is defined by the contract.
func (s OperationState) Valid() bool {
	switch s {
	case OpAccepted, OpDispatched, OpInProgress, OpSucceeded, OpFailed,
		OpUnknown, OpCancelled:
		return true
	}
	return false
}

// Terminal reports whether the state is final.
func (s OperationState) Terminal() bool {
	switch s {
	case OpSucceeded, OpFailed, OpUnknown, OpCancelled:
		return true
	}
	return false
}

// Success reports whether the state is the only state that may be reported as
// success.
func (s OperationState) Success() bool { return s == OpSucceeded }

// InFlight reports whether the state still occupies the per-runtime mutation
// slot.
func (s OperationState) InFlight() bool {
	return s == OpAccepted || s == OpDispatched || s == OpInProgress
}

// Sanitized error codes exchanged over the UDS and returned by the API.
const (
	CodeStaleGeneration     = "stale-generation"
	CodeOperationNotAllowed = "operation-not-allowed"
	CodeConflict            = "conflict"
	CodeNotFound            = "not-found"
	CodeInvalidRequest      = "invalid-request"
	CodeDigestMismatch      = "digest-mismatch"
	CodeImageNotAllowed     = "image-not-allowed"
	CodeBudgetExceeded      = "budget-exceeded"
	CodePeerRejected        = "peer-rejected"
	CodeUnknownVersion      = "unknown-version"
	CodeFrameTooLarge       = "frame-too-large"
	CodeSecretStale         = "secret-stale"
	CodeUnmanagedContainer  = "unmanaged-container"
	CodeNotStopped          = "not-stopped"
	CodeOperationInFlight   = "operation-in-flight"
	CodeRevisionNotApproved = "revision-not-approved"
	CodePinMismatch         = "mapping-pin-mismatch"
	CodeUnauthorized        = "unauthorized"
	CodeInternal            = "internal-error"
	CodeTimeout             = "timeout"
	CodeUnavailable         = "unavailable"
)

// Sentinel errors shared by the store, the service and the agent.
var (
	ErrNotFound            = errors.New("runtime not found")
	ErrExists              = errors.New("runtime already exists")
	ErrStaleGeneration     = errors.New("stale runtime generation")
	ErrIdempotencyConflict = errors.New("idempotency key reused with a different request")
	ErrOperationInFlight   = errors.New("a mutating operation is already in flight for this runtime")
	ErrOperationState      = errors.New("operation state conflict")
	ErrRevisionNotApproved = errors.New("pipeline revision is not approved")
	ErrPinMismatch         = errors.New("mapping pin does not match an approved immutable revision")
	ErrImageNotAllowed     = errors.New("image reference is not on the installation allow-list")
	ErrDigestMismatch      = errors.New("image digest does not match the allow-list")
	ErrUnmanagedContainer  = errors.New("container is not managed by this Toolkit")
	ErrSecretStale         = errors.New("runtime secret plan is stale")
	ErrNotStopped          = errors.New("runtime must be stopped first")
)

// ImageReference is an immutable, digest-pinned container image reference
// (contract section 15.1). A tag without a digest is not a valid reference.
type ImageReference struct {
	// Name is the repository name without a tag, for example
	// "docker.io/library/telegraf" or "telegraf".
	Name string
	// Digest is the lowercase "sha256:<64 hex>" manifest digest.
	Digest string
}

// digestPattern matches "sha256:" followed by exactly 64 lowercase hex digits.
var digestPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// Repository name shape: lowercase path segments, optionally preceded by a
// registry host and port. No tag, no scheme and no shell metacharacters.
var (
	segmentPattern = regexp.MustCompile(`^[a-z0-9]+([._-][a-z0-9]+)*$`)
	hostPattern    = regexp.MustCompile(`^[a-z0-9]+([.-][a-z0-9]+)*$`)
	portPattern    = regexp.MustCompile(`^[0-9]{1,5}$`)
)

// validRepositoryName accepts "name", "namespace/name" or
// "registry.example:5000/namespace/name". A colon is only allowed in the
// registry host segment, so a tag can never pass as part of the name.
func validRepositoryName(name string) bool {
	segments := strings.Split(name, "/")
	for i, segment := range segments {
		if i == 0 {
			if host, port, ok := strings.Cut(segment, ":"); ok {
				if !hostPattern.MatchString(host) || !portPattern.MatchString(port) {
					return false
				}
				continue
			}
		}
		if !segmentPattern.MatchString(segment) {
			return false
		}
	}
	return true
}

// ParseImageReference parses a "name@sha256:<digest>" reference. A floating or
// ordinary tag, a missing digest or a malformed digest is refused.
func ParseImageReference(raw string) (ImageReference, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ImageReference{}, errors.New("image reference is required")
	}
	at := strings.LastIndex(trimmed, "@")
	if at <= 0 || at == len(trimmed)-1 {
		return ImageReference{}, fmt.Errorf("image reference %q must be pinned as name@sha256:<digest>", trimmed)
	}
	name := trimmed[:at]
	digest := trimmed[at+1:]
	if strings.Contains(name, ":") && !strings.Contains(name, "/") {
		return ImageReference{}, fmt.Errorf("image reference %q carries a tag; only a digest pin is accepted", trimmed)
	}
	if !validRepositoryName(name) {
		return ImageReference{}, fmt.Errorf("image reference name %q is not a valid repository name (a tag is not accepted)", name)
	}
	if !digestPattern.MatchString(digest) {
		return ImageReference{}, fmt.Errorf("image digest %q must be sha256 followed by 64 lowercase hex digits", digest)
	}
	return ImageReference{Name: name, Digest: digest}, nil
}

// String renders the canonical reference.
func (r ImageReference) String() string {
	if r.Name == "" || r.Digest == "" {
		return ""
	}
	return r.Name + "@" + r.Digest
}

// Valid reports whether the reference is complete and well-formed.
func (r ImageReference) Valid() bool {
	_, err := ParseImageReference(r.String())
	return err == nil
}

// ResourceBudget is the enforced resource envelope of one runtime (section 9).
type ResourceBudget struct {
	NanoCPUs               int64 `json:"nano_cpus"`
	MemoryBytes            int64 `json:"memory_bytes"`
	MemoryReservationBytes int64 `json:"memory_reservation_bytes"`
	PidsLimit              int64 `json:"pids_limit"`
	OpenFilesLimit         int64 `json:"open_files_limit"`
}

// Minimum and maximum accepted budgets. The floors keep a runtime from being
// admitted with a budget too small for Telegraf to start; the ceilings keep a
// single runtime from consuming the whole host.
const (
	MinNanoCPUs       = int64(100_000_000)    // 0.1 CPU
	MaxNanoCPUs       = int64(16_000_000_000) // 16 CPUs
	MinMemoryBytes    = int64(16 << 20)       // 16 MiB
	MaxMemoryBytes    = int64(64 << 30)       // 64 GiB
	MinPidsLimit      = int64(16)             // 16 processes
	MaxPidsLimit      = int64(4096)           // 4096 processes
	MinOpenFilesLimit = int64(64)             // 64 open files
	MaxOpenFilesLimit = int64(65536)          // 65536 open files
)

// Validate checks the budget is complete, positive and inside the accepted
// envelope. An over-budget request is refused rather than overcommitted.
func (b ResourceBudget) Validate() error {
	if b.NanoCPUs < MinNanoCPUs || b.NanoCPUs > MaxNanoCPUs {
		return fmt.Errorf("cpu budget %d is outside %d..%d", b.NanoCPUs, MinNanoCPUs, MaxNanoCPUs)
	}
	if b.MemoryBytes < MinMemoryBytes || b.MemoryBytes > MaxMemoryBytes {
		return fmt.Errorf("memory budget %d is outside %d..%d", b.MemoryBytes, MinMemoryBytes, MaxMemoryBytes)
	}
	if b.MemoryReservationBytes < 0 || b.MemoryReservationBytes > b.MemoryBytes {
		return fmt.Errorf("memory reservation %d must be between 0 and the memory limit %d", b.MemoryReservationBytes, b.MemoryBytes)
	}
	if b.PidsLimit < MinPidsLimit || b.PidsLimit > MaxPidsLimit {
		return fmt.Errorf("pid limit %d is outside %d..%d", b.PidsLimit, MinPidsLimit, MaxPidsLimit)
	}
	if b.OpenFilesLimit < MinOpenFilesLimit || b.OpenFilesLimit > MaxOpenFilesLimit {
		return fmt.Errorf("open-file limit %d is outside %d..%d", b.OpenFilesLimit, MinOpenFilesLimit, MaxOpenFilesLimit)
	}
	return nil
}

// RestartPolicy is the bounded container restart policy (section 9).
type RestartPolicy struct {
	// Policy is one of "no", "on-failure" or "unless-stopped". "always" is not
	// accepted because it defeats bounded failure handling.
	Policy         string `json:"policy"`
	MaxRetries     int    `json:"max_retries"`
	BackoffSeconds int    `json:"backoff_seconds"`
}

// Validate checks the restart policy.
func (p RestartPolicy) Validate() error {
	switch p.Policy {
	case "no":
		if p.MaxRetries != 0 {
			return errors.New("restart policy \"no\" does not accept retries")
		}
	case "on-failure":
		if p.MaxRetries < 1 || p.MaxRetries > 10 {
			return fmt.Errorf("restart max retries %d is outside 1..10", p.MaxRetries)
		}
	case "unless-stopped":
		if p.MaxRetries != 0 {
			return errors.New("restart policy \"unless-stopped\" does not accept retries")
		}
	default:
		return fmt.Errorf("restart policy %q is not accepted (use no, on-failure or unless-stopped)", p.Policy)
	}
	if p.BackoffSeconds < 0 || p.BackoffSeconds > 300 {
		return fmt.Errorf("restart backoff %d is outside 0..300 seconds", p.BackoffSeconds)
	}
	return nil
}

// LogBudget bounds a runtime's local log volume (section 8).
type LogBudget struct {
	// Driver is the bounded local log driver. Only "local" and "json-file" are
	// accepted; remote log drivers are outside the contract.
	Driver string `json:"driver"`
	// MaxBytes is the per-file rotation size.
	MaxBytes int64 `json:"max_bytes"`
	// MaxFiles is the number of rotated files retained.
	MaxFiles int `json:"max_files"`
}

// Log budget limits.
const (
	MinLogMaxBytes = int64(64 << 10)  // 64 KiB
	MaxLogMaxBytes = int64(256 << 20) // 256 MiB
	MaxLogMaxFiles = 10               // 10 rotated files
)

// Validate checks the log budget is bounded and local.
func (b LogBudget) Validate() error {
	switch b.Driver {
	case "local", "json-file":
	default:
		return fmt.Errorf("log driver %q is not a bounded local driver", b.Driver)
	}
	if b.MaxBytes < MinLogMaxBytes || b.MaxBytes > MaxLogMaxBytes {
		return fmt.Errorf("log max bytes %d is outside %d..%d", b.MaxBytes, MinLogMaxBytes, MaxLogMaxBytes)
	}
	if b.MaxFiles < 1 || b.MaxFiles > MaxLogMaxFiles {
		return fmt.Errorf("log max files %d is outside 1..%d", b.MaxFiles, MaxLogMaxFiles)
	}
	return nil
}

// Mapping pin kinds recorded for every deployment (section 4.3).
const (
	PinMappingProfile  = "mapping_profile"
	PinCanonicalSchema = "canonical_schema"
)

// MappingPin is one immutable revision a deployment resolved. Only identities
// and content hashes are recorded; no revision content is copied here.
type MappingPin struct {
	Kind        string `json:"kind"`
	LogicalKey  string `json:"logical_key"`
	Revision    int    `json:"revision"`
	ContentHash string `json:"content_hash"`
}

// Validate checks the pin identity.
func (p MappingPin) Validate() error {
	if p.Kind != PinMappingProfile && p.Kind != PinCanonicalSchema {
		return fmt.Errorf("mapping pin kind %q is not recognised", p.Kind)
	}
	if strings.TrimSpace(p.LogicalKey) == "" {
		return errors.New("mapping pin logical key is required")
	}
	if p.Revision < 1 {
		return fmt.Errorf("mapping pin revision %d must be positive", p.Revision)
	}
	if !digestPattern.MatchString(p.ContentHash) {
		return fmt.Errorf("mapping pin content hash %q must be sha256 followed by 64 lowercase hex digits", p.ContentHash)
	}
	return nil
}

// SecretPlan names the credential references a runtime resolves at deploy
// time. It carries references only; a secret value never appears here
// (section 14).
type SecretPlan struct {
	// References are credential reference identities, not values.
	References []string `json:"references"`
}

// Validate checks that a plan carries only non-empty references.
func (p SecretPlan) Validate() error {
	for _, ref := range p.References {
		if strings.TrimSpace(ref) == "" {
			return errors.New("secret plan contains an empty credential reference")
		}
		if strings.Contains(ref, "@{toolkit:") {
			return errors.New("secret plan must name credential references, not rendered references")
		}
	}
	return nil
}

// DesiredState is the declarative state the API owns (section 5).
type DesiredState struct {
	RuntimeID     string
	AgentID       string
	Generation    int
	RevisionID    string
	RevisionHash  string
	ConfigDigest  string
	Image         ImageReference
	Budget        ResourceBudget
	RestartPolicy RestartPolicy
	LogBudget     LogBudget
	SecretPlan    SecretPlan
	Pins          []MappingPin
	CreatedBy     string
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// Validate checks the desired state is complete and internally consistent.
func (d DesiredState) Validate() error {
	if strings.TrimSpace(d.RuntimeID) == "" {
		return errors.New("runtime id is required")
	}
	if strings.TrimSpace(d.AgentID) == "" {
		return errors.New("agent id is required")
	}
	if d.Generation < 1 {
		return fmt.Errorf("desired generation %d must be positive", d.Generation)
	}
	if strings.TrimSpace(d.RevisionID) == "" {
		return errors.New("pipeline revision id is required")
	}
	if !digestPattern.MatchString(d.RevisionHash) {
		return fmt.Errorf("revision hash %q must be sha256 followed by 64 lowercase hex digits", d.RevisionHash)
	}
	if !digestPattern.MatchString(d.ConfigDigest) {
		return fmt.Errorf("config digest %q must be sha256 followed by 64 lowercase hex digits", d.ConfigDigest)
	}
	if !d.Image.Valid() {
		return fmt.Errorf("image reference %q is not digest pinned", d.Image.String())
	}
	if err := d.Budget.Validate(); err != nil {
		return err
	}
	if err := d.RestartPolicy.Validate(); err != nil {
		return err
	}
	if err := d.LogBudget.Validate(); err != nil {
		return err
	}
	if err := d.SecretPlan.Validate(); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, pin := range d.Pins {
		if err := pin.Validate(); err != nil {
			return err
		}
		key := pin.Kind + "\x00" + pin.LogicalKey
		if seen[key] {
			return fmt.Errorf("mapping pin %s %q is duplicated", pin.Kind, pin.LogicalKey)
		}
		seen[key] = true
	}
	return nil
}

// Observation is the state the agent reports from the actual container
// (section 5). It is never inferred by the API.
type Observation struct {
	RuntimeID      string
	AgentID        string
	ContainerID    string
	ObservedAt     time.Time
	State          State
	ImageDigest    string
	ConfigDigest   string
	StartedAt      time.Time
	RestartCount   int
	Health         string
	ExitCode       int
	LastError      string
	ResourceSample ResourceSample
	LogVolumeBytes int64
	AgentSequence  int64
	// Managed reports whether the container carries this Toolkit's ownership
	// labels. An unmanaged container is never adopted or mutated.
	Managed bool
}

// ResourceSample is one on-demand stats sample (section 8).
type ResourceSample struct {
	CPUNanoSeconds  int64  `json:"cpu_nano_seconds"`
	MemoryBytes     int64  `json:"memory_bytes"`
	Pids            int64  `json:"pids"`
	NetworkRxBytes  int64  `json:"network_rx_bytes"`
	NetworkTxBytes  int64  `json:"network_tx_bytes"`
	BlockReadBytes  int64  `json:"block_read_bytes"`
	BlockWriteBytes int64  `json:"block_write_bytes"`
	SampledAt       string `json:"sampled_at"`
}

// Validate checks the observation identifies a runtime and a defined state.
func (o Observation) Validate() error {
	if strings.TrimSpace(o.RuntimeID) == "" {
		return errors.New("observation runtime id is required")
	}
	if !o.State.Valid() {
		return fmt.Errorf("observation state %q is not defined", o.State)
	}
	if o.AgentSequence < 0 {
		return errors.New("observation agent sequence must not be negative")
	}
	return nil
}

// Converged reports whether the observation proves the desired state. It
// requires a running container whose observed config digest and image digest
// match desired state and which carries this Toolkit's ownership labels. A
// container that merely exists is not converged (section 5).
func (d DesiredState) Converged(o Observation) bool {
	return o.State == StateRunning &&
		o.Managed &&
		o.ConfigDigest == d.ConfigDigest &&
		o.ImageDigest == d.Image.Digest
}

// Drifted reports whether the observation proves a difference from desired
// state that requires an operator decision. Reconciliation is report-only
// (section 5 open decision resolved to report-only by the 2026-11-30
// authorization).
func (d DesiredState) Drifted(o Observation) bool {
	if o.State != StateRunning {
		return false
	}
	if !o.Managed {
		return true
	}
	return o.ConfigDigest != d.ConfigDigest || o.ImageDigest != d.Image.Digest
}

// Operation is one requested side effect (section 6.1).
type Operation struct {
	OperationID        string
	RuntimeID          string
	Generation         int
	Kind               Kind
	IdempotencyKey     string
	RequestFingerprint string
	RequestedBy        string
	RequestedAt        time.Time
	UpdatedAt          time.Time
	State              OperationState
	AgentOperationID   string
	Attempt            int
	ResultSummary      string
	ErrorCode          string
	AuditID            string
}

// Validate checks the operation record is complete.
func (o Operation) Validate() error {
	if strings.TrimSpace(o.OperationID) == "" {
		return errors.New("operation id is required")
	}
	if strings.TrimSpace(o.RuntimeID) == "" {
		return errors.New("operation runtime id is required")
	}
	if !o.Kind.Valid() {
		return fmt.Errorf("operation kind %q is not on the allow-list", o.Kind)
	}
	if !o.State.Valid() {
		return fmt.Errorf("operation state %q is not defined", o.State)
	}
	if o.Generation < 1 {
		return fmt.Errorf("operation generation %d must be positive", o.Generation)
	}
	if strings.TrimSpace(o.RequestedBy) == "" {
		return errors.New("operation requested_by is required")
	}
	return nil
}

// ConfigDigest returns the SHA-256 digest of exact rendered configuration bytes
// in the recorded "sha256:<hex>" form.
func ConfigDigest(rendered []byte) string {
	sum := sha256.Sum256(rendered)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// ContentHash returns the "sha256:<hex>" content hash of arbitrary bytes.
func ContentHash(content []byte) string { return ConfigDigest(content) }

// referencePattern matches a Phase 4 protected secret reference.
var referencePattern = regexp.MustCompile(`@\{toolkit:[^}]*\}`)

// Sanitize removes protected secret references and control characters from a
// message that may be logged, stored in an operation record or returned to a
// caller. It is a defensive filter, not a substitute for not handling secret
// values at all.
func Sanitize(message string) string {
	cleaned := referencePattern.ReplaceAllString(message, "@{toolkit:redacted}")
	cleaned = strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\t' {
			return ' '
		}
		return r
	}, cleaned)
	if len(cleaned) > 512 {
		cleaned = cleaned[:512]
	}
	return strings.TrimSpace(cleaned)
}

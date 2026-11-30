package hostagent

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/tamzrod/telegraf_toolkit/backend/internal/runtimecontract"
)

// Target identifies one runtime and the desired generation an operation is
// fenced by (contract section 6.3).
type Target struct {
	RuntimeID  string
	Generation int
	// IdempotencyKey lets the agent recognise a duplicate delivery. A repeated
	// key with the same generation is answered from the recorded outcome rather
	// than applied twice.
	IdempotencyKey string
}

// CreateSpec is the input of a create or replace operation. It carries the
// rendered configuration bytes and the resolved secret values; both are
// sensitive and must never be logged.
type CreateSpec struct {
	Target
	Image         string
	Config        []byte
	ConfigDigest  string
	Budget        runtimecontract.ResourceBudget
	RestartPolicy runtimecontract.RestartPolicy
	LogBudget     runtimecontract.LogBudget
	SecretPlan    runtimecontract.SecretPlan
	// Secrets holds resolved values keyed by reference identity. The executor
	// writes them into the per-runtime configuration file and nowhere else.
	Secrets map[string]string
}

// Outcome is the executor's reply to an allow-listed operation.
type Outcome struct {
	OperationID string
	Observation *runtimecontract.Observation
	Logs        *LogResponse
	Stats       *StatsResponse
}

// Executor performs allow-listed operations. P5-003 defines the boundary; the
// Docker implementation arrives in P5-004 and the fake implementation below is
// used by protocol tests and by a protocol-only agent build.
type Executor interface {
	Create(ctx context.Context, spec CreateSpec) (Outcome, error)
	Replace(ctx context.Context, spec CreateSpec) (Outcome, error)
	Start(ctx context.Context, target Target) (Outcome, error)
	Stop(ctx context.Context, target Target, graceSeconds int) (Outcome, error)
	Restart(ctx context.Context, target Target) (Outcome, error)
	Remove(ctx context.Context, target Target) (Outcome, error)
	Inspect(ctx context.Context, runtimeID string) (Outcome, error)
	Logs(ctx context.Context, runtimeID string, req LogRequest) (Outcome, error)
	Stats(ctx context.Context, runtimeID string) (Outcome, error)
	Capabilities(ctx context.Context) (Capabilities, error)
}

// ErrExecutorUnavailable is returned by an executor that is not configured for
// the requested operation. It is a refusal, never a silent success.
var ErrExecutorUnavailable = errors.New("executor is not configured for this operation")

// UnavailableExecutor refuses every operation. An agent started with it can
// authenticate peers and enforce the allow-list but cannot change a container.
type UnavailableExecutor struct {
	Reason string
}

func (e UnavailableExecutor) refuse() error {
	reason := e.Reason
	if reason == "" {
		reason = "this agent build has no container executor"
	}
	return NewError(runtimecontract.CodeUnavailable, reason)
}

// Create refuses the operation.
func (e UnavailableExecutor) Create(context.Context, CreateSpec) (Outcome, error) {
	return Outcome{}, e.refuse()
}

// Replace refuses the operation.
func (e UnavailableExecutor) Replace(context.Context, CreateSpec) (Outcome, error) {
	return Outcome{}, e.refuse()
}

// Start refuses the operation.
func (e UnavailableExecutor) Start(context.Context, Target) (Outcome, error) {
	return Outcome{}, e.refuse()
}

// Stop refuses the operation.
func (e UnavailableExecutor) Stop(context.Context, Target, int) (Outcome, error) {
	return Outcome{}, e.refuse()
}

// Restart refuses the operation.
func (e UnavailableExecutor) Restart(context.Context, Target) (Outcome, error) {
	return Outcome{}, e.refuse()
}

// Remove refuses the operation.
func (e UnavailableExecutor) Remove(context.Context, Target) (Outcome, error) {
	return Outcome{}, e.refuse()
}

// Inspect refuses the operation.
func (e UnavailableExecutor) Inspect(context.Context, string) (Outcome, error) {
	return Outcome{}, e.refuse()
}

// Logs refuses the operation.
func (e UnavailableExecutor) Logs(context.Context, string, LogRequest) (Outcome, error) {
	return Outcome{}, e.refuse()
}

// Stats refuses the operation.
func (e UnavailableExecutor) Stats(context.Context, string) (Outcome, error) {
	return Outcome{}, e.refuse()
}

// Capabilities reports an empty operation set.
func (e UnavailableExecutor) Capabilities(context.Context) (Capabilities, error) {
	return Capabilities{Protocol: ProtocolVersion, Executor: "unavailable"}, nil
}

// FakeCall is one recorded executor call.
type FakeCall struct {
	Operation string
	Target    Target
	Spec      *CreateSpec
	Logs      *LogRequest
	Grace     int
}

// FakeExecutor is a recording executor used by protocol tests and by a
// protocol-only agent build. It never touches a container and never claims a
// real side effect: it is always reported as a fake in Capabilities.
type FakeExecutor struct {
	mu sync.Mutex
	// Calls records every call in order.
	Calls []FakeCall
	// Fail, when set, is returned by the next call.
	Fail error
	// Observations overrides the observation returned by a mutation.
	Observations map[string]runtimecontract.Observation
	// LogLines is returned by a log read.
	LogLines []string
	// TruncateLogs marks a log response truncated.
	TruncateLogs bool
	// StatsSample overrides the stats sample.
	StatsSample *StatsResponse
	sequence    int64
}

// RecordedCalls returns a copy of the recorded calls.
func (f *FakeExecutor) RecordedCalls() []FakeCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]FakeCall, len(f.Calls))
	copy(out, f.Calls)
	return out
}

func (f *FakeExecutor) record(call FakeCall) (Outcome, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, call)
	if f.Fail != nil {
		return Outcome{}, f.Fail
	}
	f.sequence++
	outcome := Outcome{OperationID: "fake-op-" + call.Target.RuntimeID + "-" + string(rune('0'+f.sequence%10))}
	if observation, ok := f.Observations[call.Target.RuntimeID]; ok {
		copied := observation
		copied.AgentSequence = f.sequence
		outcome.Observation = &copied
	}
	return outcome, nil
}

// Create records a create call.
func (f *FakeExecutor) Create(_ context.Context, spec CreateSpec) (Outcome, error) {
	copied := spec
	return f.record(FakeCall{Operation: "runtime.create", Target: spec.Target, Spec: &copied})
}

// Replace records a replace call.
func (f *FakeExecutor) Replace(_ context.Context, spec CreateSpec) (Outcome, error) {
	copied := spec
	return f.record(FakeCall{Operation: "runtime.replace", Target: spec.Target, Spec: &copied})
}

// Start records a start call.
func (f *FakeExecutor) Start(_ context.Context, target Target) (Outcome, error) {
	return f.record(FakeCall{Operation: "runtime.start", Target: target})
}

// Stop records a stop call.
func (f *FakeExecutor) Stop(_ context.Context, target Target, grace int) (Outcome, error) {
	return f.record(FakeCall{Operation: "runtime.stop", Target: target, Grace: grace})
}

// Restart records a restart call.
func (f *FakeExecutor) Restart(_ context.Context, target Target) (Outcome, error) {
	return f.record(FakeCall{Operation: "runtime.restart", Target: target})
}

// Remove records a remove call.
func (f *FakeExecutor) Remove(_ context.Context, target Target) (Outcome, error) {
	return f.record(FakeCall{Operation: "runtime.remove", Target: target})
}

// Inspect records an inspect call.
func (f *FakeExecutor) Inspect(_ context.Context, runtimeID string) (Outcome, error) {
	return f.record(FakeCall{Operation: "runtime.inspect", Target: Target{RuntimeID: runtimeID}})
}

// Logs records a log read.
func (f *FakeExecutor) Logs(_ context.Context, runtimeID string, req LogRequest) (Outcome, error) {
	copied := req
	outcome, err := f.record(FakeCall{Operation: "runtime.logs", Target: Target{RuntimeID: runtimeID}, Logs: &copied})
	if err != nil {
		return outcome, err
	}
	outcome.Logs = &LogResponse{Lines: append([]string(nil), f.LogLines...), Truncated: f.TruncateLogs}
	return outcome, nil
}

// Stats records a stats read.
func (f *FakeExecutor) Stats(_ context.Context, runtimeID string) (Outcome, error) {
	outcome, err := f.record(FakeCall{Operation: "runtime.stats", Target: Target{RuntimeID: runtimeID}})
	if err != nil {
		return outcome, err
	}
	outcome.Stats = f.StatsSample
	return outcome, nil
}

// Capabilities reports the fake executor.
func (f *FakeExecutor) Capabilities(context.Context) (Capabilities, error) {
	return Capabilities{
		AgentID:    "fake-agent",
		Protocol:   ProtocolVersion,
		Operations: allowedOperationNames(),
		Executor:   "fake",
	}, nil
}

// allowedOperationNames returns the allow-list as strings.
func allowedOperationNames() []string {
	out := make([]string, 0, len(runtimecontract.AllowedKinds))
	for _, kind := range runtimecontract.AllowedKinds {
		out = append(out, string(kind))
	}
	return out
}

// nowFunc is replaced in tests that need a deterministic timestamp.
var nowFunc = func() time.Time { return time.Now().UTC() }

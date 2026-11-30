// Package hostagent implements the restricted host agent of
// docs/contracts/runtime.md sections 11-13: a filesystem Unix domain socket,
// SO_PEERCRED peer authentication, bounded versioned JSON frames, the
// operation allow-list and the executor boundary that P5-004 fills with the
// Docker implementation.
//
// The package deliberately contains no Docker client and no TCP listener. An
// agent built from this package alone cannot mutate a container; it can only
// authenticate a peer, enforce the allow-list and dispatch an allow-listed
// operation to its configured Executor.
package hostagent

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/tamzrod/telegraf_toolkit/backend/internal/runtimecontract"
)

// ProtocolVersion is the frame protocol version this build speaks. A peer that
// declares any other version is refused with CodeUnknownVersion.
const ProtocolVersion = "1"

// Frame and payload bounds. A length prefix above MaxRequestBytes is refused
// before the body is read, so a hostile peer cannot make the agent allocate
// unbounded memory.
const (
	// MaxRequestBytes bounds one request frame, including the rendered
	// configuration of a create or replace.
	MaxRequestBytes = int64(2 << 20)
	// MaxResponseBytes bounds one response frame, including a bounded log tail.
	MaxResponseBytes = int64(4 << 20)
	// MaxLogTailLines bounds a log request.
	MaxLogTailLines = 2000
	// MaxFollowSeconds bounds a follow stream in time.
	MaxFollowSeconds = 60
	// DefaultFollowSeconds is the follow bound when the caller asks for none.
	DefaultFollowSeconds = 10
	// DefaultCapacityFraction is the share of host memory the agent commits to
	// runtimes when the installation does not choose one.
	DefaultCapacityFraction = 0.9
)

// Error is a sanitized protocol error. Message never contains a rendered
// configuration or a secret value; the caller stores only Code.
type Error struct {
	Code    string
	Message string
}

// Error implements the error interface.
func (e *Error) Error() string {
	if e.Message == "" {
		return e.Code
	}
	return e.Code + ": " + e.Message
}

// NewError builds a sanitized protocol error.
func NewError(code, message string) *Error {
	return &Error{Code: code, Message: runtimecontract.Sanitize(message)}
}

// Request is one decoded request frame.
type Request struct {
	Version    string `json:"version"`
	RequestID  string `json:"request_id"`
	Operation  string `json:"operation"`
	RuntimeID  string `json:"runtime_id,omitempty"`
	Generation int    `json:"generation,omitempty"`

	// Create and replace payload.
	Image         string                          `json:"image,omitempty"`
	Config        []byte                          `json:"config,omitempty"`
	ConfigDigest  string                          `json:"config_digest,omitempty"`
	Budget        *runtimecontract.ResourceBudget `json:"budget,omitempty"`
	RestartPolicy *runtimecontract.RestartPolicy  `json:"restart_policy,omitempty"`
	LogBudget     *runtimecontract.LogBudget      `json:"log_budget,omitempty"`
	SecretPlan    *runtimecontract.SecretPlan     `json:"secret_plan,omitempty"`
	// Secrets holds resolved secret values keyed by reference identity. It is
	// populated only by the API after runtime.secret.bind authorization and is
	// never echoed in a response, an audit row or a log line.
	Secrets map[string]string `json:"secrets,omitempty"`

	// Control payload.
	GracePeriodSeconds int         `json:"grace_period_seconds,omitempty"`
	LogRequest         *LogRequest `json:"log_request,omitempty"`
}

// Response is one encoded response frame.
type Response struct {
	Version     string `json:"version"`
	RequestID   string `json:"request_id"`
	OK          bool   `json:"ok"`
	ErrorCode   string `json:"error_code,omitempty"`
	Message     string `json:"message,omitempty"`
	OperationID string `json:"operation_id,omitempty"`

	Observation  *WireObservation `json:"observation,omitempty"`
	Logs         *LogResponse     `json:"logs,omitempty"`
	Stats        *StatsResponse   `json:"stats,omitempty"`
	Capabilities *Capabilities    `json:"capabilities,omitempty"`
}

// LogRequest is a bounded log tail request (contract section 8).
type LogRequest struct {
	// TailLines is the maximum number of lines to return.
	TailLines int `json:"tail_lines"`
	// MaxBytes is the maximum number of bytes to return.
	MaxBytes int64 `json:"max_bytes"`
	// SinceUnix bounds the tail to lines written after this instant. Zero means
	// the tail alone bounds the response.
	SinceUnix int64 `json:"since_unix"`
	// Follow requests a bounded follow stream.
	Follow bool `json:"follow"`
	// FollowSeconds bounds a follow stream.
	FollowSeconds int `json:"follow_seconds"`
}

// LogResponse is a bounded log tail. Truncated is set when the cap stopped the
// response; the agent never silently cuts.
type LogResponse struct {
	Lines     []string `json:"lines"`
	Bytes     int64    `json:"bytes"`
	Truncated bool     `json:"truncated"`
	Redacted  int      `json:"redacted"`
}

// StatsResponse is one on-demand stats sample (contract section 8). A stale
// sample is labelled, never presented as current.
type StatsResponse struct {
	RuntimeID string                         `json:"runtime_id"`
	Sample    runtimecontract.ResourceSample `json:"sample"`
	SampledAt time.Time                      `json:"sampled_at"`
	Stale     bool                           `json:"stale"`
}

// Capabilities describes the agent's build to the API.
type Capabilities struct {
	AgentID        string   `json:"agent_id"`
	Protocol       string   `json:"protocol"`
	Operations     []string `json:"operations"`
	ImageAllowList []string `json:"image_allow_list"`
	Executor       string   `json:"executor"`
}

// WireObservation is the versioned wire form of an observation.
type WireObservation struct {
	RuntimeID      string                         `json:"runtime_id"`
	AgentID        string                         `json:"agent_id"`
	ContainerID    string                         `json:"container_id"`
	ObservedAt     time.Time                      `json:"observed_at"`
	State          string                         `json:"state"`
	ImageDigest    string                         `json:"image_digest"`
	ConfigDigest   string                         `json:"config_digest"`
	StartedAt      time.Time                      `json:"started_at"`
	RestartCount   int                            `json:"restart_count"`
	Health         string                         `json:"health"`
	ExitCode       int                            `json:"exit_code"`
	LastError      string                         `json:"last_error,omitempty"`
	ResourceSample runtimecontract.ResourceSample `json:"resource_sample"`
	LogVolumeBytes int64                          `json:"log_volume_bytes"`
	AgentSequence  int64                          `json:"agent_sequence"`
	Managed        bool                           `json:"managed"`
}

// ToContract converts the wire observation into the domain type.
func (w WireObservation) ToContract() runtimecontract.Observation {
	return runtimecontract.Observation{
		RuntimeID:      w.RuntimeID,
		AgentID:        w.AgentID,
		ContainerID:    w.ContainerID,
		ObservedAt:     w.ObservedAt,
		State:          runtimecontract.State(w.State),
		ImageDigest:    w.ImageDigest,
		ConfigDigest:   w.ConfigDigest,
		StartedAt:      w.StartedAt,
		RestartCount:   w.RestartCount,
		Health:         w.Health,
		ExitCode:       w.ExitCode,
		LastError:      runtimecontract.Sanitize(w.LastError),
		ResourceSample: w.ResourceSample,
		LogVolumeBytes: w.LogVolumeBytes,
		AgentSequence:  w.AgentSequence,
		Managed:        w.Managed,
	}
}

// WireObservationFrom converts a domain observation into the wire form.
func WireObservationFrom(o runtimecontract.Observation) *WireObservation {
	return &WireObservation{
		RuntimeID:      o.RuntimeID,
		AgentID:        o.AgentID,
		ContainerID:    o.ContainerID,
		ObservedAt:     o.ObservedAt,
		State:          string(o.State),
		ImageDigest:    o.ImageDigest,
		ConfigDigest:   o.ConfigDigest,
		StartedAt:      o.StartedAt,
		RestartCount:   o.RestartCount,
		Health:         o.Health,
		ExitCode:       o.ExitCode,
		LastError:      runtimecontract.Sanitize(o.LastError),
		ResourceSample: o.ResourceSample,
		LogVolumeBytes: o.LogVolumeBytes,
		AgentSequence:  o.AgentSequence,
		Managed:        o.Managed,
	}
}

// Validate checks the frame envelope before dispatch. It is the only place a
// request's declared version and operation name are trusted.
func (r Request) Validate() error {
	if r.Version != ProtocolVersion {
		return NewError(runtimecontract.CodeUnknownVersion, fmt.Sprintf("protocol version %q is not supported", r.Version))
	}
	if r.RequestID == "" {
		return NewError(runtimecontract.CodeInvalidRequest, "request_id is required")
	}
	kind := runtimecontract.Kind(r.Operation)
	if !kind.Valid() {
		return NewError(runtimecontract.CodeOperationNotAllowed, fmt.Sprintf("operation %q is not on the allow-list", r.Operation))
	}
	if kind.Mutating() && r.Generation < 1 {
		return NewError(runtimecontract.CodeInvalidRequest, "a mutating operation requires a positive desired generation")
	}
	if kind != runtimecontract.KindCapabilities && kind != runtimecontract.KindAgentHealth && r.RuntimeID == "" {
		return NewError(runtimecontract.CodeInvalidRequest, "runtime_id is required")
	}
	return nil
}

// readFrame reads one length-prefixed frame, refusing an oversized or empty
// frame without reading its body.
func readFrame(r io.Reader, max int64) ([]byte, error) {
	var header [4]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return nil, err
	}
	size := int64(binary.BigEndian.Uint32(header[:]))
	if size <= 0 {
		return nil, NewError(runtimecontract.CodeInvalidRequest, "empty frame")
	}
	if size > max {
		return nil, NewError(runtimecontract.CodeFrameTooLarge, fmt.Sprintf("frame of %d bytes exceeds the %d byte limit", size, max))
	}
	body := make([]byte, size)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, err
	}
	return body, nil
}

// writeFrame writes one length-prefixed frame.
func writeFrame(w io.Writer, body []byte, max int64) error {
	if int64(len(body)) > max {
		return NewError(runtimecontract.CodeFrameTooLarge, "response exceeds the frame limit")
	}
	var header [4]byte
	binary.BigEndian.PutUint32(header[:], uint32(len(body)))
	if _, err := w.Write(header[:]); err != nil {
		return err
	}
	_, err := w.Write(body)
	return err
}

// errPeerRejected is returned when the connecting process is not the approved
// API account.
var errPeerRejected = errors.New("peer credentials are not approved")

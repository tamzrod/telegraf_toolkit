package hostagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/tamzrod/telegraf_toolkit/backend/internal/runtimecontract"
)

// Audit outcomes recorded by the agent.
const (
	AuditAllowed   = "allowed"
	AuditDenied    = "denied"
	AuditSucceeded = "succeeded"
	AuditFailed    = "failed"
)

// AuditEvent is one agent-side audit record. It never contains a configuration
// byte, a secret value or a peer-supplied identity string.
type AuditEvent struct {
	At         time.Time
	PeerUID    int
	PeerGID    int
	RequestID  string
	Operation  string
	RuntimeID  string
	Generation int
	Outcome    string
	ErrorCode  string
}

// Auditor records agent audit events.
type Auditor interface {
	Record(event AuditEvent) error
}

// NopAuditor discards audit events. It is used only where an operator has
// deliberately disabled agent auditing; the agent build enables FileAuditor by
// default.
type NopAuditor struct{}

// Record discards the event.
func (NopAuditor) Record(AuditEvent) error { return nil }

// Config configures an agent server.
type Config struct {
	// AgentID identifies this agent in desired state and observations.
	AgentID string
	// Network is the listener kind. Only "unix" is accepted; an empty value
	// defaults to "unix". Any other value is refused at construction so a TCP
	// listener can never be started by accident (contract section 11).
	Network string
	// SocketPath is the fixed installation socket path.
	SocketPath string
	// SocketDirMode is the socket directory mode. Default 0750.
	SocketDirMode os.FileMode
	// SocketMode is the socket mode. Default 0660 and never relaxed.
	SocketMode os.FileMode
	// SocketGID is the dedicated group that owns the socket. A negative value
	// leaves the group unchanged.
	SocketGID int
	// AllowedUID and AllowedGID are the approved API service account and group
	// verified through SO_PEERCRED. Both must be set explicitly.
	AllowedUID int
	AllowedGID int
	// ReadTimeout and WriteTimeout bound one request and one response.
	ReadTimeout  time.Duration
	WriteTimeout time.Duration
	// MaxRequestBytes and MaxResponseBytes bound one frame.
	MaxRequestBytes  int64
	MaxResponseBytes int64
	// MaxConcurrent bounds concurrently served connections.
	MaxConcurrent int
	// Executor performs allow-listed operations.
	Executor Executor
	// Auditor records agent audit events. Defaults to NopAuditor.
	Auditor Auditor
	// Logger receives operational messages. Defaults to the standard logger.
	Logger *log.Logger
}

// DefaultConfig returns a configuration with the contract defaults applied.
func DefaultConfig(agentID, socketPath string, allowedUID, allowedGID int) Config {
	return Config{
		AgentID:          agentID,
		Network:          "unix",
		SocketPath:       socketPath,
		SocketDirMode:    0o750,
		SocketMode:       0o660,
		SocketGID:        -1,
		AllowedUID:       allowedUID,
		AllowedGID:       allowedGID,
		ReadTimeout:      10 * time.Second,
		WriteTimeout:     10 * time.Second,
		MaxRequestBytes:  MaxRequestBytes,
		MaxResponseBytes: MaxResponseBytes,
		MaxConcurrent:    16,
		Auditor:          NopAuditor{},
		Logger:           log.New(os.Stderr, "hostagent: ", log.LstdFlags),
	}
}

// Server is the restricted host agent listener.
type Server struct {
	cfg     Config
	auditor Auditor
	logger  *log.Logger

	mu       sync.Mutex
	listener *net.UnixListener
	closed   bool
	wg       sync.WaitGroup
	sem      chan struct{}
	// socketInode identifies the socket file this server created, so shutdown
	// never removes a socket owned by another process.
	socketInode uint64
}

// NewServer validates the configuration and returns a server that is not yet
// listening.
func NewServer(cfg Config) (*Server, error) {
	if strings.TrimSpace(cfg.AgentID) == "" {
		return nil, errors.New("agent id is required")
	}
	if cfg.Network == "" {
		cfg.Network = "unix"
	}
	if cfg.Network != "unix" {
		// Contract section 11: no TCP listener, no abstract namespace.
		return nil, fmt.Errorf("agent refuses network %q: only a filesystem Unix domain socket is accepted", cfg.Network)
	}
	if cfg.SocketPath == "" {
		return nil, errors.New("socket path is required")
	}
	if !filepath.IsAbs(cfg.SocketPath) {
		return nil, fmt.Errorf("socket path %q must be absolute and fixed at installation", cfg.SocketPath)
	}
	if strings.HasPrefix(cfg.SocketPath, "@") {
		return nil, errors.New("agent refuses an abstract-namespace socket")
	}
	if cfg.AllowedUID < 0 || cfg.AllowedGID < 0 {
		return nil, errors.New("the approved API uid and gid must be configured explicitly")
	}
	if cfg.Executor == nil {
		return nil, errors.New("an executor is required (use UnavailableExecutor to refuse every operation)")
	}
	if cfg.SocketDirMode == 0 {
		cfg.SocketDirMode = 0o750
	}
	if cfg.SocketMode == 0 {
		cfg.SocketMode = 0o660
	}
	if cfg.SocketMode.Perm() != 0o660 {
		return nil, fmt.Errorf("socket mode %#o is refused: the contract requires 0660", cfg.SocketMode.Perm())
	}
	if cfg.ReadTimeout <= 0 {
		cfg.ReadTimeout = 10 * time.Second
	}
	if cfg.WriteTimeout <= 0 {
		cfg.WriteTimeout = 10 * time.Second
	}
	if cfg.MaxRequestBytes <= 0 {
		cfg.MaxRequestBytes = MaxRequestBytes
	}
	if cfg.MaxResponseBytes <= 0 {
		cfg.MaxResponseBytes = MaxResponseBytes
	}
	if cfg.MaxConcurrent <= 0 {
		cfg.MaxConcurrent = 16
	}
	if cfg.Auditor == nil {
		cfg.Auditor = NopAuditor{}
	}
	if cfg.Logger == nil {
		cfg.Logger = log.New(os.Stderr, "hostagent: ", log.LstdFlags)
	}
	return &Server{cfg: cfg, auditor: cfg.Auditor, logger: cfg.Logger, sem: make(chan struct{}, cfg.MaxConcurrent)}, nil
}

// SocketPath returns the configured socket path.
func (s *Server) SocketPath() string { return s.cfg.SocketPath }

// AgentID returns the configured agent identity.
func (s *Server) AgentID() string { return s.cfg.AgentID }

// Listen prepares the socket directory and socket, and starts listening.
//
// It refuses to replace a non-socket file, a socket owned by another user or a
// socket with an unexpected mode, so it cannot take over another process's
// endpoint (contract section 11).
func (s *Server) Listen() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listener != nil {
		return errors.New("agent is already listening")
	}
	if s.closed {
		return errors.New("agent is closed")
	}
	if err := s.prepareSocket(); err != nil {
		return err
	}
	addr := &net.UnixAddr{Name: s.cfg.SocketPath, Net: "unix"}
	listener, err := net.ListenUnix("unix", addr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", s.cfg.SocketPath, err)
	}
	// Unlink on close is disabled: Close removes the socket only when it is
	// still the file this server created.
	listener.SetUnlinkOnClose(false)
	if err := os.Chmod(s.cfg.SocketPath, s.cfg.SocketMode.Perm()); err != nil {
		_ = listener.Close()
		_ = os.Remove(s.cfg.SocketPath)
		return fmt.Errorf("set socket mode: %w", err)
	}
	if s.cfg.SocketGID >= 0 {
		if err := os.Chown(s.cfg.SocketPath, -1, s.cfg.SocketGID); err != nil {
			_ = listener.Close()
			_ = os.Remove(s.cfg.SocketPath)
			return fmt.Errorf("set socket group: %w", err)
		}
	}
	if inode, err := socketInode(s.cfg.SocketPath); err == nil {
		s.socketInode = inode
	}
	s.listener = listener
	return nil
}

// Addr returns the bound socket address, or nil when not listening.
func (s *Server) Addr() net.Addr {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listener == nil {
		return nil
	}
	return s.listener.Addr()
}

// Serve accepts connections until the context is cancelled or the server is
// closed.
func (s *Server) Serve(ctx context.Context) error {
	s.mu.Lock()
	listener := s.listener
	s.mu.Unlock()
	if listener == nil {
		return errors.New("agent is not listening")
	}

	go func() {
		<-ctx.Done()
		_ = s.Close()
	}()

	for {
		conn, err := listener.AcceptUnix()
		if err != nil {
			s.mu.Lock()
			closed := s.closed
			s.mu.Unlock()
			if closed || errors.Is(err, net.ErrClosed) {
				return nil
			}
			if ctx.Err() != nil {
				return nil
			}
			s.logger.Printf("accept failed: %v", err)
			continue
		}
		select {
		case s.sem <- struct{}{}:
		default:
			// The agent is saturated. Refuse rather than queue without bound.
			s.audit(AuditEvent{Operation: "connection", Outcome: AuditDenied, ErrorCode: runtimecontract.CodeUnavailable})
			_ = conn.Close()
			continue
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer func() { <-s.sem }()
			s.serveConn(ctx, conn)
		}()
	}
}

// Close stops the listener and removes the socket if this server still owns it.
func (s *Server) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	listener := s.listener
	s.listener = nil
	s.mu.Unlock()

	if listener != nil {
		_ = listener.Close()
	}
	if s.cfg.SocketPath != "" {
		if inode, err := socketInode(s.cfg.SocketPath); err == nil && inode == s.socketInode {
			_ = os.Remove(s.cfg.SocketPath)
		}
	}
	s.wg.Wait()
	return nil
}

// prepareSocket creates the directory, and refuses to reuse a socket it does
// not own or whose mode is not the contract mode.
func (s *Server) prepareSocket() error {
	dir := filepath.Dir(s.cfg.SocketPath)
	if err := os.MkdirAll(dir, s.cfg.SocketDirMode); err != nil {
		return fmt.Errorf("create socket directory: %w", err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("stat socket directory: %w", err)
	}
	if info.Mode().Perm()&0o007 != 0 {
		// The contract fixes the directory mode. A pre-existing directory with a
		// looser mode is tightened when this account owns it, and refused
		// otherwise, so the socket is never exposed through a world-accessible
		// directory.
		if err := os.Chmod(dir, s.cfg.SocketDirMode); err != nil {
			return fmt.Errorf("socket directory %s mode %#o is world-accessible and cannot be tightened: %w", dir, info.Mode().Perm(), err)
		}
		info, err = os.Stat(dir)
		if err != nil {
			return fmt.Errorf("stat socket directory: %w", err)
		}
		if info.Mode().Perm()&0o007 != 0 {
			return fmt.Errorf("socket directory %s mode %#o is world-accessible; require at most 0750", dir, info.Mode().Perm())
		}
	}

	existing, err := os.Lstat(s.cfg.SocketPath)
	switch {
	case err == nil:
		if existing.Mode()&os.ModeSocket == 0 {
			return fmt.Errorf("refusing to replace non-socket file at %s", s.cfg.SocketPath)
		}
		stat, ok := existing.Sys().(*syscall.Stat_t)
		if !ok {
			return fmt.Errorf("cannot verify ownership of existing socket %s", s.cfg.SocketPath)
		}
		if int(stat.Uid) != os.Geteuid() {
			return fmt.Errorf("existing socket %s is owned by uid %d, not this agent (uid %d)", s.cfg.SocketPath, stat.Uid, os.Geteuid())
		}
		if mode := existing.Mode().Perm(); mode != s.cfg.SocketMode.Perm() {
			return fmt.Errorf("existing socket %s mode %#o is not %#o", s.cfg.SocketPath, mode, s.cfg.SocketMode.Perm())
		}
		if err := os.Remove(s.cfg.SocketPath); err != nil {
			return fmt.Errorf("remove stale socket: %w", err)
		}
	case !os.IsNotExist(err):
		return fmt.Errorf("stat socket path: %w", err)
	}
	return nil
}

func socketInode(path string) (uint64, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return 0, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, errors.New("unsupported stat type")
	}
	return stat.Ino, nil
}

// serveConn authenticates the peer and serves one request.
func (s *Server) serveConn(ctx context.Context, conn *net.UnixConn) {
	defer func() { _ = conn.Close() }()

	uid, gid, err := peerCredentials(conn)
	if err != nil {
		s.logger.Printf("peer credential lookup failed: %v", err)
		s.audit(AuditEvent{Operation: "connection", Outcome: AuditFailed, ErrorCode: runtimecontract.CodePeerRejected})
		return
	}
	if uid != s.cfg.AllowedUID || gid != s.cfg.AllowedGID {
		// Contract section 11: a mismatch is refused and audited. The refusal is
		// sanitized and carries no configuration data.
		s.audit(AuditEvent{
			PeerUID: uid, PeerGID: gid, Operation: "connection",
			Outcome: AuditDenied, ErrorCode: runtimecontract.CodePeerRejected,
		})
		s.writeResponse(conn, Response{
			Version: ProtocolVersion, OK: false,
			ErrorCode: runtimecontract.CodePeerRejected,
			Message:   "peer credentials are not approved",
		})
		return
	}

	_ = conn.SetReadDeadline(time.Now().Add(s.cfg.ReadTimeout))
	body, err := readFrame(conn, s.cfg.MaxRequestBytes)
	if err != nil {
		s.writeFrameError(conn, "", err)
		return
	}

	var req Request
	if err := json.Unmarshal(body, &req); err != nil {
		s.audit(AuditEvent{PeerUID: uid, PeerGID: gid, Operation: "unknown", Outcome: AuditDenied, ErrorCode: runtimecontract.CodeInvalidRequest})
		s.writeResponse(conn, Response{
			Version: ProtocolVersion, OK: false,
			ErrorCode: runtimecontract.CodeInvalidRequest,
			Message:   "request frame is not valid JSON",
		})
		return
	}

	response := s.dispatch(ctx, req, uid, gid)
	_ = conn.SetWriteDeadline(time.Now().Add(s.cfg.WriteTimeout))
	s.writeResponse(conn, response)
}

// dispatch validates the request, enforces the allow-list and calls the
// executor.
func (s *Server) dispatch(ctx context.Context, req Request, uid, gid int) Response {
	base := Response{Version: ProtocolVersion, RequestID: req.RequestID}

	if err := req.Validate(); err != nil {
		code := runtimecontract.CodeInvalidRequest
		var protocolErr *Error
		if errors.As(err, &protocolErr) {
			code = protocolErr.Code
		}
		s.audit(AuditEvent{
			PeerUID: uid, PeerGID: gid, RequestID: req.RequestID,
			Operation: req.Operation, RuntimeID: req.RuntimeID, Generation: req.Generation,
			Outcome: AuditDenied, ErrorCode: code,
		})
		base.ErrorCode = code
		base.Message = runtimecontract.Sanitize(err.Error())
		return base
	}

	kind := runtimecontract.Kind(req.Operation)
	event := AuditEvent{
		PeerUID: uid, PeerGID: gid, RequestID: req.RequestID,
		Operation: req.Operation, RuntimeID: req.RuntimeID, Generation: req.Generation,
	}

	switch kind {
	case runtimecontract.KindAgentHealth:
		s.audit(withOutcome(event, AuditSucceeded, ""))
		base.OK = true
		return base
	case runtimecontract.KindCapabilities:
		capabilities, err := s.cfg.Executor.Capabilities(ctx)
		if err != nil {
			return s.fail(base, event, err)
		}
		if capabilities.AgentID == "" {
			capabilities.AgentID = s.cfg.AgentID
		}
		capabilities.Protocol = ProtocolVersion
		base.OK = true
		base.Capabilities = &capabilities
		s.audit(withOutcome(event, AuditSucceeded, ""))
		return base
	}

	outcome, err := s.execute(ctx, kind, req)
	if err != nil {
		return s.fail(base, event, err)
	}
	base.OK = true
	base.OperationID = outcome.OperationID
	if outcome.Observation != nil {
		base.Observation = WireObservationFrom(*outcome.Observation)
	}
	if outcome.Logs != nil {
		base.Logs = outcome.Logs
	}
	if outcome.Stats != nil {
		base.Stats = outcome.Stats
	}
	s.audit(withOutcome(event, AuditSucceeded, ""))
	return base
}

func (s *Server) execute(ctx context.Context, kind runtimecontract.Kind, req Request) (Outcome, error) {
	target := Target{RuntimeID: req.RuntimeID, Generation: req.Generation, IdempotencyKey: req.RequestID}
	switch kind {
	case runtimecontract.KindInspect:
		return s.cfg.Executor.Inspect(ctx, req.RuntimeID)
	case runtimecontract.KindLogs:
		bounded, err := boundLogRequest(req.LogRequest)
		if err != nil {
			return Outcome{}, err
		}
		return s.cfg.Executor.Logs(ctx, req.RuntimeID, bounded)
	case runtimecontract.KindStats:
		return s.cfg.Executor.Stats(ctx, req.RuntimeID)
	case runtimecontract.KindCreate, runtimecontract.KindReplace:
		spec, err := createSpec(req, target)
		if err != nil {
			return Outcome{}, err
		}
		if kind == runtimecontract.KindCreate {
			return s.cfg.Executor.Create(ctx, spec)
		}
		return s.cfg.Executor.Replace(ctx, spec)
	case runtimecontract.KindStart:
		return s.cfg.Executor.Start(ctx, target)
	case runtimecontract.KindStop:
		grace := req.GracePeriodSeconds
		if grace < 0 || grace > 120 {
			return Outcome{}, NewError(runtimecontract.CodeInvalidRequest, "grace period must be between 0 and 120 seconds")
		}
		return s.cfg.Executor.Stop(ctx, target, grace)
	case runtimecontract.KindRestart:
		return s.cfg.Executor.Restart(ctx, target)
	case runtimecontract.KindRemove:
		return s.cfg.Executor.Remove(ctx, target)
	}
	return Outcome{}, NewError(runtimecontract.CodeOperationNotAllowed, "operation is not on the allow-list")
}

// createSpec validates a create or replace payload. The agent never compiles
// configuration: it verifies the delivered bytes against the declared digest
// and passes them on (contract section 4.2).
func createSpec(req Request, target Target) (CreateSpec, error) {
	if len(req.Config) == 0 {
		return CreateSpec{}, NewError(runtimecontract.CodeInvalidRequest, "rendered configuration bytes are required")
	}
	if req.ConfigDigest == "" {
		return CreateSpec{}, NewError(runtimecontract.CodeInvalidRequest, "config_digest is required")
	}
	if actual := runtimecontract.ConfigDigest(req.Config); actual != req.ConfigDigest {
		return CreateSpec{}, NewError(runtimecontract.CodeDigestMismatch, "delivered configuration does not match config_digest")
	}
	image, err := runtimecontract.ParseImageReference(req.Image)
	if err != nil {
		return CreateSpec{}, NewError(runtimecontract.CodeImageNotAllowed, err.Error())
	}
	if req.Budget == nil {
		return CreateSpec{}, NewError(runtimecontract.CodeInvalidRequest, "a resource budget is required")
	}
	if err := req.Budget.Validate(); err != nil {
		return CreateSpec{}, NewError(runtimecontract.CodeBudgetExceeded, err.Error())
	}
	if req.RestartPolicy == nil {
		return CreateSpec{}, NewError(runtimecontract.CodeInvalidRequest, "a restart policy is required")
	}
	if err := req.RestartPolicy.Validate(); err != nil {
		return CreateSpec{}, NewError(runtimecontract.CodeInvalidRequest, err.Error())
	}
	if req.LogBudget == nil {
		return CreateSpec{}, NewError(runtimecontract.CodeInvalidRequest, "a log budget is required")
	}
	if err := req.LogBudget.Validate(); err != nil {
		return CreateSpec{}, NewError(runtimecontract.CodeInvalidRequest, err.Error())
	}
	plan := runtimecontract.SecretPlan{}
	if req.SecretPlan != nil {
		plan = *req.SecretPlan
	}
	if err := plan.Validate(); err != nil {
		return CreateSpec{}, NewError(runtimecontract.CodeInvalidRequest, err.Error())
	}
	return CreateSpec{
		Target:        target,
		Image:         image.String(),
		Config:        append([]byte(nil), req.Config...),
		ConfigDigest:  req.ConfigDigest,
		Budget:        *req.Budget,
		RestartPolicy: *req.RestartPolicy,
		LogBudget:     *req.LogBudget,
		SecretPlan:    plan,
		Secrets:       copySecrets(req.Secrets),
	}, nil
}

func copySecrets(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}

// boundLogRequest clamps a log request to the agent's caps before any data is
// read (contract section 8).
func boundLogRequest(req *LogRequest) (LogRequest, error) {
	if req == nil {
		return LogRequest{}, NewError(runtimecontract.CodeInvalidRequest, "a log request is required")
	}
	bounded := *req
	if bounded.TailLines <= 0 || bounded.TailLines > MaxLogTailLines {
		bounded.TailLines = MaxLogTailLines
	}
	if bounded.MaxBytes <= 0 || bounded.MaxBytes > MaxResponseBytes {
		bounded.MaxBytes = MaxResponseBytes
	}
	if bounded.Follow {
		if bounded.FollowSeconds <= 0 {
			bounded.FollowSeconds = DefaultFollowSeconds
		}
		if bounded.FollowSeconds > MaxFollowSeconds {
			bounded.FollowSeconds = MaxFollowSeconds
		}
	}
	if bounded.SinceUnix < 0 {
		bounded.SinceUnix = 0
	}
	return bounded, nil
}

func (s *Server) fail(base Response, event AuditEvent, err error) Response {
	code := runtimecontract.CodeInternal
	var protocolErr *Error
	if errors.As(err, &protocolErr) {
		code = protocolErr.Code
	}
	base.OK = false
	base.ErrorCode = code
	base.Message = runtimecontract.Sanitize(err.Error())
	s.audit(withOutcome(event, AuditFailed, code))
	return base
}

func withOutcome(event AuditEvent, outcome, code string) AuditEvent {
	event.Outcome = outcome
	event.ErrorCode = code
	event.At = nowFunc()
	return event
}

func (s *Server) audit(event AuditEvent) {
	if event.At.IsZero() {
		event.At = nowFunc()
	}
	if err := s.auditor.Record(event); err != nil {
		s.logger.Printf("audit write failed: %v", err)
	}
}

func (s *Server) writeFrameError(conn *net.UnixConn, requestID string, err error) {
	code := runtimecontract.CodeInvalidRequest
	var protocolErr *Error
	if errors.As(err, &protocolErr) {
		code = protocolErr.Code
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		// The peer disconnected mid-frame; there is nobody to answer.
		return
	}
	_ = conn.SetWriteDeadline(time.Now().Add(s.cfg.WriteTimeout))
	s.writeResponse(conn, Response{
		Version: ProtocolVersion, RequestID: requestID, OK: false,
		ErrorCode: code, Message: runtimecontract.Sanitize(err.Error()),
	})
}

func (s *Server) writeResponse(conn *net.UnixConn, response Response) {
	if response.Version == "" {
		response.Version = ProtocolVersion
	}
	body, err := json.Marshal(response)
	if err != nil {
		s.logger.Printf("encode response: %v", err)
		return
	}
	if err := writeFrame(conn, body, s.cfg.MaxResponseBytes); err != nil {
		s.logger.Printf("write response: %v", err)
	}
}

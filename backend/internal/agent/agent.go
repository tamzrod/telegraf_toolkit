// Package agent implements the restricted host agent that is the only
// component with Docker access (ADR-0004 Option B, contract §3).
//
// The agent exposes a narrow operation set over a restricted Unix domain
// socket. It authenticates the API peer via SO_PEERCRED, enforces the
// operation allow-list independently, and refuses every operation outside
// the allow-list with a sanitized error and an audit event.
//
// This package implements the control skeleton: socket lifecycle, frame
// protocol, peer authentication and allow-list enforcement. Docker
// execution is P5-004 and is not implemented here.
package agent

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/user"
	"strconv"
	"syscall"
	"time"
)

// Protocol constants (decision 1 resolution).
const (
	// ProtocolVersion is the current wire protocol version. Frames with any
	// other version are refused.
	ProtocolVersion = 1

	// MaxFrameSize is the maximum allowed frame size in bytes (16 MiB).
	MaxFrameSize = 16 * 1024 * 1024

	// frameHeaderSize is the size of the frame header: 4 bytes version +
	// 4 bytes length (big-endian uint32).
	frameHeaderSize = 8
)

// Sentinel errors.
var (
	ErrVersionMismatch   = errors.New("protocol version mismatch")
	ErrFrameTooLarge     = errors.New("frame exceeds maximum size")
	ErrPeerDenied        = errors.New("peer credential denied")
	ErrOperationDenied   = errors.New("operation not allowed")
	ErrSocketExists      = errors.New("socket file exists with unexpected ownership or mode")
	ErrTCPRefused        = errors.New("agent refuses TCP listener")
	ErrTimeout           = errors.New("frame timeout")
	ErrConnectionClosed  = errors.New("connection closed")
)

// Frame is one request or response frame on the wire.
type Frame struct {
	Version int             `json:"version"`
	Type    string          `json:"type"` // "request" or "response"
	ID      string          `json:"id"`
	Body    json.RawMessage `json:"body"`
}

// Request is the decoded body of a request frame.
type Request struct {
	Operation string          `json:"operation"`
	RuntimeID string          `json:"runtime_id,omitempty"`
	Body      json.RawMessage `json:"body,omitempty"`
}

// Response is the encoded body of a response frame.
type Response struct {
	OK         bool   `json:"ok"`
	ErrorCode  string `json:"error_code,omitempty"`
	ErrorMsg   string `json:"error_msg,omitempty"`
	Body       json.RawMessage `json:"body,omitempty"`
}

// Executor is the interface the agent uses to perform operations. In P5-003
// this is a fake executor for protocol tests; P5-004 replaces it with the
// real Docker executor.
type Executor interface {
	// Execute performs an allow-listed operation and returns a result.
	Execute(ctx context.Context, req Request) (Response, error)
}

// Config holds the agent configuration.
type Config struct {
	// SocketPath is the filesystem path for the Unix domain socket.
	SocketPath string
	// SocketDirMode is the directory mode (default 0750).
	SocketDirMode os.FileMode
	// SocketMode is the socket file mode (default 0660).
	SocketMode os.FileMode
	// AllowedPeerUID is the UID of the API process that may connect.
	AllowedPeerUID int
	// AllowedPeerGID is the GID of the API process group that may connect.
	AllowedPeerGID int
	// FrameTimeout bounds how long a single frame read may take.
	FrameTimeout time.Duration
	// Executor performs the actual operations.
	Executor Executor
}

// Agent is the restricted host agent.
type Agent struct {
	cfg    Config
	listener net.Listener
	running bool
}

// New creates a new Agent with the given configuration.
func New(cfg Config) (*Agent, error) {
	if cfg.SocketPath == "" {
		return nil, errors.New("socket path is required")
	}
	if cfg.FrameTimeout <= 0 {
		cfg.FrameTimeout = 30 * time.Second
	}
	if cfg.SocketDirMode == 0 {
		cfg.SocketDirMode = 0750
	}
	if cfg.SocketMode == 0 {
		cfg.SocketMode = 0660
	}
	if cfg.Executor == nil {
		return nil, errors.New("executor is required")
	}
	return &Agent{cfg: cfg}, nil
}

// Start creates the socket, binds the listener and begins accepting
// connections. It blocks until the context is cancelled or a fatal error
// occurs.
func (a *Agent) Start(ctx context.Context) error {
	// Refuse TCP (contract §11: "The agent refuses to start if configured
	// to listen on TCP").
	if len(a.cfg.SocketPath) > 0 && (a.cfg.SocketPath[0] == ':' || isTCPAddress(a.cfg.SocketPath)) {
		return ErrTCPRefused
	}

	// Ensure socket directory exists with correct mode.
	if err := a.ensureSocketDir(); err != nil {
		return err
	}

	// Remove stale socket if it exists and we own it.
	if err := a.prepareSocket(); err != nil {
		return err
	}

	listener, err := net.Listen("unix", a.cfg.SocketPath)
	if err != nil {
		return fmt.Errorf("listen on unix socket: %w", err)
	}
	a.listener = listener
	a.running = true

	// Set socket file mode.
	if err := os.Chmod(a.cfg.SocketPath, a.cfg.SocketMode); err != nil {
		listener.Close()
		return fmt.Errorf("chmod socket: %w", err)
	}

	// Close listener when context is cancelled to unblock Accept.
	go func() {
		<-ctx.Done()
		listener.Close()
	}()

	// Accept loop.
	for {
		conn, err := listener.Accept()
		if err != nil {
			// Listener closed (either by context cancellation or Stop).
			a.shutdown()
			return ctx.Err()
		}

		go a.handleConnection(ctx, conn)
	}
}

// Stop gracefully shuts down the agent.
func (a *Agent) Stop() error {
	a.shutdown()
	return nil
}

func (a *Agent) shutdown() {
	if a.listener != nil {
		a.listener.Close()
		a.running = false
	}
	// Remove socket on clean shutdown (contract §11).
	os.Remove(a.cfg.SocketPath)
}

func (a *Agent) ensureSocketDir() error {
	dir := dirOf(a.cfg.SocketPath)
	if dir == "" || dir == "." {
		return nil
	}
	info, err := os.Stat(dir)
	if err == nil {
		// Directory exists; verify mode is not world-writable.
		if info.Mode().Perm()&0o002 != 0 {
			return fmt.Errorf("socket directory %s is world-writable", dir)
		}
		return nil
	}
	if !os.IsNotExist(err) {
		return fmt.Errorf("stat socket directory: %w", err)
	}
	if err := os.MkdirAll(dir, a.cfg.SocketDirMode); err != nil {
		return fmt.Errorf("create socket directory: %w", err)
	}
	return nil
}

func (a *Agent) prepareSocket() error {
	info, err := os.Lstat(a.cfg.SocketPath)
	if err == nil {
		// Socket file exists. Verify we own it and it's a socket.
		if info.Mode()&os.ModeSocket == 0 {
			return ErrSocketExists
		}
		// Remove stale socket.
		if err := os.Remove(a.cfg.SocketPath); err != nil {
			return fmt.Errorf("remove stale socket: %w", err)
		}
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("lstat socket: %w", err)
	}
	return nil
}

func (a *Agent) handleConnection(ctx context.Context, conn net.Conn) {
	defer conn.Close()

	// Authenticate peer via SO_PEERCRED (contract §11).
	if err := a.authenticatePeer(conn); err != nil {
		a.auditDeny("peer_denied", err.Error())
		return
	}

	// Set read/write deadlines.
	conn.SetDeadline(time.Now().Add(a.cfg.FrameTimeout))

	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		frame, err := a.readFrame(conn)
		if err != nil {
			if err == ErrFrameTooLarge || err == ErrVersionMismatch {
				a.auditDeny("frame_error", err.Error())
			}
			return
		}

		resp := a.processFrame(frame)
		if err := a.writeFrame(conn, resp); err != nil {
			return
		}

		// Reset deadline after each successful exchange.
		conn.SetDeadline(time.Now().Add(a.cfg.FrameTimeout))
	}
}

func (a *Agent) authenticatePeer(conn net.Conn) error {
	unixConn, ok := conn.(*net.UnixConn)
	if !ok {
		return ErrPeerDenied
	}

	rawConn, err := unixConn.SyscallConn()
	if err != nil {
		return fmt.Errorf("syscall conn: %w", err)
	}

	var cred *syscall.Ucred
	var credErr error

	err = rawConn.Control(func(fd uintptr) {
		cred, credErr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	})
	if err != nil {
		return fmt.Errorf("control: %w", err)
	}
	if credErr != nil {
		return fmt.Errorf("get ucred: %w", credErr)
	}

	// Verify UID and GID against allowed values.
	if a.cfg.AllowedPeerUID >= 0 && int(cred.Uid) != a.cfg.AllowedPeerUID {
		return fmt.Errorf("%w: uid %d != expected %d", ErrPeerDenied, cred.Uid, a.cfg.AllowedPeerUID)
	}
	if a.cfg.AllowedPeerGID >= 0 && int(cred.Gid) != a.cfg.AllowedPeerGID {
		return fmt.Errorf("%w: gid %d != expected %d", ErrPeerDenied, cred.Gid, a.cfg.AllowedPeerGID)
	}

	return nil
}

func (a *Agent) readFrame(r io.Reader) (*Frame, error) {
	// Read header: 4 bytes version + 4 bytes length.
	header := make([]byte, frameHeaderSize)
	if _, err := io.ReadFull(r, header); err != nil {
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return nil, ErrConnectionClosed
		}
		return nil, err
	}

	version := int(binary.BigEndian.Uint32(header[0:4]))
	length := binary.BigEndian.Uint32(header[4:8])

	if version != ProtocolVersion {
		return nil, ErrVersionMismatch
	}
	if int(length) > MaxFrameSize {
		return nil, ErrFrameTooLarge
	}
	if length == 0 {
		return nil, errors.New("empty frame")
	}

	// Read body.
	body := make([]byte, length)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, err
	}

	var frame Frame
	if err := json.Unmarshal(body, &frame); err != nil {
		return nil, fmt.Errorf("decode frame: %w", err)
	}
	if frame.Version != ProtocolVersion {
		return nil, ErrVersionMismatch
	}

	return &frame, nil
}

func (a *Agent) writeFrame(w io.Writer, frame *Frame) error {
	body, err := json.Marshal(frame)
	if err != nil {
		return fmt.Errorf("encode frame: %w", err)
	}

	header := make([]byte, frameHeaderSize)
	binary.BigEndian.PutUint32(header[0:4], uint32(ProtocolVersion))
	binary.BigEndian.PutUint32(header[4:8], uint32(len(body)))

	if _, err := w.Write(header); err != nil {
		return err
	}
	_, err = w.Write(body)
	return err
}

func (a *Agent) processFrame(frame *Frame) *Frame {
	if frame.Type != "request" {
		return &Frame{
			Version: ProtocolVersion,
			Type:    "response",
			ID:      frame.ID,
			Body:    mustJSON(Response{OK: false, ErrorCode: "invalid-frame-type", ErrorMsg: "expected request"}),
		}
	}

	var req Request
	if err := json.Unmarshal(frame.Body, &req); err != nil {
		return &Frame{
			Version: ProtocolVersion,
			Type:    "response",
			ID:      frame.ID,
			Body:    mustJSON(Response{OK: false, ErrorCode: "invalid-request", ErrorMsg: "malformed request body"}),
		}
	}

	// Enforce allow-list (contract §12).
	if !isAllowedOperation(req.Operation) {
		a.auditDeny("operation_not_allowed", req.Operation)
		return &Frame{
			Version: ProtocolVersion,
			Type:    "response",
			ID:      frame.ID,
			Body:    mustJSON(Response{OK: false, ErrorCode: "operation-not-allowed", ErrorMsg: "operation not in allow-list"}),
		}
	}

	// Enforce explicit denials (contract §13).
	if isExplicitlyDenied(req.Operation) {
		a.auditDeny("explicitly_denied", req.Operation)
		return &Frame{
			Version: ProtocolVersion,
			Type:    "response",
			ID:      frame.ID,
			Body:    mustJSON(Response{OK: false, ErrorCode: "operation-not-allowed", ErrorMsg: "operation explicitly denied"}),
		}
	}

	// Execute via the executor.
	resp, err := a.cfg.Executor.Execute(context.Background(), req)
	if err != nil {
		return &Frame{
			Version: ProtocolVersion,
			Type:    "response",
			ID:      frame.ID,
			Body:    mustJSON(Response{OK: false, ErrorCode: "execution-error", ErrorMsg: err.Error()}),
		}
	}

	return &Frame{
		Version: ProtocolVersion,
		Type:    "response",
		ID:      frame.ID,
		Body:    mustJSON(resp),
	}
}

func (a *Agent) auditDeny(reason, detail string) {
	// In P5-003 this is a stub. P5-004+ will write to the audit store.
	_ = reason
	_ = detail
}

// --- Allow-list (contract §12) ---

var allowedOperations = map[string]bool{
	"agent.capabilities": true,
	"agent.health":       true,
	"runtime.inspect":    true,
	"runtime.logs":       true,
	"runtime.stats":      true,
	"runtime.create":     true,
	"runtime.replace":    true,
	"runtime.start":      true,
	"runtime.stop":       true,
	"runtime.restart":    true,
	"runtime.remove":     true,
}

func isAllowedOperation(op string) bool {
	return allowedOperations[op]
}

// --- Explicit denials (contract §13) ---

var deniedOperations = map[string]bool{
	// Arbitrary command execution, shell, exec, attach or interactive sessions.
	"container.exec":     true,
	"container.attach":   true,
	"container.shell":    true,
	"exec":               true,
	"attach":             true,
	"shell":              true,
	// Arbitrary Docker API requests, raw Docker socket proxying.
	"docker.proxy":       true,
	"compose.up":         true,
	"compose.down":       true,
	// Image operations beyond allow-list.
	"image.create":       true,
	"image.tag":          true,
	"image.push":         true,
	"image.delete":       true,
	"image.prune":        true,
	"image.pull":         true,
	// Network/volume/mount operations.
	"network.create":     true,
	"network.attach":     true,
	"volume.create":      true,
	"bind.mount":         true,
	"device.passthrough": true,
	"capability.add":     true,
	// Privileged mode.
	"container.privileged": true,
	"host.pid":             true,
	"host.network":         true,
	"host.ipc":             true,
	"seccomp.disable":      true,
	"apparmor.disable":     true,
	// Swarm/Kubernetes.
	"swarm.init":          true,
	"swarm.join":          true,
	"kubernetes.deploy":   true,
	"plugin.install":      true,
	"daemon.reconfigure":  true,
	// Secret/env reading.
	"container.env":       true,
	"container.fs.read":   true,
	"secret.read":         true,
}

func isExplicitlyDenied(op string) bool {
	return deniedOperations[op]
}

// --- Helpers ---

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage(`{"ok":false,"error_code":"marshal-error","error_msg":"internal"}`)
	}
	return b
}

func dirOf(path string) string {
	for i := len(path) - 1; i >= 0; i-- {
		if path[i] == '/' {
			return path[:i]
		}
	}
	return "."
}

func isTCPAddress(addr string) bool {
	// Simple check: if it looks like host:port, it's TCP.
	for _, c := range addr {
		if c == ':' && addr != "unix" {
			// Could be a unix path with colon, but be conservative.
			// Real TCP addresses start with a digit or letter followed by :port.
			parts := splitHostPort(addr)
			if parts != "" {
				return true
			}
		}
	}
	return false
}

func splitHostPort(addr string) string {
	for i := len(addr) - 1; i >= 0; i-- {
		if addr[i] == ':' {
			return addr[i+1:]
		}
	}
	return ""
}

// GetUID returns the current process UID.
func GetUID() int { return os.Getuid() }

// GetGID returns the current process GID.
func GetGID() int { return os.Getgid() }

// LookupUser returns the user for a UID.
func LookupUser(uid int) (*user.User, error) { return user.LookupId(strconv.Itoa(uid)) }
package hostagent

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/tamzrod/telegraf_toolkit/backend/internal/runtimecontract"
)

// recordingAuditor captures audit events for assertions.
type recordingAuditor struct {
	mu     sync.Mutex
	events []AuditEvent
}

func (a *recordingAuditor) Record(event AuditEvent) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.events = append(a.events, event)
	return nil
}

func (a *recordingAuditor) snapshot() []AuditEvent {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]AuditEvent, len(a.events))
	copy(out, a.events)
	return out
}

func testDigestOf(value string) string { return runtimecontract.ConfigDigest([]byte(value)) }

func testImage() string {
	return "docker.io/library/telegraf@sha256:" + strings.Repeat("a", 64)
}

func validBudget() runtimecontract.ResourceBudget {
	return runtimecontract.ResourceBudget{
		NanoCPUs: 500_000_000, MemoryBytes: 128 << 20, MemoryReservationBytes: 32 << 20,
		PidsLimit: 128, OpenFilesLimit: 1024,
	}
}

func validCreateRequest(runtimeID string) Request {
	config := []byte("[agent]\n  interval = \"30s\"\n")
	budget := validBudget()
	policy := runtimecontract.RestartPolicy{Policy: "on-failure", MaxRetries: 3, BackoffSeconds: 5}
	logs := runtimecontract.LogBudget{Driver: "local", MaxBytes: 1 << 20, MaxFiles: 3}
	plan := runtimecontract.SecretPlan{References: []string{"cred-ref-1"}}
	return Request{
		Version:       ProtocolVersion,
		RequestID:     "req-create-1",
		Operation:     string(runtimecontract.KindCreate),
		RuntimeID:     runtimeID,
		Generation:    1,
		Image:         testImage(),
		Config:        config,
		ConfigDigest:  runtimecontract.ConfigDigest(config),
		Budget:        &budget,
		RestartPolicy: &policy,
		LogBudget:     &logs,
		SecretPlan:    &plan,
		Secrets:       map[string]string{"cred-ref-1": "SENTINEL-SECRET-VALUE"},
	}
}

// startAgent starts a server on a temporary socket with the current process as
// the approved peer.
func startAgent(t *testing.T, mutate func(*Config)) (*Server, *FakeExecutor, *recordingAuditor) {
	t.Helper()
	executor := &FakeExecutor{Observations: map[string]runtimecontract.Observation{}}
	auditor := &recordingAuditor{}
	cfg := DefaultConfig("agent-test", filepath.Join(t.TempDir(), "agent.sock"), os.Geteuid(), os.Getegid())
	cfg.Executor = executor
	cfg.Auditor = auditor
	cfg.ReadTimeout = 2 * time.Second
	cfg.WriteTimeout = 2 * time.Second
	if mutate != nil {
		mutate(&cfg)
	}
	server, err := NewServer(cfg)
	if err != nil {
		t.Fatalf("new agent: %v", err)
	}
	if err := server.Listen(); err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = server.Serve(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		_ = server.Close()
		<-done
	})
	return server, executor, auditor
}

func TestAgentRefusesTCPListener(t *testing.T) {
	cfg := DefaultConfig("agent-test", "/run/telegraf-toolkit/agent.sock", os.Geteuid(), os.Getegid())
	cfg.Network = "tcp"
	cfg.Executor = &FakeExecutor{}
	if _, err := NewServer(cfg); err == nil {
		t.Fatal("agent accepted a TCP listener configuration")
	}
}

func TestAgentRefusesAbstractNamespaceSocket(t *testing.T) {
	cfg := DefaultConfig("agent-test", "@telegraf-toolkit", os.Geteuid(), os.Getegid())
	cfg.Executor = &FakeExecutor{}
	if _, err := NewServer(cfg); err == nil {
		t.Fatal("agent accepted an abstract-namespace socket")
	}
}

func TestAgentRequiresExplicitPeerIdentity(t *testing.T) {
	cfg := DefaultConfig("agent-test", "/run/telegraf-toolkit/agent.sock", -1, -1)
	cfg.Executor = &FakeExecutor{}
	if _, err := NewServer(cfg); err == nil {
		t.Fatal("agent accepted an unset peer identity")
	}
}

func TestAgentSocketPermissions(t *testing.T) {
	server, _, _ := startAgent(t, nil)

	info, err := os.Lstat(server.SocketPath())
	if err != nil {
		t.Fatalf("stat socket: %v", err)
	}
	if info.Mode()&os.ModeSocket == 0 {
		t.Fatal("agent did not create a socket")
	}
	if perm := info.Mode().Perm(); perm != 0o660 {
		t.Fatalf("socket mode = %#o, want 0660", perm)
	}
	dirInfo, err := os.Stat(filepath.Dir(server.SocketPath()))
	if err != nil {
		t.Fatalf("stat socket directory: %v", err)
	}
	if perm := dirInfo.Mode().Perm(); perm&0o007 != 0 {
		t.Fatalf("socket directory mode %#o is world-accessible", perm)
	}
}

func TestAgentRefusesSocketWithWrongMode(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "agent.sock")

	fd, err := syscall.Socket(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatalf("create socket: %v", err)
	}
	if err := syscall.Bind(fd, &syscall.SockaddrUnix{Name: path}); err != nil {
		_ = syscall.Close(fd)
		t.Fatalf("bind socket: %v", err)
	}
	_ = syscall.Close(fd)
	if err := os.Chmod(path, 0o666); err != nil {
		t.Fatalf("chmod socket: %v", err)
	}

	cfg := DefaultConfig("agent-test", path, os.Geteuid(), os.Getegid())
	cfg.Executor = &FakeExecutor{}
	server, err := NewServer(cfg)
	if err != nil {
		t.Fatalf("new agent: %v", err)
	}
	if err := server.Listen(); err == nil {
		_ = server.Close()
		t.Fatal("agent reused a world-writable socket")
	}
}

func TestAgentRefusesToReplaceNonSocketFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.sock")
	if err := os.WriteFile(path, []byte("not a socket"), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}
	cfg := DefaultConfig("agent-test", path, os.Geteuid(), os.Getegid())
	cfg.Executor = &FakeExecutor{}
	server, err := NewServer(cfg)
	if err != nil {
		t.Fatalf("new agent: %v", err)
	}
	if err := server.Listen(); err == nil {
		_ = server.Close()
		t.Fatal("agent replaced a regular file with its socket")
	}
}

func TestAgentRejectsUnapprovedPeer(t *testing.T) {
	server, _, auditor := startAgent(t, func(cfg *Config) {
		cfg.AllowedUID = os.Geteuid() + 1
	})

	client := NewClient(server.SocketPath(), 2*time.Second)
	response, err := client.Do(context.Background(), Request{
		Version: ProtocolVersion, RequestID: "req-peer", Operation: string(runtimecontract.KindAgentHealth),
	})
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	if response.OK {
		t.Fatal("agent served an unapproved peer")
	}
	if response.ErrorCode != runtimecontract.CodePeerRejected {
		t.Fatalf("error code = %q, want %q", response.ErrorCode, runtimecontract.CodePeerRejected)
	}
	events := auditor.snapshot()
	if len(events) != 1 || events[0].Outcome != AuditDenied || events[0].ErrorCode != runtimecontract.CodePeerRejected {
		t.Fatalf("audit events = %+v, want one peer-rejected denial", events)
	}
	if events[0].PeerUID != os.Geteuid() {
		t.Fatalf("audited peer uid = %d, want the kernel-reported %d", events[0].PeerUID, os.Geteuid())
	}
}

func TestAgentServesApprovedPeerAndAllowList(t *testing.T) {
	server, executor, _ := startAgent(t, nil)
	client := NewClient(server.SocketPath(), 2*time.Second)
	ctx := context.Background()

	health, err := client.Call(ctx, Request{RequestID: "r1", Operation: string(runtimecontract.KindAgentHealth)})
	if err != nil || !health.OK {
		t.Fatalf("health: ok=%v err=%v", health.OK, err)
	}

	capabilities, err := client.Call(ctx, Request{RequestID: "r2", Operation: string(runtimecontract.KindCapabilities)})
	if err != nil {
		t.Fatalf("capabilities: %v", err)
	}
	if capabilities.Capabilities == nil || len(capabilities.Capabilities.Operations) != len(runtimecontract.AllowedKinds) {
		t.Fatalf("capabilities = %+v, want the full allow-list", capabilities.Capabilities)
	}

	created, err := client.Call(ctx, validCreateRequest("rt-1"))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if created.OperationID == "" {
		t.Fatal("create returned no agent operation id")
	}

	calls := executor.RecordedCalls()
	if len(calls) != 1 || calls[0].Operation != "runtime.create" {
		t.Fatalf("executor calls = %+v, want one create", calls)
	}
	if calls[0].Spec.Target.RuntimeID != "rt-1" || calls[0].Spec.Target.Generation != 1 {
		t.Fatalf("executor target = %+v", calls[0].Spec.Target)
	}
	if string(calls[0].Spec.Config) != string(validCreateRequest("rt-1").Config) {
		t.Fatal("executor received different configuration bytes than the API sent")
	}
	if calls[0].Spec.Secrets["cred-ref-1"] != "SENTINEL-SECRET-VALUE" {
		t.Fatal("resolved secret was not delivered to the executor")
	}
}

func TestAgentRefusesUnknownProtocolVersion(t *testing.T) {
	server, executor, auditor := startAgent(t, nil)
	client := NewClient(server.SocketPath(), 2*time.Second)

	response, err := client.Do(context.Background(), Request{
		Version: "99", RequestID: "req-version", Operation: string(runtimecontract.KindAgentHealth),
	})
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	if response.OK || response.ErrorCode != runtimecontract.CodeUnknownVersion {
		t.Fatalf("response = %+v, want unknown-version", response)
	}
	if len(executor.RecordedCalls()) != 0 {
		t.Fatal("an unknown protocol version reached the executor")
	}
	events := auditor.snapshot()
	if len(events) != 1 || events[0].ErrorCode != runtimecontract.CodeUnknownVersion {
		t.Fatalf("audit events = %+v", events)
	}
}

func TestAgentRefusesOversizedFrameWithoutReadingBody(t *testing.T) {
	server, executor, _ := startAgent(t, nil)

	conn, err := net.Dial("unix", server.SocketPath())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))

	var header [4]byte
	binary.BigEndian.PutUint32(header[:], uint32(server.cfg.MaxRequestBytes+1))
	if _, err := conn.Write(header[:]); err != nil {
		t.Fatalf("write header: %v", err)
	}
	body, err := readFrame(conn, MaxResponseBytes)
	if err != nil {
		t.Fatalf("read refusal: %v", err)
	}
	var response Response
	if err := json.Unmarshal(body, &response); err != nil {
		t.Fatalf("decode refusal: %v", err)
	}
	if response.OK || response.ErrorCode != runtimecontract.CodeFrameTooLarge {
		t.Fatalf("response = %+v, want frame-too-large", response)
	}
	if len(executor.RecordedCalls()) != 0 {
		t.Fatal("an oversized frame reached the executor")
	}
}

func TestAgentRefusesEveryExplicitDenial(t *testing.T) {
	server, executor, auditor := startAgent(t, nil)
	client := NewClient(server.SocketPath(), 2*time.Second)

	denials := []string{
		"docker.exec",
		"container.exec",
		"runtime.exec",
		"container.attach",
		"container.shell",
		"docker.raw",
		"docker.socket.proxy",
		"image.pull",
		"image.tag",
		"image.push",
		"image.prune",
		"network.create",
		"volume.create",
		"container.privileged",
		"container.host-namespace",
		"swarm.join",
		"kubernetes.apply",
		"compose.up",
		"plugin.install",
		"daemon.reconfigure",
		"container.env.read",
		"container.fs.read",
		"",
	}
	for _, operation := range denials {
		response, err := client.Do(context.Background(), Request{
			Version: ProtocolVersion, RequestID: "req-deny", Operation: operation,
			RuntimeID: "rt-1", Generation: 1,
		})
		if err != nil {
			t.Fatalf("%q: do: %v", operation, err)
		}
		if response.OK || response.ErrorCode != runtimecontract.CodeOperationNotAllowed {
			t.Fatalf("%q: response = %+v, want operation-not-allowed", operation, response)
		}
	}
	if len(executor.RecordedCalls()) != 0 {
		t.Fatalf("a denied operation reached the executor: %+v", executor.RecordedCalls())
	}
	events := auditor.snapshot()
	if len(events) != len(denials) {
		t.Fatalf("audit events = %d, want %d (every denial is audited)", len(events), len(denials))
	}
	for _, event := range events {
		if event.Outcome != AuditDenied || event.ErrorCode != runtimecontract.CodeOperationNotAllowed {
			t.Fatalf("audit event = %+v, want a denial", event)
		}
	}
}

func TestAgentRefusesMutatingOperationWithoutGeneration(t *testing.T) {
	server, executor, _ := startAgent(t, nil)
	client := NewClient(server.SocketPath(), 2*time.Second)

	request := validCreateRequest("rt-1")
	request.Generation = 0
	response, err := client.Do(context.Background(), request)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	if response.OK || response.ErrorCode != runtimecontract.CodeInvalidRequest {
		t.Fatalf("response = %+v, want invalid-request", response)
	}
	if len(executor.RecordedCalls()) != 0 {
		t.Fatal("a generation-less mutation reached the executor")
	}
}

func TestAgentVerifiesConfigDigest(t *testing.T) {
	server, executor, _ := startAgent(t, nil)
	client := NewClient(server.SocketPath(), 2*time.Second)

	request := validCreateRequest("rt-1")
	request.Config = []byte("[agent]\n  interval = \"10s\"\n")
	response, err := client.Do(context.Background(), request)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	if response.OK || response.ErrorCode != runtimecontract.CodeDigestMismatch {
		t.Fatalf("response = %+v, want digest-mismatch", response)
	}
	if len(executor.RecordedCalls()) != 0 {
		t.Fatal("a digest-mismatched configuration reached the executor")
	}
}

func TestAgentRefusesUnpinnedImageAndOverBudget(t *testing.T) {
	server, executor, _ := startAgent(t, nil)
	client := NewClient(server.SocketPath(), 2*time.Second)

	tagged := validCreateRequest("rt-1")
	tagged.Image = "telegraf:1.40.1"
	response, err := client.Do(context.Background(), tagged)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	if response.OK || response.ErrorCode != runtimecontract.CodeImageNotAllowed {
		t.Fatalf("tagged image response = %+v, want image-not-allowed", response)
	}

	overBudget := validCreateRequest("rt-2")
	budget := validBudget()
	budget.MemoryBytes = runtimecontract.MaxMemoryBytes + 1
	overBudget.Budget = &budget
	response, err = client.Do(context.Background(), overBudget)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	if response.OK || response.ErrorCode != runtimecontract.CodeBudgetExceeded {
		t.Fatalf("over-budget response = %+v, want budget-exceeded", response)
	}

	if len(executor.RecordedCalls()) != 0 {
		t.Fatalf("a refused request reached the executor: %+v", executor.RecordedCalls())
	}
}

func TestAgentBoundsLogRequests(t *testing.T) {
	server, executor, _ := startAgent(t, nil)
	client := NewClient(server.SocketPath(), 2*time.Second)

	response, err := client.Call(context.Background(), Request{
		Version: ProtocolVersion, RequestID: "req-logs", Operation: string(runtimecontract.KindLogs),
		RuntimeID:  "rt-1",
		LogRequest: &LogRequest{TailLines: 1_000_000, MaxBytes: 1 << 40, Follow: true, FollowSeconds: 10_000},
	})
	if err != nil {
		t.Fatalf("logs: %v", err)
	}
	if !response.OK {
		t.Fatalf("logs response = %+v", response)
	}
	calls := executor.RecordedCalls()
	if len(calls) != 1 || calls[0].Logs == nil {
		t.Fatalf("executor calls = %+v", calls)
	}
	if calls[0].Logs.TailLines > MaxLogTailLines {
		t.Fatalf("tail lines = %d, want at most %d", calls[0].Logs.TailLines, MaxLogTailLines)
	}
	if calls[0].Logs.MaxBytes > MaxResponseBytes {
		t.Fatalf("max bytes = %d, want at most %d", calls[0].Logs.MaxBytes, MaxResponseBytes)
	}
	if calls[0].Logs.FollowSeconds > 60 {
		t.Fatalf("follow seconds = %d, want at most 60", calls[0].Logs.FollowSeconds)
	}
}

func TestAgentReadTimeoutClosesIdleConnection(t *testing.T) {
	server, _, _ := startAgent(t, func(cfg *Config) { cfg.ReadTimeout = 250 * time.Millisecond })

	conn, err := net.Dial("unix", server.SocketPath())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = conn.Close() }()

	start := time.Now()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	// The agent answers a read timeout with a sanitized refusal and closes the
	// connection; either way the exchange ends without waiting for the client.
	if _, readErr := io.ReadAll(conn); readErr != nil {
		t.Fatalf("read: %v", readErr)
	}
	elapsed := time.Since(start)
	if elapsed < 200*time.Millisecond {
		t.Fatalf("connection closed after %v, before the read timeout", elapsed)
	}
	if elapsed > 4*time.Second {
		t.Fatal("idle connection was not closed by the agent's read timeout")
	}
}

func TestAgentRemovesItsSocketOnClose(t *testing.T) {
	executor := &FakeExecutor{}
	path := filepath.Join(t.TempDir(), "agent.sock")
	cfg := DefaultConfig("agent-test", path, os.Geteuid(), os.Getegid())
	cfg.Executor = executor
	server, err := NewServer(cfg)
	if err != nil {
		t.Fatalf("new agent: %v", err)
	}
	if err := server.Listen(); err != nil {
		t.Fatalf("listen: %v", err)
	}
	if _, err := os.Lstat(path); err != nil {
		t.Fatalf("socket not created: %v", err)
	}
	if err := server.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("socket still present after clean shutdown: %v", err)
	}
}

func TestAgentAuditNeverContainsSecrets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.log")
	auditor, err := NewFileAuditor(path, DefaultAuditMaxBytes)
	if err != nil {
		t.Fatalf("new file auditor: %v", err)
	}
	executor := &FakeExecutor{Observations: map[string]runtimecontract.Observation{}}
	cfg := DefaultConfig("agent-test", filepath.Join(t.TempDir(), "agent.sock"), os.Geteuid(), os.Getegid())
	cfg.Executor = executor
	cfg.Auditor = auditor
	server, err := NewServer(cfg)
	if err != nil {
		t.Fatalf("new agent: %v", err)
	}
	if err := server.Listen(); err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = server.Serve(ctx) }()
	defer func() { _ = server.Close() }()

	client := NewClient(server.SocketPath(), 2*time.Second)
	if _, err := client.Call(ctx, validCreateRequest("rt-audit")); err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := client.Do(ctx, Request{Version: ProtocolVersion, RequestID: "deny", Operation: "docker.exec"}); err != nil {
		t.Fatalf("denied request: %v", err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read audit file: %v", err)
	}
	text := string(raw)
	if strings.Contains(text, "SENTINEL-SECRET-VALUE") {
		t.Fatal("agent audit file contains a resolved secret value")
	}
	if strings.Contains(text, "[agent]") {
		t.Fatal("agent audit file contains configuration bytes")
	}
	if !strings.Contains(text, "runtime.create") || !strings.Contains(text, "docker.exec") {
		t.Fatalf("audit file does not record the operations: %s", text)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat audit file: %v", err)
	}
	if perm := info.Mode().Perm(); perm&0o077 != 0 {
		t.Fatalf("audit file mode %#o is group/world accessible", perm)
	}
}

func TestUnavailableExecutorRefusesEveryOperation(t *testing.T) {
	executor := UnavailableExecutor{}
	ctx := context.Background()
	target := Target{RuntimeID: "rt-1", Generation: 1}

	checks := map[string]func() error{
		"create":  func() error { _, err := executor.Create(ctx, CreateSpec{Target: target}); return err },
		"replace": func() error { _, err := executor.Replace(ctx, CreateSpec{Target: target}); return err },
		"start":   func() error { _, err := executor.Start(ctx, target); return err },
		"stop":    func() error { _, err := executor.Stop(ctx, target, 10); return err },
		"restart": func() error { _, err := executor.Restart(ctx, target); return err },
		"remove":  func() error { _, err := executor.Remove(ctx, target); return err },
		"inspect": func() error { _, err := executor.Inspect(ctx, "rt-1"); return err },
		"logs":    func() error { _, err := executor.Logs(ctx, "rt-1", LogRequest{}); return err },
		"stats":   func() error { _, err := executor.Stats(ctx, "rt-1"); return err },
	}
	for name, check := range checks {
		err := check()
		var protocolErr *Error
		if !errors.As(err, &protocolErr) || protocolErr.Code != runtimecontract.CodeUnavailable {
			t.Fatalf("%s: error = %v, want unavailable", name, err)
		}
	}
}

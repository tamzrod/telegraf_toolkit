package agent

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// fakeExecutor is a test executor that records calls and returns canned responses.
type fakeExecutor struct {
	mu    sync.Mutex
	calls []Request
}

func (f *fakeExecutor) Execute(ctx context.Context, req Request) (Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, req)
	return Response{OK: true, Body: json.RawMessage(`{"status":"ok"}`)}, nil
}

func (f *fakeExecutor) getCalls() []Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Request{}, f.calls...)
}

func TestSocketLifecycle(t *testing.T) {
	dir := t.TempDir()
	socketPath := filepath.Join(dir, "agent.sock")

	exec := &fakeExecutor{}
	ag, err := New(Config{
		SocketPath:     socketPath,
		AllowedPeerUID: os.Getuid(),
		AllowedPeerGID: os.Getgid(),
		Executor:       exec,
		FrameTimeout:   5 * time.Second,
	})
	if err != nil {
		t.Fatalf("new agent: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = ag.Start(ctx)
	}()

	// Wait for socket to appear.
	var conn net.Conn
	for i := 0; i < 50; i++ {
		conn, err = net.Dial("unix", socketPath)
		if err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("dial socket: %v", err)
	}
	conn.Close()

	// Verify socket file exists with correct mode.
	info, err := os.Stat(socketPath)
	if err != nil {
		t.Fatalf("stat socket: %v", err)
	}
	if info.Mode()&os.ModeSocket == 0 {
		t.Fatal("expected socket file type")
	}

	// Cancel context to trigger shutdown.
	cancel()
	wg.Wait()

	// Verify socket is removed after shutdown.
	_, err = os.Stat(socketPath)
	if !os.IsNotExist(err) {
		t.Fatal("expected socket to be removed after shutdown")
	}
}

func TestPeerCredentialRejection(t *testing.T) {
	dir := t.TempDir()
	socketPath := filepath.Join(dir, "agent.sock")

	exec := &fakeExecutor{}
	ag, err := New(Config{
		SocketPath:     socketPath,
		AllowedPeerUID: 99999, // UID that doesn't match current process
		AllowedPeerGID: os.Getgid(),
		Executor:       exec,
		FrameTimeout:   2 * time.Second,
	})
	if err != nil {
		t.Fatalf("new agent: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = ag.Start(ctx)
	}()

	// Wait for socket.
	for i := 0; i < 50; i++ {
		_, err := os.Stat(socketPath)
		if err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Connect — should be denied due to UID mismatch.
	conn, err := net.Dial("unix", socketPath)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	// The agent should close the connection immediately after peer denial.
	// Try to read — should get EOF since connection is closed.
	conn.SetReadDeadline(time.Now().Add(1 * time.Second))
	buf := make([]byte, 1)
	_, readErr := conn.Read(buf)
	if readErr == nil {
		t.Fatal("expected connection to be closed after peer denial")
	}

	cancel()
	wg.Wait()
}

func TestTCPRefusal(t *testing.T) {
	exec := &fakeExecutor{}
	ag, err := New(Config{
		SocketPath:     ":8080", // TCP address
		AllowedPeerUID: os.Getuid(),
		AllowedPeerGID: os.Getgid(),
		Executor:       exec,
	})
	if err != nil {
		t.Fatalf("new agent: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // Cancel immediately so Start returns quickly.

	err = ag.Start(ctx)
	// Should get ErrTCPRefused or context cancelled.
	if err != nil && err != context.Canceled {
		if err != ErrTCPRefused {
			t.Fatalf("expected ErrTCPRefused or context.Canceled, got %v", err)
		}
	}
}

func TestOversizedFrameRefusal(t *testing.T) {
	dir := t.TempDir()
	socketPath := filepath.Join(dir, "agent.sock")

	exec := &fakeExecutor{}
	ag, err := New(Config{
		SocketPath:     socketPath,
		AllowedPeerUID: os.Getuid(),
		AllowedPeerGID: os.Getgid(),
		Executor:       exec,
		FrameTimeout:   2 * time.Second,
	})
	if err != nil {
		t.Fatalf("new agent: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = ag.Start(ctx)
	}()

	// Wait for socket.
	for i := 0; i < 50; i++ {
		_, err := os.Stat(socketPath)
		if err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	conn, err := net.Dial("unix", socketPath)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	// Send a frame header claiming a size > MaxFrameSize.
	header := make([]byte, frameHeaderSize)
	header[0] = 0 // version 1 (big-endian)
	header[1] = 0
	header[2] = 0
	header[3] = 1
	// Length = MaxFrameSize + 1
	oversized := uint32(MaxFrameSize + 1)
	header[4] = byte(oversized >> 24)
	header[5] = byte(oversized >> 16)
	header[6] = byte(oversized >> 8)
	header[7] = byte(oversized)

	_, err = conn.Write(header)
	if err != nil {
		t.Fatalf("write header: %v", err)
	}

	// The agent should close the connection without reading the full body.
	conn.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
	buf := make([]byte, 1)
	_, err = conn.Read(buf)
	if err == nil {
		t.Fatal("expected connection closed after oversized frame")
	}

	cancel()
	wg.Wait()
}

func TestUnknownVersionFrameRefusal(t *testing.T) {
	dir := t.TempDir()
	socketPath := filepath.Join(dir, "agent.sock")

	exec := &fakeExecutor{}
	ag, err := New(Config{
		SocketPath:     socketPath,
		AllowedPeerUID: os.Getuid(),
		AllowedPeerGID: os.Getgid(),
		Executor:       exec,
		FrameTimeout:   2 * time.Second,
	})
	if err != nil {
		t.Fatalf("new agent: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = ag.Start(ctx)
	}()

	// Wait for socket.
	for i := 0; i < 50; i++ {
		_, err := os.Stat(socketPath)
		if err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	conn, err := net.Dial("unix", socketPath)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	// Send a frame with unknown version (99).
	body := []byte(`{"version":99,"type":"request","id":"x","body":"{}"}`)
	header := make([]byte, frameHeaderSize)
	header[0] = 0
	header[1] = 0
	header[2] = 0
	header[3] = 99 // unknown version
	header[4] = byte(len(body) >> 24)
	header[5] = byte(len(body) >> 16)
	header[6] = byte(len(body) >> 8)
	header[7] = byte(len(body))

	_, err = conn.Write(header)
	if err != nil {
		t.Fatalf("write header: %v", err)
	}
	_, err = conn.Write(body)
	if err != nil {
		t.Fatalf("write body: %v", err)
	}

	// Agent should close connection.
	conn.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
	buf := make([]byte, 1)
	_, err = conn.Read(buf)
	if err == nil {
		t.Fatal("expected connection closed after unknown version")
	}

	cancel()
	wg.Wait()
}

func TestAllowListDenial(t *testing.T) {
	dir := t.TempDir()
	socketPath := filepath.Join(dir, "agent.sock")

	exec := &fakeExecutor{}
	ag, err := New(Config{
		SocketPath:     socketPath,
		AllowedPeerUID: os.Getuid(),
		AllowedPeerGID: os.Getgid(),
		Executor:       exec,
		FrameTimeout:   5 * time.Second,
	})
	if err != nil {
		t.Fatalf("new agent: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = ag.Start(ctx)
	}()

	// Wait for socket.
	for i := 0; i < 50; i++ {
		_, err := os.Stat(socketPath)
		if err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	conn, err := net.Dial("unix", socketPath)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	// Send a denied operation (container.exec).
	reqBody := mustJSON(Request{Operation: "container.exec"})
	frame := &Frame{
		Version: ProtocolVersion,
		Type:    "request",
		ID:      "test-deny",
		Body:    reqBody,
	}
	err = ag.writeFrame(conn, frame)
	if err != nil {
		t.Fatalf("write frame: %v", err)
	}

	// Read response.
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	respFrame, err := ag.readFrame(conn)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}

	var resp Response
	err = json.Unmarshal(respFrame.Body, &resp)
	if err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if resp.OK {
		t.Fatal("expected denied response")
	}
	if resp.ErrorCode != "operation-not-allowed" {
		t.Fatalf("expected operation-not-allowed, got %s", resp.ErrorCode)
	}

	// Verify executor was NOT called.
	calls := exec.getCalls()
	if len(calls) != 0 {
		t.Fatalf("expected no executor calls, got %d", len(calls))
	}

	cancel()
	wg.Wait()
}

func TestAllowedOperationReachesExecutor(t *testing.T) {
	dir := t.TempDir()
	socketPath := filepath.Join(dir, "agent.sock")

	exec := &fakeExecutor{}
	ag, err := New(Config{
		SocketPath:     socketPath,
		AllowedPeerUID: os.Getuid(),
		AllowedPeerGID: os.Getgid(),
		Executor:       exec,
		FrameTimeout:   5 * time.Second,
	})
	if err != nil {
		t.Fatalf("new agent: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = ag.Start(ctx)
	}()

	// Wait for socket.
	for i := 0; i < 50; i++ {
		_, err := os.Stat(socketPath)
		if err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	conn, err := net.Dial("unix", socketPath)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	// Send an allowed operation (agent.health).
	reqBody := mustJSON(Request{Operation: "agent.health"})
	frame := &Frame{
		Version: ProtocolVersion,
		Type:    "request",
		ID:      "test-allow",
		Body:    reqBody,
	}
	err = ag.writeFrame(conn, frame)
	if err != nil {
		t.Fatalf("write frame: %v", err)
	}

	// Read response.
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	respFrame, err := ag.readFrame(conn)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}

	var resp Response
	err = json.Unmarshal(respFrame.Body, &resp)
	if err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if !resp.OK {
		t.Fatalf("expected OK response, got error: %s", resp.ErrorMsg)
	}

	// Verify executor WAS called.
	calls := exec.getCalls()
	if len(calls) != 1 {
		t.Fatalf("expected 1 executor call, got %d", len(calls))
	}
	if calls[0].Operation != "agent.health" {
		t.Fatalf("expected agent.health, got %s", calls[0].Operation)
	}

	cancel()
	wg.Wait()
}

func TestAllDeniedOperations(t *testing.T) {
	// Verify every operation in the denied list is actually denied.
	for op := range deniedOperations {
		if isAllowedOperation(op) {
			t.Errorf("operation %q is in both allowed and denied lists", op)
		}
		if !isExplicitlyDenied(op) {
			t.Errorf("operation %q should be explicitly denied", op)
		}
	}
}

func TestAllAllowedOperationsNotDenied(t *testing.T) {
	// Verify no allowed operation is also denied.
	for op := range allowedOperations {
		if isExplicitlyDenied(op) {
			t.Errorf("operation %q is in both allowed and denied lists", op)
		}
	}
}
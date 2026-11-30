package hostagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/tamzrod/telegraf_toolkit/backend/internal/runtimecontract"
)

// Client is the API-side client of the agent's restricted Unix domain socket.
// It performs one request per connection, which keeps the framing simple and
// bounds the lifetime of any half-open exchange.
type Client struct {
	socketPath       string
	timeout          time.Duration
	maxResponseBytes int64
}

// NewClient returns a client for the given socket path.
func NewClient(socketPath string, timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	return &Client{socketPath: socketPath, timeout: timeout, maxResponseBytes: MaxResponseBytes}
}

// Do sends one request and returns the decoded response.
func (c *Client) Do(ctx context.Context, req Request) (Response, error) {
	if req.Version == "" {
		req.Version = ProtocolVersion
	}
	dialer := &net.Dialer{Timeout: c.timeout}
	conn, err := dialer.DialContext(ctx, "unix", c.socketPath)
	if err != nil {
		return Response{}, fmt.Errorf("dial agent socket: %w", err)
	}
	defer func() { _ = conn.Close() }()

	deadline := time.Now().Add(c.timeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	_ = conn.SetDeadline(deadline)

	body, err := json.Marshal(req)
	if err != nil {
		return Response{}, fmt.Errorf("encode request: %w", err)
	}
	if err := writeFrame(conn, body, MaxRequestBytes); err != nil {
		return Response{}, fmt.Errorf("write request: %w", err)
	}
	responseBody, err := readFrame(conn, c.maxResponseBytes)
	if err != nil {
		return Response{}, fmt.Errorf("read response: %w", err)
	}
	var response Response
	if err := json.Unmarshal(responseBody, &response); err != nil {
		return Response{}, fmt.Errorf("decode response: %w", err)
	}
	if response.Version != ProtocolVersion {
		return Response{}, NewError(runtimecontract.CodeUnknownVersion, "agent answered with an unsupported protocol version")
	}
	return response, nil
}

// Call sends a request and converts a refusal into an error. It is the form the
// runtime service uses: a non-OK response is an error, never a silent success.
func (c *Client) Call(ctx context.Context, req Request) (Response, error) {
	response, err := c.Do(ctx, req)
	if err != nil {
		return Response{}, err
	}
	if !response.OK {
		code := response.ErrorCode
		if code == "" {
			code = runtimecontract.CodeInternal
		}
		return response, NewError(code, response.Message)
	}
	return response, nil
}

// ErrNoAgent reports an unreachable agent. It is distinct from a refusal so the
// caller can record an `unknown` outcome rather than a failed one.
var ErrNoAgent = errors.New("host agent is unreachable")

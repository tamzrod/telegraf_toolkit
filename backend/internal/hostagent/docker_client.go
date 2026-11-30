package hostagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// dockerClient is a minimal Docker Engine API client over a Unix domain socket.
//
// It exists instead of the Docker SDK so the agent gains no new dependency and
// can only express the handful of endpoints the executor needs: there is no
// generic request method, so an allow-listed operation cannot be widened into a
// raw Docker proxy.
type dockerClient struct {
	http       *http.Client
	socketPath string
	base       string
}

func newDockerClient(socketPath string) *dockerClient {
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			dialer := &net.Dialer{Timeout: 10 * time.Second}
			return dialer.DialContext(ctx, "unix", socketPath)
		},
		MaxIdleConns:        4,
		IdleConnTimeout:     30 * time.Second,
		DisableCompression:  true,
		MaxIdleConnsPerHost: 2,
	}
	return &dockerClient{
		http:       &http.Client{Transport: transport, Timeout: 60 * time.Second},
		socketPath: socketPath,
		base:       "http://docker",
	}
}

// newDockerClientForServer returns a client against a test server, so the
// executor's Docker API handling can be exercised without a daemon.
func newDockerClientForServer(base string) *dockerClient {
	return &dockerClient{http: &http.Client{Timeout: 10 * time.Second}, base: base}
}

// dockerError is a bounded, sanitized Docker API failure.
type dockerError struct {
	Status int
	Body   string
}

func (e *dockerError) Error() string {
	return fmt.Sprintf("docker api status %d: %s", e.Status, e.Body)
}

// isDockerNotFound reports a 404 from the Docker API.
func isDockerNotFound(err error) bool {
	var de *dockerError
	return errors.As(err, &de) && de.Status == http.StatusNotFound
}

// isDockerConflict reports a 409 from the Docker API.
func isDockerConflict(err error) bool {
	var de *dockerError
	return errors.As(err, &de) && de.Status == http.StatusConflict
}

// jsonMarshal encodes a value for a Docker query parameter.
func jsonMarshal(value any) (string, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("encode docker filter: %w", err)
	}
	return string(encoded), nil
}

// do performs one Docker API call. body is encoded as JSON when non-nil; out is
// decoded from the response when non-nil.
func (c *dockerClient) do(ctx context.Context, method, path string, query url.Values, body any, out any) error {
	endpoint := c.base + path
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode docker request: %w", err)
		}
		reader = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, endpoint, reader)
	if err != nil {
		return fmt.Errorf("build docker request: %w", err)
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := c.http.Do(request)
	if err != nil {
		return fmt.Errorf("docker %s %s: %w", method, path, err)
	}
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode < 200 || response.StatusCode >= 300 {
		limited := io.LimitReader(response.Body, 512)
		message, _ := io.ReadAll(limited)
		return &dockerError{
			Status: response.StatusCode,
			Body:   strings.TrimSpace(string(message)),
		}
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, response.Body)
		return nil
	}
	if err := json.NewDecoder(response.Body).Decode(out); err != nil && err != io.EOF {
		return fmt.Errorf("decode docker response: %w", err)
	}
	return nil
}

// doStream performs a Docker API call and hands the response body to fn. The
// caller must stop reading; the body is closed afterwards.
func (c *dockerClient) doStream(ctx context.Context, method, path string, query url.Values, fn func(io.Reader) error) error {
	endpoint := c.base + path
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}
	request, err := http.NewRequestWithContext(ctx, method, endpoint, nil)
	if err != nil {
		return fmt.Errorf("build docker request: %w", err)
	}
	response, err := c.http.Do(request)
	if err != nil {
		return fmt.Errorf("docker %s %s: %w", method, path, err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		limited := io.LimitReader(response.Body, 512)
		message, _ := io.ReadAll(limited)
		return &dockerError{Status: response.StatusCode, Body: strings.TrimSpace(string(message))}
	}
	return fn(response.Body)
}

// Docker API payload shapes. Only the fields the executor reads or writes are
// modelled.

type dockerImageInspect struct {
	ID          string   `json:"Id"`
	RepoDigests []string `json:"RepoDigests"`
	RepoTags    []string `json:"RepoTags"`
}

type dockerContainerCreate struct {
	Image      string            `json:"Image"`
	Labels     map[string]string `json:"Labels"`
	Env        []string          `json:"Env"`
	User       string            `json:"User,omitempty"`
	WorkingDir string            `json:"WorkingDir,omitempty"`
	HostConfig dockerHostConfig  `json:"HostConfig"`
	// NetworkingConfig is deliberately empty: no caller-supplied network.
}

type dockerHostConfig struct {
	// Only the fields below are ever populated. There is deliberately no field
	// for devices, extra capabilities, host namespaces, mounts, links or port
	// bindings, so the executor cannot express them even if a caller tried.
	Binds             []string            `json:"Binds"`
	ReadonlyRootfs    bool                `json:"ReadonlyRootfs"`
	Tmpfs             map[string]string   `json:"Tmpfs,omitempty"`
	Privileged        bool                `json:"Privileged"`
	CapDrop           []string            `json:"CapDrop"`
	SecurityOpt       []string            `json:"SecurityOpt"`
	Memory            int64               `json:"Memory"`
	MemoryReservation int64               `json:"MemoryReservation"`
	NanoCpus          int64               `json:"NanoCpus"`
	PidsLimit         *int64              `json:"PidsLimit,omitempty"`
	Ulimits           []dockerUlimit      `json:"Ulimits,omitempty"`
	RestartPolicy     dockerRestartPolicy `json:"RestartPolicy"`
	LogConfig         dockerLogConfig     `json:"LogConfig"`
	NetworkMode       string              `json:"NetworkMode"`
}

type dockerUlimit struct {
	Name string `json:"Name"`
	Soft int64  `json:"Soft"`
	Hard int64  `json:"Hard"`
}

type dockerRestartPolicy struct {
	Name              string `json:"Name"`
	MaximumRetryCount int    `json:"MaximumRetryCount"`
}

type dockerLogConfig struct {
	Type   string            `json:"Type"`
	Config map[string]string `json:"Config"`
}

type dockerContainerInspect struct {
	ID      string   `json:"Id"`
	Name    string   `json:"Name"`
	Image   string   `json:"Image"`
	Created string   `json:"Created"`
	Path    string   `json:"Path"`
	Args    []string `json:"Args"`
	LogPath string   `json:"LogPath"`
	State   struct {
		Status     string `json:"Status"`
		Running    bool   `json:"Running"`
		Paused     bool   `json:"Paused"`
		Restarting bool   `json:"Restarting"`
		OOMKilled  bool   `json:"OOMKilled"`
		Dead       bool   `json:"Dead"`
		Pid        int    `json:"Pid"`
		ExitCode   int    `json:"ExitCode"`
		Error      string `json:"Error"`
		StartedAt  string `json:"StartedAt"`
		FinishedAt string `json:"FinishedAt"`
		Health     *struct {
			Status string `json:"Status"`
		} `json:"Health"`
	} `json:"State"`
	RestartCount int `json:"RestartCount"`
	Config       struct {
		Image  string            `json:"Image"`
		Labels map[string]string `json:"Labels"`
		Env    []string          `json:"Env"`
		User   string            `json:"User"`
	} `json:"Config"`
	HostConfig struct {
		Binds             []string            `json:"Binds"`
		Privileged        bool                `json:"Privileged"`
		CapDrop           []string            `json:"CapDrop"`
		CapAdd            []string            `json:"CapAdd"`
		ReadonlyRootfs    bool                `json:"ReadonlyRootfs"`
		NetworkMode       string              `json:"NetworkMode"`
		Devices           []any               `json:"Devices"`
		PidsLimit         *int64              `json:"PidsLimit"`
		Memory            int64               `json:"Memory"`
		MemoryReservation int64               `json:"MemoryReservation"`
		NanoCpus          int64               `json:"NanoCpus"`
		Ulimits           []dockerUlimit      `json:"Ulimits"`
		RestartPolicy     dockerRestartPolicy `json:"RestartPolicy"`
		LogConfig         dockerLogConfig     `json:"LogConfig"`
	} `json:"HostConfig"`
}

type dockerContainerSummary struct {
	ID      string            `json:"Id"`
	Names   []string          `json:"Names"`
	Image   string            `json:"Image"`
	State   string            `json:"State"`
	Status  string            `json:"Status"`
	Labels  map[string]string `json:"Labels"`
	Created int64             `json:"Created"`
}

type dockerStats struct {
	Read     string `json:"read"`
	CPUStats struct {
		CPUUsage struct {
			TotalUsage int64 `json:"total_usage"`
		} `json:"cpu_usage"`
	} `json:"cpu_stats"`
	MemoryStats struct {
		Usage int64 `json:"usage"`
		Limit int64 `json:"limit"`
	} `json:"memory_stats"`
	PidsStats struct {
		Current int64 `json:"current"`
	} `json:"pids_stats"`
	Networks map[string]struct {
		RxBytes int64 `json:"rx_bytes"`
		TxBytes int64 `json:"tx_bytes"`
	} `json:"networks"`
	BlkioStats struct {
		IoServiceBytesRecursive []struct {
			Op    string `json:"op"`
			Value int64  `json:"value"`
		} `json:"io_service_bytes_recursive"`
	} `json:"blkio_stats"`
}

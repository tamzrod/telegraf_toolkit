package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
)

// DockerExecutor implements the Executor interface using the Docker API.
// It enforces the operation allow-list, digest verification, ownership
// labels and non-privileged container constraints (contract §12-§13, §15).
type DockerExecutor struct {
	client *client.Client
	// allowedImages is the installation allow-list of image references
	// (name@sha256:digest). Only these images may be used.
	allowedImages map[string]bool
	// ownershipLabel is the label key used to mark Toolkit-managed containers.
	ownershipLabel string
	// ownershipValue is the label value for Toolkit-managed containers.
	ownershipValue string
}

// DockerConfig holds configuration for the Docker executor.
type DockerConfig struct {
	// DockerHost is the Docker daemon address (e.g. "unix:///var/run/docker.sock").
	DockerHost string
	// AllowedImages is the set of allowed image references (name@sha256:digest).
	AllowedImages []string
	// OwnershipLabel is the label key for Toolkit management (default "io.telegraf-toolkit/managed").
	OwnershipLabel string
	// OwnershipValue is the label value (default "true").
	OwnershipValue string
}

// NewDockerExecutor creates a Docker executor.
func NewDockerExecutor(cfg DockerConfig) (*DockerExecutor, error) {
	if cfg.DockerHost == "" {
		return nil, errors.New("docker host is required")
	}
	if len(cfg.AllowedImages) == 0 {
		return nil, errors.New("at least one allowed image is required")
	}
	if cfg.OwnershipLabel == "" {
		cfg.OwnershipLabel = "io.telegraf-toolkit/managed"
	}
	if cfg.OwnershipValue == "" {
		cfg.OwnershipValue = "true"
	}

	allowed := make(map[string]bool, len(cfg.AllowedImages))
	for _, img := range cfg.AllowedImages {
		// Normalize: trim spaces, ensure digest format.
		img = strings.TrimSpace(img)
		if img == "" {
			continue
		}
		// Must contain @sha256: digest.
		if !strings.Contains(img, "@sha256:") {
			return nil, fmt.Errorf("image reference %q must include a digest (@sha256:...)", img)
		}
		allowed[img] = true
	}
	if len(allowed) == 0 {
		return nil, errors.New("no valid allowed images")
	}

	cli, err := client.NewClientWithOpts(client.WithHost(cfg.DockerHost))
	if err != nil {
		return nil, fmt.Errorf("create docker client: %w", err)
	}

	return &DockerExecutor{
		client:         cli,
		allowedImages:  allowed,
		ownershipLabel: cfg.OwnershipLabel,
		ownershipValue: cfg.OwnershipValue,
	}, nil
}

// Close releases the Docker client connection.
func (d *DockerExecutor) Close() error {
	return d.client.Close()
}

// Execute performs an allow-listed Docker operation.
func (d *DockerExecutor) Execute(ctx context.Context, req Request) (Response, error) {
	switch req.Operation {
	case "agent.capabilities":
		return d.capabilities()
	case "agent.health":
		return d.health(ctx)
	case "runtime.inspect":
		return d.inspect(ctx, req)
	case "runtime.create":
		return d.create(ctx, req)
	case "runtime.replace":
		return d.replace(ctx, req)
	case "runtime.start":
		return d.start(ctx, req)
	case "runtime.stop":
		return d.stop(ctx, req)
	case "runtime.restart":
		return d.restart(ctx, req)
	case "runtime.remove":
		return d.remove(ctx, req)
	case "runtime.logs":
		return Response{OK: false, ErrorCode: "not-implemented", ErrorMsg: "logs not yet implemented"}, nil
	case "runtime.stats":
		return Response{OK: false, ErrorCode: "not-implemented", ErrorMsg: "stats not yet implemented"}, nil
	default:
		return Response{OK: false, ErrorCode: "operation-not-allowed", ErrorMsg: "unknown operation"}, nil
	}
}

func (d *DockerExecutor) capabilities() (Response, error) {
	caps := map[string]any{
		"operations": []string{
			"agent.capabilities", "agent.health",
			"runtime.inspect", "runtime.create", "runtime.replace",
			"runtime.start", "runtime.stop", "runtime.restart", "runtime.remove",
		},
		"version": ProtocolVersion,
	}
	body, _ := json.Marshal(caps)
	return Response{OK: true, Body: body}, nil
}

func (d *DockerExecutor) health(ctx context.Context) (Response, error) {
	_, err := d.client.Ping(ctx, client.PingOptions{})
	if err != nil {
		return Response{OK: false, ErrorCode: "daemon-unreachable", ErrorMsg: "docker daemon unreachable"}, nil
	}
	body, _ := json.Marshal(map[string]string{"status": "healthy"})
	return Response{OK: true, Body: body}, nil
}

func (d *DockerExecutor) inspect(ctx context.Context, req Request) (Response, error) {
	if req.RuntimeID == "" {
		return Response{OK: false, ErrorCode: "missing-runtime-id", ErrorMsg: "runtime_id is required"}, nil
	}

	// Find container by ownership label and runtime_id.
	filters := client.Filters{}.Add(d.ownershipLabel, d.ownershipValue)
	result, err := d.client.ContainerList(ctx, client.ContainerListOptions{
		Filters: filters,
		All:     true,
	})
	if err != nil {
		return Response{OK: false, ErrorCode: "inspect-failed", ErrorMsg: err.Error()}, nil
	}

	for _, c := range result.Items {
		if hasLabel(c.Labels, "io.telegraf-toolkit/runtime-id", req.RuntimeID) {
			body, _ := json.Marshal(map[string]any{
				"container_id": c.ID,
				"state":        c.State,
				"image":        c.Image,
				"labels":       c.Labels,
			})
			return Response{OK: true, Body: body}, nil
		}
	}

	return Response{OK: false, ErrorCode: "not-found", ErrorMsg: "runtime not found"}, nil
}

func (d *DockerExecutor) create(ctx context.Context, req Request) (Response, error) {
	var params createParams
	if err := json.Unmarshal(req.Body, &params); err != nil {
		return Response{OK: false, ErrorCode: "invalid-params", ErrorMsg: "malformed create parameters"}, nil
	}

	// Verify image is on the allow-list.
	if !d.allowedImages[params.Image] {
		return Response{OK: false, ErrorCode: "image-not-allowed", ErrorMsg: "image reference not on installation allow-list"}, nil
	}

	// Build container config with security constraints.
	labels := map[string]string{
		d.ownershipLabel:                 d.ownershipValue,
		"io.telegraf-toolkit/runtime-id": params.RuntimeID,
		"io.telegraf-toolkit/generation": fmt.Sprintf("%d", params.DesiredGeneration),
	}

	// Parse port bindings if present.
	var portBindings network.PortMap
	if len(params.PortBindings) > 0 {
		portBindings = make(network.PortMap)
		for containerPort, bindings := range params.PortBindings {
			port, err := network.ParsePort(containerPort)
			if err != nil {
				return Response{OK: false, ErrorCode: "invalid-params", ErrorMsg: fmt.Sprintf("invalid container port %q: %v", containerPort, err)}, nil
			}
			var hostBindings []network.PortBinding
			for _, b := range bindings {
				hostBindings = append(hostBindings, network.PortBinding{
					HostPort: b.HostPort,
				})
			}
			portBindings[port] = hostBindings
		}
	}

	// Parse restart policy.
	restartPolicy := container.RestartPolicy{
		Name: container.RestartPolicyDisabled,
	}
	if params.RestartPolicy != "" {
		restartPolicy.Name = container.RestartPolicyMode(params.RestartPolicy)
	}

	config := &container.Config{
		Image:  params.Image,
		Labels: labels,
	}

	hostConfig := &container.HostConfig{
		ReadonlyRootfs: true,
		Privileged:     false,
		RestartPolicy:  restartPolicy,
		Binds:          params.Binds,
		PortBindings:   portBindings,
	}

	// Create container.
	result, err := d.client.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name:       fmt.Sprintf("ttk-%s", params.RuntimeID),
		Config:     config,
		HostConfig: hostConfig,
	})
	if err != nil {
		return Response{OK: false, ErrorCode: "create-failed", ErrorMsg: err.Error()}, nil
	}

	// Start container.
	_, err = d.client.ContainerStart(ctx, result.ID, client.ContainerStartOptions{})
	if err != nil {
		return Response{OK: false, ErrorCode: "start-failed", ErrorMsg: err.Error()}, nil
	}

	body, _ := json.Marshal(map[string]string{
		"container_id": result.ID,
		"runtime_id":   params.RuntimeID,
	})
	return Response{OK: true, Body: body}, nil
}

func (d *DockerExecutor) replace(ctx context.Context, req Request) (Response, error) {
	// Replace = stop old + create new + start new.
	// For now, return not-implemented as it requires more complex orchestration.
	return Response{OK: false, ErrorCode: "not-implemented", ErrorMsg: "replace requires P5-005 reconciliation"}, nil
}

func (d *DockerExecutor) start(ctx context.Context, req Request) (Response, error) {
	containerID, err := d.findManagedContainer(ctx, req.RuntimeID)
	if err != nil {
		return Response{OK: false, ErrorCode: "not-found", ErrorMsg: err.Error()}, nil
	}

	_, err = d.client.ContainerStart(ctx, containerID, client.ContainerStartOptions{})
	if err != nil {
		return Response{OK: false, ErrorCode: "start-failed", ErrorMsg: err.Error()}, nil
	}

	body, _ := json.Marshal(map[string]string{"container_id": containerID, "state": "started"})
	return Response{OK: true, Body: body}, nil
}

func (d *DockerExecutor) stop(ctx context.Context, req Request) (Response, error) {
	containerID, err := d.findManagedContainer(ctx, req.RuntimeID)
	if err != nil {
		return Response{OK: false, ErrorCode: "not-found", ErrorMsg: err.Error()}, nil
	}

	timeout := 10 // default 10 second grace period
	_, err = d.client.ContainerStop(ctx, containerID, client.ContainerStopOptions{Timeout: &timeout})
	if err != nil {
		return Response{OK: false, ErrorCode: "stop-failed", ErrorMsg: err.Error()}, nil
	}

	body, _ := json.Marshal(map[string]string{"container_id": containerID, "state": "stopped"})
	return Response{OK: true, Body: body}, nil
}

func (d *DockerExecutor) restart(ctx context.Context, req Request) (Response, error) {
	containerID, err := d.findManagedContainer(ctx, req.RuntimeID)
	if err != nil {
		return Response{OK: false, ErrorCode: "not-found", ErrorMsg: err.Error()}, nil
	}

	timeout := 10
	_, err = d.client.ContainerRestart(ctx, containerID, client.ContainerRestartOptions{Timeout: &timeout})
	if err != nil {
		return Response{OK: false, ErrorCode: "restart-failed", ErrorMsg: err.Error()}, nil
	}

	body, _ := json.Marshal(map[string]string{"container_id": containerID, "state": "restarted"})
	return Response{OK: true, Body: body}, nil
}

func (d *DockerExecutor) remove(ctx context.Context, req Request) (Response, error) {
	containerID, err := d.findManagedContainer(ctx, req.RuntimeID)
	if err != nil {
		return Response{OK: false, ErrorCode: "not-found", ErrorMsg: err.Error()}, nil
	}

	// Verify container is stopped before removal.
	inspect, err := d.client.ContainerInspect(ctx, containerID, client.ContainerInspectOptions{})
	if err != nil {
		return Response{OK: false, ErrorCode: "inspect-failed", ErrorMsg: err.Error()}, nil
	}
	if inspect.Container.State != nil && inspect.Container.State.Running {
		return Response{OK: false, ErrorCode: "not-stopped", ErrorMsg: "container must be stopped before removal"}, nil
	}

	_, err = d.client.ContainerRemove(ctx, containerID, client.ContainerRemoveOptions{Force: false})
	if err != nil {
		return Response{OK: false, ErrorCode: "remove-failed", ErrorMsg: err.Error()}, nil
	}

	body, _ := json.Marshal(map[string]string{"container_id": containerID, "state": "removed"})
	return Response{OK: true, Body: body}, nil
}

func (d *DockerExecutor) findManagedContainer(ctx context.Context, runtimeID string) (string, error) {
	if runtimeID == "" {
		return "", errors.New("runtime_id is required")
	}

	filters := client.Filters{}.Add(d.ownershipLabel, d.ownershipValue)
	result, err := d.client.ContainerList(ctx, client.ContainerListOptions{
		Filters: filters,
		All:     true,
	})
	if err != nil {
		return "", err
	}

	for _, c := range result.Items {
		if hasLabel(c.Labels, "io.telegraf-toolkit/runtime-id", runtimeID) {
			return c.ID, nil
		}
	}
	return "", fmt.Errorf("no managed container found for runtime %s", runtimeID)
}

// --- Helper types and functions ---

type createParams struct {
	RuntimeID         string                       `json:"runtime_id"`
	DesiredGeneration int                          `json:"desired_generation"`
	Image             string                       `json:"image"`
	ConfigDigest      string                       `json:"config_digest"`
	RestartPolicy     string                       `json:"restart_policy"`
	Binds             []string                     `json:"binds"`
	PortBindings      map[string][]PortBindingSpec `json:"port_bindings"`
}

type PortBindingSpec struct {
	HostPort string `json:"host_port"`
}

func boolPtr(b bool) *bool { return &b }

func hasLabel(labels map[string]string, key, value string) bool {
	v, ok := labels[key]
	return ok && v == value
}
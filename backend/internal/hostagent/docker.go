package hostagent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/tamzrod/telegraf_toolkit/backend/internal/runtimecontract"
)

// Toolkit ownership labels. A container without them is never adopted, started,
// stopped, replaced or removed (runtime contract section 3).
const (
	LabelManaged      = "io.telegraf-toolkit.managed"
	LabelRuntimeID    = "io.telegraf-toolkit.runtime-id"
	LabelAgentID      = "io.telegraf-toolkit.agent-id"
	LabelGeneration   = "io.telegraf-toolkit.generation"
	LabelConfigDigest = "io.telegraf-toolkit.config-digest"
	LabelRevisionID   = "io.telegraf-toolkit.revision-id"
	// LabelLogMaxBytes and LabelLogMaxFiles record the declared log budget so an
	// observation can prove the driver is holding it.
	LabelLogMaxBytes = "io.telegraf-toolkit.log-max-bytes"
	LabelLogMaxFiles = "io.telegraf-toolkit.log-max-files"
)

// Container and config layout constants.
const (
	containerPrefix = "telegraf-toolkit-"
	// containerConfigPath is where the rendered configuration is mounted inside
	// the collector container. It is read-only.
	containerConfigPath = "/etc/telegraf/telegraf.conf"
	// runtimeConfigDirMode and runtimeConfigFileMode are the contract modes for
	// the per-runtime configuration directory and file (section 14.1).
	runtimeConfigDirMode  = os.FileMode(0o700)
	runtimeConfigFileMode = os.FileMode(0o400)
)

// DefaultRuntimeUID and DefaultRuntimeGID are the unprivileged "telegraf"
// account baked into the pinned official image.
const (
	DefaultRuntimeUID = 999
	DefaultRuntimeGID = 999
)

// tmpfsMagic is the statfs f_type of a tmpfs filesystem.
const tmpfsMagic = 0x01021994

// DockerConfig configures the Docker executor.
type DockerConfig struct {
	// SocketPath is the Docker Engine socket. Only this process holds it.
	SocketPath string
	// AgentID identifies this agent in ownership labels.
	AgentID string
	// AllowList is the approved, digest-pinned runtime image set.
	AllowList ImageAllowList
	// ConfigRoot is the tmpfs-backed directory that holds per-runtime
	// configuration. It must be on a tmpfs; a disk-backed root is refused.
	ConfigRoot string
	// NetworkMode is the fixed installation network mode. An empty value
	// defaults to "bridge". Callers cannot choose a network.
	NetworkMode string
	// RuntimeUID and RuntimeGID run the collector unprivileged, matching the
	// official image's own "telegraf" account. The rendered configuration is
	// owned by that account so the container needs no capability to read it.
	// Zero means the default 999:999 baked into the pinned image.
	RuntimeUID int
	RuntimeGID int
	// CapacityFraction is the share of host memory this agent will commit to
	// runtimes. Zero means DefaultCapacityFraction. Admission refuses a create
	// that would exceed it, or the host CPU count, rather than overcommitting.
	CapacityFraction float64
	// Clock is overridable in tests.
	Clock func() time.Time
}

// DockerExecutor implements Executor against the Docker Engine API. It is the
// only component in the Toolkit with Docker access.
type DockerExecutor struct {
	cfg    DockerConfig
	client *dockerClient

	mu       sync.Mutex
	sequence int64
	// secrets holds the resolved secret values of the last applied
	// configuration per runtime, in memory only, so log lines can be redacted.
	// It is never persisted and never logged.
	secrets map[string][]string
}

// NewDockerExecutor validates the configuration and returns an executor.
func NewDockerExecutor(cfg DockerConfig) (*DockerExecutor, error) {
	if strings.TrimSpace(cfg.SocketPath) == "" {
		return nil, errors.New("docker socket path is required")
	}
	if strings.TrimSpace(cfg.AgentID) == "" {
		return nil, errors.New("agent id is required")
	}
	if err := cfg.AllowList.Validate(); err != nil {
		return nil, fmt.Errorf("image allow-list: %w", err)
	}
	if strings.TrimSpace(cfg.ConfigRoot) == "" {
		return nil, errors.New("runtime configuration root is required")
	}
	if !filepath.IsAbs(cfg.ConfigRoot) {
		return nil, errors.New("runtime configuration root must be an absolute path")
	}
	if err := ensureTmpfs(cfg.ConfigRoot); err != nil {
		return nil, err
	}
	if cfg.NetworkMode == "" {
		cfg.NetworkMode = "bridge"
	}
	if cfg.NetworkMode == "host" || cfg.NetworkMode == "container" {
		return nil, fmt.Errorf("network mode %q is refused: a collector must not share the host network namespace", cfg.NetworkMode)
	}
	if cfg.RuntimeUID == 0 && cfg.RuntimeGID == 0 {
		cfg.RuntimeUID, cfg.RuntimeGID = DefaultRuntimeUID, DefaultRuntimeGID
	}
	if cfg.RuntimeUID <= 0 || cfg.RuntimeGID <= 0 {
		return nil, errors.New("runtime uid and gid must be positive: the collector runs unprivileged")
	}
	if cfg.Clock == nil {
		cfg.Clock = func() time.Time { return time.Now().UTC() }
	}
	if cfg.CapacityFraction <= 0 || cfg.CapacityFraction > 1 {
		cfg.CapacityFraction = DefaultCapacityFraction
	}
	return &DockerExecutor{
		cfg:     cfg,
		client:  newDockerClient(cfg.SocketPath),
		secrets: map[string][]string{},
	}, nil
}

// ensureTmpfs creates the configuration root and verifies it is on a tmpfs, so
// a rendered configuration carrying a secret is not written to disk (contract
// section 14.1 open decision, resolved to a tmpfs requirement).
func ensureTmpfs(root string) error {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return fmt.Errorf("create runtime configuration root: %w", err)
	}
	var stat syscall.Statfs_t
	if err := syscall.Statfs(root, &stat); err != nil {
		return fmt.Errorf("stat runtime configuration root: %w", err)
	}
	if stat.Type != tmpfsMagic {
		return fmt.Errorf("runtime configuration root %s is not on a tmpfs (fs type %#x); refusing to write rendered configuration to disk", root, stat.Type)
	}
	return nil
}

// Capabilities reports the executor identity and the approved images.
func (e *DockerExecutor) Capabilities(context.Context) (Capabilities, error) {
	return Capabilities{
		AgentID:        e.cfg.AgentID,
		Protocol:       ProtocolVersion,
		Operations:     allowedOperationNames(),
		ImageAllowList: e.cfg.AllowList.References(),
		Executor:       "docker",
	}, nil
}

// Create creates and starts one managed container.
func (e *DockerExecutor) Create(ctx context.Context, spec CreateSpec) (Outcome, error) {
	return e.apply(ctx, spec, false)
}

// Replace creates the new generation, proves it converged and only then removes
// the previous container (contract section 6.4).
func (e *DockerExecutor) Replace(ctx context.Context, spec CreateSpec) (Outcome, error) {
	return e.apply(ctx, spec, true)
}

func (e *DockerExecutor) apply(ctx context.Context, spec CreateSpec, replace bool) (Outcome, error) {
	image, err := runtimecontract.ParseImageReference(spec.Image)
	if err != nil {
		return Outcome{}, NewError(runtimecontract.CodeImageNotAllowed, err.Error())
	}
	if err := e.cfg.AllowList.Verify(image); err != nil {
		return Outcome{}, NewError(runtimecontract.CodeImageNotAllowed, err.Error())
	}
	if err := e.verifyLocalImage(ctx, image); err != nil {
		return Outcome{}, err
	}
	if err := spec.Budget.Validate(); err != nil {
		return Outcome{}, NewError(runtimecontract.CodeBudgetExceeded, err.Error())
	}
	if err := spec.RestartPolicy.Validate(); err != nil {
		return Outcome{}, NewError(runtimecontract.CodeInvalidRequest, err.Error())
	}
	if err := spec.LogBudget.Validate(); err != nil {
		return Outcome{}, NewError(runtimecontract.CodeInvalidRequest, err.Error())
	}
	if len(spec.Config) == 0 || runtimecontract.ConfigDigest(spec.Config) != spec.ConfigDigest {
		return Outcome{}, NewError(runtimecontract.CodeDigestMismatch, "configuration does not match config_digest")
	}

	existing, err := e.findRuntimeContainer(ctx, spec.RuntimeID)
	if err != nil {
		return Outcome{}, err
	}
	if existing != nil {
		if !isManagedByAgent(existing.Labels, spec.RuntimeID, e.cfg.AgentID) {
			return Outcome{}, NewError(runtimecontract.CodeUnmanagedContainer, "an unmanaged or foreign-agent container already uses this runtime id")
		}
		if !replace {
			// A duplicate create delivery: if the existing container already
			// carries this configuration and generation it is the same side
			// effect, otherwise the create conflicts.
			if labelInt(existing.Labels, LabelGeneration) == spec.Generation &&
				existing.Labels[LabelConfigDigest] == spec.ConfigDigest {
				observation, err := e.observe(ctx, existing)
				if err != nil {
					return Outcome{}, err
				}
				return Outcome{OperationID: e.nextOperationID(spec.RuntimeID), Observation: &observation}, nil
			}
			return Outcome{}, NewError(runtimecontract.CodeConflict, "runtime already exists with a different configuration")
		}
		// Fencing: a container of a newer generation must not be replaced by an
		// older request.
		if current := labelInt(existing.Labels, LabelGeneration); current > spec.Generation {
			return Outcome{}, NewError(runtimecontract.CodeStaleGeneration,
				fmt.Sprintf("container generation %d is newer than the requested %d", current, spec.Generation))
		}
	}

	if err := e.admit(ctx, spec, existing); err != nil {
		return Outcome{}, err
	}

	configPath, err := e.writeRuntimeConfig(spec)
	if err != nil {
		return Outcome{}, err
	}

	name := e.containerName(spec.RuntimeID, spec.Generation)
	created, err := e.createContainer(ctx, name, spec, image, configPath)
	if err != nil {
		_ = os.Remove(configPath)
		return Outcome{}, err
	}
	if err := e.startContainer(ctx, created.ID); err != nil {
		_ = e.removeContainer(ctx, created.ID, true)
		return Outcome{}, err
	}

	observation, err := e.awaitConvergence(ctx, created.ID, spec, image)
	if err != nil {
		// The new container did not converge. Leave the previous one untouched
		// and remove the failed attempt.
		_ = e.removeContainer(ctx, created.ID, true)
		return Outcome{}, err
	}

	if existing != nil && existing.ID != created.ID {
		// Only now, with the replacement proven, is the old container removed.
		_ = e.stopContainer(ctx, existing.ID, 10)
		if err := e.removeContainer(ctx, existing.ID, true); err != nil {
			return Outcome{}, err
		}
	}
	e.rememberSecrets(spec)
	return Outcome{OperationID: e.nextOperationID(spec.RuntimeID), Observation: &observation}, nil
}

// admit refuses a create the host cannot accommodate (contract section 9).
// Capacity is checked against the host's own CPU count and a bounded share of
// its memory, minus what the other managed runtimes of this agent already
// commit. An over-budget request is refused, never silently overcommitted.
func (e *DockerExecutor) admit(ctx context.Context, spec CreateSpec, existing *dockerContainerSummary) error {
	var info struct {
		NCPU     int   `json:"NCPU"`
		MemTotal int64 `json:"MemTotal"`
	}
	if err := e.client.do(ctx, "GET", "/info", nil, nil, &info); err != nil {
		return NewError(runtimecontract.CodeUnavailable, "read host capacity: "+err.Error())
	}
	if info.NCPU <= 0 || info.MemTotal <= 0 {
		return NewError(runtimecontract.CodeUnavailable, "the host did not report its capacity; refusing to deploy blind")
	}
	usedMemory, usedCPU, err := e.committedCapacity(ctx, spec.RuntimeID, existing)
	if err != nil {
		return err
	}
	memoryCeiling := int64(float64(info.MemTotal) * e.cfg.CapacityFraction)
	if usedMemory+spec.Budget.MemoryBytes > memoryCeiling {
		return NewError(runtimecontract.CodeBudgetExceeded,
			fmt.Sprintf("memory budget %d bytes would exceed the host capacity share (%d of %d bytes already committed)",
				spec.Budget.MemoryBytes, usedMemory, memoryCeiling))
	}
	cpuCeiling := int64(info.NCPU) * 1_000_000_000
	if usedCPU+spec.Budget.NanoCPUs > cpuCeiling {
		return NewError(runtimecontract.CodeBudgetExceeded,
			fmt.Sprintf("cpu budget %d nanocpus would exceed the host capacity (%d of %d already committed)",
				spec.Budget.NanoCPUs, usedCPU, cpuCeiling))
	}
	return nil
}

// committedCapacity sums the budgets the agent's other running runtimes reserve.
// The runtime being deployed is excluded, so a replacement is judged against
// the rest of the host rather than against itself.
func (e *DockerExecutor) committedCapacity(ctx context.Context, runtimeID string, existing *dockerContainerSummary) (int64, int64, error) {
	filters, err := jsonFilter(map[string][]string{
		"label":  {LabelManaged + "=true", LabelAgentID + "=" + e.cfg.AgentID},
		"status": {"running"},
	})
	if err != nil {
		return 0, 0, NewError(runtimecontract.CodeInternal, err.Error())
	}
	var containers []dockerContainerSummary
	query := url.Values{"filters": []string{filters}}
	if err := e.client.do(ctx, "GET", "/containers/json", query, nil, &containers); err != nil {
		return 0, 0, NewError(runtimecontract.CodeInternal, "list running containers: "+err.Error())
	}
	var memory, cpu int64
	for _, container := range containers {
		if container.Labels[LabelRuntimeID] == runtimeID || (existing != nil && container.ID == existing.ID) {
			continue
		}
		var inspected dockerContainerInspect
		if err := e.client.do(ctx, "GET", "/containers/"+container.ID+"/json", nil, nil, &inspected); err != nil {
			return 0, 0, NewError(runtimecontract.CodeInternal, "inspect running container: "+err.Error())
		}
		memory += inspected.HostConfig.Memory
		cpu += inspected.HostConfig.NanoCpus
	}
	return memory, cpu, nil
}

// awaitConvergence polls until the new container is running with the desired
// configuration and image digest, so a replacement is only proven once it
// actually converged (contract section 6.4).
func (e *DockerExecutor) awaitConvergence(ctx context.Context, containerID string, spec CreateSpec, image runtimecontract.ImageReference) (runtimecontract.Observation, error) {
	deadline := time.Now().Add(10 * time.Second)
	// settleWindow requires the container to stay running, so a collector that
	// starts and immediately exits on a bad configuration is not mistaken for a
	// converged replacement.
	const settleWindow = 800 * time.Millisecond
	var settledAt time.Time
	for {
		observation, err := e.observeContainerID(ctx, containerID)
		if err != nil {
			return observation, err
		}
		converged := observation.Managed &&
			observation.ConfigDigest == spec.ConfigDigest &&
			observation.ImageDigest == image.Digest
		if converged && observation.State == runtimecontract.StateRunning {
			if settledAt.IsZero() {
				settledAt = time.Now()
			}
			if time.Since(settledAt) >= settleWindow {
				return observation, nil
			}
		} else {
			settledAt = time.Time{}
			if observation.State == runtimecontract.StateFailed && observation.ExitCode != 0 {
				return observation, NewError(runtimecontract.CodeInternal,
					fmt.Sprintf("the new container exited with status %d during start", observation.ExitCode))
			}
		}
		if time.Now().After(deadline) {
			return observation, NewError(runtimecontract.CodeInternal, "the new container did not converge within the start window")
		}
		select {
		case <-ctx.Done():
			return observation, NewError(runtimecontract.CodeUnavailable, "the start was cancelled")
		case <-time.After(150 * time.Millisecond):
		}
	}
}

func (e *DockerExecutor) verifyLocalImage(ctx context.Context, image runtimecontract.ImageReference) error {
	var inspected dockerImageInspect
	if err := e.client.do(ctx, "GET", "/images/"+url.PathEscape(image.String())+"/json", nil, nil, &inspected); err != nil {
		if isDockerNotFound(err) {
			return NewError(runtimecontract.CodeImageNotAllowed, "the approved image is not present locally; the agent does not pull images")
		}
		return NewError(runtimecontract.CodeInternal, "image verification failed: "+err.Error())
	}
	for _, repoDigest := range inspected.RepoDigests {
		if strings.HasSuffix(repoDigest, "@"+image.Digest) {
			return nil
		}
	}
	return NewError(runtimecontract.CodeDigestMismatch,
		fmt.Sprintf("local image digest does not match the allow-list digest %s", image.Digest))
}

func (e *DockerExecutor) writeRuntimeConfig(spec CreateSpec) (string, error) {
	// Per-generation configuration path: {ConfigRoot}/{runtimeID}/g{generation}/telegraf.conf
	// This ensures each generation has an immutable configuration directory and
	// a failed replacement does not touch the previous generation's config (PM-007).
	dir := filepath.Join(e.cfg.ConfigRoot, spec.RuntimeID, fmt.Sprintf("g%d", spec.Generation))
	if err := os.MkdirAll(dir, runtimeConfigDirMode); err != nil {
		return "", NewError(runtimecontract.CodeInternal, "create runtime configuration directory: "+err.Error())
	}
	if err := os.Chmod(dir, runtimeConfigDirMode); err != nil {
		return "", NewError(runtimecontract.CodeInternal, "set runtime configuration directory mode: "+err.Error())
	}
	path := filepath.Join(dir, "telegraf.conf")
	temp := path + ".tmp"
	file, err := os.OpenFile(temp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, runtimeConfigFileMode)
	if err != nil {
		return "", NewError(runtimecontract.CodeInternal, "write runtime configuration: "+err.Error())
	}
	if _, err := file.Write(spec.Config); err != nil {
		_ = file.Close()
		_ = os.Remove(temp)
		return "", NewError(runtimecontract.CodeInternal, "write runtime configuration: "+err.Error())
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		_ = os.Remove(temp)
		return "", NewError(runtimecontract.CodeInternal, "flush runtime configuration: "+err.Error())
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(temp)
		return "", NewError(runtimecontract.CodeInternal, "close runtime configuration: "+err.Error())
	}
	if err := os.Chmod(temp, runtimeConfigFileMode); err != nil {
		_ = os.Remove(temp)
		return "", NewError(runtimecontract.CodeInternal, "set runtime configuration mode: "+err.Error())
	}
	// The collector runs unprivileged, so the file is owned by the runtime
	// account and still unreadable by anyone else.
	if err := os.Chown(temp, e.cfg.RuntimeUID, e.cfg.RuntimeGID); err != nil {
		_ = os.Remove(temp)
		return "", NewError(runtimecontract.CodeInternal,
			"the agent cannot assign the runtime configuration to the collector account: "+err.Error())
	}
	if err := os.Rename(temp, path); err != nil {
		_ = os.Remove(temp)
		return "", NewError(runtimecontract.CodeInternal, "install runtime configuration: "+err.Error())
	}
	return path, nil
}

func (e *DockerExecutor) createContainer(ctx context.Context, name string, spec CreateSpec, image runtimecontract.ImageReference, configPath string) (dockerContainerSummary, error) {
	pids := spec.Budget.PidsLimit
	body := dockerContainerCreate{
		Image:  image.String(),
		Labels: e.labels(spec),
		// No environment: a credential delivered through the environment is
		// visible through docker inspect and is refused by the contract.
		Env:  []string{},
		User: fmt.Sprintf("%d:%d", e.cfg.RuntimeUID, e.cfg.RuntimeGID),
		HostConfig: dockerHostConfig{
			Binds:             []string{configPath + ":" + containerConfigPath + ":ro"},
			ReadonlyRootfs:    true,
			Tmpfs:             map[string]string{"/tmp": "rw,noexec,nosuid,size=16m"},
			Privileged:        false,
			CapDrop:           []string{"ALL"},
			SecurityOpt:       []string{"no-new-privileges:true"},
			Memory:            spec.Budget.MemoryBytes,
			MemoryReservation: spec.Budget.MemoryReservationBytes,
			NanoCpus:          spec.Budget.NanoCPUs,
			PidsLimit:         &pids,
			Ulimits:           []dockerUlimit{{Name: "nofile", Soft: spec.Budget.OpenFilesLimit, Hard: spec.Budget.OpenFilesLimit}},
			RestartPolicy:     dockerRestartPolicy{Name: spec.RestartPolicy.Policy, MaximumRetryCount: spec.RestartPolicy.MaxRetries},
			LogConfig: dockerLogConfig{
				Type: spec.LogBudget.Driver,
				Config: map[string]string{
					"max-size": strconv.FormatInt(spec.LogBudget.MaxBytes, 10),
					"max-file": strconv.Itoa(spec.LogBudget.MaxFiles),
				},
			},
			NetworkMode: e.cfg.NetworkMode,
		},
	}
	var created struct {
		ID       string   `json:"Id"`
		Warnings []string `json:"Warnings"`
	}
	query := url.Values{"name": []string{name}}
	if err := e.client.do(ctx, "POST", "/containers/create", query, body, &created); err != nil {
		if isDockerConflict(err) {
			return dockerContainerSummary{}, NewError(runtimecontract.CodeConflict, "a container with the managed name already exists")
		}
		return dockerContainerSummary{}, NewError(runtimecontract.CodeInternal, "create container: "+err.Error())
	}
	return dockerContainerSummary{ID: created.ID, Names: []string{"/" + name}, Labels: body.Labels}, nil
}

func (e *DockerExecutor) labels(spec CreateSpec) map[string]string {
	return map[string]string{
		LabelManaged:      "true",
		LabelRuntimeID:    spec.RuntimeID,
		LabelAgentID:      e.cfg.AgentID,
		LabelGeneration:   strconv.Itoa(spec.Generation),
		LabelConfigDigest: spec.ConfigDigest,
		LabelRevisionID:   "",
		LabelLogMaxBytes:  strconv.FormatInt(spec.LogBudget.MaxBytes, 10),
		LabelLogMaxFiles:  strconv.Itoa(spec.LogBudget.MaxFiles),
	}
}

func (e *DockerExecutor) containerName(runtimeID string, generation int) string {
	return fmt.Sprintf("%s%s-g%d", containerPrefix, runtimeID, generation)
}

// findRuntimeContainer returns the highest-generation managed container for a
// runtime, or nil. It queries by the Toolkit runtime label AND the agent ID, so
// an unmanaged container or a container belonging to a different agent
// installation is never returned as "the" container (PM-006, runtime contract §3).
func (e *DockerExecutor) findRuntimeContainer(ctx context.Context, runtimeID string) (*dockerContainerSummary, error) {
	filters, err := jsonFilter(map[string][]string{
		"label": {
			LabelRuntimeID + "=" + runtimeID,
			LabelAgentID + "=" + e.cfg.AgentID,
		},
	})
	if err != nil {
		return nil, NewError(runtimecontract.CodeInternal, err.Error())
	}
	var containers []dockerContainerSummary
	query := url.Values{"all": []string{"1"}, "filters": []string{filters}}
	if err := e.client.do(ctx, "GET", "/containers/json", query, nil, &containers); err != nil {
		return nil, NewError(runtimecontract.CodeInternal, "list containers: "+err.Error())
	}
	var selected *dockerContainerSummary
	for i := range containers {
		candidate := containers[i]
		if !isManagedByAgent(candidate.Labels, runtimeID, e.cfg.AgentID) {
			continue
		}
		if selected == nil || labelInt(candidate.Labels, LabelGeneration) > labelInt(selected.Labels, LabelGeneration) {
			selected = &candidate
		}
	}
	return selected, nil
}

func jsonFilter(values map[string][]string) (string, error) {
	// The Docker API accepts a JSON-encoded filter map as a query parameter.
	encoded, err := jsonMarshal(values)
	if err != nil {
		return "", err
	}
	return encoded, nil
}

// Inspect returns the observation for a runtime. It never infers state: a
// runtime with no managed container is reported as unknown.
func (e *DockerExecutor) Inspect(ctx context.Context, runtimeID string) (Outcome, error) {
	container, err := e.findRuntimeContainer(ctx, runtimeID)
	if err != nil {
		return Outcome{}, err
	}
	if container == nil {
		observation := runtimecontract.Observation{
			RuntimeID: runtimeID, AgentID: e.cfg.AgentID,
			ObservedAt: e.cfg.Clock(), State: runtimecontract.StateUnknown,
			AgentSequence: e.nextSequence(),
		}
		return Outcome{Observation: &observation}, nil
	}
	observation, err := e.observe(ctx, container)
	if err != nil {
		return Outcome{}, err
	}
	return Outcome{Observation: &observation}, nil
}

func (e *DockerExecutor) observe(ctx context.Context, container *dockerContainerSummary) (runtimecontract.Observation, error) {
	return e.observeContainerID(ctx, container.ID)
}

func (e *DockerExecutor) observeContainerID(ctx context.Context, containerID string) (runtimecontract.Observation, error) {
	var inspected dockerContainerInspect
	if err := e.client.do(ctx, "GET", "/containers/"+containerID+"/json", nil, nil, &inspected); err != nil {
		if isDockerNotFound(err) {
			return runtimecontract.Observation{State: runtimecontract.StateUnknown}, nil
		}
		return runtimecontract.Observation{}, NewError(runtimecontract.CodeInternal, "inspect container: "+err.Error())
	}

	runtimeID := inspected.Config.Labels[LabelRuntimeID]
	observation := runtimecontract.Observation{
		RuntimeID:     runtimeID,
		AgentID:       e.cfg.AgentID,
		ContainerID:   inspected.ID,
		ObservedAt:    e.cfg.Clock(),
		RestartCount:  inspected.RestartCount,
		ExitCode:      inspected.State.ExitCode,
		LastError:     runtimecontract.Sanitize(inspected.State.Error),
		AgentSequence: e.nextSequence(),
		Managed:       isManaged(inspected.Config.Labels, runtimeID),
	}
	if inspected.State.Health != nil {
		observation.Health = inspected.State.Health.Status
	}
	if started, err := time.Parse(time.RFC3339Nano, inspected.State.StartedAt); err == nil {
		observation.StartedAt = started
	}
	if image, err := runtimecontract.ParseImageReference(inspected.Config.Image); err == nil {
		observation.ImageDigest = image.Digest
	}
	// The observed configuration digest is recomputed from the file this agent
	// manages, so a modified file is detected rather than trusted from a label.
	// Read from the per-generation config path (PM-007).
	if observation.Managed {
		generation := labelInt(inspected.Config.Labels, LabelGeneration)
		if digest, err := e.configFileDigest(runtimeID, generation); err == nil {
			observation.ConfigDigest = digest
		}
	}
	observation.LogVolumeBytes = e.logVolume(inspected.LogPath)
	switch {
	case inspected.State.Running:
		switch {
		case inspected.State.Restarting:
			observation.State = runtimecontract.StateDegraded
		case observation.Health == "unhealthy":
			observation.State = runtimecontract.StateDegraded
		default:
			observation.State = runtimecontract.StateRunning
		}
	case inspected.State.Dead:
		observation.State = runtimecontract.StateFailed
	case inspected.State.Status == "created":
		observation.State = runtimecontract.StatePending
	case inspected.State.ExitCode == 0:
		observation.State = runtimecontract.StateStopped
	default:
		observation.State = runtimecontract.StateFailed
	}
	// A runtime whose log volume has outgrown its declared budget is a failure,
	// not an accepted state: the driver is no longer holding the bound and the
	// host disk is at risk.
	if ceiling := logBudgetCeiling(inspected.Config.Labels); ceiling > 0 && observation.LogVolumeBytes > ceiling {
		observation.State = runtimecontract.StateFailed
		observation.LastError = "log-budget-exceeded"
	}
	return observation, nil
}

// logBudgetCeiling is the maximum log volume the recorded budget allows, or
// zero when the container carries no recorded budget.
func logBudgetCeiling(labels map[string]string) int64 {
	maxBytes := int64(labelInt(labels, LabelLogMaxBytes))
	maxFiles := labelInt(labels, LabelLogMaxFiles)
	if maxBytes <= 0 || maxFiles <= 0 {
		return 0
	}
	return maxBytes * int64(maxFiles)
}

func (e *DockerExecutor) configFileDigest(runtimeID string, generation int) (string, error) {
	// Read from the per-generation config path: {ConfigRoot}/{runtimeID}/g{generation}/telegraf.conf
	content, err := os.ReadFile(filepath.Join(e.cfg.ConfigRoot, runtimeID, fmt.Sprintf("g%d", generation), "telegraf.conf"))
	if err != nil {
		return "", err
	}
	return runtimecontract.ConfigDigest(content), nil
}

// logVolume sums the container log file and its rotations, best effort.
func (e *DockerExecutor) logVolume(logPath string) int64 {
	if logPath == "" {
		return 0
	}
	var total int64
	if info, err := os.Stat(logPath); err == nil {
		total += info.Size()
	}
	matches, _ := filepath.Glob(logPath + ".*")
	sort.Strings(matches)
	for _, match := range matches {
		if info, err := os.Stat(match); err == nil {
			total += info.Size()
		}
	}
	return total
}

// Start starts a managed container.
func (e *DockerExecutor) Start(ctx context.Context, target Target) (Outcome, error) {
	container, err := e.requireManaged(ctx, target)
	if err != nil {
		return Outcome{}, err
	}
	if err := e.startContainer(ctx, container.ID); err != nil {
		return Outcome{}, err
	}
	observation, err := e.observeContainerID(ctx, container.ID)
	if err != nil {
		return Outcome{}, err
	}
	return Outcome{OperationID: e.nextOperationID(target.RuntimeID), Observation: &observation}, nil
}

// Stop stops a managed container with a bounded grace period.
func (e *DockerExecutor) Stop(ctx context.Context, target Target, graceSeconds int) (Outcome, error) {
	container, err := e.requireManaged(ctx, target)
	if err != nil {
		return Outcome{}, err
	}
	if err := e.stopContainer(ctx, container.ID, graceSeconds); err != nil {
		return Outcome{}, err
	}
	observation, err := e.observeContainerID(ctx, container.ID)
	if err != nil {
		return Outcome{}, err
	}
	return Outcome{OperationID: e.nextOperationID(target.RuntimeID), Observation: &observation}, nil
}

// Restart restarts a managed container.
func (e *DockerExecutor) Restart(ctx context.Context, target Target) (Outcome, error) {
	container, err := e.requireManaged(ctx, target)
	if err != nil {
		return Outcome{}, err
	}
	query := url.Values{"t": []string{"10"}}
	if err := e.client.do(ctx, "POST", "/containers/"+container.ID+"/restart", query, nil, nil); err != nil {
		return Outcome{}, NewError(runtimecontract.CodeInternal, "restart container: "+err.Error())
	}
	observation, err := e.observeContainerID(ctx, container.ID)
	if err != nil {
		return Outcome{}, err
	}
	return Outcome{OperationID: e.nextOperationID(target.RuntimeID), Observation: &observation}, nil
}

// Remove removes a stopped managed container and its managed configuration.
func (e *DockerExecutor) Remove(ctx context.Context, target Target) (Outcome, error) {
	container, err := e.requireManaged(ctx, target)
	if err != nil {
		return Outcome{}, err
	}
	var inspected dockerContainerInspect
	if err := e.client.do(ctx, "GET", "/containers/"+container.ID+"/json", nil, nil, &inspected); err != nil {
		return Outcome{}, NewError(runtimecontract.CodeInternal, "inspect container: "+err.Error())
	}
	if inspected.State.Running {
		return Outcome{}, NewError(runtimecontract.CodeNotStopped, "the runtime is still running; stop it before removal")
	}
	if err := e.removeContainer(ctx, container.ID, true); err != nil {
		return Outcome{}, err
	}
	generation := labelInt(container.Labels, LabelGeneration)
	if err := e.removeRuntimeConfig(target.RuntimeID, generation); err != nil {
		return Outcome{}, err
	}
	e.forgetSecrets(target.RuntimeID)
	observation := runtimecontract.Observation{
		RuntimeID: target.RuntimeID, AgentID: e.cfg.AgentID, ObservedAt: e.cfg.Clock(),
		State: runtimecontract.StateUnknown, AgentSequence: e.nextSequence(),
	}
	return Outcome{OperationID: e.nextOperationID(target.RuntimeID), Observation: &observation}, nil
}

// Logs returns a bounded log tail with secret values redacted. The response is
// bounded by lines, bytes and, for a follow stream, duration; each bound that
// stops the response marks it truncated.
func (e *DockerExecutor) Logs(ctx context.Context, runtimeID string, req LogRequest) (Outcome, error) {
	container, err := e.requireManagedRuntime(ctx, runtimeID)
	if err != nil {
		return Outcome{}, err
	}
	tail := req.TailLines
	if tail <= 0 || tail > MaxLogTailLines {
		tail = MaxLogTailLines
	}
	query := url.Values{
		"stdout":     []string{"1"},
		"stderr":     []string{"1"},
		"tail":       []string{strconv.Itoa(tail)},
		"timestamps": []string{"0"},
	}
	since := req.SinceUnix
	deadlineBound := false
	if req.Follow {
		seconds := req.FollowSeconds
		if seconds <= 0 {
			seconds = DefaultFollowSeconds
		}
		if seconds > MaxFollowSeconds {
			seconds = MaxFollowSeconds
		}
		if since <= 0 {
			since = e.cfg.Clock().Unix()
		}
		query.Set("follow", "1")
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(seconds)*time.Second)
		defer cancel()
		deadlineBound = true
	}
	if since > 0 {
		query.Set("since", strconv.FormatInt(since, 10))
	}

	maxBytes := req.MaxBytes
	if maxBytes <= 0 || maxBytes > MaxResponseBytes {
		maxBytes = MaxResponseBytes
	}

	var (
		lines     []string
		total     int64
		truncated bool
		redacted  int
	)
	err = e.client.doStream(ctx, "GET", "/containers/"+container.ID+"/logs", query, func(reader io.Reader) error {
		return readDockerLogFrames(reader, maxBytes, func(line string) bool {
			cleaned, count := e.redact(runtimeID, line)
			redacted += count
			if total+int64(len(cleaned)) > maxBytes {
				truncated = true
				return false
			}
			total += int64(len(cleaned))
			lines = append(lines, cleaned)
			return true
		})
	})
	if errors.Is(err, context.DeadlineExceeded) && deadlineBound {
		// The follow stream reached its time bound; what was read is complete and
		// the caller is told the stream stopped rather than ended.
		truncated = true
		err = nil
	}
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, context.Canceled) {
		return Outcome{}, NewError(runtimecontract.CodeInternal, "read container logs: "+err.Error())
	}
	if len(lines) > tail {
		lines = lines[len(lines)-tail:]
		truncated = true
	}
	return Outcome{Logs: &LogResponse{Lines: lines, Bytes: total, Truncated: truncated, Redacted: redacted}}, nil
}

// Stats returns one on-demand sample.
func (e *DockerExecutor) Stats(ctx context.Context, runtimeID string) (Outcome, error) {
	container, err := e.requireManagedRuntime(ctx, runtimeID)
	if err != nil {
		return Outcome{}, err
	}
	var stats dockerStats
	query := url.Values{"stream": []string{"false"}, "one-shot": []string{"true"}}
	if err := e.client.do(ctx, "GET", "/containers/"+container.ID+"/stats", query, nil, &stats); err != nil {
		return Outcome{}, NewError(runtimecontract.CodeInternal, "read container stats: "+err.Error())
	}
	sample := runtimecontract.ResourceSample{
		CPUNanoSeconds: stats.CPUStats.CPUUsage.TotalUsage,
		MemoryBytes:    stats.MemoryStats.Usage,
		Pids:           stats.PidsStats.Current,
		SampledAt:      e.cfg.Clock().Format(time.RFC3339Nano),
	}
	for _, network := range stats.Networks {
		sample.NetworkRxBytes += network.RxBytes
		sample.NetworkTxBytes += network.TxBytes
	}
	for _, entry := range stats.BlkioStats.IoServiceBytesRecursive {
		switch strings.ToLower(entry.Op) {
		case "read":
			sample.BlockReadBytes += entry.Value
		case "write":
			sample.BlockWriteBytes += entry.Value
		}
	}
	sampledAt := e.cfg.Clock()
	if parsed, err := time.Parse(time.RFC3339Nano, stats.Read); err == nil {
		sampledAt = parsed
		sample.SampledAt = parsed.Format(time.RFC3339Nano)
	}
	return Outcome{Stats: &StatsResponse{
		RuntimeID: runtimeID,
		Sample:    sample,
		SampledAt: sampledAt,
		Stale:     e.cfg.Clock().Sub(sampledAt) > 30*time.Second,
	}}, nil
}

// requireManaged resolves a runtime's managed container and enforces fencing.
func (e *DockerExecutor) requireManaged(ctx context.Context, target Target) (*dockerContainerSummary, error) {
	container, err := e.requireManagedRuntime(ctx, target.RuntimeID)
	if err != nil {
		return nil, err
	}
	if current := labelInt(container.Labels, LabelGeneration); target.Generation > 0 && current > target.Generation {
		return nil, NewError(runtimecontract.CodeStaleGeneration,
			fmt.Sprintf("container generation %d is newer than the requested %d", current, target.Generation))
	}
	return container, nil
}

func (e *DockerExecutor) requireManagedRuntime(ctx context.Context, runtimeID string) (*dockerContainerSummary, error) {
	container, err := e.findRuntimeContainer(ctx, runtimeID)
	if err != nil {
		return nil, err
	}
	if container == nil {
		return nil, NewError(runtimecontract.CodeNotFound, "no managed container exists for this runtime")
	}
	if !isManagedByAgent(container.Labels, runtimeID, e.cfg.AgentID) {
		return nil, NewError(runtimecontract.CodeUnmanagedContainer, "the container is not managed by this Toolkit or belongs to a different agent")
	}
	return container, nil
}

func (e *DockerExecutor) startContainer(ctx context.Context, containerID string) error {
	if err := e.client.do(ctx, "POST", "/containers/"+containerID+"/start", nil, nil, nil); err != nil {
		if isDockerConflict(err) || strings.Contains(err.Error(), "already started") {
			return nil
		}
		return NewError(runtimecontract.CodeInternal, "start container: "+err.Error())
	}
	return nil
}

func (e *DockerExecutor) stopContainer(ctx context.Context, containerID string, graceSeconds int) error {
	query := url.Values{"t": []string{strconv.Itoa(graceSeconds)}}
	if err := e.client.do(ctx, "POST", "/containers/"+containerID+"/stop", query, nil, nil); err != nil {
		if isDockerNotFound(err) || strings.Contains(err.Error(), "is not running") {
			return nil
		}
		return NewError(runtimecontract.CodeInternal, "stop container: "+err.Error())
	}
	return nil
}

func (e *DockerExecutor) removeContainer(ctx context.Context, containerID string, force bool) error {
	query := url.Values{"v": []string{"1"}, "force": []string{boolString(force)}}
	if err := e.client.do(ctx, "DELETE", "/containers/"+containerID, query, nil, nil); err != nil {
		if isDockerNotFound(err) {
			return nil
		}
		return NewError(runtimecontract.CodeInternal, "remove container: "+err.Error())
	}
	return nil
}

func (e *DockerExecutor) removeRuntimeConfig(runtimeID string, generation int) error {
	// Remove the per-generation config directory: {ConfigRoot}/{runtimeID}/g{generation}/
	dir := filepath.Join(e.cfg.ConfigRoot, runtimeID, fmt.Sprintf("g%d", generation))
	path := filepath.Join(dir, "telegraf.conf")
	// Best-effort zeroization of the file before it is unlinked. This is
	// best-effort, not a guarantee (contract section 14.1).
	if info, err := os.Stat(path); err == nil && info.Size() > 0 {
		if file, err := os.OpenFile(path, os.O_WRONLY, 0); err == nil {
			zeros := make([]byte, info.Size())
			_, _ = file.Write(zeros)
			_ = file.Sync()
			_ = file.Close()
		}
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return NewError(runtimecontract.CodeInternal, "remove runtime configuration: "+err.Error())
	}
	if err := os.Remove(dir); err != nil && !os.IsNotExist(err) {
		return NewError(runtimecontract.CodeInternal, "remove runtime configuration directory: "+err.Error())
	}
	// Attempt to remove the runtime root directory if it is now empty.
	runtimeRoot := filepath.Join(e.cfg.ConfigRoot, runtimeID)
	_ = os.Remove(runtimeRoot) // Best-effort; ignore errors if not empty.
	return nil
}

func (e *DockerExecutor) rememberSecrets(spec CreateSpec) {
	e.mu.Lock()
	defer e.mu.Unlock()
	values := make([]string, 0, len(spec.Secrets))
	for _, value := range spec.Secrets {
		if value != "" {
			values = append(values, value)
		}
	}
	e.secrets[spec.RuntimeID] = values
}

func (e *DockerExecutor) forgetSecrets(runtimeID string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.secrets, runtimeID)
}

// redact removes resolved secret values and protected references from a log
// line, reporting how many replacements were made.
func (e *DockerExecutor) redact(runtimeID, line string) (string, int) {
	e.mu.Lock()
	values := append([]string(nil), e.secrets[runtimeID]...)
	e.mu.Unlock()

	redactions := 0
	cleaned := line
	for _, value := range values {
		if value == "" {
			continue
		}
		if strings.Contains(cleaned, value) {
			cleaned = strings.ReplaceAll(cleaned, value, "[redacted]")
			redactions++
		}
	}
	sanitized := runtimecontract.Sanitize(cleaned)
	if sanitized != cleaned {
		redactions++
	}
	return sanitized, redactions
}

func (e *DockerExecutor) nextSequence() int64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.sequence++
	return e.sequence
}

func (e *DockerExecutor) nextOperationID(runtimeID string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.sequence++
	return fmt.Sprintf("agent-%s-%d", runtimeID, e.sequence)
}

// readDockerLogFrames demultiplexes the Docker log stream (8-byte header per
// frame) and calls emit for each complete line, stopping when emit returns
// false or the byte budget is exhausted.
func readDockerLogFrames(reader io.Reader, maxBytes int64, emit func(line string) bool) error {
	var (
		pending []byte
		read    int64
	)
	header := make([]byte, 8)
	for {
		if read >= maxBytes {
			return nil
		}
		if _, err := io.ReadFull(reader, header); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				break
			}
			return err
		}
		size := int64(header[4])<<24 | int64(header[5])<<16 | int64(header[6])<<8 | int64(header[7])
		if size < 0 || size > MaxResponseBytes {
			return nil
		}
		buffer := make([]byte, size)
		if _, err := io.ReadFull(reader, buffer); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				break
			}
			return err
		}
		read += int64(size)
		pending = append(pending, buffer...)
		for {
			index := indexByte(pending, '\n')
			if index < 0 {
				break
			}
			line := string(pending[:index])
			pending = pending[index+1:]
			if !emit(line) {
				return nil
			}
		}
	}
	if len(pending) > 0 {
		emit(string(pending))
	}
	return nil
}

func indexByte(buffer []byte, target byte) int {
	for i, value := range buffer {
		if value == target {
			return i
		}
	}
	return -1
}

func isManaged(labels map[string]string, runtimeID string) bool {
	if labels == nil {
		return false
	}
	if labels[LabelManaged] != "true" {
		return false
	}
	return runtimeID == "" || labels[LabelRuntimeID] == runtimeID
}

// isManagedByAgent verifies the container is managed by this Toolkit AND belongs
// to this specific agent installation. A container with the correct runtime ID
// but a different agent ID is a foreign-agent container and must never be
// inspected, started, stopped, replaced or removed (PM-006, runtime contract §3).
func isManagedByAgent(labels map[string]string, runtimeID, agentID string) bool {
	if !isManaged(labels, runtimeID) {
		return false
	}
	return labels[LabelAgentID] == agentID
}

func labelInt(labels map[string]string, key string) int {
	if labels == nil {
		return 0
	}
	value, err := strconv.Atoi(labels[key])
	if err != nil {
		return 0
	}
	return value
}

func boolString(value bool) string {
	if value {
		return "1"
	}
	return "0"
}

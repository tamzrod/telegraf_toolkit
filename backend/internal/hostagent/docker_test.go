//go:build linux

package hostagent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/tamzrod/telegraf_toolkit/backend/internal/runtimecontract"
)

// dockerTestSocket returns the Docker socket for the isolated synthetic host
// tests, or skips when the suite was not asked to touch Docker.
func dockerTestSocket(t *testing.T) string {
	t.Helper()
	if os.Getenv("TELEGRAF_TOOLKIT_DOCKER_TESTS") != "1" {
		t.Skip("set TELEGRAF_TOOLKIT_DOCKER_TESTS=1 on a disposable isolated synthetic host to run Docker acceptance")
	}
	socket := os.Getenv("TELEGRAF_TOOLKIT_DOCKER_SOCKET")
	if socket == "" {
		socket = "/var/run/docker.sock"
	}
	if _, err := os.Stat(socket); err != nil {
		t.Skipf("docker socket %s is not available: %v", socket, err)
	}
	return socket
}

func repoAllowList(t *testing.T) ImageAllowList {
	t.Helper()
	list, err := LoadImageAllowList(filepath.Join("..", "..", "..", "testing", "runtime", "image-allowlist.json"))
	if err != nil {
		t.Fatalf("load repository allow-list: %v", err)
	}
	return list
}

func tmpfsConfigRoot(t *testing.T) string {
	t.Helper()
	root := filepath.Join("/dev/shm", fmt.Sprintf("telegraf-toolkit-test-%d", os.Getpid()))
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatalf("create config root: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	return root
}

func newDockerTestExecutor(t *testing.T) *DockerExecutor {
	t.Helper()
	executor, err := NewDockerExecutor(DockerConfig{
		SocketPath:  dockerTestSocket(t),
		AgentID:     "agent-docker-test",
		AllowList:   repoAllowList(t),
		ConfigRoot:  tmpfsConfigRoot(t),
		NetworkMode: "bridge",
		RuntimeUID:  os.Getuid(),
		RuntimeGID:  os.Getgid(),
	})
	if err != nil {
		t.Fatalf("new docker executor: %v", err)
	}
	return executor
}

func syntheticConfig(t *testing.T) []byte {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("..", "..", "..", "testing", "runtime", "synthetic-telegraf.conf"))
	if err != nil {
		t.Fatalf("read synthetic config: %v", err)
	}
	return content
}

func dockerSpec(t *testing.T, runtimeID string, generation int, config []byte) CreateSpec {
	t.Helper()
	list := repoAllowList(t)
	return CreateSpec{
		Target:       Target{RuntimeID: runtimeID, Generation: generation, IdempotencyKey: fmt.Sprintf("key-%s-%d", runtimeID, generation)},
		Image:        list.Images[0].Reference,
		Config:       config,
		ConfigDigest: runtimecontract.ConfigDigest(config),
		Budget: runtimecontract.ResourceBudget{
			NanoCPUs: 500_000_000, MemoryBytes: 256 << 20, MemoryReservationBytes: 64 << 20,
			PidsLimit: 128, OpenFilesLimit: 1024,
		},
		RestartPolicy: runtimecontract.RestartPolicy{Policy: "no"},
		LogBudget:     runtimecontract.LogBudget{Driver: "local", MaxBytes: 1 << 20, MaxFiles: 2},
	}
}

func cleanupRuntime(t *testing.T, executor *DockerExecutor, runtimeID string) {
	t.Helper()
	ctx := context.Background()
	container, err := executor.findRuntimeContainer(ctx, runtimeID)
	if err == nil && container != nil {
		_ = executor.stopContainer(ctx, container.ID, 2)
		_ = executor.removeContainer(ctx, container.ID, true)
	}
	_ = os.RemoveAll(filepath.Join(executor.cfg.ConfigRoot, runtimeID))
}

func inspectRaw(t *testing.T, executor *DockerExecutor, containerID string) dockerContainerInspect {
	t.Helper()
	var inspected dockerContainerInspect
	if err := executor.client.do(context.Background(), "GET", "/containers/"+containerID+"/json", nil, nil, &inspected); err != nil {
		t.Fatalf("inspect container: %v", err)
	}
	return inspected
}

func TestDockerExecutorLifecycle(t *testing.T) {
	executor := newDockerTestExecutor(t)
	ctx := context.Background()
	runtimeID := fmt.Sprintf("rt-lifecycle-%d", time.Now().UnixNano())
	t.Cleanup(func() { cleanupRuntime(t, executor, runtimeID) })

	spec := dockerSpec(t, runtimeID, 1, syntheticConfig(t))
	outcome, err := executor.Create(ctx, spec)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if outcome.Observation == nil {
		t.Fatal("create returned no observation")
	}
	if outcome.Observation.State != runtimecontract.StateRunning {
		t.Fatalf("state = %q, want running", outcome.Observation.State)
	}
	if !outcome.Observation.Managed {
		t.Fatal("created container is not marked managed")
	}
	if outcome.Observation.ConfigDigest != spec.ConfigDigest {
		t.Fatalf("observed config digest = %q, want %q", outcome.Observation.ConfigDigest, spec.ConfigDigest)
	}
	if outcome.Observation.ImageDigest != repoAllowList(t).Images[0].Digest {
		t.Fatalf("observed image digest = %q", outcome.Observation.ImageDigest)
	}

	// The container must be constrained: no privilege, no extra capability, no
	// host namespace, a read-only root filesystem, one read-only config mount,
	// a bounded log driver and the requested budget.
	inspected := inspectRaw(t, executor, outcome.Observation.ContainerID)
	if inspected.HostConfig.Privileged {
		t.Fatal("container is privileged")
	}
	if len(inspected.HostConfig.CapDrop) != 1 || inspected.HostConfig.CapDrop[0] != "ALL" {
		t.Fatalf("CapDrop = %v, want [ALL]", inspected.HostConfig.CapDrop)
	}
	if len(inspected.HostConfig.CapAdd) != 0 {
		t.Fatalf("CapAdd = %v, want none", inspected.HostConfig.CapAdd)
	}
	if !inspected.HostConfig.ReadonlyRootfs {
		t.Fatal("root filesystem is writable")
	}
	if len(inspected.HostConfig.Devices) != 0 {
		t.Fatalf("Devices = %v, want none", inspected.HostConfig.Devices)
	}
	if inspected.HostConfig.NetworkMode != "bridge" {
		t.Fatalf("NetworkMode = %q, want bridge", inspected.HostConfig.NetworkMode)
	}
	if len(inspected.HostConfig.Binds) != 1 || !strings.HasSuffix(inspected.HostConfig.Binds[0], containerConfigPath+":ro") {
		t.Fatalf("Binds = %v, want exactly one read-only config mount", inspected.HostConfig.Binds)
	}
	if inspected.HostConfig.LogConfig.Type != "local" {
		t.Fatalf("log driver = %q, want local", inspected.HostConfig.LogConfig.Type)
	}
	if inspected.HostConfig.LogConfig.Config["max-size"] == "" || inspected.HostConfig.LogConfig.Config["max-file"] == "" {
		t.Fatalf("log config is not bounded: %v", inspected.HostConfig.LogConfig.Config)
	}
	if inspected.HostConfig.Memory != spec.Budget.MemoryBytes {
		t.Fatalf("memory = %d, want %d", inspected.HostConfig.Memory, spec.Budget.MemoryBytes)
	}
	if inspected.HostConfig.PidsLimit == nil || *inspected.HostConfig.PidsLimit != spec.Budget.PidsLimit {
		t.Fatalf("pids limit = %v, want %d", inspected.HostConfig.PidsLimit, spec.Budget.PidsLimit)
	}
	if len(inspected.Config.Env) != 0 {
		// The image's own defaults (PATH, TELEGRAF_VERSION) are inherited; what
		// matters is that the executor added no variable of its own, because a
		// credential in the environment is visible through docker inspect.
		var imageInspect dockerImageInspect
		if err := executor.client.do(context.Background(), "GET", "/images/"+url.PathEscape(spec.Image)+"/json", nil, nil, &imageInspect); err != nil {
			t.Fatalf("inspect image: %v", err)
		}
		var imageConfig struct {
			Config struct {
				Env []string `json:"Env"`
			} `json:"Config"`
		}
		if err := executor.client.do(context.Background(), "GET", "/images/"+url.PathEscape(spec.Image)+"/json", nil, nil, &imageConfig); err != nil {
			t.Fatalf("inspect image config: %v", err)
		}
		if strings.Join(inspected.Config.Env, "\n") != strings.Join(imageConfig.Config.Env, "\n") {
			t.Fatalf("container environment %v differs from the image environment %v", inspected.Config.Env, imageConfig.Config.Env)
		}
	}

	// The rendered configuration is owner-only on a tmpfs and mounted read-only.
	configPath := filepath.Join(executor.cfg.ConfigRoot, runtimeID, "telegraf.conf")
	fileInfo, err := os.Stat(configPath)
	if err != nil {
		t.Fatalf("stat config: %v", err)
	}
	if perm := fileInfo.Mode().Perm(); perm != 0o400 {
		t.Fatalf("config mode = %#o, want 0400", perm)
	}
	if stat, ok := fileInfo.Sys().(*syscall.Stat_t); ok {
		if int(stat.Uid) != executor.cfg.RuntimeUID || int(stat.Gid) != executor.cfg.RuntimeGID {
			t.Fatalf("config owner = %d:%d, want the runtime account %d:%d", stat.Uid, stat.Gid, executor.cfg.RuntimeUID, executor.cfg.RuntimeGID)
		}
	} else {
		t.Fatal("cannot verify the configuration owner")
	}
	dirInfo, err := os.Stat(filepath.Dir(configPath))
	if err != nil {
		t.Fatalf("stat config dir: %v", err)
	}
	if perm := dirInfo.Mode().Perm(); perm != 0o700 {
		t.Fatalf("config dir mode = %#o, want 0700", perm)
	}

	// Telegraf 1.40.1 is actually running inside the container.
	logs, err := executor.Logs(ctx, runtimeID, LogRequest{TailLines: 200, MaxBytes: 1 << 20})
	if err != nil {
		t.Fatalf("logs: %v", err)
	}
	if logs.Logs == nil || len(logs.Logs.Lines) == 0 {
		t.Fatal("no collector logs")
	}
	if !strings.Contains(strings.Join(logs.Logs.Lines, "\n"), "1.40.1") {
		t.Fatalf("collector logs do not show the 1.40.1 baseline:\n%s", strings.Join(logs.Logs.Lines, "\n"))
	}

	stats, err := executor.Stats(ctx, runtimeID)
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	if stats.Stats == nil || stats.Stats.Sample.Pids < 1 {
		t.Fatalf("stats sample = %+v, want a running process count", stats.Stats)
	}
	if stats.Stats.Stale {
		t.Fatal("a fresh stats sample is marked stale")
	}

	// A running runtime cannot be removed.
	if _, err := executor.Remove(ctx, Target{RuntimeID: runtimeID, Generation: 1}); err == nil {
		t.Fatal("removed a running runtime")
	} else {
		var protocolErr *Error
		if !errors.As(err, &protocolErr) || protocolErr.Code != runtimecontract.CodeNotStopped {
			t.Fatalf("remove running error = %v, want not-stopped", err)
		}
	}

	stopped, err := executor.Stop(ctx, Target{RuntimeID: runtimeID, Generation: 1}, 5)
	if err != nil {
		t.Fatalf("stop: %v", err)
	}
	if stopped.Observation.State != runtimecontract.StateStopped {
		t.Fatalf("state after stop = %q, want stopped", stopped.Observation.State)
	}

	started, err := executor.Start(ctx, Target{RuntimeID: runtimeID, Generation: 1})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if started.Observation.State != runtimecontract.StateRunning {
		t.Fatalf("state after start = %q, want running", started.Observation.State)
	}

	restarted, err := executor.Restart(ctx, Target{RuntimeID: runtimeID, Generation: 1})
	if err != nil {
		t.Fatalf("restart: %v", err)
	}
	if restarted.Observation.State != runtimecontract.StateRunning {
		t.Fatalf("state after restart = %q, want running", restarted.Observation.State)
	}

	if _, err := executor.Stop(ctx, Target{RuntimeID: runtimeID, Generation: 1}, 5); err != nil {
		t.Fatalf("stop before remove: %v", err)
	}
	removed, err := executor.Remove(ctx, Target{RuntimeID: runtimeID, Generation: 1})
	if err != nil {
		t.Fatalf("remove: %v", err)
	}
	if removed.Observation.State != runtimecontract.StateUnknown {
		t.Fatalf("state after remove = %q, want unknown", removed.Observation.State)
	}
	if _, err := os.Stat(configPath); !os.IsNotExist(err) {
		t.Fatalf("configuration file still present after remove: %v", err)
	}
	inspected2, err := executor.Inspect(ctx, runtimeID)
	if err != nil {
		t.Fatalf("inspect after remove: %v", err)
	}
	if inspected2.Observation.State != runtimecontract.StateUnknown {
		t.Fatalf("inspect after remove = %q, want unknown", inspected2.Observation.State)
	}
}

func TestDockerExecutorIgnoresUnmanagedContainers(t *testing.T) {
	executor := newDockerTestExecutor(t)
	ctx := context.Background()
	runtimeID := fmt.Sprintf("rt-unmanaged-%d", time.Now().UnixNano())

	// A container that looks like a Toolkit container but carries no ownership
	// labels must never be adopted, stopped, started or removed.
	name := executor.containerName(runtimeID, 1)
	var created struct {
		ID string `json:"Id"`
	}
	body := map[string]any{
		"Image":  repoAllowList(t).Images[0].Reference,
		"Labels": map[string]string{"com.example.owner": "someone-else"},
		"HostConfig": map[string]any{
			"AutoRemove": false,
			"Cmd":        []string{"sleep", "120"},
		},
		"Cmd": []string{"sleep", "120"},
	}
	query := url.Values{"name": []string{name}}
	if err := executor.client.do(ctx, "POST", "/containers/create", query, body, &created); err != nil {
		t.Fatalf("create unmanaged container: %v", err)
	}
	t.Cleanup(func() { _ = executor.removeContainer(ctx, created.ID, true) })

	observation, err := executor.Inspect(ctx, runtimeID)
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}
	if observation.Observation.State != runtimecontract.StateUnknown {
		t.Fatalf("unmanaged container was reported as state %q", observation.Observation.State)
	}
	if observation.Observation.Managed {
		t.Fatal("unmanaged container was reported as managed")
	}

	for _, operation := range []struct {
		name string
		call func() error
	}{
		{"start", func() error { _, err := executor.Start(ctx, Target{RuntimeID: runtimeID, Generation: 1}); return err }},
		{"stop", func() error { _, err := executor.Stop(ctx, Target{RuntimeID: runtimeID, Generation: 1}, 5); return err }},
		{"restart", func() error { _, err := executor.Restart(ctx, Target{RuntimeID: runtimeID, Generation: 1}); return err }},
		{"remove", func() error { _, err := executor.Remove(ctx, Target{RuntimeID: runtimeID, Generation: 1}); return err }},
		{"logs", func() error { _, err := executor.Logs(ctx, runtimeID, LogRequest{TailLines: 10}); return err }},
		{"stats", func() error { _, err := executor.Stats(ctx, runtimeID); return err }},
	} {
		err := operation.call()
		var protocolErr *Error
		if !errors.As(err, &protocolErr) || protocolErr.Code != runtimecontract.CodeNotFound {
			t.Fatalf("%s: error = %v, want not-found", operation.name, err)
		}
	}

	// The unmanaged container is still there, untouched.
	var inspected dockerContainerInspect
	if err := executor.client.do(ctx, "GET", "/containers/"+created.ID+"/json", nil, nil, &inspected); err != nil {
		t.Fatalf("inspect unmanaged container: %v", err)
	}
	if inspected.ID != created.ID {
		t.Fatal("the unmanaged container was replaced")
	}
}

func TestDockerExecutorRefusesImageOutsideAllowList(t *testing.T) {
	executor := newDockerTestExecutor(t)
	ctx := context.Background()
	runtimeID := fmt.Sprintf("rt-image-%d", time.Now().UnixNano())
	t.Cleanup(func() { cleanupRuntime(t, executor, runtimeID) })

	cases := []struct {
		name  string
		image string
		code  string
	}{
		{"tag", "docker.io/library/telegraf:1.40.1", runtimecontract.CodeImageNotAllowed},
		{"other digest", "docker.io/library/telegraf@sha256:" + strings.Repeat("b", 64), runtimecontract.CodeImageNotAllowed},
		{"other repository", "docker.io/library/alpine@sha256:" + strings.Repeat("c", 64), runtimecontract.CodeImageNotAllowed},
	}
	for _, testCase := range cases {
		spec := dockerSpec(t, runtimeID, 1, syntheticConfig(t))
		spec.Image = testCase.image
		_, err := executor.Create(ctx, spec)
		var protocolErr *Error
		if !errors.As(err, &protocolErr) || protocolErr.Code != testCase.code {
			t.Fatalf("%s: error = %v, want %s", testCase.name, err, testCase.code)
		}
	}
	if container, _ := executor.findRuntimeContainer(ctx, runtimeID); container != nil {
		t.Fatal("a refused image still produced a container")
	}
}

func TestDockerExecutorRefusesLocalDigestMismatch(t *testing.T) {
	socket := dockerTestSocket(t)
	list := repoAllowList(t)
	// An allow-list entry whose digest is not the locally verified digest: the
	// local image verification must refuse it rather than trusting the file.
	forged := list
	forged.Images = []AllowListEntry{{
		Reference:  "docker.io/library/telegraf@sha256:" + strings.Repeat("d", 64),
		Name:       "docker.io/library/telegraf",
		Digest:     "sha256:" + strings.Repeat("d", 64),
		Version:    TelegrafBaselineVersion,
		Source:     "forged entry for a negative test",
		RecordedAt: "2026-11-30",
	}}
	executor, err := NewDockerExecutor(DockerConfig{
		SocketPath: socket, AgentID: "agent-docker-test", AllowList: forged, ConfigRoot: tmpfsConfigRoot(t),
	})
	if err != nil {
		t.Fatalf("new executor: %v", err)
	}
	runtimeID := fmt.Sprintf("rt-forged-%d", time.Now().UnixNano())
	t.Cleanup(func() { cleanupRuntime(t, executor, runtimeID) })

	spec := dockerSpec(t, runtimeID, 1, syntheticConfig(t))
	spec.Image = forged.Images[0].Reference
	_, err = executor.Create(context.Background(), spec)
	var protocolErr *Error
	if !errors.As(err, &protocolErr) {
		t.Fatalf("error = %v, want a protocol refusal", err)
	}
	// An unknown digest is either absent locally or present with a different
	// digest; both are refusals, and neither may create a container.
	if protocolErr.Code != runtimecontract.CodeDigestMismatch && protocolErr.Code != runtimecontract.CodeImageNotAllowed {
		t.Fatalf("error code = %q, want digest-mismatch or image-not-allowed", protocolErr.Code)
	}
	if container, _ := executor.findRuntimeContainer(context.Background(), runtimeID); container != nil {
		t.Fatal("a forged digest still produced a container")
	}
}

func TestDockerExecutorReplaceKeepsOldOnFailure(t *testing.T) {
	executor := newDockerTestExecutor(t)
	ctx := context.Background()
	runtimeID := fmt.Sprintf("rt-replace-%d", time.Now().UnixNano())
	t.Cleanup(func() { cleanupRuntime(t, executor, runtimeID) })

	if _, err := executor.Create(ctx, dockerSpec(t, runtimeID, 1, syntheticConfig(t))); err != nil {
		t.Fatalf("create generation 1: %v", err)
	}
	first, err := executor.findRuntimeContainer(ctx, runtimeID)
	if err != nil || first == nil {
		t.Fatalf("find generation 1: %v", err)
	}

	// A configuration Telegraf refuses to load: the replacement must fail and
	// the generation-1 container must remain the observed runtime.
	broken := []byte("[[outputs.not_a_plugin]]\n  endpoint = \"http://127.0.0.1:1\"\n")
	_, err = executor.Replace(ctx, dockerSpec(t, runtimeID, 2, broken))
	if err == nil {
		t.Fatal("replace with a broken configuration succeeded")
	}

	observation, err := executor.Inspect(ctx, runtimeID)
	if err != nil {
		t.Fatalf("inspect after failed replace: %v", err)
	}
	if observation.Observation.ContainerID != first.ID {
		t.Fatalf("observed container = %s, want the untouched generation-1 container %s", observation.Observation.ContainerID, first.ID)
	}
	if observation.Observation.State != runtimecontract.StateRunning {
		t.Fatalf("state = %q, want the old container still running", observation.Observation.State)
	}

	// A successful replace removes the old container.
	second, err := executor.Replace(ctx, dockerSpec(t, runtimeID, 3, syntheticConfig(t)))
	if err != nil {
		t.Fatalf("replace generation 3: %v", err)
	}
	if second.Observation.ContainerID == first.ID {
		t.Fatal("replace reused the previous container")
	}
	var old dockerContainerInspect
	if err := executor.client.do(ctx, "GET", "/containers/"+first.ID+"/json", nil, nil, &old); !isDockerNotFound(err) {
		t.Fatalf("the previous container was not removed: err=%v", err)
	}
}

func TestDockerExecutorRefusesStaleGeneration(t *testing.T) {
	executor := newDockerTestExecutor(t)
	ctx := context.Background()
	runtimeID := fmt.Sprintf("rt-stale-%d", time.Now().UnixNano())
	t.Cleanup(func() { cleanupRuntime(t, executor, runtimeID) })

	if _, err := executor.Create(ctx, dockerSpec(t, runtimeID, 5, syntheticConfig(t))); err != nil {
		t.Fatalf("create generation 5: %v", err)
	}
	_, err := executor.Stop(ctx, Target{RuntimeID: runtimeID, Generation: 4}, 5)
	var protocolErr *Error
	if !errors.As(err, &protocolErr) || protocolErr.Code != runtimecontract.CodeStaleGeneration {
		t.Fatalf("error = %v, want stale-generation", err)
	}
	observation, err := executor.Inspect(ctx, runtimeID)
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}
	if observation.Observation.State != runtimecontract.StateRunning {
		t.Fatalf("a stale request changed the runtime: %q", observation.Observation.State)
	}
}

func TestDockerExecutorBoundsLogs(t *testing.T) {
	executor := newDockerTestExecutor(t)
	ctx := context.Background()
	runtimeID := fmt.Sprintf("rt-logs-%d", time.Now().UnixNano())
	t.Cleanup(func() { cleanupRuntime(t, executor, runtimeID) })

	if _, err := executor.Create(ctx, dockerSpec(t, runtimeID, 1, syntheticConfig(t))); err != nil {
		t.Fatalf("create: %v", err)
	}
	// Give the collector a moment to produce more than a couple of lines.
	time.Sleep(2500 * time.Millisecond)

	logs, err := executor.Logs(ctx, runtimeID, LogRequest{TailLines: 3, MaxBytes: 1 << 20})
	if err != nil {
		t.Fatalf("logs: %v", err)
	}
	if len(logs.Logs.Lines) > 3 {
		t.Fatalf("returned %d lines for a 3-line request", len(logs.Logs.Lines))
	}
	small, err := executor.Logs(ctx, runtimeID, LogRequest{TailLines: 200, MaxBytes: 64})
	if err != nil {
		t.Fatalf("small logs: %v", err)
	}
	if small.Logs.Bytes > 64 {
		t.Fatalf("returned %d bytes for a 64-byte cap", small.Logs.Bytes)
	}
	if !small.Logs.Truncated {
		t.Fatal("a capped log response was not marked truncated")
	}
}

func TestAllowListMatchesLocalImage(t *testing.T) {
	executor := newDockerTestExecutor(t)
	image := repoAllowList(t).Images[0]
	var inspected dockerImageInspect
	if err := executor.client.do(context.Background(), "GET", "/images/"+url.PathEscape(image.Reference)+"/json", nil, nil, &inspected); err != nil {
		t.Fatalf("inspect local image: %v", err)
	}
	matched := false
	for _, repoDigest := range inspected.RepoDigests {
		if strings.HasSuffix(repoDigest, "@"+image.Digest) {
			matched = true
		}
	}
	if !matched {
		t.Fatalf("the allow-list digest %s is not the digest Docker reports locally (%v)", image.Digest, inspected.RepoDigests)
	}
}

func TestDockerExecutorRedactsResolvedSecrets(t *testing.T) {
	executor, err := NewDockerExecutor(DockerConfig{
		SocketPath: "/var/run/docker.sock", AgentID: "agent-docker-test",
		AllowList: repoAllowList(t), ConfigRoot: tmpfsConfigRoot(t),
	})
	if err != nil {
		t.Fatalf("new executor: %v", err)
	}
	executor.rememberSecrets(CreateSpec{
		Target:  Target{RuntimeID: "rt-redact"},
		Secrets: map[string]string{"cred": "SENTINEL-LOG-SECRET"},
	})
	cleaned, count := executor.redact("rt-redact", "token=SENTINEL-LOG-SECRET url=@{toolkit:cred}")
	if strings.Contains(cleaned, "SENTINEL-LOG-SECRET") {
		t.Fatalf("secret survived redaction: %q", cleaned)
	}
	if strings.Contains(cleaned, "@{toolkit:cred}") {
		t.Fatalf("protected reference survived redaction: %q", cleaned)
	}
	if count < 2 {
		t.Fatalf("redaction count = %d, want at least 2", count)
	}
	executor.forgetSecrets("rt-redact")
	afterForget, _ := executor.redact("rt-redact", "token=SENTINEL-LOG-SECRET")
	if strings.Contains(afterForget, "[redacted]") {
		t.Fatalf("forgotten secret was still redacted from memory: %q", afterForget)
	}
}

func TestDockerExecutorKeepsRuntimeConfigurationsIsolated(t *testing.T) {
	executor := newDockerTestExecutor(t)
	ctx := context.Background()
	first := fmt.Sprintf("rt-iso-a-%d", time.Now().UnixNano())
	second := fmt.Sprintf("rt-iso-b-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		cleanupRuntime(t, executor, first)
		cleanupRuntime(t, executor, second)
	})

	configA := append(append([]byte(nil), syntheticConfig(t)...), []byte("\n# runtime a\n")...)
	configB := append(append([]byte(nil), syntheticConfig(t)...), []byte("\n# runtime b\n")...)
	specA := dockerSpec(t, first, 1, configA)
	specA.Secrets = map[string]string{"cred": "SENTINEL-A-SECRET"}
	specB := dockerSpec(t, second, 1, configB)
	specB.Secrets = map[string]string{"cred": "SENTINEL-B-SECRET"}

	if _, err := executor.Create(ctx, specA); err != nil {
		t.Fatalf("create first: %v", err)
	}
	if _, err := executor.Create(ctx, specB); err != nil {
		t.Fatalf("create second: %v", err)
	}

	dirA := filepath.Join(executor.cfg.ConfigRoot, first)
	dirB := filepath.Join(executor.cfg.ConfigRoot, second)
	if dirA == dirB {
		t.Fatal("two runtimes share a configuration directory")
	}
	for _, dir := range []string{dirA, dirB} {
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatalf("stat %s: %v", dir, err)
		}
		if info.Mode().Perm() != 0o700 {
			t.Fatalf("%s mode = %v, want 0700", dir, info.Mode().Perm())
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("read %s: %v", dir, err)
		}
		if len(entries) != 1 {
			t.Fatalf("%s holds %d files, want exactly the runtime's own configuration", dir, len(entries))
		}
		fileInfo, err := os.Stat(filepath.Join(dir, entries[0].Name()))
		if err != nil {
			t.Fatalf("stat config file: %v", err)
		}
		if fileInfo.Mode().Perm() != 0o400 {
			t.Fatalf("config file mode = %v, want 0400", fileInfo.Mode().Perm())
		}
	}

	// Each container mounts only its own configuration file, read-only.
	containerA, err := executor.findRuntimeContainer(ctx, first)
	if err != nil || containerA == nil {
		t.Fatalf("find first container: %v", err)
	}
	containerB, err := executor.findRuntimeContainer(ctx, second)
	if err != nil || containerB == nil {
		t.Fatalf("find second container: %v", err)
	}
	bindsA := inspectRaw(t, executor, containerA.ID).HostConfig.Binds
	bindsB := inspectRaw(t, executor, containerB.ID).HostConfig.Binds
	if len(bindsA) != 1 || !strings.Contains(bindsA[0], dirA) || strings.Contains(bindsA[0], dirB) {
		t.Fatalf("first container binds = %v, want only its own configuration", bindsA)
	}
	if len(bindsB) != 1 || !strings.Contains(bindsB[0], dirB) || strings.Contains(bindsB[0], dirA) {
		t.Fatalf("second container binds = %v, want only its own configuration", bindsB)
	}
	if strings.Contains(bindsA[0], bindsB[0]) || bindsA[0] == bindsB[0] {
		t.Fatal("the two containers share a configuration mount")
	}

	// The rendered file holds only the values of its own runtime.
	fileA, err := os.ReadFile(filepath.Join(dirA, "telegraf.conf"))
	if err != nil {
		t.Fatalf("read first configuration: %v", err)
	}
	fileB, err := os.ReadFile(filepath.Join(dirB, "telegraf.conf"))
	if err != nil {
		t.Fatalf("read second configuration: %v", err)
	}
	if bytes.Contains(fileA, []byte("# runtime b")) || bytes.Contains(fileB, []byte("# runtime a")) {
		t.Fatal("a runtime's configuration file holds another runtime's content")
	}
}

func TestDockerExecutorRestartDoesNotDisturbAnotherRuntime(t *testing.T) {
	executor := newDockerTestExecutor(t)
	ctx := context.Background()
	first := fmt.Sprintf("rt-iso-r-a-%d", time.Now().UnixNano())
	second := fmt.Sprintf("rt-iso-r-b-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		cleanupRuntime(t, executor, first)
		cleanupRuntime(t, executor, second)
	})

	configA := append(append([]byte(nil), syntheticConfig(t)...), []byte("\n# runtime a\n")...)
	configB := append(append([]byte(nil), syntheticConfig(t)...), []byte("\n# runtime b\n")...)
	if _, err := executor.Create(ctx, dockerSpec(t, first, 1, configA)); err != nil {
		t.Fatalf("create first: %v", err)
	}
	if _, err := executor.Create(ctx, dockerSpec(t, second, 1, configB)); err != nil {
		t.Fatalf("create second: %v", err)
	}

	other, err := executor.findRuntimeContainer(ctx, second)
	if err != nil || other == nil {
		t.Fatalf("find second container: %v", err)
	}
	before := inspectRaw(t, executor, other.ID)

	own, err := executor.findRuntimeContainer(ctx, first)
	if err != nil || own == nil {
		t.Fatalf("find first container: %v", err)
	}
	ownBefore := inspectRaw(t, executor, own.ID)

	if _, err := executor.Restart(ctx, Target{RuntimeID: first, Generation: 1, IdempotencyKey: "restart-first"}); err != nil {
		t.Fatalf("restart first: %v", err)
	}

	after := inspectRaw(t, executor, other.ID)
	if !after.State.Running {
		t.Fatal("restarting one runtime stopped another")
	}
	if after.State.StartedAt != before.State.StartedAt {
		t.Fatalf("restarting one runtime restarted another: %q became %q", before.State.StartedAt, after.State.StartedAt)
	}
	if after.RestartCount != before.RestartCount {
		t.Fatalf("another runtime's restart count changed: %d became %d", before.RestartCount, after.RestartCount)
	}

	// The restarted runtime itself is the same container, running again.
	ownAfter := inspectRaw(t, executor, own.ID)
	if !ownAfter.State.Running {
		t.Fatal("the restarted runtime is not running")
	}
	if ownAfter.State.StartedAt == ownBefore.State.StartedAt {
		t.Fatalf("the restarted runtime kept its start time %q: it was not restarted", ownBefore.State.StartedAt)
	}
}

func TestDockerExecutorEnforcesBudgetsAndRefusesOverCapacity(t *testing.T) {
	executor := newDockerTestExecutor(t)
	ctx := context.Background()
	runtimeID := fmt.Sprintf("rt-budget-%d", time.Now().UnixNano())
	t.Cleanup(func() { cleanupRuntime(t, executor, runtimeID) })

	spec := dockerSpec(t, runtimeID, 1, syntheticConfig(t))
	spec.Budget = runtimecontract.ResourceBudget{
		NanoCPUs: 250_000_000, MemoryBytes: 96 << 20, MemoryReservationBytes: 32 << 20,
		PidsLimit: 48, OpenFilesLimit: 256,
	}
	if _, err := executor.Create(ctx, spec); err != nil {
		t.Fatalf("create budgeted runtime: %v", err)
	}

	container, err := executor.findRuntimeContainer(ctx, runtimeID)
	if err != nil || container == nil {
		t.Fatalf("find budgeted runtime: %v", err)
	}
	inspected := inspectRaw(t, executor, container.ID)
	if !inspected.State.Running {
		t.Fatal("the budgeted runtime is not running")
	}
	host := inspected.HostConfig
	if host.Memory != spec.Budget.MemoryBytes {
		t.Fatalf("memory limit = %d, want %d", host.Memory, spec.Budget.MemoryBytes)
	}
	if host.MemoryReservation != spec.Budget.MemoryReservationBytes {
		t.Fatalf("memory reservation = %d, want %d", host.MemoryReservation, spec.Budget.MemoryReservationBytes)
	}
	if host.NanoCpus != spec.Budget.NanoCPUs {
		t.Fatalf("cpu limit = %d, want %d", host.NanoCpus, spec.Budget.NanoCPUs)
	}
	if host.PidsLimit == nil || *host.PidsLimit != int64(spec.Budget.PidsLimit) {
		t.Fatalf("pids limit = %v, want %d", host.PidsLimit, spec.Budget.PidsLimit)
	}
	var nofile *dockerUlimit
	for i := range host.Ulimits {
		if host.Ulimits[i].Name == "nofile" {
			nofile = &host.Ulimits[i]
		}
	}
	if nofile == nil || nofile.Soft != spec.Budget.OpenFilesLimit || nofile.Hard != spec.Budget.OpenFilesLimit {
		t.Fatalf("nofile limit = %v, want %d/%d", nofile, spec.Budget.OpenFilesLimit, spec.Budget.OpenFilesLimit)
	}
	if host.LogConfig.Type != "local" || host.LogConfig.Config["max-size"] == "" || host.LogConfig.Config["max-file"] == "" {
		t.Fatalf("log budget not applied: %+v", host.LogConfig)
	}

	// The kernel-visible limits are what the collector actually runs under: the
	// runtime is healthy with the same small budget it was created with.
	observation, err := executor.observeContainerID(ctx, container.ID)
	if err != nil {
		t.Fatalf("observe budgeted runtime: %v", err)
	}
	if observation.State != runtimecontract.StateRunning {
		t.Fatalf("state = %q with the enforced budget, want running", observation.State)
	}
	if observation.LogVolumeBytes > spec.LogBudget.MaxBytes*int64(spec.LogBudget.MaxFiles) {
		t.Fatalf("log volume %d already exceeds the budget", observation.LogVolumeBytes)
	}

	// Admission against the real host: a request larger than the host's memory
	// is refused before any container is created.
	over := fmt.Sprintf("rt-over-%d", time.Now().UnixNano())
	overSpec := dockerSpec(t, over, 1, syntheticConfig(t))
	overSpec.Budget.MemoryBytes = 1 << 50
	overSpec.Budget.MemoryReservationBytes = 1 << 49
	if _, err := executor.Create(ctx, overSpec); err == nil {
		t.Fatal("an over-capacity request was accepted")
	} else {
		var protocolErr *Error
		if !errors.As(err, &protocolErr) || protocolErr.Code != runtimecontract.CodeBudgetExceeded {
			t.Fatalf("error = %v, want budget-exceeded", err)
		}
	}
	if leaked, err := executor.findRuntimeContainer(ctx, over); err != nil {
		t.Fatalf("find refused runtime: %v", err)
	} else if leaked != nil {
		t.Fatal("a container exists for a refused request")
	}
}

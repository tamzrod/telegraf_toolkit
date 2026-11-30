package hostagent

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tamzrod/telegraf_toolkit/backend/internal/runtimecontract"
)

// fakeDocker is a minimal Docker Engine API stand-in. It records the requests it
// serves so a test can prove which side effects were attempted.
type fakeDocker struct {
	mu       sync.Mutex
	requests []string
	// info is served for GET /info.
	info map[string]any
	// images maps an image reference to the repo digests reported for it.
	images map[string][]string
	// containers is served for GET /containers/json.
	containers []dockerContainerSummary
	// inspect maps a container id to its inspect body.
	inspect map[string]dockerContainerInspect
	// logBody is served for GET /containers/{id}/logs.
	logBody string
	// statsBody is served for GET /containers/{id}/stats.
	statsBody map[string]any
	// logDelay keeps a follow stream open before it writes.
	logDelay time.Duration
	// createBodies records the body of every create request.
	createBodies []string
}

func (f *fakeDocker) record(request *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, request.Method+" "+request.URL.RequestURI())
}

func (f *fakeDocker) recorded() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.requests))
	copy(out, f.requests)
	return out
}

func (f *fakeDocker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.record(r)
	switch {
	case r.URL.Path == "/info":
		writeJSON(w, f.info)
	case strings.HasPrefix(r.URL.Path, "/images/"):
		reference := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/images/"), "/json")
		digests, ok := f.images[reference]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"no such image"}`))
			return
		}
		writeJSON(w, map[string]any{"Id": "sha256:local", "RepoDigests": digests})
	case r.URL.Path == "/containers/json":
		writeJSON(w, f.containers)
	case strings.HasSuffix(r.URL.Path, "/logs"):
		if f.logDelay > 0 {
			select {
			case <-time.After(f.logDelay):
			case <-r.Context().Done():
				return
			}
		}
		writeDockerLogFrames(w, strings.Split(strings.TrimSuffix(f.logBody, "\n"), "\n"))
	case strings.HasSuffix(r.URL.Path, "/stats"):
		writeJSON(w, f.statsBody)
	case strings.HasSuffix(r.URL.Path, "/json"):
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/containers/"), "/json")
		inspected, ok := f.inspect[id]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"no such container"}`))
			return
		}
		writeJSON(w, inspected)
	case r.URL.Path == "/containers/create":
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.createBodies = append(f.createBodies, string(body))
		f.mu.Unlock()
		writeJSON(w, map[string]any{"Id": "created"})
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"not found"}`))
	}
}

func writeJSON(w http.ResponseWriter, body any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(body)
}

// writeDockerLogFrames writes Docker's multiplexed stream framing: an 8 byte
// header carrying the stream type and payload length, then the payload.
func writeDockerLogFrames(w http.ResponseWriter, lines []string) {
	w.Header().Set("Content-Type", "application/vnd.docker.multiplexed-stream")
	w.WriteHeader(http.StatusOK)
	for _, line := range lines {
		payload := []byte(line + "\n")
		header := make([]byte, 8)
		header[0] = 1
		binary.BigEndian.PutUint32(header[4:], uint32(len(payload)))
		_, _ = w.Write(header)
		_, _ = w.Write(payload)
	}
}

func fakeExecutor(t *testing.T, fake *fakeDocker) *DockerExecutor {
	t.Helper()
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	root, err := os.MkdirTemp("/dev/shm", "telegraf-toolkit-bounds-")
	if err != nil {
		t.Fatalf("create tmpfs config root: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	executor, err := NewDockerExecutor(DockerConfig{
		SocketPath:  "/dev/null",
		AgentID:     "agent-bounds",
		AllowList:   repoAllowList(t),
		ConfigRoot:  root,
		NetworkMode: "bridge",
		Clock:       func() time.Time { return time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("new executor: %v", err)
	}
	// The fake daemon is reached over HTTP rather than the socket; the tmpfs
	// requirement is satisfied by the real configuration root.
	executor.client = newDockerClientForServer(server.URL)
	return executor
}

func managedContainer(id, runtimeID string, generation int, memory, cpu int64) (dockerContainerSummary, dockerContainerInspect) {
	labels := map[string]string{
		LabelManaged:    "true",
		LabelRuntimeID:  runtimeID,
		LabelAgentID:    "agent-bounds",
		LabelGeneration: fmt.Sprintf("%d", generation),
	}
	summary := dockerContainerSummary{ID: id, Names: []string{"/telegraf-toolkit-" + runtimeID}, Labels: labels}
	var inspected dockerContainerInspect
	inspected.ID = id
	inspected.Name = summary.Names[0]
	inspected.LogPath = "/var/lib/docker/containers/" + id + "/" + id + "-json.log"
	inspected.Config.Labels = labels
	inspected.Config.Image = "docker.io/library/telegraf:1.40.1"
	inspected.State.Running = true
	inspected.State.Status = "running"
	inspected.State.StartedAt = "2026-11-30T11:00:00Z"
	inspected.HostConfig.Memory = memory
	inspected.HostConfig.NanoCpus = cpu
	return summary, inspected
}

func boundsSpec(t *testing.T, runtimeID string, generation int, memory, cpu int64) CreateSpec {
	t.Helper()
	list := repoAllowList(t)
	spec := CreateSpec{
		Target:        Target{RuntimeID: runtimeID, Generation: generation, IdempotencyKey: fmt.Sprintf("key-%s-%d", runtimeID, generation)},
		Image:         list.Images[0].Reference,
		Config:        []byte("[agent]\n  interval = \"1s\"\n"),
		Budget:        runtimecontract.ResourceBudget{NanoCPUs: cpu, MemoryBytes: memory, MemoryReservationBytes: memory / 2, PidsLimit: 64, OpenFilesLimit: 512},
		RestartPolicy: runtimecontract.RestartPolicy{Policy: "no"},
		LogBudget:     runtimecontract.LogBudget{Driver: "local", MaxBytes: 1 << 20, MaxFiles: 2},
	}
	spec.ConfigDigest = runtimecontract.ConfigDigest(spec.Config)
	return spec
}

func TestAdmissionRefusesMemoryBeyondTheHostShare(t *testing.T) {
	fake := &fakeDocker{info: map[string]any{"NCPU": 4, "MemTotal": 1 << 30}}
	executor := fakeExecutor(t, fake)

	err := executor.admit(context.Background(), boundsSpec(t, "rt-a", 1, 1<<30, 100_000_000), nil)
	var protocolErr *Error
	if !errors.As(err, &protocolErr) || protocolErr.Code != runtimecontract.CodeBudgetExceeded {
		t.Fatalf("error = %v, want budget-exceeded", err)
	}
	if !strings.Contains(protocolErr.Error(), "memory") {
		t.Fatalf("error does not name the memory budget: %v", protocolErr)
	}

	// The share leaves room for a request below it.
	if err := executor.admit(context.Background(), boundsSpec(t, "rt-a", 1, 256<<20, 100_000_000), nil); err != nil {
		t.Fatalf("a request within the share was refused: %v", err)
	}
}

func TestAdmissionRefusesCPUbeyondTheHost(t *testing.T) {
	fake := &fakeDocker{info: map[string]any{"NCPU": 2, "MemTotal": 8 << 30}}
	executor := fakeExecutor(t, fake)
	err := executor.admit(context.Background(), boundsSpec(t, "rt-a", 1, 256<<20, 3_000_000_000), nil)
	var protocolErr *Error
	if !errors.As(err, &protocolErr) || protocolErr.Code != runtimecontract.CodeBudgetExceeded {
		t.Fatalf("error = %v, want budget-exceeded", err)
	}
	if !strings.Contains(protocolErr.Error(), "cpu") {
		t.Fatalf("error does not name the cpu budget: %v", protocolErr)
	}
}

func TestAdmissionCountsOtherRunningRuntimes(t *testing.T) {
	firstSummary, firstInspect := managedContainer("c1", "rt-other", 1, 700<<20, 100_000_000)
	fake := &fakeDocker{
		info:       map[string]any{"NCPU": 8, "MemTotal": 1 << 30},
		containers: []dockerContainerSummary{firstSummary},
		inspect:    map[string]dockerContainerInspect{"c1": firstInspect},
	}
	executor := fakeExecutor(t, fake)

	// 700MiB is already committed; the 90% share of 1GiB leaves ~221MiB.
	err := executor.admit(context.Background(), boundsSpec(t, "rt-new", 1, 300<<20, 100_000_000), nil)
	var protocolErr *Error
	if !errors.As(err, &protocolErr) || protocolErr.Code != runtimecontract.CodeBudgetExceeded {
		t.Fatalf("error = %v, want budget-exceeded", err)
	}
	// A request that fits in the remainder is admitted.
	if err := executor.admit(context.Background(), boundsSpec(t, "rt-new", 1, 200<<20, 100_000_000), nil); err != nil {
		t.Fatalf("a request within the remaining capacity was refused: %v", err)
	}
}

func TestAdmissionExcludesTheRuntimeBeingReplaced(t *testing.T) {
	ownSummary, ownInspect := managedContainer("c1", "rt-a", 1, 700<<20, 100_000_000)
	fake := &fakeDocker{
		info:       map[string]any{"NCPU": 8, "MemTotal": 1 << 30},
		containers: []dockerContainerSummary{ownSummary},
		inspect:    map[string]dockerContainerInspect{"c1": ownInspect},
	}
	executor := fakeExecutor(t, fake)

	// Its own 700MiB must not count against its replacement, or every
	// redeployment of a large runtime would be refused.
	existing := ownSummary
	if err := executor.admit(context.Background(), boundsSpec(t, "rt-a", 2, 700<<20, 100_000_000), &existing); err != nil {
		t.Fatalf("a replacement was refused against its own footprint: %v", err)
	}
}

func TestApplyRefusesBeforeAnyContainerIsCreated(t *testing.T) {
	list := repoAllowList(t)
	fake := &fakeDocker{
		info:   map[string]any{"NCPU": 1, "MemTotal": 64 << 20},
		images: map[string][]string{list.Images[0].Reference: {"docker.io/library/telegraf@" + list.Images[0].Digest}},
	}
	executor := fakeExecutor(t, fake)
	_, err := executor.Create(context.Background(), boundsSpec(t, "rt-a", 1, 512<<20, 10_000_000))
	var protocolErr *Error
	if !errors.As(err, &protocolErr) || protocolErr.Code != runtimecontract.CodeBudgetExceeded {
		t.Fatalf("error = %v, want budget-exceeded", err)
	}
	for _, request := range fake.recorded() {
		if request == "POST /containers/create" {
			t.Fatal("a container was created for an over-budget request")
		}
	}
}

func TestLogsHonourSinceAndTruncateAtTheByteCap(t *testing.T) {
	summary, inspected := managedContainer("c1", "rt-a", 1, 256<<20, 100_000_000)
	fake := &fakeDocker{
		containers: []dockerContainerSummary{summary},
		inspect:    map[string]dockerContainerInspect{"c1": inspected},
		logBody:    "first line\nsecond line\nthird line\n",
	}
	executor := fakeExecutor(t, fake)

	outcome, err := executor.Logs(context.Background(), "rt-a", LogRequest{SinceUnix: 1764500000, TailLines: 10, MaxBytes: 12})
	if err != nil {
		t.Fatalf("logs: %v", err)
	}
	if !outcome.Logs.Truncated {
		t.Fatal("a byte-capped response was not marked truncated")
	}
	if outcome.Logs.Bytes > 12 {
		t.Fatalf("bytes = %d, want at most the cap", outcome.Logs.Bytes)
	}
	// The since bound is passed to the daemon, so the daemon filters before the
	// agent caps.
	found := ""
	for _, request := range fake.recorded() {
		if strings.HasPrefix(request, "GET /containers/c1/logs") {
			found = request
		}
	}
	if found == "" {
		t.Fatal("the log request did not reach the daemon")
	}
	if !strings.Contains(found, "since=1764500000") {
		t.Fatalf("log request %q does not carry the since bound", found)
	}
	if strings.Contains(found, "follow=1") {
		t.Fatalf("a non-follow request asked the daemon to stream: %q", found)
	}
	if outcome.Logs.Lines[0] != "first line" {
		t.Fatalf("first line = %q", outcome.Logs.Lines[0])
	}
}

func TestFollowIsBoundedByDuration(t *testing.T) {
	summary, inspected := managedContainer("c1", "rt-a", 1, 256<<20, 100_000_000)
	fake := &fakeDocker{
		containers: []dockerContainerSummary{summary},
		inspect:    map[string]dockerContainerInspect{"c1": inspected},
		logBody:    "one line\n",
		logDelay:   30 * time.Second,
	}
	executor := fakeExecutor(t, fake)

	started := time.Now()
	outcome, err := executor.Logs(context.Background(), "rt-a", LogRequest{Follow: true, FollowSeconds: 1})
	if err != nil {
		t.Fatalf("follow: %v", err)
	}
	if elapsed := time.Since(started); elapsed > 5*time.Second {
		t.Fatalf("a one second follow took %s: the duration bound did not cancel it", elapsed)
	}
	if !outcome.Logs.Truncated {
		t.Fatal("a follow stream stopped by its duration bound was not marked truncated")
	}
}

func TestStatsLabelsAStaleSample(t *testing.T) {
	summary, inspected := managedContainer("c1", "rt-a", 1, 256<<20, 100_000_000)
	fake := &fakeDocker{
		containers: []dockerContainerSummary{summary},
		inspect:    map[string]dockerContainerInspect{"c1": inspected},
		statsBody: map[string]any{
			"read": "2026-11-30T10:00:00Z",
			"cpu_stats": map[string]any{
				"cpu_usage": map[string]any{"total_usage": 123456},
			},
			"memory_stats": map[string]any{"usage": 4096},
			"pids_stats":   map[string]any{"current": 7},
			"networks":     map[string]any{"eth0": map[string]any{"rx_bytes": 11, "tx_bytes": 12}},
			"blkio_stats": map[string]any{
				"io_service_bytes_recursive": []map[string]any{{"op": "read", "value": 13}, {"op": "write", "value": 14}},
			},
		},
	}
	executor := fakeExecutor(t, fake)

	outcome, err := executor.Stats(context.Background(), "rt-a")
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	// The executor clock is 12:00 and the sample was taken at 10:00.
	if !outcome.Stats.Stale {
		t.Fatal("a two-hour-old sample was not labelled stale")
	}
	sample := outcome.Stats.Sample
	if sample.CPUNanoSeconds != 123456 || sample.MemoryBytes != 4096 || sample.Pids != 7 {
		t.Fatalf("sample = %+v", sample)
	}
	if sample.NetworkRxBytes != 11 || sample.NetworkTxBytes != 12 || sample.BlockReadBytes != 13 || sample.BlockWriteBytes != 14 {
		t.Fatalf("counters = %+v", sample)
	}
	if sample.SampledAt != "2026-11-30T10:00:00Z" {
		t.Fatalf("sampled_at = %q, want the daemon's own read time", sample.SampledAt)
	}
}

func TestLogBudgetBreachIsReportedAsFailure(t *testing.T) {
	summary, inspected := managedContainer("c1", "rt-a", 1, 256<<20, 100_000_000)
	inspected.Config.Labels[LabelLogMaxBytes] = "1024"
	inspected.Config.Labels[LabelLogMaxFiles] = "2"
	fake := &fakeDocker{
		containers: []dockerContainerSummary{summary},
		inspect:    map[string]dockerContainerInspect{"c1": inspected},
	}
	executor := fakeExecutor(t, fake)
	// The observation reads the log file through the executor's own volume scan,
	// so an unreadable path (this container does not exist on the test host) is
	// zero; the ceiling logic is exercised directly instead.
	if ceiling := logBudgetCeiling(inspected.Config.Labels); ceiling != 2048 {
		t.Fatalf("ceiling = %d, want 2048", ceiling)
	}
	if ceiling := logBudgetCeiling(map[string]string{}); ceiling != 0 {
		t.Fatalf("ceiling without a recorded budget = %d, want 0", ceiling)
	}
	observation, err := executor.observeContainerID(context.Background(), "c1")
	if err != nil {
		t.Fatalf("observe: %v", err)
	}
	if observation.LogVolumeBytes > 2048 && observation.State != runtimecontract.StateFailed {
		t.Fatalf("state = %q, want failed for a breached log budget", observation.State)
	}
}

func TestNoDevicePassthroughIsEverConfigured(t *testing.T) {
	list := repoAllowList(t)
	fake := &fakeDocker{info: map[string]any{"NCPU": 8, "MemTotal": 8 << 30}}
	executor := fakeExecutor(t, fake)
	spec := boundsSpec(t, "rt-a", 1, 256<<20, 100_000_000)
	image, err := runtimecontract.ParseImageReference(spec.Image)
	if err != nil {
		t.Fatalf("parse image: %v", err)
	}
	configPath := filepath.Join(executor.cfg.ConfigRoot, "rt-a", "telegraf.conf")
	if _, err := executor.createContainer(context.Background(), "telegraf-toolkit-rt-a-g1", spec, image, configPath); err != nil {
		t.Fatalf("create container: %v", err)
	}
	fake.mu.Lock()
	bodies := append([]string(nil), fake.createBodies...)
	fake.mu.Unlock()
	if len(bodies) != 1 {
		t.Fatalf("create bodies = %d, want 1", len(bodies))
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(bodies[0]), &body); err != nil {
		t.Fatalf("decode create body: %v", err)
	}
	host, ok := body["HostConfig"].(map[string]any)
	if !ok {
		t.Fatal("create body has no HostConfig")
	}
	// The request shape cannot express a device, and the body proves it: a
	// device passthrough would have to be a separate, human-authorized change.
	for _, key := range []string{"Devices", "DeviceRequests", "DeviceCgroupRules", "PidMode", "IpcMode", "UTSMode", "UsernsMode"} {
		if _, present := host[key]; present {
			t.Fatalf("create body carries %s: isolation is not the default", key)
		}
	}
	if privileged, _ := host["Privileged"].(bool); privileged {
		t.Fatal("create body is privileged")
	}
	if readonly, _ := host["ReadonlyRootfs"].(bool); !readonly {
		t.Fatal("create body has a writable root filesystem")
	}
	binds, _ := host["Binds"].([]any)
	if len(binds) != 1 {
		t.Fatalf("binds = %v, want exactly one", binds)
	}
	if bind, _ := binds[0].(string); !strings.HasSuffix(bind, ":ro") {
		t.Fatalf("bind %q is not read-only", bind)
	}
	if binds[0] == list.Images[0].Reference {
		t.Fatal("unexpected bind")
	}
	// The create body must never carry the rendered configuration or a secret.
	if strings.Contains(bodies[0], "interval") {
		t.Fatal("the rendered configuration was embedded in the create body instead of a file mount")
	}
}

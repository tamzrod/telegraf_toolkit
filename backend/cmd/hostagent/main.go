// Command hostagent runs the restricted host agent of
// docs/contracts/runtime.md sections 11-13.
//
// It listens on a fixed filesystem Unix domain socket, authenticates the
// connecting peer with SO_PEERCRED, enforces the operation allow-list and
// dispatches allow-listed operations to its executor. It never listens on TCP,
// never proxies the Docker socket and never logs configuration bytes or secret
// values.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/tamzrod/telegraf_toolkit/backend/internal/hostagent"
	"github.com/tamzrod/telegraf_toolkit/backend/internal/runtimecontract"
	"github.com/tamzrod/telegraf_toolkit/backend/internal/version"
)

func main() {
	socketPath := flag.String("socket", "/run/telegraf-toolkit/agent.sock", "fixed installation Unix domain socket path")
	agentID := flag.String("agent-id", "", "stable agent identity recorded in desired state and observations")
	allowedUID := flag.Int("allowed-uid", -1, "uid of the approved API service account (SO_PEERCRED)")
	allowedGID := flag.Int("allowed-gid", -1, "gid of the approved API service account (SO_PEERCRED)")
	socketGID := flag.Int("socket-gid", -1, "gid that owns the socket (dedicated group); -1 leaves it unchanged")
	auditPath := flag.String("audit-file", "/var/log/telegraf-toolkit/agent-audit.log", "append-only agent audit file")
	executorKind := flag.String("executor", "unavailable", "executor: docker, unavailable (refuse every operation) or fake (protocol-only, no container)")
	dockerSocket := flag.String("docker-socket", "/var/run/docker.sock", "Docker Engine socket (agent-only; never exposed to the API or browser)")
	imageAllowList := flag.String("image-allowlist", "/etc/telegraf-toolkit/image-allowlist.json", "human-reviewed digest-pinned image allow-list")
	configRoot := flag.String("config-root", "/run/telegraf-toolkit/runtimes", "tmpfs-backed per-runtime configuration root")
	networkMode := flag.String("network", "bridge", "fixed installation network mode for collector containers")
	runtimeUser := flag.String("runtime-user", "999:999", "unprivileged uid:gid the collector runs as and that owns its rendered configuration")
	readTimeout := flag.Duration("read-timeout", 10*time.Second, "per-request read timeout")
	writeTimeout := flag.Duration("write-timeout", 10*time.Second, "per-response write timeout")
	flag.Parse()

	executorOptions := executorConfig{
		kind:           *executorKind,
		dockerSocket:   *dockerSocket,
		imageAllowList: *imageAllowList,
		configRoot:     *configRoot,
		networkMode:    *networkMode,
		runtimeUser:    *runtimeUser,
		agentID:        *agentID,
	}
	if err := run(*socketPath, *agentID, *allowedUID, *allowedGID, *socketGID, *auditPath, executorOptions, *readTimeout, *writeTimeout); err != nil {
		log.Fatalf("hostagent: %v", err)
	}
}

// executorConfig carries the executor selection flags.
type executorConfig struct {
	kind           string
	dockerSocket   string
	imageAllowList string
	configRoot     string
	networkMode    string
	runtimeUser    string
	agentID        string
}

// parseRuntimeUser splits a "uid:gid" installation value.
func parseRuntimeUser(value string) (int, int, error) {
	parts := strings.SplitN(value, ":", 2)
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("runtime user %q must be uid:gid", value)
	}
	uid, err := strconv.Atoi(parts[0])
	if err != nil {
		return 0, 0, fmt.Errorf("runtime user uid %q is not a number", parts[0])
	}
	gid, err := strconv.Atoi(parts[1])
	if err != nil {
		return 0, 0, fmt.Errorf("runtime user gid %q is not a number", parts[1])
	}
	if uid <= 0 || gid <= 0 {
		return 0, 0, errors.New("runtime user uid and gid must be positive")
	}
	return uid, gid, nil
}

func run(socketPath, agentID string, allowedUID, allowedGID, socketGID int, auditPath string, executorOptions executorConfig, readTimeout, writeTimeout time.Duration) error {
	executor, err := buildExecutor(executorOptions)
	if err != nil {
		return err
	}
	auditor, err := hostagent.NewFileAuditor(auditPath, hostagent.DefaultAuditMaxBytes)
	if err != nil {
		return err
	}

	cfg := hostagent.DefaultConfig(agentID, socketPath, allowedUID, allowedGID)
	cfg.SocketGID = socketGID
	cfg.Executor = executor
	cfg.Auditor = auditor
	cfg.ReadTimeout = readTimeout
	cfg.WriteTimeout = writeTimeout
	cfg.Logger = log.New(os.Stderr, "hostagent: ", log.LstdFlags)

	server, err := hostagent.NewServer(cfg)
	if err != nil {
		return err
	}
	if err := server.Listen(); err != nil {
		return err
	}
	log.Printf("telegraf-toolkit hostagent %s listening on %s (executor=%s, audit=%s)", version.Version, socketPath, executorOptions.kind, auditPath)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- server.Serve(ctx) }()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	select {
	case sig := <-stop:
		log.Printf("received %s, shutting down", sig)
		cancel()
		_ = server.Close()
		return <-done
	case err := <-done:
		return err
	}
}

// buildExecutor selects the executor. Without a container executor the agent
// refuses every container operation rather than pretending to succeed.
func buildExecutor(options executorConfig) (hostagent.Executor, error) {
	switch options.kind {
	case "unavailable":
		return hostagent.UnavailableExecutor{Reason: "this agent build has no container executor"}, nil
	case "fake":
		return &hostagent.FakeExecutor{Observations: map[string]runtimecontract.Observation{}}, nil
	case "docker":
		allowList, err := hostagent.LoadImageAllowList(options.imageAllowList)
		if err != nil {
			return nil, err
		}
		uid, gid, err := parseRuntimeUser(options.runtimeUser)
		if err != nil {
			return nil, err
		}
		return hostagent.NewDockerExecutor(hostagent.DockerConfig{
			SocketPath:  options.dockerSocket,
			AgentID:     options.agentID,
			AllowList:   allowList,
			ConfigRoot:  options.configRoot,
			NetworkMode: options.networkMode,
			RuntimeUID:  uid,
			RuntimeGID:  gid,
		})
	default:
		return nil, fmt.Errorf("executor %q is not available in this build", options.kind)
	}
}

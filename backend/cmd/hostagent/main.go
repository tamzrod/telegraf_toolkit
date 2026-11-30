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
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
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
	executorKind := flag.String("executor", "unavailable", "executor: unavailable (refuse every operation) or fake (protocol-only, no container)")
	readTimeout := flag.Duration("read-timeout", 10*time.Second, "per-request read timeout")
	writeTimeout := flag.Duration("write-timeout", 10*time.Second, "per-response write timeout")
	flag.Parse()

	if err := run(*socketPath, *agentID, *allowedUID, *allowedGID, *socketGID, *auditPath, *executorKind, *readTimeout, *writeTimeout); err != nil {
		log.Fatalf("hostagent: %v", err)
	}
}

func run(socketPath, agentID string, allowedUID, allowedGID, socketGID int, auditPath, executorKind string, readTimeout, writeTimeout time.Duration) error {
	executor, err := buildExecutor(executorKind)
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
	log.Printf("telegraf-toolkit hostagent %s listening on %s (executor=%s, audit=%s)", version.Version, socketPath, executorKind, auditPath)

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

// buildExecutor selects the executor. "docker" is added by P5-004; until then a
// build without a container executor refuses every container operation rather
// than pretending to succeed.
func buildExecutor(kind string) (hostagent.Executor, error) {
	switch kind {
	case "unavailable":
		return hostagent.UnavailableExecutor{Reason: "this agent build has no container executor"}, nil
	case "fake":
		return &hostagent.FakeExecutor{Observations: map[string]runtimecontract.Observation{}}, nil
	default:
		return nil, fmt.Errorf("executor %q is not available in this build", kind)
	}
}

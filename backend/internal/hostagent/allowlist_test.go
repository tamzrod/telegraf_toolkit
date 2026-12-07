package hostagent

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/tamzrod/telegraf_toolkit/backend/internal/runtimecontract"
)

func writeAllowList(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "allowlist.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write allow-list: %v", err)
	}
	return path
}

func validEntryJSON(reference, version string) string {
	return `{
  "version": 1,
  "images": [
    {
      "reference": "` + reference + `",
      "version": "` + version + `",
      "platform": "linux/amd64",
      "source": "test",
      "recorded_at": "2026-11-30"
    }
  ]
}`
}

const validDigestReference = "docker.io/library/telegraf@sha256:e91237482edcb054c81571923c6b7cf64f06ed6087a2f9cf0bd3bc2cd8c0ed61"

func TestLoadImageAllowListAcceptsPinnedBaseline(t *testing.T) {
	list, err := LoadImageAllowList(writeAllowList(t, validEntryJSON(validDigestReference, "1.40.1")))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	ref, err := parseTestReference(validDigestReference)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := list.Verify(ref); err != nil {
		t.Fatalf("verify approved reference: %v", err)
	}
}

func TestLoadImageAllowListRefusesTagReference(t *testing.T) {
	if _, err := LoadImageAllowList(writeAllowList(t, validEntryJSON("docker.io/library/telegraf:1.40.1", "1.40.1"))); err == nil {
		t.Fatal("allow-list accepted a tag-only reference")
	}
}

func TestLoadImageAllowListRefusesOtherRepository(t *testing.T) {
	other := "docker.io/library/alpine@sha256:" + strings.Repeat("a", 64)
	if _, err := LoadImageAllowList(writeAllowList(t, validEntryJSON(other, "1.40.1"))); err == nil {
		t.Fatal("allow-list accepted a non-Telegraf repository")
	}
}

func TestLoadImageAllowListRefusesOtherVersion(t *testing.T) {
	if _, err := LoadImageAllowList(writeAllowList(t, validEntryJSON(validDigestReference, "1.41.0"))); err == nil {
		t.Fatal("allow-list accepted a version other than the pinned baseline")
	}
}

func TestLoadImageAllowListRefusesMismatchedDigest(t *testing.T) {
	content := `{
  "version": 1,
  "images": [
    {
      "reference": "` + validDigestReference + `",
      "digest": "sha256:` + strings.Repeat("f", 64) + `",
      "version": "1.40.1",
      "source": "test",
      "recorded_at": "2026-11-30"
    }
  ]
}`
	if _, err := LoadImageAllowList(writeAllowList(t, content)); err == nil {
		t.Fatal("allow-list accepted a digest that does not match its reference")
	}
}

func TestLoadImageAllowListRefusesMissingProvenance(t *testing.T) {
	content := `{
  "version": 1,
  "images": [
    {
      "reference": "` + validDigestReference + `",
      "version": "1.40.1",
      "recorded_at": "2026-11-30"
    }
  ]
}`
	if _, err := LoadImageAllowList(writeAllowList(t, content)); err == nil {
		t.Fatal("allow-list accepted an entry without a provenance source")
	}
}

func TestLoadImageAllowListRefusesEmptySet(t *testing.T) {
	if _, err := LoadImageAllowList(writeAllowList(t, `{"version":1,"images":[]}`)); err == nil {
		t.Fatal("allow-list accepted an empty set")
	}
}

func TestDockerExecutorRefusesNonTmpfsConfigRoot(t *testing.T) {
	list, err := LoadImageAllowList(filepath.Join("..", "..", "..", "testing", "runtime", "image-allowlist.json"))
	if err != nil {
		t.Fatalf("load repository allow-list: %v", err)
	}
	// Create a unique temporary directory on the disk-backed root filesystem.
	// We use os.MkdirTemp with a pattern in /var/tmp to ensure it's not on tmpfs.
	// The test verifies the filesystem type and cleans up only test-owned files.
	diskBackedDir, err := os.MkdirTemp("/var/tmp", "telegraf-toolkit-test-non-tmpfs-*")
	if err != nil {
		t.Fatalf("create temporary directory: %v", err)
	}
	defer func() {
		if err := os.RemoveAll(diskBackedDir); err != nil {
			t.Logf("cleanup temporary directory %s: %v", diskBackedDir, err)
		}
	}()

	// Verify the directory is not on tmpfs before testing.
	var stat syscall.Statfs_t
	if err := syscall.Statfs(diskBackedDir, &stat); err != nil {
		t.Fatalf("stat temporary directory: %v", err)
	}
	if stat.Type == 0x01021994 { // tmpfs magic
		t.Skip("test environment has /var/tmp on tmpfs; cannot test disk-backed refusal")
	}

	_, err = NewDockerExecutor(DockerConfig{
		SocketPath: "/var/run/docker.sock",
		AgentID:    "agent-test",
		AllowList:  list,
		ConfigRoot: diskBackedDir,
	})
	if err == nil {
		t.Fatal("executor accepted a disk-backed configuration root")
	}
	if !strings.Contains(err.Error(), "tmpfs") {
		t.Fatalf("error = %v, want a tmpfs refusal", err)
	}
}

func TestDockerExecutorRefusesHostNetwork(t *testing.T) {
	list, err := LoadImageAllowList(filepath.Join("..", "..", "..", "testing", "runtime", "image-allowlist.json"))
	if err != nil {
		t.Fatalf("load repository allow-list: %v", err)
	}
	for _, mode := range []string{"host", "container"} {
		_, err := NewDockerExecutor(DockerConfig{
			SocketPath: "/var/run/docker.sock", AgentID: "agent-test",
			AllowList: list, ConfigRoot: "/dev/shm", NetworkMode: mode,
		})
		if err == nil {
			t.Fatalf("executor accepted network mode %q", mode)
		}
	}
}

func TestDockerExecutorRefusesMissingImageInAllowList(t *testing.T) {
	list, err := LoadImageAllowList(filepath.Join("..", "..", "..", "testing", "runtime", "image-allowlist.json"))
	if err != nil {
		t.Fatalf("load repository allow-list: %v", err)
	}
	ref, err := parseTestReference("docker.io/library/telegraf@sha256:" + strings.Repeat("9", 64))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := list.Verify(ref); err == nil {
		t.Fatal("an unapproved digest passed verification")
	}
}

func parseTestReference(value string) (runtimecontract.ImageReference, error) {
	return runtimecontract.ParseImageReference(value)
}

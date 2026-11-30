package runtimecontract

import (
	"strings"
	"testing"
)

func TestParseImageReferenceRequiresDigestPin(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	valid := []string{
		"telegraf@" + digest,
		"docker.io/library/telegraf@" + digest,
		"registry.example.test:5000/tools/telegraf@" + digest,
	}
	for _, raw := range valid {
		if _, err := ParseImageReference(raw); err != nil {
			t.Fatalf("ParseImageReference(%q) = %v, want success", raw, err)
		}
	}

	invalid := []string{
		"",
		"telegraf",
		"telegraf:1.40.1",
		"telegraf:latest",
		"telegraf:1.40.1@" + digest,
		"telegraf@sha256:" + strings.Repeat("A", 64),
		"telegraf@sha256:abc",
		"telegraf@md5:" + strings.Repeat("a", 32),
		"Telegraf@" + digest,
		"telegraf@",
		"telegraf@sha256:" + strings.Repeat("a", 63),
	}
	for _, raw := range invalid {
		if _, err := ParseImageReference(raw); err == nil {
			t.Fatalf("ParseImageReference(%q) succeeded, want refusal", raw)
		}
	}
}

func TestImageReferenceRoundTrips(t *testing.T) {
	digest := "sha256:" + strings.Repeat("b", 64)
	ref, err := ParseImageReference("telegraf@" + digest)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if ref.String() != "telegraf@"+digest {
		t.Fatalf("String() = %q", ref.String())
	}
	if !ref.Valid() {
		t.Fatal("a parsed reference must be valid")
	}
}

func TestResourceBudgetRefusesOverAndUnderBudget(t *testing.T) {
	valid := ResourceBudget{
		NanoCPUs: 500_000_000, MemoryBytes: 256 << 20, MemoryReservationBytes: 64 << 20,
		PidsLimit: 128, OpenFilesLimit: 1024,
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid budget refused: %v", err)
	}

	overCPU := valid
	overCPU.NanoCPUs = MaxNanoCPUs + 1
	if err := overCPU.Validate(); err == nil {
		t.Fatal("an over-budget CPU request was accepted")
	}

	overMemory := valid
	overMemory.MemoryBytes = MaxMemoryBytes + 1
	if err := overMemory.Validate(); err == nil {
		t.Fatal("an over-budget memory request was accepted")
	}

	reservationAboveLimit := valid
	reservationAboveLimit.MemoryReservationBytes = valid.MemoryBytes + 1
	if err := reservationAboveLimit.Validate(); err == nil {
		t.Fatal("a reservation above the limit was accepted")
	}

	noPids := valid
	noPids.PidsLimit = 0
	if err := noPids.Validate(); err == nil {
		t.Fatal("an unlimited PID budget was accepted")
	}
}

func TestRestartPolicyRejectsAlways(t *testing.T) {
	if err := (RestartPolicy{Policy: "always"}).Validate(); err == nil {
		t.Fatal("restart policy always was accepted")
	}
	if err := (RestartPolicy{Policy: "on-failure", MaxRetries: 3, BackoffSeconds: 5}).Validate(); err != nil {
		t.Fatalf("bounded on-failure policy refused: %v", err)
	}
	if err := (RestartPolicy{Policy: "no", MaxRetries: 2}).Validate(); err == nil {
		t.Fatal("policy no accepted retries")
	}
}

func TestLogBudgetRequiresBoundedLocalDriver(t *testing.T) {
	if err := (LogBudget{Driver: "local", MaxBytes: 1 << 20, MaxFiles: 3}).Validate(); err != nil {
		t.Fatalf("bounded local log budget refused: %v", err)
	}
	if err := (LogBudget{Driver: "syslog", MaxBytes: 1 << 20, MaxFiles: 3}).Validate(); err == nil {
		t.Fatal("a remote log driver was accepted")
	}
	if err := (LogBudget{Driver: "local", MaxBytes: 0, MaxFiles: 3}).Validate(); err == nil {
		t.Fatal("an unbounded log size was accepted")
	}
	if err := (LogBudget{Driver: "local", MaxBytes: 1 << 20, MaxFiles: 0}).Validate(); err == nil {
		t.Fatal("zero retained log files was accepted")
	}
}

func TestAllowListIsExplicit(t *testing.T) {
	if len(AllowedKinds) != 11 {
		t.Fatalf("allow-list has %d entries, want 11", len(AllowedKinds))
	}
	for _, kind := range AllowedKinds {
		if !kind.Valid() {
			t.Fatalf("allow-listed kind %q is not Valid", kind)
		}
	}
	for _, denied := range []Kind{"docker.exec", "container.remove-all", "image.pull", "runtime.exec", ""} {
		if denied.Valid() {
			t.Fatalf("kind %q must not be on the allow-list", denied)
		}
	}
	if KindInspect.Mutating() || KindLogs.Mutating() {
		t.Fatal("read operations must not be treated as mutating")
	}
	if !KindCreate.Mutating() || !KindRemove.Mutating() {
		t.Fatal("create and remove must be mutating")
	}
}

func TestConvergenceRequiresMatchingDigestsAndOwnership(t *testing.T) {
	desired := DesiredState{
		ConfigDigest: "sha256:" + strings.Repeat("c", 64),
		Image:        ImageReference{Name: "telegraf", Digest: "sha256:" + strings.Repeat("d", 64)},
	}
	converged := Observation{
		State:        StateRunning,
		Managed:      true,
		ConfigDigest: desired.ConfigDigest,
		ImageDigest:  desired.Image.Digest,
	}
	if !desired.Converged(converged) {
		t.Fatal("matching observation was not converged")
	}

	cases := map[string]Observation{
		"unknown state":       {State: StateUnknown, Managed: true, ConfigDigest: desired.ConfigDigest, ImageDigest: desired.Image.Digest},
		"unmanaged container": {State: StateRunning, Managed: false, ConfigDigest: desired.ConfigDigest, ImageDigest: desired.Image.Digest},
		"different config":    {State: StateRunning, Managed: true, ConfigDigest: "sha256:" + strings.Repeat("e", 64), ImageDigest: desired.Image.Digest},
		"different image":     {State: StateRunning, Managed: true, ConfigDigest: desired.ConfigDigest, ImageDigest: "sha256:" + strings.Repeat("f", 64)},
	}
	for name, observation := range cases {
		if desired.Converged(observation) {
			t.Fatalf("%s: reported as converged", name)
		}
	}
}

func TestOperationStatesNeverTreatUnknownAsSuccess(t *testing.T) {
	if OpUnknown.Success() {
		t.Fatal("unknown must not be reported as success")
	}
	if !OpSucceeded.Success() {
		t.Fatal("succeeded must be success")
	}
	if !OpDispatched.InFlight() || !OpAccepted.InFlight() || !OpInProgress.InFlight() {
		t.Fatal("non-terminal operations must occupy the in-flight slot")
	}
	if OpSucceeded.InFlight() || OpFailed.InFlight() || OpUnknown.InFlight() || OpCancelled.InFlight() {
		t.Fatal("terminal operations must not occupy the in-flight slot")
	}
}

func TestSanitizeRedactsRenderedReferences(t *testing.T) {
	message := "deploy failed: token=@{toolkit:cred-ref-9}\nsecond line"
	cleaned := Sanitize(message)
	if strings.Contains(cleaned, "cred-ref-9") {
		t.Fatalf("sanitize retained the reference: %q", cleaned)
	}
	if strings.Contains(cleaned, "\n") {
		t.Fatalf("sanitize retained a control character: %q", cleaned)
	}
	long := Sanitize(strings.Repeat("x", 2000))
	if len(long) > 512 {
		t.Fatalf("sanitize did not bound the message length: %d", len(long))
	}
}

func TestSecretPlanRejectsRenderedReferences(t *testing.T) {
	if err := (SecretPlan{References: []string{"cred-ref-1"}}).Validate(); err != nil {
		t.Fatalf("reference-only plan refused: %v", err)
	}
	if err := (SecretPlan{References: []string{"@{toolkit:cred-ref-1}"}}).Validate(); err == nil {
		t.Fatal("a rendered reference was accepted as a plan entry")
	}
	if err := (SecretPlan{References: []string{"  "}}).Validate(); err == nil {
		t.Fatal("an empty reference was accepted")
	}
}

package runtime

import (
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/run"
)

func TestPreparePolicyRequiresNetworkNATAndSnapshots(t *testing.T) {
	dir := t.TempDir()
	if _, err := preparePolicy([]string{"closed"}, "none", dir); err == nil || !strings.Contains(err.Error(), "--network nat") {
		t.Fatalf("none policy error = %v", err)
	}
	policy, err := preparePolicy([]string{"closed"}, "nat", dir)
	if err != nil {
		t.Fatal(err)
	}
	if policy == nil || !strings.HasPrefix(policy.Digest, "sha256:") {
		t.Fatalf("policy = %+v", policy)
	}
	snapshot := filepath.Join(dir, policySnapshotName)
	info, err := os.Stat(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if goruntime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("snapshot mode = %o", info.Mode().Perm())
	}
	state := run.NewState("job", "image", "/image", dir, 1024)
	applyPolicyState(&state, policy, dir)
	if state.NetworkPolicy != policy.Digest || state.NetworkLog != filepath.Join(dir, networkLogName) {
		t.Fatalf("state = %+v", state)
	}
	loaded, err := loadRunPolicy(dir, state)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Digest != policy.Digest {
		t.Fatalf("loaded digest = %q, want %q", loaded.Digest, policy.Digest)
	}
	state.NetworkPolicy = "sha256:different"
	if _, err := loadRunPolicy(dir, state); err == nil {
		t.Fatal("digest mismatch accepted")
	}
}

func TestPreparePolicyRejectsInvalidSourceAndMissingNetwork(t *testing.T) {
	dir := t.TempDir()
	if _, err := preparePolicy([]string{"does-not-exist"}, "nat", dir); err == nil {
		t.Fatal("missing policy source accepted")
	}
	if _, err := preparePolicy(nil, "none", dir); err != nil {
		t.Fatalf("no policy rejected: %v", err)
	}
}

func TestNetworkLogPath(t *testing.T) {
	homeDir := t.TempDir()
	name := "job"
	runDir := home.RunDir(homeDir, name)
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	state := run.NewState(name, "image", "/image", runDir, 1024)
	state.NetworkLog = filepath.Join(runDir, networkLogName)
	if err := state.Save(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(state.NetworkLog, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	path, err := NetworkLogPath(homeDir, name)
	if err != nil || path != state.NetworkLog {
		t.Fatalf("path = %q, err=%v", path, err)
	}

	noPolicyDir := home.RunDir(homeDir, "plain")
	if err := os.MkdirAll(noPolicyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	plain := run.NewState("plain", "image", "/image", noPolicyDir, 1024)
	if err := plain.Save(); err != nil {
		t.Fatal(err)
	}
	if _, err := NetworkLogPath(homeDir, "plain"); err == nil {
		t.Fatal("run without policy reported a network log")
	}
}

func TestPreserveNetworkLog(t *testing.T) {
	homeDir := t.TempDir()
	runDir := home.RunDir(homeDir, "job")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runDir, networkLogName), []byte("{\"v\":1}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var logged string
	preserveNetworkLog(homeDir, runDir, "job", func(message string) { logged = message })
	destination := filepath.Join(home.AuditNetwork(homeDir), "job.jsonl")
	data, err := os.ReadFile(destination)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "{\"v\":1}\n" {
		t.Fatalf("preserved log = %q", data)
	}
	if !strings.Contains(logged, destination) {
		t.Fatalf("logged path = %q", logged)
	}
}

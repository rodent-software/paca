package run

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStateRoundTrip(t *testing.T) {
	dir := t.TempDir()
	network := "none"
	cpus := 2
	memory := 2048
	state := State{
		Name: "job-1", Image: "tahoe-base", ImageDirectory: "/images/tahoe-base",
		RunDirectory: dir, CreatedAt: "2026-12-05T00:00:00Z", PID: 9,
		MACAddress: "02:00:00:00:00:01", AgentPort: 8080,
		Network: &network, CPUCount: &cpus, MemoryMiB: &memory,
		Shares: []Share{{HostPath: "/tmp/cache", Tag: "cache", MountPoint: "/cache"}},
	}
	if err := state.Save(); err != nil {
		t.Fatal(err)
	}
	got, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != state.Name || got.Network == nil || *got.Network != "none" {
		t.Fatalf("state = %+v", got)
	}
	if got.UsesNetwork() {
		t.Fatal("network none reported as using network")
	}
	if got.IsReady() {
		t.Fatal("new state reported ready")
	}
	if err := os.WriteFile(filepath.Join(dir, ReadyName), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if !got.IsReady() {
		t.Fatal("ready marker not seen")
	}
}

func TestListAndFind(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"a", "b"} {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		state := NewState(name, "image", "/image", dir, 8080)
		if err := state.Save(); err != nil {
			t.Fatal(err)
		}
	}
	states, err := List(root)
	if err != nil || len(states) != 2 || states[0].Name != "a" {
		t.Fatalf("List = %+v, %v", states, err)
	}
	state, err := Find(root, "b")
	if err != nil || state.Name != "b" {
		t.Fatalf("Find = %+v, %v", state, err)
	}
	if _, err := Find(root, "a"); err != nil {
		t.Fatal(err)
	}
}

func TestSecretSpecPersistsNoSource(t *testing.T) {
	dir := t.TempDir()
	state := NewState("job", "image", "/image", dir, 8080)
	state.Secrets = []SecretSpec{{
		ID:     "token",
		Source: "command:echo very-secret-command-text",
		Target: "/run/secrets/token",
	}}
	if err := state.Save(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, StateFile))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, forbidden := range []string{"very-secret-command-text", `"source"`} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("run state leaked %q: %s", forbidden, text)
		}
	}
	for _, want := range []string{`"id": "token"`, `"target": "/run/secrets/token"`} {
		if !strings.Contains(text, want) {
			t.Fatalf("run state missing %q: %s", want, text)
		}
	}
	loaded, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Secrets) != 1 || loaded.Secrets[0].Source != "" || loaded.Secrets[0].Target != "/run/secrets/token" {
		t.Fatalf("loaded secrets = %+v", loaded.Secrets)
	}

	// Legacy state files that embedded a source remain readable.
	legacy := []byte(`{"name":"legacy","secrets":[{"id":"token","source":"env:OLD","target":"/token"}]}`)
	if err := os.WriteFile(filepath.Join(dir, StateFile), legacy, 0o644); err != nil {
		t.Fatal(err)
	}
	old, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(old.Secrets) != 1 || old.Secrets[0].Source != "env:OLD" {
		t.Fatalf("legacy secret source = %+v", old.Secrets)
	}
}

func TestValidName(t *testing.T) {
	for _, name := range []string{"job-1", "a.b_c", ""} {
		if got := ValidName(name); name == "" {
			if got {
				t.Errorf("ValidName(%q) = true", name)
			}
		} else if !got {
			t.Errorf("ValidName(%q) = false", name)
		}
	}
	for _, name := range []string{"bad/name", "bad name", "bad:name", string(make([]byte, 65))} {
		if ValidName(name) {
			t.Errorf("ValidName(%q) = true", name)
		}
	}
}

// TestSaveAtIsAtomic guards the create path where the parent rewrites run.json
// with the VM host PID while the host daemon is loading it. A reader must never
// observe a truncated or missing state file.
func TestSaveAtIsAtomic(t *testing.T) {
	dir := t.TempDir()
	state := NewState("job", "image", "/image", dir, 8080)
	payload := strings.Repeat("x", 2<<20)
	state.Annotations = map[string]string{"payload": payload}
	if err := state.Save(); err != nil {
		t.Fatal(err)
	}

	stop := make(chan struct{})
	errs := make(chan error, 4)
	done := make(chan struct{}, 4)
	for i := 0; i < 4; i++ {
		go func() {
			defer func() { done <- struct{}{} }()
			for {
				select {
				case <-stop:
					return
				default:
				}
				got, err := Load(dir)
				if err != nil {
					select {
					case errs <- err:
					default:
					}
					return
				}
				if got.Name != "job" || got.Annotations["payload"] != payload {
					select {
					case errs <- fmt.Errorf("read partial state: name=%q payload=%d", got.Name, len(got.Annotations["payload"])):
					default:
					}
					return
				}
			}
		}()
	}
	for i := 0; i < 30; i++ {
		state.PID = int32(i + 1)
		err := state.Save()
		if err != nil {
			close(stop)
			t.Fatal(err)
		}
	}
	close(stop)
	for i := 0; i < 4; i++ {
		<-done
	}
	select {
	case err := <-errs:
		t.Fatalf("concurrent Load failed during Save: %v", err)
	default:
	}
}

package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	pacahome "rodent.software/paca/internal/home"
	"rodent.software/paca/internal/run"
	"rodent.software/paca/internal/runtime"
)

func writeRunState(t *testing.T, homeDir, name, guestIP, networkLog string) run.State {
	t.Helper()
	runDir := pacahome.RunDir(homeDir, name)
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	state := run.NewState(name, "img", t.TempDir(), runDir, 1024)
	state.PID = 0
	if guestIP != "" {
		state.GuestIP = &guestIP
	}
	if networkLog != "" {
		state.NetworkLog = networkLog
	}
	if err := state.Save(); err != nil {
		t.Fatal(err)
	}
	return state
}

func TestSessionListGcIPStopAndRemoveCommands(t *testing.T) {
	homeDir := t.TempDir()
	code, out, _ := runCLI(t, "", "ps", "--home", homeDir)
	if code != 0 || !strings.Contains(out, "no runs") {
		t.Fatalf("ps empty = %d %q", code, out)
	}
	code, out, _ = runCLI(t, "", "ps", "--format=json", "--home="+homeDir)
	if code != 0 || strings.TrimSpace(out) != "[]" {
		t.Fatalf("ps empty json = %d %q", code, out)
	}
	state := writeRunState(t, homeDir, "job", "192.168.127.2", "")
	networkLog := filepath.Join(state.RunDirectory, "network.log")
	if err := os.WriteFile(networkLog, []byte("policy log line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	state.NetworkLog = networkLog
	if err := state.Save(); err != nil {
		t.Fatal(err)
	}
	code, out, _ = runCLI(t, "", "ps", "--home", homeDir)
	if code != 0 || !strings.Contains(out, "job") || !strings.Contains(out, "192.168.127.2") {
		t.Fatalf("ps state = %d %q", code, out)
	}
	code, out, _ = runCLI(t, "", "list", "--home", homeDir)
	if code != 0 || !strings.Contains(out, "ID") || !strings.Contains(out, "job") {
		t.Fatalf("list = %d %q", code, out)
	}
	code, out, _ = runCLI(t, "", "ps", "--format", "json", "--home", homeDir)
	if code != 0 || !strings.Contains(out, `"id":"job"`) {
		t.Fatalf("ps json = %d %q", code, out)
	}
	code, out, _ = runCLI(t, "", "ip", "job", "--home", homeDir)
	if code != 0 || strings.TrimSpace(out) != "192.168.127.2" {
		t.Fatalf("ip = %d %q", code, out)
	}
	code, out, _ = runCLI(t, "", "network", "log", "job", "--home", homeDir)
	if code != 0 || out != "policy log line\n" {
		t.Fatalf("network log = %d %q", code, out)
	}
	// gc is a dry-run when asked, then removes the dead run.
	code, out, _ = runCLI(t, "", "gc", "--dry-run", "--home", homeDir)
	if code != 0 || !strings.Contains(out, "would remove job") {
		t.Fatalf("gc dry-run = %d %q", code, out)
	}
	if goruntime.GOOS != "windows" {
		code, out, _ = runCLI(t, "", "gc", "--home", homeDir)
		if code != 0 || !strings.Contains(out, "removed job") {
			t.Fatalf("gc = %d %q", code, out)
		}
	} else {
		// Windows GC also reconciles HNS endpoints, which the CI guest lacks;
		// remove the fixture directory directly before testing the missing-run error.
		if err := os.RemoveAll(pacahome.RunDir(homeDir, "job")); err != nil {
			t.Fatal(err)
		}
	}
	writeRunState(t, homeDir, "stopme", "", "")
	code, out, _ = runCLI(t, "", "stop", "stopme", "--home", homeDir)
	if code != 0 || !strings.Contains(out, "stopped stopme") {
		t.Fatalf("stop = %d %q", code, out)
	}
	code, out, _ = runCLI(t, "", "rm", "--force", "stopme", "--home", homeDir)
	if code != 0 || !strings.Contains(out, "removed stopme") {
		t.Fatalf("rm = %d %q", code, out)
	}

	for _, args := range [][]string{
		{"ps", "--bad"},
		{"gc", "--bad"},
		{"ip"},
		{"ip", "missing", "--home", homeDir},
		{"network"},
		{"network", "bad"},
		{"network", "log"},
		{"network", "log", "missing", "--home", homeDir},
		{"network", "log", "job", "--home", homeDir},
		{"network", "log", "--bad"},
		{"stop"},
		{"stop", "--bad"},
		{"stop", "missing", "--home", homeDir},
		{"rm"},
		{"rm", "--bad"},
		{"rm", "missing", "--home", homeDir},
	} {
		_, errOut := runCLIError(t, "", args...)
		if errOut == "" {
			t.Errorf("paca %v returned no stderr", args)
		}
	}
	// ps handles a state with no guest IP and no address path.
	writeRunState(t, homeDir, "booting", "", "")
	_, errOut := runCLIError(t, "", "ip", "booting", "--home", homeDir)
	if errOut == "" {
		t.Fatal("ip without guest address returned no error")
	}
}

func TestSessionExecCpCapabilitiesAndImageCommit(t *testing.T) {
	homeDir := t.TempDir()
	writeRunState(t, homeDir, "job", "", "")

	code, out, _ := runCLI(t, "", "capabilities")
	if code != 0 || !strings.Contains(out, "backend") {
		t.Fatalf("capabilities = %d %q", code, out)
	}
	code, out, _ = runCLI(t, "", "capabilities", "--json")
	if code != 0 || !strings.Contains(out, `"backend"`) {
		t.Fatalf("capabilities json = %d %q", code, out)
	}
	for _, args := range [][]string{
		{"capabilities", "--bad"},
		{"capabilities", "extra"},
		{"exec"},
		{"exec", "job"},
		{"exec", "--bad"},
		{"exec", "--cwd"},
		{"exec", "--timeout=bad", "job", "--", "x"},
		{"exec", "job", "--home", homeDir, "--", "true"},
		{"exec", "missing", "--home", homeDir, "--", "true"},
		{"cp"},
		{"cp", "one"},
		{"cp", "--bad", "a", "b"},
		{"cp", "host", "missing:/x", "--home", homeDir},
	} {
		runCLIError(t, "", args...)
	}
	// exec with all option forms reaches the runtime and fails on the dead run.
	runCLIError(t, "", "exec", "job", "--cwd", "/", "--user", "root", "--env", "A=B", "--timeout", "5", "--stdin", "--home="+homeDir, "--", "true")
	// cp with missing source and a known run fails inside the copy.
	runCLIError(t, "", "cp", filepath.Join(t.TempDir(), "missing"), "job:/x", "--home", homeDir)

	// image commit validation and runtime error.
	for _, args := range [][]string{
		{"image", "commit"},
		{"image", "commit", "only-one"},
		{"image", "commit", "run", "img", "--bad"},
		{"image", "commit", "run", "img", "--home"},
		{"image", "commit", "missing", "img", "--home", homeDir},
	} {
		runCLIError(t, "", args...)
	}
	// image prepare dispatch on Linux.
	for _, args := range [][]string{
		{"image", "prepare"},
		{"image", "prepare", "one", "two"},
		{"image", "prepare", "missing", "--home", homeDir},
		{"image", "prepare", "x", "--bad"},
		{"image", "prepare", "x", "--agent"},
		{"image", "prepare", "x", "--home"},
	} {
		runCLIError(t, "", args...)
	}
}

func TestCreateParseAllOptionsAndAssetsErrors(t *testing.T) {
	// Missing values for every value-taking create flag.
	flags := []string{"--name", "--network", "--policy", "--boot-timeout", "--memory", "--cpu",
		"--secret", "--secret-file", "--share", "--publish", "--kernel", "--initramfs", "--agent", "--rootfs", "--home"}
	for _, flag := range flags {
		if _, err := parseCreateArgs([]string{"img", flag}, 10, nil); err == nil {
			t.Errorf("parseCreateArgs accepted missing value for %s", flag)
		}
	}
	for _, arg := range []string{"--boot-timeout=x", "--memory=x", "--cpu=x", "--no-image-policy=x", "--secret-file=missing", "--share=relative"} {
		if _, err := parseCreateArgs([]string{"img", arg}, 10, nil); err == nil {
			t.Errorf("parseCreateArgs accepted %s", arg)
		}
	}
	// finishCreate reports a missing image instead of creating a run.
	if err := finishCreate(createParseState{Image: "missing", HomePath: t.TempDir(), Options: runtime.CreateOptions{}}); err == nil {
		t.Fatal("finishCreate accepted a missing image")
	}

	// Assets command validation and a server error path.
	if code, _, _ := captureRunCLI(t, "assets"); code == 0 {
		t.Fatal("assets without args returned no error")
	}
	for _, args := range [][]string{
		{"assets", "bogus"},
		{"assets", "install-linux", "--bad"},
		{"assets", "install-linux", "positional"},
		{"assets", "install-linux", "--channel"},
		{"assets", "install-linux", "--channel", "bad/channel"},
		{"assets", "install-linux", "--version"},
		{"assets", "install-linux", "--version", "bad/version"},
		{"assets", "install-linux", "--base-url"},
		{"assets", "install-linux", "--base-url", ""},
		{"assets", "install-linux", "--home"},
		{"assets", "install-linux", "--force", "--channel=stable", "--version=1.0.0", "--base-url=http://127.0.0.1:1", "--home", t.TempDir()},
	} {
		runCLIError(t, "", args...)
	}
	// A local server answering 404 exercises the installer's fetch error path.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer server.Close()
	runCLIError(t, "", "assets", "install-linux", "--base-url", server.URL, "--home", t.TempDir(), "--force")

	// vmhost command validation (never starts a real VM host).
	for _, args := range [][]string{
		{"__vmhost"},
		{"__vmhost", "--bad"},
		{"__vmhost", "--run-dir"},
		{"__vmhost", "--boot-timeout", "bad"},
		{"__vmhost", "--boot-timeout"},
		{"__vmhost", "--run-dir", filepath.Join(t.TempDir(), "missing")},
	} {
		runCLIError(t, "", args...)
	}
}

func captureRunCLI(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	return runCLI(t, "", args...)
}

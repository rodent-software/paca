package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type cliExit int

// runCLI invokes main with args in-process, capturing stdout/stderr and turning
// an exitProcess call into a returned status.
func runCLI(t *testing.T, stdin string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	oldArgs, oldExit := os.Args, exitProcess
	oldStdout, oldStderr, oldStdin := os.Stdout, os.Stderr, os.Stdin

	outFile, err := os.CreateTemp(t.TempDir(), "stdout-*")
	if err != nil {
		t.Fatal(err)
	}
	errFile, err := os.CreateTemp(t.TempDir(), "stderr-*")
	if err != nil {
		t.Fatal(err)
	}
	inFile, err := os.CreateTemp(t.TempDir(), "stdin-*")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := inFile.WriteString(stdin); err != nil {
		t.Fatal(err)
	}
	if _, err := inFile.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	os.Stdout, os.Stderr, os.Stdin = outFile, errFile, inFile
	os.Args = append([]string{"paca"}, args...)
	exitProcess = func(status int) { panic(cliExit(status)) }

	var recovered any
	func() {
		defer func() { recovered = recover() }()
		main()
	}()

	os.Args, exitProcess = oldArgs, oldExit
	os.Stdout, os.Stderr, os.Stdin = oldStdout, oldStderr, oldStdin
	for _, file := range []*os.File{outFile, errFile, inFile} {
		if err := file.Close(); err != nil && recovered == nil {
			t.Fatal(err)
		}
	}
	outData, err := os.ReadFile(outFile.Name())
	if err != nil {
		t.Fatal(err)
	}
	errData, err := os.ReadFile(errFile.Name())
	if err != nil {
		t.Fatal(err)
	}
	if recovered != nil {
		status, ok := recovered.(cliExit)
		if !ok {
			panic(recovered)
		}
		code = int(status)
	}
	return code, string(outData), string(errData)
}

func runCLIError(t *testing.T, stdin string, args ...string) (string, string) {
	t.Helper()
	code, stdout, stderr := runCLI(t, stdin, args...)
	if code == 0 {
		t.Fatalf("paca %s succeeded, want an error; stdout=%q stderr=%q", strings.Join(args, " "), stdout, stderr)
	}
	return stdout, stderr
}

func writeImageFixture(t *testing.T, homeDir, name string, prepared bool) {
	t.Helper()
	dir := filepath.Join(homeDir, "vms", name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	config := `{"version":1,"os":"linux","arch":"amd64","boot":"rootfs","diskFormat":"rootfs","diskSize":1073741824}`
	if prepared {
		config = `{"version":1,"os":"linux","arch":"amd64","boot":"disk","diskFormat":"raw","diskSize":2147483648,"vtpm":true}`
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "source.json"), []byte(`{"name":"`+name+`","reference":"file:///tmp/base.tar.gz","definition":"Pacafile","builtAt":"2026-01-01T00:00:00Z","base":"scratch:abc"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if prepared {
		if err := os.WriteFile(filepath.Join(dir, "agent.json"), []byte(`{"protocolVersion":1,"port":1024,"user":"root","installedAt":"2026-01-01T00:00:00Z","agentPath":"/agent","guestOS":"linux"}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "policy.yaml"), []byte("version: 1\nnetwork: nat\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCLIMainDispatchAndHelp(t *testing.T) {
	code, stdout, _ := runCLI(t, "", "version")
	if code != 0 || !strings.HasPrefix(stdout, "paca ") {
		t.Fatalf("version = %d %q", code, stdout)
	}
	code, stdout, _ = runCLI(t, "", "help")
	if code != 0 || !strings.Contains(stdout, "Usage:") || !strings.Contains(stdout, "paca run") {
		t.Fatalf("help = %d %q", code, stdout)
	}
	_, stderr := runCLIError(t, "", "unknown-command")
	if !strings.Contains(stderr, `unknown command "unknown-command"`) {
		t.Fatalf("unknown command stderr = %q", stderr)
	}
	_, stderr = runCLIError(t, "", "image")
	if !strings.Contains(stderr, "usage: paca image") {
		t.Fatalf("image usage stderr = %q", stderr)
	}
	_, stderr = runCLIError(t, "", "image", "bogus")
	if !strings.Contains(stderr, `unknown command "bogus"`) {
		t.Fatalf("image unknown stderr = %q", stderr)
	}
	_, stderr = runCLIError(t, "", "agent")
	if !strings.Contains(stderr, "usage: paca agent") {
		t.Fatalf("agent usage stderr = %q", stderr)
	}
	_, stderr = runCLIError(t, "", "agent", "bogus")
	if !strings.Contains(stderr, `unknown command "bogus"`) {
		t.Fatalf("agent unknown stderr = %q", stderr)
	}
	_, stderr = runCLIError(t, "", "secret")
	if !strings.Contains(stderr, "usage: paca secret") {
		t.Fatalf("secret usage stderr = %q", stderr)
	}
	_, stderr = runCLIError(t, "", "source")
	if !strings.Contains(stderr, "usage: paca source") {
		t.Fatalf("source usage stderr = %q", stderr)
	}
}

func TestCLIImageCommands(t *testing.T) {
	homeDir := t.TempDir()
	code, stdout, _ := runCLI(t, "", "image", "list", "--home", homeDir)
	if code != 0 || !strings.Contains(stdout, "no local images") {
		t.Fatalf("empty image list = %d %q", code, stdout)
	}

	writeImageFixture(t, homeDir, "base-linux", false)
	writeImageFixture(t, homeDir, "prepared-linux", true)
	code, stdout, _ = runCLI(t, "", "image", "list", "--home="+homeDir)
	if code != 0 || !strings.Contains(stdout, "base-linux") || !strings.Contains(stdout, "prepared-linux") || !strings.Contains(stdout, "prepared") || !strings.Contains(stdout, "unprepared") {
		t.Fatalf("image list = %d %q", code, stdout)
	}

	code, stdout, _ = runCLI(t, "", "image", "inspect", "base-linux", "--home", homeDir)
	if code != 0 || !strings.Contains(stdout, "reference  file:///tmp/base.tar.gz") || !strings.Contains(stdout, "agent      not prepared") || !strings.Contains(stdout, "base       scratch:abc") {
		t.Fatalf("image inspect text = %d %q", code, stdout)
	}
	code, stdout, _ = runCLI(t, "", "image", "inspect", "--json", "prepared-linux", "--home="+homeDir)
	if code != 0 || !strings.Contains(stdout, `"name": "prepared-linux"`) || !strings.Contains(stdout, `"prepared": true`) || !strings.Contains(stdout, `"vtpm": true`) {
		t.Fatalf("image inspect json = %d %q", code, stdout)
	}
	code, stdout, _ = runCLI(t, "", "image", "inspect", "--home", homeDir, "prepared-linux")
	if code != 0 || !strings.Contains(stdout, "agent      prepared") || !strings.Contains(stdout, "policy     sha256:") || !strings.Contains(stdout, "vtpm       default enabled") {
		t.Fatalf("image inspect prepared = %d %q", code, stdout)
	}
	_, _ = runCLIError(t, "", "image", "inspect", "--home", homeDir, "missing")
	_, _ = runCLIError(t, "", "image", "inspect", "--bad", "x")
	_, _ = runCLIError(t, "", "image", "inspect", "one", "two")
	_, _ = runCLIError(t, "", "image", "inspect", "--home")
	_, _ = runCLIError(t, "", "image", "inspect")

	code, stdout, _ = runCLI(t, "", "image", "prune", "--home", homeDir, "--dry-run", "--images", "--age=30")
	if code != 0 || !strings.Contains(stdout, "reclaimed 0") {
		t.Fatalf("image prune dry-run = %d %q", code, stdout)
	}
	code, stdout, _ = runCLI(t, "", "image", "prune", "--home", homeDir)
	if code != 0 || !strings.Contains(stdout, "reclaimed") {
		t.Fatalf("image prune = %d %q", code, stdout)
	}
	_, _ = runCLIError(t, "", "image", "prune", "--bad")
	_, _ = runCLIError(t, "", "image", "prune", "--age")
	_, _ = runCLIError(t, "", "image", "prune", "--home")
	_, _ = runCLIError(t, "", "image", "prune", "extra")
}

func TestCLIInitAndBuildInspection(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "Pacafile")
	code, stdout, _ := runCLI(t, "", "init", path, "--name", "demo")
	if code != 0 || !strings.Contains(stdout, "wrote "+path) || !strings.Contains(stdout, "paca build -f "+path+" --check") {
		t.Fatalf("init = %d %q", code, stdout)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "name: demo\n") || !strings.Contains(string(data), "bootstrap: ") {
		t.Fatalf("init file = %s", data)
	}
	_, _ = runCLIError(t, "", "init", path)
	_, _ = runCLIError(t, "", "init", "--from", "x")
	_, _ = runCLIError(t, "", "init", "--from=x")
	_, _ = runCLIError(t, "", "init", "--name")
	_, _ = runCLIError(t, "", "init", "--name", "bad name")
	_, _ = runCLIError(t, "", "init", "--unknown")
	_, _ = runCLIError(t, "", "init", "one", "two")
	_, _ = runCLIError(t, "", "init", filepath.Join(dir, "other"), "--scratch", "no-such-image")

	code, stdout, _ = runCLI(t, "", "build", "--schema")
	if code != 0 || !strings.Contains(stdout, "pacafile-v1alpha3") {
		t.Fatalf("build --schema = %d %q", code, stdout[:min(len(stdout), 200)])
	}
	code, stdout, stderr := runCLI(t, "", "build", "-f", path, "--check")
	if code != 0 || !strings.Contains(stdout, "Pacafile demo is valid") {
		t.Fatalf("build --check = %d stdout=%q stderr=%q", code, stdout, stderr)
	}
	code, stdout, _ = runCLI(t, "", "build", "--file="+path, "--print-plan", "--home="+t.TempDir())
	if code != 0 || !strings.Contains(stdout, "bootstrap") || !strings.Contains(stdout, "steps") {
		t.Fatalf("build --print-plan = %d %q", code, stdout)
	}
	_, _ = runCLIError(t, "", "build", "-f")
	_, _ = runCLIError(t, "", "build", "--file")
	_, _ = runCLIError(t, "", "build", "--secret")
	_, _ = runCLIError(t, "", "build", "--secret=bad")
	_, _ = runCLIError(t, "", "build", "--secret-file")
	_, _ = runCLIError(t, "", "build", "--home")
	_, _ = runCLIError(t, "", "build", "-t")
	_, _ = runCLIError(t, "", "build", "--unknown")
	_, _ = runCLIError(t, "", "build", "positional")
	_, _ = runCLIError(t, "", "build", "-f", filepath.Join(dir, "missing"))
	bad := filepath.Join(dir, "bad.yaml")
	if err := os.WriteFile(bad, []byte("name: [\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _ = runCLIError(t, "", "build", "-f", bad)

	if entry, err := defaultInitCatalog(runtime.GOOS, runtime.GOARCH); err == nil {
		code, stdout, stderr = runCLI(t, "", "image", "bootstrap", entry.Name, "--check", "--home", t.TempDir())
		if code != 0 || !strings.Contains(stdout, "is valid") {
			t.Fatalf("image bootstrap --check = %d stdout=%q stderr=%q", code, stdout, stderr)
		}
	}
}

func TestCLIBootstrapCatalogAndSource(t *testing.T) {
	homeDir := t.TempDir()
	code, stdout, _ := runCLI(t, "", "image", "bootstrap", "--list")
	if code != 0 || !strings.Contains(stdout, "PLATFORM") || !strings.Contains(stdout, "paca image bootstrap") {
		t.Fatalf("bootstrap list = %d %q", code, stdout)
	}
	_, _ = runCLIError(t, "", "image", "bootstrap")
	_, _ = runCLIError(t, "", "image", "bootstrap", "no-such-catalog")
	_, _ = runCLIError(t, "", "image", "bootstrap", "one", "two")
	_, _ = runCLIError(t, "", "image", "bootstrap", "--unknown")
	_, _ = runCLIError(t, "", "image", "bootstrap", "x", "--source")
	_, _ = runCLIError(t, "", "image", "bootstrap", "x", "--home")
	_, _ = runCLIError(t, "", "image", "bootstrap", "x", "-t")
	_, _ = runCLIError(t, "", "image", "bootstrap", "x", "--source", filepath.Join(t.TempDir(), "missing"))
	_, _ = runCLIError(t, "", "image", "bootstrap", "x", "--source", t.TempDir())
	_, _ = runCLIError(t, "", "image", "bootstrap", "--list", "--unknown")

	media := filepath.Join(t.TempDir(), "media.iso")
	if err := os.WriteFile(media, []byte("media"), 0o644); err != nil {
		t.Fatal(err)
	}
	entry, err := defaultInitCatalog(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := runCLI(t, "", "image", "bootstrap", entry.Name, "--source", media, "--check", "--home", homeDir)
	if code != 0 || !strings.Contains(stdout, "is valid") {
		t.Fatalf("bootstrap --source --check = %d stdout=%q stderr=%q", code, stdout, stderr)
	}

	code, stdout, _ = runCLI(t, "", "source", "list", "--home", homeDir)
	if code != 0 || !strings.Contains(stdout, "no cached bootstrap media") {
		t.Fatalf("source list = %d %q", code, stdout)
	}
	code, stdout, _ = runCLI(t, "", "source", "prune", "--home", homeDir)
	if code != 0 || !strings.Contains(stdout, "no cached bootstrap media") {
		t.Fatalf("source prune = %d %q", code, stdout)
	}
	_, _ = runCLIError(t, "", "source", "verify", entry.Name, "--home", homeDir)
}

func TestCLIAgentListAndSecretFile(t *testing.T) {
	code, stdout, _ := runCLI(t, "", "agent", "list")
	if code != 0 || !strings.Contains(stdout, "PLATFORM") || !strings.Contains(stdout, "FILENAME") {
		t.Fatalf("agent list = %d %q", code, stdout)
	}
	_, _ = runCLIError(t, "", "agent", "extract")
	_, _ = runCLIError(t, "", "agent", "extract", "plan9/mips", filepath.Join(t.TempDir(), "out"))

	homeDir := t.TempDir()
	t.Setenv("PACA_SECRET_STORE", "file")
	code, _, _ = runCLI(t, "value-one\n", "secret", "set", "token", "--home", homeDir)
	if code != 0 {
		t.Fatal("secret set failed")
	}
	code, stdout, _ = runCLI(t, "", "secret", "ls", "--home="+homeDir)
	if code != 0 || strings.TrimSpace(stdout) != "token" {
		t.Fatalf("secret ls = %d %q", code, stdout)
	}
	code, stdout, _ = runCLI(t, "", "secret", "rm", "token", "--home", homeDir)
	if code != 0 || stdout != "" {
		t.Fatalf("secret rm = %d %q", code, stdout)
	}
	_, _ = runCLIError(t, "", "secret", "set", "--home", homeDir)
	_, _ = runCLIError(t, "", "secret", "set", "bad/name", "--home", homeDir)
	_, _ = runCLIError(t, "", "secret", "ls", "extra", "--home", homeDir)
	_, _ = runCLIError(t, "", "secret", "rm", "--home", homeDir)
	_, _ = runCLIError(t, "", "secret", "bogus", "--home", homeDir)
	_, _ = runCLIError(t, "", "secret", "ls", "--bad")
	_, _ = runCLIError(t, "", "secret", "ls", "--home")

	secretFile := filepath.Join(t.TempDir(), "secrets.txt")
	if err := os.WriteFile(secretFile, []byte("# comment\n\ntoken=env:TOKEN\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	secrets := map[string]string{}
	if err := appendBuildSecretFile(secretFile, secrets); err != nil || secrets["token"] != "env:TOKEN" {
		t.Fatalf("appendBuildSecretFile = %v, %v", secrets, err)
	}
	if _, err := readSecretFileLines("-"); err != nil {
		t.Fatalf("stdin secret file = %v", err)
	}
}

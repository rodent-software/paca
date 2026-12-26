//go:build linux || darwin

package build

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"rodent.software/paca/artifact"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/pacafile"
)

func TestApplyImageDefaults(t *testing.T) {
	t.Parallel()
	config := image.Config{OS: "linux", Process: &image.Process{Env: []string{"A=old", "B=keep"}}}
	defaults := pacafile.Image{
		Env:        map[string]string{"A": "new", "C": "added"},
		Workdir:    "/workspace",
		User:       "ci",
		Entrypoint: []string{"/init"},
		Cmd:        []string{"run"},
	}
	if err := applyImageDefaults(&config, defaults); err != nil {
		t.Fatal(err)
	}
	if config.Process == nil {
		t.Fatal("process was not created")
	}
	wantEnv := []string{"A=new", "B=keep", "C=added"}
	if strings.Join(config.Process.Env, ",") != strings.Join(wantEnv, ",") {
		t.Fatalf("env = %v, want %v", config.Process.Env, wantEnv)
	}
	if config.Process.WorkingDir != "/workspace" || config.Process.User != "ci" {
		t.Fatalf("workdir/user = %+v", config.Process)
	}
	defaults.Entrypoint[0] = "/changed"
	defaults.Cmd[0] = "changed"
	if config.Process.Entrypoint[0] != "/init" || config.Process.Cmd[0] != "run" {
		t.Fatalf("input slices were not copied: %+v", config.Process)
	}

	untouched := image.Config{OS: "linux"}
	if err := applyImageDefaults(&untouched, pacafile.Image{}); err != nil || untouched.Process != nil {
		t.Fatalf("empty defaults changed config = %+v, %v", untouched, err)
	}
	emptyProcess := image.Config{OS: "linux"}
	if err := applyImageDefaults(&emptyProcess, pacafile.Image{Env: map[string]string{"Z": "1"}}); err != nil {
		t.Fatal(err)
	}
	if emptyProcess.Process == nil || len(emptyProcess.Process.Env) != 1 || emptyProcess.Process.Env[0] != "Z=1" {
		t.Fatalf("process from nil = %+v", emptyProcess.Process)
	}
}

func TestPublishBuildCreatesReproducibleImageDirectory(t *testing.T) {
	home := t.TempDir()
	builtDir := t.TempDir()
	rootfs := filepath.Join(builtDir, "rootfs", "etc")
	if err := os.MkdirAll(rootfs, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootfs, "os-release"), []byte("Alpine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	built := image.Image{
		Name:   "built",
		Dir:    builtDir,
		Config: image.Config{OS: "linux", Arch: "amd64", Boot: "rootfs", DiskFormat: "rootfs", CPUCount: 2, MemorySize: 1 << 30, MACAddress: "02:00:00:00:00:01"},
		Agent:  &image.AgentMarker{ProtocolVersion: 1, Port: 1024, User: "root", InstalledAt: time.Now().UTC().Format(time.RFC3339), AgentPath: "/usr/local/bin/paca-agent", GuestOS: "linux"},
		Policy: []byte("version: 1\ndefault: deny\nrules: []\n"),
	}
	plan := pacafile.Plan{
		Target:        "demo",
		Backend:       "linux-rootfs",
		HostOS:        "linux",
		Platform:      pacafile.Platform{OS: "linux", Arch: "amd64"},
		DiskSizeBytes: 24 << 30,
		File: pacafile.File{
			Name:   "demo.Pacafile",
			Digest: artifact.FromBytes([]byte("definition")),
			Image:  pacafile.Image{Env: map[string]string{"CI": "1"}, Workdir: "/workspace"},
		},
	}
	base := artifact.FromBytes([]byte("base"))
	contextDigest := artifact.FromBytes([]byte("context"))
	target, digest, err := publishBuild(plan, home, built, built.Policy, base, contextDigest)
	if err != nil {
		t.Fatal(err)
	}
	if target != "demo" || digest == "" {
		t.Fatalf("publishBuild = %q %q", target, digest)
	}
	published, err := image.Load(filepath.Join(home, "vms", "demo"))
	if err != nil {
		t.Fatal(err)
	}
	if published.Identity() != digest {
		t.Fatalf("published identity = %s, want %s", published.Identity(), digest)
	}
	if published.Config.DiskSize != 24<<30 {
		t.Fatalf("published disk size = %d, want 24GiB", published.Config.DiskSize)
	}
	if published.Source == nil || published.Source.Definition != "demo.Pacafile" ||
		published.Source.DefinitionDigest != plan.File.Digest.String() ||
		published.Source.Base != "scratch:"+base.String() ||
		published.Source.Context != contextDigest.String() ||
		published.Source.Digest != digest.String() {
		t.Fatalf("source = %+v", published.Source)
	}
	if published.Source.Reference != "demo" || published.Source.Directory != filepath.Join(home, "vms", "demo") || published.Source.BuiltAt == "" {
		t.Fatalf("source defaults = %+v", published.Source)
	}
	if published.Agent == nil || published.Agent.InstalledAt != "" || published.Agent.Port != 1024 {
		t.Fatalf("agent marker = %+v", published.Agent)
	}
	if string(published.Policy) != string(built.Policy) {
		t.Fatalf("policy = %q", published.Policy)
	}
	if _, err := os.Stat(filepath.Join(published.Dir, "rootfs", "etc", "os-release")); err != nil {
		t.Fatalf("rootfs was not moved into place: %v", err)
	}
	if _, err := os.Stat(filepath.Join(builtDir, "rootfs")); !os.IsNotExist(err) {
		t.Fatalf("built rootfs still exists after publish: %v", err)
	}
	if got := outputAgent(image.Image{}); got != nil {
		t.Fatalf("nil agent = %+v", got)
	}
	if got := lockBase(base); got != "scratch:"+base.String() {
		t.Fatalf("lockBase = %q", got)
	}
	if name, version := builderProvenance(pacafile.Plan{Backend: "unknown"}); name != "unknown" || version != "unknown" {
		t.Fatalf("unknown provenance = %q/%q", name, version)
	}
	if name, _ := builderProvenance(pacafile.Plan{Backend: "linux-rootfs", HostOS: "windows"}); name != "linux-rootfs" {
		t.Fatalf("windows Linux provenance = %q", name)
	}
}

func TestOutputPolicyAndBootstrapHelpers(t *testing.T) {
	t.Parallel()
	built := image.Image{Policy: []byte("fallback policy")}
	data, digest, err := outputPolicy(pacafile.Plan{File: pacafile.File{}}, built)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "fallback policy" || digest != artifact.FromBytes(data) {
		t.Fatalf("outputPolicy = %q %s", data, digest)
	}
	none, empty, err := outputPolicy(pacafile.Plan{File: pacafile.File{}}, image.Image{})
	if err != nil || len(none) != 0 || empty != "" {
		t.Fatalf("empty outputPolicy = %q %q %v", none, empty, err)
	}

	values := map[int64]string{
		0: "0 B", 1023: "1023 B", 1024: "1.0 KiB", 1536: "1.5 KiB", 1 << 20: "1.0 MiB", 1 << 30: "1.0 GiB",
	}
	for n, want := range values {
		if got := formatByteCount(n); got != want {
			t.Errorf("formatByteCount(%d) = %q, want %q", n, got, want)
		}
	}

	dir := t.TempDir()
	if _, ok := cachedBootstrapFile(dir); ok {
		t.Fatal("empty cache directory has a cached file")
	}
	if err := os.WriteFile(filepath.Join(dir, ".hidden"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := cachedBootstrapFile(dir); ok {
		t.Fatal("hidden partial file was treated as cached media")
	}
	media := filepath.Join(dir, "alpine.tar.gz")
	if err := os.WriteFile(media, []byte("media"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, ok := cachedBootstrapFile(dir); !ok || got != media {
		t.Fatalf("cachedBootstrapFile = %q, %v", got, ok)
	}
	for _, tc := range []struct {
		url  string
		want string
	}{
		{"https://example.test/releases/media.tar.gz", "media.tar.gz"},
		{"https://example.test/", "source"},
		{"", "source"},
	} {
		var target string
		if tc.url == "" {
			target, err = cacheTargetPath(dir, nil)
		} else {
			u, parseErr := url.Parse(tc.url)
			if parseErr != nil {
				t.Fatal(parseErr)
			}
			target, err = cacheTargetPath(dir, u)
		}
		if err != nil || filepath.Base(target) != tc.want {
			t.Errorf("cacheTargetPath(%q) = %q, %v; want %q", tc.url, target, err, tc.want)
		}
	}

	var log strings.Builder
	start := time.Now().Add(-5 * time.Second)
	p := &downloadProgress{
		label: "rootfs", written: 512, total: 2048, start: start, last: start,
		logf: func(format string, args ...any) {
			fmt.Fprintf(&log, format+"\n", args...)
		},
	}
	if n, err := p.Write(make([]byte, 128)); err != nil || n != 128 {
		t.Fatalf("progress write = %d, %v", n, err)
	}
	if p.written != 640 {
		t.Fatalf("progress written = %d", p.written)
	}
	p.report(true)
	if !strings.Contains(log.String(), "fetching rootfs:") {
		t.Fatalf("progress log = %q", log.String())
	}

	ctx := context.Background()
	if _, err := resolveBootstrapSource(ctx, dir, pacafile.Source{Catalog: "missing-catalog-entry"}, "rootfs", nil); err == nil || !strings.Contains(err.Error(), "unknown catalog") {
		t.Fatalf("unknown catalog error = %v", err)
	}
	if _, err := resolveBootstrapSource(ctx, dir, pacafile.Source{URL: "ftp://example.test/rootfs.tar.gz", SHA256: strings.Repeat("a", 64)}, "rootfs", nil); err == nil || !strings.Contains(err.Error(), "must use https") {
		t.Fatalf("unsupported scheme error = %v", err)
	}
	if _, err := resolveBootstrapSource(ctx, dir, pacafile.Source{URL: "https://example.test/rootfs.tar.gz", SHA256: "bad"}, "rootfs", nil); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("bad checksum error = %v", err)
	}
}

func TestBuildHelperFunctions(t *testing.T) {
	t.Parallel()
	if got := stepTotal(pacafile.Plan{File: pacafile.File{Build: pacafile.Build{Steps: make([]pacafile.Step, 3)}}}, 1); got != 3 {
		t.Fatalf("stepTotal = %d", got)
	}
	if got := stepTotal(pacafile.Plan{}, 2); got != 3 {
		t.Fatalf("stepTotal beyond steps = %d", got)
	}
	if got := summarizeStepText("  one\n two   three  ", 80); got != "one two three" {
		t.Fatalf("summarizeStepText = %q", got)
	}
	if got := summarizeStepText("abcdefghij", 7); got != "abcd..." {
		t.Fatalf("summarizeStepText truncation = %q", got)
	}
	copyStep := pacafile.Step{Copy: &pacafile.CopyStep{From: "a", To: "/b", Mode: "0644", Owner: "root:root"}}
	if got := describeStep(copyStep); got != "copy: a -> /b (mode 0644) (owner root:root)" {
		t.Fatalf("copy description = %q", got)
	}
	reboot := pacafile.Step{Reboot: &pacafile.RebootStep{Timeout: "2m"}}
	if got := describeStep(reboot); got != "reboot (timeout 2m)" {
		t.Fatalf("reboot description = %q", got)
	}
	if got := describeStep(pacafile.Step{Reboot: &pacafile.RebootStep{}}); got != "reboot" {
		t.Fatalf("reboot description = %q", got)
	}
	if got := describeStep(pacafile.Step{}); got != "unknown step" {
		t.Fatalf("empty step = %q", got)
	}

	env := envPairs(map[string]string{"B": "base", "A": "base"}, map[string]string{"A": "step", "C": "step"})
	sort.Strings(env)
	if strings.Join(env, ",") != "A=step,B=base,C=step" {
		t.Fatalf("envPairs = %v", env)
	}

	plan := pacafile.Plan{File: pacafile.File{Build: pacafile.Build{Secrets: pacafile.Secrets{
		{ID: "token", Target: "/run/secrets/token"},
	}}}}
	specs, err := buildSecretSpecs(plan, map[string]string{"token": "env:TOKEN"})
	if err != nil || len(specs) != 1 || specs[0].ID != "token" || specs[0].Source != "env:TOKEN" || specs[0].Target != "/run/secrets/token" {
		t.Fatalf("buildSecretSpecs = %+v, %v", specs, err)
	}
	if _, err := buildSecretSpecs(plan, map[string]string{"token": " "}); err == nil || !strings.Contains(err.Error(), "no --secret source") {
		t.Fatalf("empty secret source error = %v", err)
	}
	if _, err := buildSecretSpecs(pacafile.Plan{File: pacafile.File{Build: pacafile.Build{Secrets: pacafile.Secrets{{ID: "x"}}}}}, map[string]string{"x": "env:X"}); err == nil || !strings.Contains(err.Error(), "no target") {
		t.Fatalf("missing secret target error = %v", err)
	}
	if cleanup, err := stageSecrets("", "", []string{"token"}, map[string]string{"token": "/target"}, map[string]string{"token": "env:TOKEN"}, nil); err != nil || cleanup != nil {
		t.Fatalf("stageSecrets valid: cleanup=%v err=%v", cleanup != nil, err)
	}
	if _, err := stageSecrets("", "", []string{"missing"}, nil, nil, nil); err == nil || !strings.Contains(err.Error(), "unknown secret") {
		t.Fatalf("stageSecrets unknown error = %v", err)
	}
	if _, err := stageSecrets("", "", []string{"token"}, map[string]string{"token": "/t"}, nil, nil); err == nil || !strings.Contains(err.Error(), "no --secret source") {
		t.Fatalf("stageSecrets source error = %v", err)
	}

	var log bytes.Buffer
	logBuildSummary(&log, 3, 1, 2, 1500*time.Millisecond)
	if !strings.Contains(log.String(), "3 steps: 1 cache hit(s), 2 executed") {
		t.Fatalf("logBuildSummary = %q", log.String())
	}
}

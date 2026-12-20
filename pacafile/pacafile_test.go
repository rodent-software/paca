package pacafile

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const validLinux = `version: v1alpha2
name: alpine-base
from: paca://forge.example.com/base/alpine@sha256:0000000000000000000000000000000000000000000000000000000000000000
build:
  steps:
    - run: |
        echo hello
`

const macOSPacafile = `name: mac
platform:
  os: macos
  arch: arm64
from: paca://forge.example.com/base/macos@sha256:0000000000000000000000000000000000000000000000000000000000000000
build:
  steps:
    - run: /usr/bin/true
`

func TestParseLinux(t *testing.T) {
	file, err := Parse([]byte(validLinux))
	if err != nil {
		t.Fatal(err)
	}
	if file.Name != "alpine-base" || file.Version != Version {
		t.Fatalf("file = %+v", file)
	}
	if len(file.Build.Steps) != 1 || file.Build.Steps[0].Run == nil {
		t.Fatalf("steps = %+v", file.Build.Steps)
	}
	plan, err := Resolve(file, "linux", "amd64")
	if err != nil {
		t.Fatal(err)
	}
	if plan.Backend != "linux-rootfs" {
		t.Fatalf("backend = %s", plan.Backend)
	}
	if plan.Platform != (Platform{OS: "linux", Arch: "amd64", Boot: "rootfs"}) {
		t.Fatalf("platform = %+v", plan.Platform)
	}
	if plan.File.Build.Shell != "/bin/sh -ec" {
		t.Fatalf("default shell = %q", plan.File.Build.Shell)
	}
}

func TestDefaultTarget(t *testing.T) {
	file, err := Parse([]byte(validLinux))
	if err != nil {
		t.Fatal(err)
	}
	plan, err := Resolve(file, "linux", "amd64")
	if err != nil {
		t.Fatal(err)
	}
	if plan.Target != "paca://local/alpine-base:latest" {
		t.Fatalf("target = %q", plan.Target)
	}
	overridden, err := ResolveWithOptions(file, "linux", "amd64", ResolveOptions{
		Target: "paca://forge.example.com/images/alpine:release",
	})
	if err != nil {
		t.Fatal(err)
	}
	if overridden.Target != "paca://forge.example.com/images/alpine:release" {
		t.Fatalf("target = %q", overridden.Target)
	}
}

func TestRejectRemovedOutputField(t *testing.T) {
	text := strings.Replace(validLinux, "build:", "output: paca://local/app:latest\nbuild:", 1)
	_, err := Parse([]byte(text))
	if err == nil || !strings.Contains(err.Error(), "output field was removed") {
		t.Fatalf("error = %v", err)
	}
}

func TestPlatformDerivedFromHost(t *testing.T) {
	if _, err := Parse([]byte(validLinux)); err != nil {
		t.Fatal(err)
	}
	file, _ := Parse([]byte(strings.Replace(validLinux, "build:", "platform:\n  os: macos\nbuild:", 1)))
	if _, err := Resolve(file, "linux", "amd64"); err == nil {
		t.Fatal("explicit macos platform accepted on linux host")
	}
}

func TestRejectOCIRef(t *testing.T) {
	_, err := Parse([]byte(strings.Replace(validLinux,
		"paca://forge.example.com/base/alpine@sha256:0000000000000000000000000000000000000000000000000000000000000000",
		"oci://ghcr.io/library/alpine:latest", 1)))
	if err == nil || !strings.Contains(err.Error(), "unsupported image reference scheme") {
		t.Fatalf("error = %v", err)
	}
}

func TestRejectRebootOnRootfs(t *testing.T) {
	text := strings.Replace(validLinux, "    - run: |\n        echo hello\n", "    - reboot\n", 1)
	file, err := Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if file.Build.Steps[0].Reboot == nil {
		t.Fatal("bare reboot step was not parsed")
	}
	if _, err := Resolve(file, "linux", "amd64"); err == nil || !strings.Contains(err.Error(), "reboot is only valid") {
		t.Fatalf("error = %v", err)
	}
}

func TestRejectUnknownField(t *testing.T) {
	text := strings.Replace(validLinux, "build:\n", "build:\n  unknown: true\n", 1)
	_, err := Parse([]byte(text))
	if err == nil || !strings.Contains(err.Error(), "field unknown not found") {
		t.Fatalf("error = %v", err)
	}
}

func TestRejectUnknownStepField(t *testing.T) {
	text := strings.Replace(validLinux, "    - run: |\n        echo hello\n", "    - run: echo hello\n      cwd: /tmp\n", 1)
	_, err := Parse([]byte(text))
	if err == nil || !strings.Contains(err.Error(), "step: field cwd not found") {
		t.Fatalf("error = %v", err)
	}
}

func TestLegacyEnvelopeHint(t *testing.T) {
	legacy := `apiVersion: paca.dev/v1alpha1
kind: Image
metadata:
  name: old
spec:
  from:
    image: paca://local/base@sha256:0000000000000000000000000000000000000000000000000000000000000000
`
	_, err := Parse([]byte(legacy))
	if err == nil || !strings.Contains(err.Error(), "old apiVersion/kind/spec envelope") {
		t.Fatalf("error = %v", err)
	}
}

func TestResolveRejectsWrongHost(t *testing.T) {
	text := strings.Replace(validLinux, "from:", "platform:\n  os: linux\n  arch: amd64\nfrom:", 1)
	file, err := Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve(file, "darwin", "arm64"); err == nil {
		t.Fatal("linux build accepted on darwin")
	}
	plan, err := Resolve(file, "windows", "amd64")
	if err != nil {
		t.Fatalf("linux build rejected on Windows: %v", err)
	}
	if plan.Backend != "linux-rootfs" || plan.Platform.OS != "linux" || plan.HostOS != "windows" {
		t.Fatalf("Windows Linux plan = %+v", plan)
	}
	if _, err := Resolve(file, "windows", "arm64"); err == nil {
		t.Fatal("linux/amd64 build accepted on windows/arm64")
	}
	arm64 := strings.Replace(text, "arch: amd64", "arch: arm64", 1)
	armFile, err := Parse([]byte(arm64))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve(armFile, "windows", "amd64"); err == nil {
		t.Fatal("linux/arm64 build accepted on Windows HCS")
	}
}

func TestMacOSRequiresAppleHost(t *testing.T) {
	file, err := Parse([]byte(macOSPacafile))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve(file, "linux", "amd64"); err == nil {
		t.Fatal("macos build accepted on linux")
	}
	if plan, err := Resolve(file, "darwin", "arm64"); err != nil || plan.Backend != "macos-vz" {
		t.Fatalf("plan = %+v, %v", plan, err)
	}
}

func TestWriteLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Pacafile.lock")
	if err := WriteLock(path, Lock{
		APIVersion:     APIVersion,
		Base:           "sha256:1111111111111111111111111111111111111111111111111111111111111111",
		Output:         "sha256:2222222222222222222222222222222222222222222222222222222222222222",
		Builder:        "linux-rootfs",
		BuilderVersion: "linux-v2",
		Context:        "sha256:3333333333333333333333333333333333333333333333333333333333333333",
		BuiltAt:        "2026-12-06T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"base:", "output:", "builder:", "builderVersion:", "context:"} {
		if !strings.Contains(string(data), field) {
			t.Fatalf("lock is missing %s: %s", field, data)
		}
	}
}

func TestParseCacheFlag(t *testing.T) {
	text := strings.Replace(validLinux, "    - run: |\n        echo hello\n",
		"    - run: |\n        echo hello\n      cache: true\n", 1)
	file, err := Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if !file.Build.Steps[0].Cache {
		t.Fatal("cache flag was not parsed")
	}
}

func TestRejectCachedReboot(t *testing.T) {
	text := strings.Replace(validLinux, "    - run: |\n        echo hello\n",
		"    - reboot: {}\n      cache: true\n", 1)
	text = strings.Replace(text, "from:", "platform:\n  os: macos\n  arch: arm64\nfrom:", 1)
	_, err := Parse([]byte(text))
	if err == nil || !strings.Contains(err.Error(), "reboot cannot be cached") {
		t.Fatalf("error = %v", err)
	}
}

func TestFloatingBasePolicy(t *testing.T) {
	pinned, err := Parse([]byte(validLinux))
	if err != nil {
		t.Fatal(err)
	}
	if plan, err := Resolve(pinned, "linux", "amd64"); err != nil {
		t.Fatal(err)
	} else if plan.FloatingBase {
		t.Fatal("pinned base was reported as floating")
	}

	floatingText := strings.Replace(validLinux,
		"paca://forge.example.com/base/alpine@sha256:0000000000000000000000000000000000000000000000000000000000000000",
		"paca://forge.example.com/base/alpine:latest", 1)
	floating, err := Parse([]byte(floatingText))
	if err != nil {
		t.Fatal(err)
	}
	plan, err := Resolve(floating, "linux", "amd64")
	if err != nil {
		t.Fatal(err)
	}
	if !plan.FloatingBase {
		t.Fatal("floating base was not reported")
	}
	if _, err := ResolveWithOptions(floating, "linux", "amd64", ResolveOptions{RequirePinned: true}); err == nil || !strings.Contains(err.Error(), "not digest-pinned") {
		t.Fatalf("error = %v", err)
	}
}

func TestPinFrom(t *testing.T) {
	input := []byte(`# build recipe
name: app
from: paca://local/base:latest
build:
  steps:
    - run: echo hello
`)
	digest := "sha256:4444444444444444444444444444444444444444444444444444444444444444"
	out, err := PinFrom(input, "paca://local/base@"+digest)
	if err != nil {
		t.Fatal(err)
	}
	text := string(out)
	if !strings.Contains(text, "from: paca://local/base@"+digest) {
		t.Fatalf("pinned output = %s", text)
	}
	if !strings.Contains(text, "# build recipe") {
		t.Fatalf("comment was lost: %s", text)
	}
	file, err := Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveWithOptions(file, "linux", "amd64", ResolveOptions{RequirePinned: true}); err != nil {
		t.Fatal(err)
	}
}

func TestSchemaIsJSON(t *testing.T) {
	var schema map[string]any
	if err := json.Unmarshal([]byte(Schema()), &schema); err != nil {
		t.Fatalf("schema is not valid JSON: %v", err)
	}
	if schema["$id"] != "https://paca.dev/schemas/pacafile-v1alpha2.json" {
		t.Fatalf("schema id = %v", schema["$id"])
	}
}

func beforeBuild(text, block string) string {
	return strings.Replace(text, "build:\n", block+"build:\n", 1)
}

func insideBuild(text, block string) string {
	return strings.Replace(text, "build:\n", "build:\n"+block, 1)
}

func TestRejectInvalidTimeout(t *testing.T) {
	_, err := Parse([]byte(insideBuild(validLinux, "  timeout: 10min\n")))
	if err == nil || !strings.Contains(err.Error(), "invalid duration") {
		t.Fatalf("error = %v", err)
	}
}

func TestRejectInvalidMemory(t *testing.T) {
	_, err := Parse([]byte(beforeBuild(validLinux, "resources:\n  memory: 8GBx\n")))
	if err == nil || !strings.Contains(err.Error(), "invalid memory") {
		t.Fatalf("error = %v", err)
	}
}

func TestMemoryForms(t *testing.T) {
	for _, value := range []string{"512MiB", "512m", "8G", "8GB", "8192", "1TiB", "4t"} {
		text := beforeBuild(validLinux, "resources:\n  memory: "+value+"\n")
		if _, err := Parse([]byte(text)); err != nil {
			t.Fatalf("%s: %v", value, err)
		}
	}
}

func TestPlatformAliases(t *testing.T) {
	text := beforeBuild(validLinux, "platform:\n  os: linux\n  arch: x86_64\n")
	file, err := Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve(file, "linux", "amd64"); err != nil {
		t.Fatal(err)
	}

	mac := beforeBuild(validLinux, "platform:\n  os: darwin\n  arch: aarch64\n")
	file, err = Parse([]byte(mac))
	if err != nil {
		t.Fatal(err)
	}
	if plan, err := Resolve(file, "darwin", "arm64"); err != nil || plan.Platform.OS != "macos" {
		t.Fatalf("plan = %+v, %v", plan, err)
	}
}

func TestPlatformBootRemoved(t *testing.T) {
	text := beforeBuild(validLinux, "platform:\n  os: macos\n  boot: disk\n")
	_, err := Parse([]byte(text))
	if err == nil || !strings.Contains(err.Error(), "field boot not found") {
		t.Fatalf("error = %v", err)
	}
}

func TestModifierNotValidOnAction(t *testing.T) {
	copyStep := `name: x
from: paca://local/b@sha256:0000000000000000000000000000000000000000000000000000000000000000
build:
  steps:
    - copy: {from: a, to: /a}
      shell: /bin/sh
`
	if _, err := Parse([]byte(copyStep)); err == nil || !strings.Contains(err.Error(), "shell is not valid on a copy step") {
		t.Fatalf("error = %v", err)
	}

	rebootStep := `name: x
platform: {os: macos, arch: arm64}
from: paca://local/b@sha256:0000000000000000000000000000000000000000000000000000000000000000
build:
  steps:
    - reboot: {}
      workdir: /tmp
`
	if _, err := Parse([]byte(rebootStep)); err == nil || !strings.Contains(err.Error(), "workdir is not valid on a reboot step") {
		t.Fatalf("error = %v", err)
	}
}

func TestMountMapForm(t *testing.T) {
	text := `name: x
from: paca://local/b@sha256:0000000000000000000000000000000000000000000000000000000000000000
build:
  secrets:
    token: /run/secrets/token
  caches:
    go: /root/go
  steps:
    - run: echo hi
      secrets: [token]
      caches: [go]
`
	file, err := Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if len(file.Build.Secrets) != 1 || file.Build.Secrets[0].ID != "token" || file.Build.Secrets[0].Target != "/run/secrets/token" {
		t.Fatalf("secrets = %+v", file.Build.Secrets)
	}
	if len(file.Build.Caches) != 1 || file.Build.Caches[0].ID != "go" {
		t.Fatalf("caches = %+v", file.Build.Caches)
	}
}

func TestContextScalar(t *testing.T) {
	text := beforeBuild(validLinux, "context: ./src\n")
	file, err := Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if file.Context.Dir != "./src" {
		t.Fatalf("context = %q", file.Context.Dir)
	}
}

func TestFieldSuggestions(t *testing.T) {
	cwd := strings.Replace(validLinux, "    - run: |\n        echo hello\n",
		"    - run: echo hello\n      cwd: /tmp\n", 1)
	if _, err := Parse([]byte(cwd)); err == nil || !strings.Contains(err.Error(), "did you mean workdir?") {
		t.Fatalf("cwd error = %v", err)
	}
	typo := insideBuild(validLinux, "  timout: 1m\n")
	if _, err := Parse([]byte(typo)); err == nil || !strings.Contains(err.Error(), "did you mean timeout?") {
		t.Fatalf("timeout error = %v", err)
	}
}

func TestCheckFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "input"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	file := File{
		Context: Context{Dir: dir},
		Build: Build{Steps: []Step{{
			Copy: &CopyStep{From: "input", To: "/tmp/input"},
		}}},
	}
	if err := CheckFiles(file); err != nil {
		t.Fatal(err)
	}
	file.Build.Steps[0].Copy.From = "missing"
	if err := CheckFiles(file); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("error = %v", err)
	}
	file = File{Context: Context{Dir: filepath.Join(dir, "absent")}}
	if err := CheckFiles(file); err == nil {
		t.Fatal("missing context accepted")
	}
}

func TestRejectBadName(t *testing.T) {
	for _, name := range []string{"has space", "tag:latest", "at@host"} {
		text := strings.Replace(validLinux, "name: alpine-base", "name: "+name, 1)
		if _, err := Parse([]byte(text)); err == nil || !strings.Contains(err.Error(), "name") {
			t.Fatalf("%q: error = %v", name, err)
		}
	}
}

func TestImageDefaults(t *testing.T) {
	text := beforeBuild(validLinux, "image:\n  env:\n    GOMODCACHE: /cache/go-mod\n  workdir: /workspace\n")
	file, err := Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if file.Image.Env["GOMODCACHE"] != "/cache/go-mod" || file.Image.Workdir != "/workspace" {
		t.Fatalf("image = %+v", file.Image)
	}
	bad := beforeBuild(validLinux, "image:\n  env:\n    \"BAD KEY\": x\n")
	if _, err := Parse([]byte(bad)); err == nil || !strings.Contains(err.Error(), "image.env") {
		t.Fatalf("error = %v", err)
	}
}

func TestWindowsVTPMResolve(t *testing.T) {
	text := beforeBuild(validLinux, "platform:\n  os: windows\n  arch: amd64\n")
	text = strings.Replace(text, "build:\n", "build:\n  vtpm: true\n", 1)
	file, err := Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if !file.Build.VTPM {
		t.Fatal("build.vtpm was not parsed")
	}
	plan, err := Resolve(file, "windows", "amd64")
	if err != nil {
		t.Fatal(err)
	}
	if !plan.File.Build.VTPM {
		t.Fatal("plan lost build.vtpm")
	}
	linuxFile, err := Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	linuxFile.Platform = nil
	if _, err := Resolve(linuxFile, "linux", "amd64"); err == nil || !strings.Contains(err.Error(), "build.vtpm") {
		t.Fatalf("linux vTPM error = %v", err)
	}
	if !strings.Contains(Schema(), `"vtpm"`) {
		t.Fatal("schema is missing build.vtpm")
	}
}

func TestWindowsResolveRequiresMatchingHost(t *testing.T) {
	text := beforeBuild(validLinux, "platform:\n  os: windows\n  arch: amd64\n")
	file, err := Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve(file, "linux", "amd64"); err == nil {
		t.Fatal("windows build accepted on linux")
	}
	if _, err := Resolve(file, "windows", "arm64"); err == nil || !strings.Contains(err.Error(), "windows guest is amd64") {
		t.Fatalf("wrong host arch error = %v", err)
	}
	plan, err := Resolve(file, "windows", "amd64")
	if err != nil {
		t.Fatal(err)
	}
	if plan.Backend != "windows-hcs" || plan.Platform.Boot != "disk" || plan.File.Build.Shell != "cmd /c" {
		t.Fatalf("plan = %+v", plan)
	}
}

func TestImagePolicyResolution(t *testing.T) {
	text := beforeBuild(validLinux, "image:\n  policy: closed\n")
	file, err := Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if file.Image.Policy != "closed" {
		t.Fatalf("policy = %q", file.Image.Policy)
	}
	if PolicyUsesContext(file) {
		t.Fatal("preset policy marked as a context input")
	}
	data, source, err := ResolvePolicy(file)
	if err != nil {
		t.Fatal(err)
	}
	if source != "closed" || !strings.Contains(string(data), "default: deny") {
		t.Fatalf("policy = %q from %q", data, source)
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "policy.yaml"), []byte("version: 1\ndefault: deny\nrules: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	file = File{
		Context: Context{Dir: dir},
		Image:   Image{Policy: "policy.yaml"},
		Build:   Build{Steps: []Step{{Run: stringPtrForTest("true")}}},
	}
	if !PolicyUsesContext(file) {
		t.Fatal("relative policy file was not marked as a context input")
	}
	if err := CheckFiles(file); err != nil {
		t.Fatal(err)
	}
	file.Image.Policy = "missing.yaml"
	if err := CheckFiles(file); err == nil || !strings.Contains(err.Error(), "missing.yaml") {
		t.Fatalf("missing policy error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bad.yaml"), []byte("version: 1\ndefault: nope\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	file.Image.Policy = "bad.yaml"
	if err := CheckFiles(file); err == nil || !strings.Contains(err.Error(), "default must be allow or deny") {
		t.Fatalf("invalid policy error = %v", err)
	}
}

func stringPtrForTest(value string) *string { return &value }

func TestLoadResolvesPathsRelativeToPacafile(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "project")
	files := filepath.Join(project, "files")
	if err := os.MkdirAll(files, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "input"), []byte("project"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(files, "input"), []byte("context"), 0o644); err != nil {
		t.Fatal(err)
	}
	text := `name: demo
from: paca://local/base:latest
build:
  steps:
    - copy:
        from: input
        to: /input
`
	// Without context, relative copy resolves against the Pacafile directory.
	pacafilePath := filepath.Join(project, "Pacafile")
	if err := os.WriteFile(pacafilePath, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "input"), []byte("wrong"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(other)
	file, err := Load(pacafilePath)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(project, "input")
	if got := file.ResolveCopySource("input"); got != want {
		t.Fatalf("copy source = %q, want %q", got, want)
	}
	if err := CheckFiles(file); err != nil {
		t.Fatalf("CheckFiles from another directory: %v", err)
	}
	// An explicit relative context is also anchored at the Pacafile directory.
	withContext := strings.Replace(text, "build:\n", "context: files\nbuild:\n", 1)
	if err := os.WriteFile(pacafilePath, []byte(withContext), 0o644); err != nil {
		t.Fatal(err)
	}
	file, err = Load(pacafilePath)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := file.ResolveCopySource("input"), filepath.Join(files, "input"); got != want {
		t.Fatalf("context copy source = %q, want %q", got, want)
	}
	if err := CheckFiles(file); err != nil {
		t.Fatalf("CheckFiles with relative context: %v", err)
	}
}

func TestWriteLockPreservesTimestampWhenUnchanged(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "Pacafile.lock")
	first := Lock{
		APIVersion:     APIVersion,
		Base:           "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		Output:         "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		Builder:        "linux-rootfs",
		BuilderVersion: "linux-v3",
		BuiltAt:        "2026-01-01T00:00:00Z",
	}
	if err := WriteLock(path, first); err != nil {
		t.Fatal(err)
	}
	unchanged := first
	unchanged.BuiltAt = "2026-02-02T00:00:00Z"
	if err := WriteLock(path, unchanged); err != nil {
		t.Fatal(err)
	}
	stored, err := ReadLock(path)
	if err != nil {
		t.Fatal(err)
	}
	if stored.BuiltAt != first.BuiltAt {
		t.Fatalf("unchanged lock timestamp = %q, want %q", stored.BuiltAt, first.BuiltAt)
	}
	changed := first
	changed.Output = "sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	changed.BuiltAt = "2026-03-03T00:00:00Z"
	if err := WriteLock(path, changed); err != nil {
		t.Fatal(err)
	}
	stored, err = ReadLock(path)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Output != changed.Output || stored.BuiltAt != changed.BuiltAt {
		t.Fatalf("changed lock = %+v", stored)
	}
	diffs := LockDifferences(first, changed)
	if len(diffs) != 1 || !strings.Contains(diffs[0], "output:") {
		t.Fatalf("LockDifferences = %v", diffs)
	}
}

func TestSchemaIncludesParserAliasesAndDescriptions(t *testing.T) {
	schema := Schema()
	for _, want := range []string{
		`"mac"`, `"osx"`, `"x64"`, `"arm64v8"`,
		`"entrypoint"`, `"cmd"`, `"Step-level cache checkpoint`,
	} {
		if !strings.Contains(schema, want) {
			t.Fatalf("schema missing %q", want)
		}
	}
}

func TestStaticValidationEnvAndMounts(t *testing.T) {
	badBuildEnv := insideBuild(validLinux, "  env:\n    \"BAD KEY\": x\n")
	if _, err := Parse([]byte(badBuildEnv)); err == nil || !strings.Contains(err.Error(), "build.env") {
		t.Fatalf("build.env error = %v", err)
	}
	badSecretID := insideBuild(validLinux, "  secrets:\n    .bad: /run/secrets/token\n")
	if _, err := Parse([]byte(badSecretID)); err == nil || !strings.Contains(err.Error(), "secret id") {
		t.Fatalf("secret id error = %v", err)
	}
	badCacheID := insideBuild(validLinux, "  caches:\n    bad/id: /root/go\n")
	if _, err := Parse([]byte(badCacheID)); err == nil || !strings.Contains(err.Error(), "cache id") {
		t.Fatalf("cache id error = %v", err)
	}
	relativeTarget := insideBuild(validLinux, "  secrets:\n    token: secrets/token\n")
	file, err := Parse([]byte(relativeTarget))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve(file, "linux", "amd64"); err == nil || !strings.Contains(err.Error(), "absolute path") {
		t.Fatalf("relative secret target error = %v", err)
	}
	reservedCache := insideBuild(validLinux, "  caches:\n    go: /proc/go\n")
	file, err = Parse([]byte(reservedCache))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve(file, "linux", "amd64"); err == nil || !strings.Contains(err.Error(), "reserved") {
		t.Fatalf("reserved cache target error = %v", err)
	}
	duplicateCache := insideBuild(validLinux, "  caches:\n    go: /root/go\n    go2: /root/go/\n")
	file, err = Parse([]byte(duplicateCache))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve(file, "linux", "amd64"); err == nil || !strings.Contains(err.Error(), "duplicate cache target") {
		t.Fatalf("duplicate cache target error = %v", err)
	}
	badWindows := insideBuild(validLinux, "  caches:\n    go: C:\\go\n")
	badWindows = strings.Replace(badWindows, "build:\n", "platform:\n  os: windows\n  arch: amd64\nbuild:\n", 1)
	file, err = Parse([]byte(badWindows))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve(file, "windows", "amd64"); err != nil {
		t.Fatalf("valid Windows target error = %v", err)
	}
}

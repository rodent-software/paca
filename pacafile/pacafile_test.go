package pacafile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const validLinux = `apiVersion: paca.dev/v1alpha1
kind: Image
metadata:
  name: alpine-base
spec:
  platform:
    os: linux
    arch: amd64
    boot: rootfs
  from:
    image: paca://forge.example.com/base/alpine@sha256:0000000000000000000000000000000000000000000000000000000000000000
  build:
    shell: /bin/sh -euc
    steps:
      - run: |
          echo hello
  output:
    type: paca
    ref: paca://forge.example.com/images/alpine:latest
`

func TestParseLinux(t *testing.T) {
	file, err := Parse([]byte(validLinux))
	if err != nil {
		t.Fatal(err)
	}
	if file.Metadata.Name != "alpine-base" || file.Spec.Platform.OS != "linux" {
		t.Fatalf("file = %+v", file)
	}
	if len(file.Spec.Build.Steps) != 1 || file.Spec.Build.Steps[0].Run == nil {
		t.Fatalf("steps = %+v", file.Spec.Build.Steps)
	}
	plan, err := Resolve(file, "linux", "amd64")
	if err != nil {
		t.Fatal(err)
	}
	if plan.Backend != "linux-rootfs" {
		t.Fatalf("backend = %s", plan.Backend)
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
	text := strings.Replace(validLinux, "  build:\n", "  build:\n    reboot: {}\n", 1)
	// Insert a real reboot step instead of an unknown build field.
	text = strings.Replace(validLinux, "      - run: |\n          echo hello\n", "      - reboot: {}\n", 1)
	_, err := Parse([]byte(text))
	if err == nil || !strings.Contains(err.Error(), "reboot is only valid") {
		t.Fatalf("error = %v", err)
	}
}

func TestRejectUnknownField(t *testing.T) {
	text := strings.Replace(validLinux, "  build:\n", "  build:\n    unknown: true\n", 1)
	_, err := Parse([]byte(text))
	if err == nil || !strings.Contains(err.Error(), "field unknown not found") {
		t.Fatalf("error = %v", err)
	}
}

func TestResolveRejectsWrongHost(t *testing.T) {
	file, err := Parse([]byte(validLinux))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve(file, "darwin", "arm64"); err == nil {
		t.Fatal("linux build accepted on darwin")
	}
}

func TestMacOSRequiresAppleHost(t *testing.T) {
	text := `apiVersion: paca.dev/v1alpha1
kind: Image
metadata:
  name: mac
spec:
  platform:
    os: macos
    arch: arm64
    boot: disk
  from:
    image: paca://forge.example.com/base/macos@sha256:0000000000000000000000000000000000000000000000000000000000000000
  build:
    shell: /bin/sh -euc
    steps:
      - run: /usr/bin/true
  output:
    type: paca
    ref: paca://forge.example.com/images/mac:latest
`
	file, err := Parse([]byte(text))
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
		BuilderVersion: "linux-v1",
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
	text := strings.Replace(validLinux, "      - run: |\n          echo hello\n",
		"      - run: |\n          echo hello\n        cache: true\n", 1)
	file, err := Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if !file.Spec.Build.Steps[0].Cache {
		t.Fatal("cache flag was not parsed")
	}
}

func TestRejectCachedReboot(t *testing.T) {
	text := `apiVersion: paca.dev/v1alpha1
kind: Image
metadata:
  name: mac
spec:
  platform:
    os: macos
    arch: arm64
    boot: disk
  from:
    image: paca://forge.example.com/base/macos@sha256:0000000000000000000000000000000000000000000000000000000000000000
  build:
    steps:
      - reboot: {}
        cache: true
  output:
    type: paca
    ref: paca://forge.example.com/images/mac:latest
`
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
	if _, err := Resolve(floating, "linux", "amd64"); err == nil || !strings.Contains(err.Error(), "not digest-pinned") {
		t.Fatalf("error = %v", err)
	}
	plan, err := ResolveWithOptions(floating, "linux", "amd64", ResolveOptions{AllowFloating: true})
	if err != nil {
		t.Fatal(err)
	}
	if !plan.FloatingBase {
		t.Fatal("floating base was not reported")
	}

	for _, base := range []string{"paca://forge.example.com/base/alpine", "file:///var/lib/paca/base"} {
		text := strings.Replace(validLinux,
			"paca://forge.example.com/base/alpine@sha256:0000000000000000000000000000000000000000000000000000000000000000",
			base, 1)
		file, err := Parse([]byte(text))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Resolve(file, "linux", "amd64"); err == nil || !strings.Contains(err.Error(), "not digest-pinned") {
			t.Fatalf("%s: error = %v", base, err)
		}
	}
}

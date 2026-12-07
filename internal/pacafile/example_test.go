package pacafile

import (
	"fmt"
	"testing"
)

const exampleLinuxPacafile = `apiVersion: paca.dev/v1alpha1
kind: Image
metadata:
  name: linux-example
spec:
  platform:
    os: linux
    arch: amd64
    boot: rootfs
  from:
    image: paca://local/linux-base@sha256:0000000000000000000000000000000000000000000000000000000000000000
  context:
    dir: .
  build:
    shell: /bin/sh -euc
    steps:
      - copy:
          from: hello.txt
          to: /hello.txt
      - run: cat /hello.txt
      - run: echo built > /built
        cache: true
  output:
    type: paca
    ref: paca://local/linux-example:latest
`

const exampleMacOSPacafile = `apiVersion: paca.dev/v1alpha1
kind: Image
metadata:
  name: macos-example
spec:
  platform:
    os: macos
    arch: arm64
    boot: disk
    diskFormat: raw
  from:
    image: paca://local/macos-base@sha256:0000000000000000000000000000000000000000000000000000000000000000
  resources:
    cpu: 4
    memory: 8GiB
    disk: 64GiB
  context:
    dir: .
  build:
    shell: /bin/sh -euc
    steps:
      - copy:
          from: hello.txt
          to: /tmp/hello.txt
      - run: cat /tmp/hello.txt
      - run: echo built > /tmp/built
        cache: true
  output:
    type: paca
    ref: paca://local/macos-example:latest
`

func TestExamplePacafiles(t *testing.T) {
	for _, test := range []struct {
		name     string
		content  string
		hostOS   string
		hostArch string
		backend  string
	}{
		{"linux", exampleLinuxPacafile, "linux", "amd64", "linux-rootfs"},
		{"macos", exampleMacOSPacafile, "darwin", "arm64", "macos-vz"},
	} {
		file, err := Parse([]byte(test.content))
		if err != nil {
			t.Fatalf("%s: %v", test.name, err)
		}
		plan, err := Resolve(file, test.hostOS, test.hostArch)
		if err != nil {
			t.Fatalf("%s: %v", test.name, err)
		}
		if plan.Backend != test.backend {
			t.Fatalf("%s backend = %s, want %s", test.name, plan.Backend, test.backend)
		}
		if plan.FloatingBase {
			t.Fatalf("%s uses a floating base", test.name)
		}
	}
}

func ExampleParse() {
	file, err := Parse([]byte(exampleLinuxPacafile))
	if err != nil {
		panic(err)
	}
	fmt.Println(file.Metadata.Name)
	// Output: linux-example
}

func ExampleResolve() {
	file, err := Parse([]byte(exampleLinuxPacafile))
	if err != nil {
		panic(err)
	}
	plan, err := Resolve(file, "linux", "amd64")
	if err != nil {
		panic(err)
	}
	fmt.Println(plan.Backend)
	// Output: linux-rootfs
}

package pacafile

import (
	"fmt"
	"testing"
)

const exampleLinuxPacafile = `name: linux-example
from: linux-base
context:
  dir: .
build:
  steps:
    - copy:
        from: hello.txt
        to: /hello.txt
    - run: cat /hello.txt
    - run: echo built > /built
      cache: true
`

const exampleMacOSPacafile = `name: macos-example
platform:
  os: macos
  arch: arm64
from: macos-base
resources:
  cpu: 4
  memory: 8GiB
context:
  dir: .
build:
  steps:
    - copy:
        from: hello.txt
        to: /tmp/hello.txt
    - run: cat /tmp/hello.txt
    - run: echo built > /tmp/built
      cache: true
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
	}
}

func ExampleParse() {
	file, err := Parse([]byte(exampleLinuxPacafile))
	if err != nil {
		panic(err)
	}
	fmt.Println(file.Name)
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

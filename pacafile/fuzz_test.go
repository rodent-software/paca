package pacafile

import (
	"testing"
)

func FuzzParse(f *testing.F) {
	f.Add([]byte(exampleLinuxPacafile))
	f.Add([]byte(exampleMacOSPacafile))
	f.Add([]byte("name: short\nbootstrap: alpine-3.22.8-amd64\n"))
	f.Add([]byte(`
name: windows
from: scratch
platform: {os: windows, arch: amd64}
bootstrap:
  windows:
    iso:
      url: https://example.test/windows.iso
      sha256: 0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
    diskSize: 64GiB
    imageIndex: 1
build:
  steps:
    - run: ver
`))
	f.Add([]byte("not: [valid"))
	f.Add([]byte("from: alpine\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		file, err := Parse(data)
		if err != nil {
			return
		}
		if err := Validate(file); err != nil {
			t.Fatalf("Parse returned a file Validate rejects: %v", err)
		}
		if file.Platform == nil {
			return
		}
		hostOS := file.Platform.OS
		if hostOS == "macos" {
			hostOS = "darwin"
		}
		_, _ = ResolveWithOptions(file, hostOS, file.Platform.Arch, ResolveOptions{})
	})
}

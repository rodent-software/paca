package pacafile

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExamples(t *testing.T) {
	for _, test := range []struct {
		path     string
		hostOS   string
		hostArch string
		backend  string
	}{
		{"linux/Pacafile", "linux", "amd64", "linux-rootfs"},
		{"macos/Pacafile", "darwin", "arm64", "macos-vz"},
	} {
		path := filepath.Join("..", "..", "Examples", "pacafiles", filepath.FromSlash(test.path))
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		file, err := Parse(data)
		if err != nil {
			t.Fatalf("%s: %v", test.path, err)
		}
		plan, err := Resolve(file, test.hostOS, test.hostArch)
		if err != nil {
			t.Fatalf("%s: %v", test.path, err)
		}
		if plan.Backend != test.backend {
			t.Fatalf("%s backend = %s, want %s", test.path, plan.Backend, test.backend)
		}
		if plan.FloatingBase {
			t.Fatalf("%s uses a floating base", test.path)
		}
	}
}

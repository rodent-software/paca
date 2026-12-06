//go:build linux

package runtime

import (
	"testing"

	"rodent.software/paca/internal/image"
)

func TestExecRequestUsesImageDefaults(t *testing.T) {
	img := image.Image{OCIConfig: &image.OCIConfig{Config: image.OCIProcess{
		Env:        []string{"PATH=/bin", "HOME=/root"},
		Entrypoint: []string{"/usr/bin/python"},
		Cmd:        []string{"-V"},
		User:       "nobody",
		WorkingDir: "/work",
	}}}
	request := execRequest(img, RunOptions{}, nil)
	if len(request.Command) != 2 || request.Command[0] != "/usr/bin/python" || request.Command[1] != "-V" {
		t.Fatalf("command = %v", request.Command)
	}
	if request.User != "nobody" || request.Cwd != "/work" {
		t.Fatalf("user/cwd = %q/%q", request.User, request.Cwd)
	}
	if request.Environment["PATH"] != "/bin" || request.Environment["HOME"] != "/root" {
		t.Fatalf("env = %v", request.Environment)
	}
}

func TestExecRequestOverridesAndCommand(t *testing.T) {
	img := image.Image{OCIConfig: &image.OCIConfig{Config: image.OCIProcess{
		Env:  []string{"PATH=/bin", "FOO=image"},
		User: "root",
	}}}
	request := execRequest(img, RunOptions{
		User: "1000",
		Cwd:  "/tmp",
		Env:  []string{"FOO=host", "BAR=1"},
	}, []string{"/bin/sh", "-c", "true"})
	if request.Command[0] != "/bin/sh" || request.User != "1000" || request.Cwd != "/tmp" {
		t.Fatalf("request = %+v", request)
	}
	if request.Environment["FOO"] != "host" || request.Environment["BAR"] != "1" || request.Environment["PATH"] != "/bin" {
		t.Fatalf("env = %v", request.Environment)
	}
}

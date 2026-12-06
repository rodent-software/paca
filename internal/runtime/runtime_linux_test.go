//go:build linux

package runtime

import (
	"strings"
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

func TestParsePublish(t *testing.T) {
	host, guest, err := parsePublish("8080:80")
	if err != nil || host != 8080 || guest != 80 {
		t.Fatalf("parsePublish = %d, %d, %v", host, guest, err)
	}
	for _, value := range []string{"", "8080", "8080:0", "0:80", "x:80", "8080:x", "1:2:3"} {
		if _, _, err := parsePublish(value); err == nil {
			t.Errorf("parsePublish(%q) accepted", value)
		}
	}
}

func TestLinuxCmdlineNetwork(t *testing.T) {
	cmdline := linuxCmdline(true, false, "nat")
	for _, value := range []string{"paca.net=1", "paca.net_port=1025", "paca.net_ip=192.168.127.2/24", "paca.net_gateway=192.168.127.1"} {
		if !strings.Contains(cmdline, value) {
			t.Errorf("cmdline %q is missing %q", cmdline, value)
		}
	}
	if strings.Contains(linuxCmdline(true, false, "none"), "paca.net=1") {
		t.Fatal("none cmdline enabled networking")
	}
}

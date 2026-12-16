//go:build linux || darwin

package runtime

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"rodent.software/paca/internal/image"
)

func TestExecRequestUsesImageDefaults(t *testing.T) {
	img := image.Image{Config: image.Config{Process: &image.Process{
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
	img := image.Image{Config: image.Config{Process: &image.Process{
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

func TestLinuxCmdlineShareTransport(t *testing.T) {
	cmdline := linuxCmdline(true, false, "none")
	if !strings.Contains(cmdline, "paca.share_transport="+linuxShareTransport()) {
		t.Fatalf("cmdline %q is missing the share transport", cmdline)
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

func TestValidateLinuxGuestRejectsPlatformMismatch(t *testing.T) {
	img := image.Image{Name: "other", Config: image.Config{
		OS: "linux", Arch: "mips64", Boot: "rootfs", DiskFormat: "rootfs",
	}}
	err := validateLinuxGuest(img)
	if err == nil || !strings.Contains(err.Error(), "emulation is not supported") {
		t.Fatalf("validateLinuxGuest = %v", err)
	}
}

func TestValidateLinuxGuestRejectsDiskImage(t *testing.T) {
	img := image.Image{Name: "disk", Config: image.Config{
		OS: "linux", Arch: runtime.GOARCH, Boot: "disk", DiskFormat: "raw",
	}}
	if err := validateLinuxGuest(img); err == nil || !strings.Contains(err.Error(), "rootfs") {
		t.Fatalf("validateLinuxGuest = %v", err)
	}
}

func TestValidateLinuxGuestAcceptsRootfs(t *testing.T) {
	img := image.Image{Name: "rootfs", Config: image.Config{
		OS: "linux", Arch: runtime.GOARCH, Boot: "rootfs", DiskFormat: "rootfs",
	}}
	if err := validateLinuxGuest(img); err != nil {
		t.Fatalf("validateLinuxGuest = %v", err)
	}
}

func TestResolveLinuxKernelPrefersTheVZKernelForHostArch(t *testing.T) {
	homeDir := t.TempDir()
	dir := filepath.Join(homeDir, "assets", "linux")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"vmlinuz", "Image"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	path, err := resolveLinuxKernel("", homeDir)
	if err != nil {
		t.Fatal(err)
	}
	want := "vmlinuz"
	if runtime.GOARCH == "arm64" {
		want = "Image"
	}
	if filepath.Base(path) != want {
		t.Fatalf("kernel = %s, want %s", path, want)
	}
	if _, err := resolveLinuxKernel("", filepath.Join(homeDir, "missing")); err == nil {
		t.Fatal("missing kernel directory accepted")
	}
}

func TestCopyOutDirectoryRenamesFileDestination(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "renamed.txt")
	extractDir, renameFrom, err := copyOutDirectory(target, "guest.txt", false)
	if err != nil {
		t.Fatal(err)
	}
	if extractDir != dir || renameFrom != filepath.Join(dir, "guest.txt") {
		t.Fatalf("copyOutDirectory = %q, %q", extractDir, renameFrom)
	}
	if err := os.WriteFile(renameFrom, []byte("body"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(renameFrom, target); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "body" {
		t.Fatalf("renamed destination = %q, %v", data, err)
	}
	existingDir := filepath.Join(dir, "dir")
	if err := os.Mkdir(existingDir, 0o755); err != nil {
		t.Fatal(err)
	}
	extractDir, renameFrom, err = copyOutDirectory(existingDir, "guest.txt", false)
	if err != nil || extractDir != existingDir || renameFrom != "" {
		t.Fatalf("existing dir target = %q, %q, %v", extractDir, renameFrom, err)
	}
	dirTarget := filepath.Join(dir, "tree")
	extractDir, renameFrom, err = copyOutDirectory(dirTarget, "guest", true)
	if err != nil || extractDir != dirTarget || renameFrom != "" {
		t.Fatalf("directory source = %q, %q, %v", extractDir, renameFrom, err)
	}
}

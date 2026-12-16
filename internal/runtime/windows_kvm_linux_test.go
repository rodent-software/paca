//go:build linux

package runtime

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/run"
)

func writeTestWindowsImage(t *testing.T, home string, format string, prepared bool) string {
	t.Helper()
	name := "win-" + format
	if !prepared {
		name += "-unprepared"
	}
	dir := filepath.Join(home, "vms", name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	config := `{"version":1,"os":"windows","arch":"amd64","boot":"disk","diskFormat":"` + format + `","cpuCount":2,"memorySize":4294967296}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	disk := "disk.img"
	if format == "vhdx" {
		disk = "disk.vhdx"
	}
	if err := os.WriteFile(filepath.Join(dir, disk), []byte("disk"), 0o644); err != nil {
		t.Fatal(err)
	}
	if prepared {
		marker := `{"protocolVersion":1,"port":8080,"guestOS":"windows","agentPath":"C:\\\\Program Files\\\\Paca\\\\paca-agent.exe"}`
		if err := os.WriteFile(filepath.Join(dir, "agent.json"), []byte(marker), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return name
}

func TestEnsureWindowsKVMImage(t *testing.T) {
	if runtime.GOARCH != "amd64" {
		t.Skip("Windows KVM images are amd64 only")
	}
	home := t.TempDir()
	for _, format := range []string{"raw", "vhdx"} {
		name := writeTestWindowsImage(t, home, format, true)
		img, err := ensureWindowsKVMImage(home, name)
		if err != nil {
			t.Fatalf("%s image rejected: %v", format, err)
		}
		if img.Config.EffectiveDiskFormat() != format {
			t.Fatalf("format = %q, want %q", img.Config.EffectiveDiskFormat(), format)
		}
	}
	unprepared := writeTestWindowsImage(t, home, "raw", false)
	if _, err := ensureWindowsKVMImage(home, unprepared); err == nil || !strings.Contains(err.Error(), "agent marker") {
		t.Fatalf("unprepared error = %v", err)
	}
	// A Windows VHDX with an arm64 guest is refused before boot.
	arm := filepath.Join(home, "vms", "win-arm")
	if err := os.MkdirAll(arm, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(arm, "config.json"), []byte(`{"version":1,"os":"windows","arch":"arm64","boot":"disk","diskFormat":"raw"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(arm, "disk.img"), []byte("disk"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(arm, "agent.json"), []byte(`{"protocolVersion":1,"port":8080,"guestOS":"windows"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ensureWindowsKVMImage(home, "win-arm"); err == nil || !strings.Contains(err.Error(), "windows/amd64") {
		t.Fatalf("windows/arm64 KVM error = %v", err)
	}
}

func TestWindowsKVMWorkflowRefusals(t *testing.T) {
	home := t.TempDir()
	name := writeTestWindowsImage(t, home, "vhdx", true)
	cases := []struct {
		name    string
		options CreateOptions
		want    string
	}{
		{name: "share", options: CreateOptions{Shares: []run.Share{{HostPath: "/tmp", Tag: "data"}}}, want: "--share"},
		{name: "rootfs", options: CreateOptions{RootfsMode: "disk"}, want: "--rootfs"},
		{name: "agent", options: CreateOptions{AgentPath: "/tmp/agent"}, want: "--agent"},
		{name: "pool", options: CreateOptions{Pool: true}, want: "--pool"},
		{name: "network", options: CreateOptions{Network: "bridge"}, want: "network"},
	}
	for _, tc := range cases {
		if _, err := createKVMWindows(home, name, tc.options); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error = %v, want substring %q", tc.name, err, tc.want)
		}
	}
}

func TestWindowsKVMExecRequest(t *testing.T) {
	img := image.Image{Config: image.Config{Process: &image.Process{
		Entrypoint: []string{"cmd.exe"},
		Cmd:        []string{"/c", "ver"},
		WorkingDir: `C:\work`,
		Env:        []string{"A=1"},
	}}}
	req := windowsKVMExecRequest(img, RunOptions{Env: []string{"B=2", "A=3"}}, nil)
	if strings.Join(req.Command, " ") != "cmd.exe /c ver" || req.Cwd != `C:\work` {
		t.Fatalf("request = %+v", req)
	}
	if req.Environment["A"] != "3" || req.Environment["B"] != "2" {
		t.Fatalf("env = %+v", req.Environment)
	}
	empty := windowsKVMExecRequest(image.Image{}, RunOptions{}, nil)
	if strings.Join(empty.Command, " ") != "cmd.exe /c ver" {
		t.Fatalf("empty request = %+v", empty)
	}
}

func TestWindowsGuestPathHelpersAndTarExtraction(t *testing.T) {
	if got := windowsGuestPathClean(`C:/Users/it's/../x/`); got != `C:\Users\it's\..\x` {
		t.Fatalf("clean = %q", got)
	}
	if got := windowsGuestDir(`C:\work\file.txt`); got != `C:\work` {
		t.Fatalf("dir = %q", got)
	}
	if got := windowsGuestDir(`C:\file.txt`); got != `C:\` {
		t.Fatalf("root dir = %q", got)
	}
	if got := windowsGuestBase(`C:\work\file.txt`); got != "file.txt" {
		t.Fatalf("base = %q", got)
	}
	var archive bytes.Buffer
	tw := tar.NewWriter(&archive)
	if err := tw.WriteHeader(&tar.Header{Name: "dir/", Typeflag: tar.TypeDir, Mode: 0o755}); err != nil {
		t.Fatal(err)
	}
	body := []byte("hello")
	if err := tw.WriteHeader(&tar.Header{Name: "dir/file.txt", Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(body))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	outDir := t.TempDir()
	if err := extractWindowsGuestTar(bytes.NewReader(archive.Bytes()), outDir, true, false); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(outDir, "dir", "file.txt"))
	if err != nil || string(got) != "hello" {
		t.Fatalf("extracted = %q, %v", got, err)
	}
}

func TestResolveWindowsKVMToolsWithOverrides(t *testing.T) {
	if runtime.GOARCH != "amd64" {
		t.Skip("Windows KVM requires linux/amd64")
	}
	dir := t.TempDir()
	writeExec := func(name string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return path
	}
	qemu := writeExec("qemu-system-x86_64")
	qemuImg := writeExec("qemu-img")
	swtpm := writeExec("swtpm")
	code := filepath.Join(dir, "OVMF_CODE_4M.secboot.fd")
	vars := filepath.Join(dir, "OVMF_VARS_4M.ms.fd")
	if err := os.WriteFile(code, []byte("code"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(vars, []byte("vars"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PACA_QEMU", qemu)
	t.Setenv("PACA_QEMU_IMG", qemuImg)
	t.Setenv("PACA_KVM_FIRMWARE_CODE", code)
	t.Setenv("PACA_KVM_FIRMWARE_VARS", vars)
	t.Setenv("PACA_SWTPM", swtpm)
	host, err := resolveWindowsKVMTools(true)
	if err != nil {
		t.Fatalf("tools rejected: %v", err)
	}
	if !host.secureBoot || host.qemuPath != qemu || host.swtpmPath != swtpm {
		t.Fatalf("host = %+v", host)
	}
	t.Setenv("PACA_SWTPM", filepath.Join(dir, "missing-swtpm"))
	if _, err := resolveWindowsKVMTools(true); err == nil || !strings.Contains(err.Error(), "swtpm") {
		t.Fatalf("missing swtpm error = %v", err)
	}
	t.Setenv("PACA_KVM_FIRMWARE_CODE", "")
	if _, err := resolveWindowsKVMTools(false); err == nil || !strings.Contains(err.Error(), "PACA_KVM_FIRMWARE_CODE") {
		t.Fatalf("partial firmware env error = %v", err)
	}
}

func TestPrepareWindowsKVMEfivarsAndDevices(t *testing.T) {
	imageDir := t.TempDir()
	runDir := t.TempDir()
	host := windowsKVMHost{firmwareVars: filepath.Join(t.TempDir(), "vars.fd")}
	if err := os.WriteFile(host.firmwareVars, []byte("template"), 0o644); err != nil {
		t.Fatal(err)
	}
	path, err := prepareWindowsKVMEfivars(runDir, imageDir, host)
	if err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); string(data) != "template" {
		t.Fatalf("efivars = %q", data)
	}
	if err := os.WriteFile(filepath.Join(imageDir, "nvram.bin"), []byte("image-vars"), 0o644); err != nil {
		t.Fatal(err)
	}
	path, err = prepareWindowsKVMEfivars(runDir, imageDir, host)
	if err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); string(data) != "image-vars" {
		t.Fatalf("image efivars = %q", data)
	}
	a := filepath.Join(t.TempDir(), "kvm")
	b := filepath.Join(t.TempDir(), "vhost-vsock")
	if err := os.WriteFile(a, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := validateWindowsKVMDevicesAt(a, b); err != nil {
		t.Fatalf("device helper = %v", err)
	}
	if err := validateWindowsKVMDevicesAt(a, filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("missing device accepted")
	}
}

func TestWindowsKVMNetworkScriptAndResources(t *testing.T) {
	script := windowsGuestNetworkScript("192.168.127.2", "192.168.127.254", 24)
	if !strings.Contains(script, "192.168.127.2") || !strings.Contains(script, "192.168.127.254") {
		t.Fatalf("network script = %s", script)
	}
	if runtime.GOARCH != "amd64" {
		t.Skip("Windows KVM requires linux/amd64")
	}
	img := image.Image{Config: image.Config{CPUCount: 2, MemorySize: 4 << 30}}
	cpu, memory, err := windowsKVMResources(img, 0, 0)
	if err != nil || cpu != 2 || memory != 4096 {
		t.Fatalf("resources = %d/%d, %v", cpu, memory, err)
	}
	if _, _, err := windowsKVMResources(img, 0, 512); err == nil || !strings.Contains(err.Error(), "below") {
		t.Fatalf("low memory error = %v", err)
	}
}

//go:build windows

package runtime

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/run"
)

func writeStreamedLinuxImage(t *testing.T, homeDir, name string, layers int) {
	t.Helper()
	dir := home.ImageDir(homeDir, name)
	if err := os.MkdirAll(filepath.Join(dir, image.RootfsLayersDirectory), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"version":1,"os":"linux","arch":"amd64","boot":"rootfs","diskFormat":"rootfs","cpuCount":2,"memorySize":1073741824,"macAddress":"02:00:00:00:00:01"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	for index := 0; index < layers; index++ {
		layer := filepath.Join(dir, image.RootfsLayersDirectory, "000"+string(rune('0'+index))+".tar.gz")
		if err := os.WriteFile(layer, []byte("layer-"+string(rune('0'+index))), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLinuxHCSRunOptionsRejectedBeforeBoot(t *testing.T) {
	homeDir := t.TempDir()
	writeStreamedLinuxImage(t, homeDir, "alpine", 1)
	sharePath := t.TempDir()
	for name, options := range map[string]RunOptions{
		"network nat": {Network: "nat"},
		"vtpm":        {VTPM: true},
		"snapshot":    {Snapshot: "snap"},
		"share":       {Shares: []run.Share{{HostPath: sharePath, Tag: "x"}}},
		"rootfs disk": {RootfsMode: "disk"},
		"cloud":       {CloudHypervisor: `C:\ch`},
		"virtiofsd":   {VirtioFSD: `C:\v`},
		"agent path":  {AgentPath: `C:\agent`},
		"bad rootfs":  {RootfsMode: "weird"},
		"bad publish": {Publish: []string{"not-a-mapping"}},
	} {
		_, err := Run(context.Background(), homeDir, "alpine", options, []string{"/bin/true"})
		if err == nil {
			t.Fatalf("%s was accepted", name)
		}
	}
	if _, err := os.Stat(filepath.Join(homeDir, "runs")); !os.IsNotExist(err) {
		t.Fatalf("rejected Linux runs created runs directory: %v", err)
	}
}

func TestLinuxHCSCreateOptionsRejectedBeforeBoot(t *testing.T) {
	homeDir := t.TempDir()
	writeStreamedLinuxImage(t, homeDir, "alpine", 1)
	sharePath := t.TempDir()
	for name, options := range map[string]CreateOptions{
		"network nat": {Network: "nat"},
		"vtpm":        {VTPM: true},
		"snapshot":    {Snapshot: "snap"},
		"cache snap":  {SnapshotDiskPath: `C:\missing.vhdx`},
		"pool":        {Pool: true},
		"share":       {Shares: []run.Share{{HostPath: sharePath, Tag: "x"}}},
		"rootfs disk": {RootfsMode: "disk"},
		"kernel opt":  {CloudHypervisor: `C:\ch`},
		"bad publish": {Publish: []string{"8080:99999"}},
	} {
		if _, err := Create(homeDir, "alpine", options); err == nil {
			t.Fatalf("%s was accepted", name)
		}
	}
	if _, err := os.Stat(filepath.Join(homeDir, "runs")); !os.IsNotExist(err) {
		t.Fatalf("rejected Linux creates created runs directory: %v", err)
	}
}

func TestLinuxHCSRunMissingAssetsBeforeBoot(t *testing.T) {
	homeDir := t.TempDir()
	writeStreamedLinuxImage(t, homeDir, "alpine", 1)
	t.Setenv("PACA_LINUX_KERNEL", "")
	t.Setenv("PACA_LINUX_INITRAMFS", "")
	_, err := Run(context.Background(), homeDir, "alpine", RunOptions{}, []string{"/bin/true"})
	if err == nil || !strings.Contains(err.Error(), "assets install-linux") {
		t.Fatalf("Run missing assets error = %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(homeDir, "runs")); !os.IsNotExist(statErr) {
		t.Fatalf("missing assets created runs directory: %v", statErr)
	}
}

func TestPrepareLinuxHCSTransport(t *testing.T) {
	homeDir := t.TempDir()
	writeStreamedLinuxImage(t, homeDir, "alpine", 2)
	img, err := image.Load(home.ImageDir(homeDir, "alpine"))
	if err != nil {
		t.Fatal(err)
	}
	runDir := t.TempDir()
	transport, names, err := prepareLinuxHCSTransport(img, runDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 2 || names[0] != "rootfs.0000.tar.gz" || names[1] != "rootfs.0001.tar.gz" {
		t.Fatalf("names = %v", names)
	}
	for index, want := range []string{"layer-0", "layer-1"} {
		data, err := os.ReadFile(filepath.Join(transport, names[index]))
		if err != nil || string(data) != want {
			t.Fatalf("transport layer %d = %q, %v", index, data, err)
		}
	}
	if transport != filepath.Join(runDir, "transport") {
		t.Fatalf("transport = %q", transport)
	}
}

func TestLinuxHCSCmdlineAndExecRequest(t *testing.T) {
	cmdline := linuxHCSCmdline([]string{"rootfs.0000.tar.gz", "rootfs.0001.tar.gz"})
	for _, want := range []string{
		"console=ttyS0,115200", "rdinit=/init", "paca.agent=1", "paca.vsock_port=1024",
		"paca.share_tag=paca-root", "paca.share_port=50001",
		"paca.rootfs_layers=rootfs.0000.tar.gz,rootfs.0001.tar.gz",
	} {
		if !strings.Contains(cmdline, want) {
			t.Fatalf("cmdline missing %q: %s", want, cmdline)
		}
	}
	img := image.Image{Config: image.Config{Process: &image.Process{
		Entrypoint: []string{"/bin/sh", "-c"},
		Cmd:        []string{"echo default"},
		WorkingDir: "/work",
		Env:        []string{"A=1"},
	}}}
	request := linuxHCSExecRequest(img, RunOptions{Env: []string{"B=2", "A=3"}}, nil)
	if got := strings.Join(request.Command, " "); got != "/bin/sh -c echo default" {
		t.Fatalf("command = %q", got)
	}
	if request.Cwd != "/work" || request.Environment["A"] != "3" || request.Environment["B"] != "2" {
		t.Fatalf("request = %+v", request)
	}
	if request.Environment["PATH"] == "" {
		t.Fatal("Linux request has no default PATH")
	}
	empty := linuxHCSExecRequest(image.Image{}, RunOptions{}, nil)
	if len(empty.Command) == 0 || empty.Command[0] != "/bin/sh" {
		t.Fatalf("default command = %#v", empty.Command)
	}
}

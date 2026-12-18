//go:build windows

package runtime

import (
	"compress/gzip"
	"context"
	"encoding/json"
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
		"bad network": {Network: "bridge"},
		"policy none": {Policies: []string{"closed"}},
		"vtpm":        {VTPM: true},
		"snapshot":    {Snapshot: "snap"},
		"bad share":   {Shares: []run.Share{{HostPath: sharePath, Tag: "x", MountPoint: "relative/path"}}},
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
		"bad network": {Network: "bridge"},
		"policy none": {Policies: []string{"closed"}},
		"vtpm":        {VTPM: true},
		"snapshot":    {Snapshot: "snap"},
		"cache snap":  {SnapshotDiskPath: `C:\missing.vhdx`},
		"pool nat":    {Pool: true, Network: "nat"},
		"bad share":   {Shares: []run.Share{{HostPath: sharePath, Tag: "x", MountPoint: "relative/path"}}},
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

func writeGzipLinuxImage(t *testing.T, homeDir, name string, uncompressed int) {
	t.Helper()
	dir := home.ImageDir(homeDir, name)
	if err := os.MkdirAll(filepath.Join(dir, image.RootfsLayersDirectory), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"version":1,"os":"linux","arch":"amd64","boot":"rootfs","diskFormat":"rootfs","cpuCount":2,"memorySize":134217728}`), 0o644); err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(filepath.Join(dir, image.RootfsLayersDirectory, "0000.tar.gz"))
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(file)
	zeros := make([]byte, 1<<20)
	for written := 0; written < uncompressed; {
		chunk := uncompressed - written
		if chunk > len(zeros) {
			chunk = len(zeros)
		}
		if _, err := gz.Write(zeros[:chunk]); err != nil {
			file.Close()
			t.Fatal(err)
		}
		written += chunk
	}
	if err := gz.Close(); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestLinuxWindowsRootfsModePromotesLargeImageToDisk(t *testing.T) {
	homeDir := t.TempDir()
	writeGzipLinuxImage(t, homeDir, "large", 64<<20)
	img, err := image.Load(home.ImageDir(homeDir, "large"))
	if err != nil {
		t.Fatal(err)
	}
	mode, err := linuxWindowsRootfsMode(img, "", 128)
	if err != nil {
		t.Fatal(err)
	}
	if mode != "disk" {
		t.Fatalf("default mode = %q, want disk", mode)
	}
	if _, err := linuxWindowsRootfsMode(img, "memory", 128); err == nil || !strings.Contains(err.Error(), "--rootfs disk") {
		t.Fatalf("explicit memory error = %v", err)
	}
	if mode, err := linuxWindowsRootfsMode(img, "disk", 128); err != nil || mode != "disk" {
		t.Fatalf("explicit disk = %q, %v", mode, err)
	}
}

func TestLinuxWindowsRootfsModeKeepsSmallImageInMemory(t *testing.T) {
	homeDir := t.TempDir()
	writeStreamedLinuxImage(t, homeDir, "small", 1)
	img, err := image.Load(home.ImageDir(homeDir, "small"))
	if err != nil {
		t.Fatal(err)
	}
	mode, err := linuxWindowsRootfsMode(img, "", 128)
	if err != nil || mode != "memory" {
		t.Fatalf("default mode = %q, %v", mode, err)
	}
	if mode, err := linuxWindowsRootfsMode(img, "memory", 128); err != nil || mode != "memory" {
		t.Fatalf("explicit memory = %q, %v", mode, err)
	}
}

func TestValidateLinuxWindowsRootfsModes(t *testing.T) {
	for _, mode := range []string{"", "memory", "copy", "disk"} {
		if _, _, err := validateLinuxWindowsRunOptions(RunOptions{RootfsMode: mode}); err != nil {
			t.Fatalf("run mode %q rejected: %v", mode, err)
		}
		if _, _, err := validateLinuxWindowsCreateOptions(CreateOptions{RootfsMode: mode}); err != nil {
			t.Fatalf("create mode %q rejected: %v", mode, err)
		}
	}
	for _, mode := range []string{"weird", "overlay"} {
		if _, _, err := validateLinuxWindowsRunOptions(RunOptions{RootfsMode: mode}); err == nil {
			t.Fatalf("run mode %q was accepted", mode)
		}
		if _, _, err := validateLinuxWindowsCreateOptions(CreateOptions{RootfsMode: mode}); err == nil {
			t.Fatalf("create mode %q was accepted", mode)
		}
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
	cmdline := linuxHCSCmdline([]string{"rootfs.0000.tar.gz", "rootfs.0001.tar.gz"}, "none", "", "", 0, false, 0)
	for _, want := range []string{
		"console=ttyS0,115200", "rdinit=/init", "paca.agent=1", "paca.vsock_port=1024",
		"paca.share_tag=paca-root", "paca.share_port=50001",
		"paca.rootfs_layers=rootfs.0000.tar.gz,rootfs.0001.tar.gz", "paca.net=0", "paca.scratch=0", "paca.time=",
	} {
		if !strings.Contains(cmdline, want) {
			t.Fatalf("cmdline missing %q: %s", want, cmdline)
		}
	}
	natCmdline := linuxHCSCmdline([]string{"rootfs.0000.tar.gz"}, "nat", "192.168.42.2", "192.168.42.1", 24, true, 0)
	for _, want := range []string{
		"paca.net=1", "paca.net_transport=hcn", "paca.net_ip=192.168.42.2/24",
		"paca.net_gateway=192.168.42.1", "paca.net_dns=192.168.42.1,8.8.8.8", "paca.scratch=1",
	} {
		if !strings.Contains(natCmdline, want) {
			t.Fatalf("nat cmdline missing %q: %s", want, natCmdline)
		}
	}
	vsockCmdline := linuxHCSCmdline([]string{"rootfs.0000.tar.gz"}, "nat", guestNetworkIP, guestGatewayIP, 24, false, 23123)
	for _, want := range []string{
		"paca.net=1", "paca.net_transport=vsock", "paca.net_port=23123",
		"paca.net_ip=192.168.127.2/24", "paca.net_gateway=192.168.127.1", "paca.net_dns=192.168.127.1",
	} {
		if !strings.Contains(vsockCmdline, want) {
			t.Fatalf("vsock cmdline missing %q: %s", want, vsockCmdline)
		}
	}
	img := image.Image{Config: image.Config{Process: &image.Process{
		Entrypoint: []string{"/bin/sh", "-c"},
		Cmd:        []string{"echo default"},
		WorkingDir: "/work",
		Env:        []string{"A=1"},
	}}}
	request := execRequest(img, RunOptions{Env: []string{"B=2", "A=3"}}, nil)
	if got := strings.Join(request.Command, " "); got != "/bin/sh -c echo default" {
		t.Fatalf("command = %q", got)
	}
	if request.Cwd != "/work" || request.Environment["A"] != "3" || request.Environment["B"] != "2" {
		t.Fatalf("request = %+v", request)
	}
	if request.Environment["PATH"] == "" {
		t.Fatal("Linux request has no default PATH")
	}
	empty := execRequest(image.Image{}, RunOptions{}, nil)
	if len(empty.Command) == 0 || empty.Command[0] != "/bin/sh" {
		t.Fatalf("default command = %#v", empty.Command)
	}
}

func TestValidateLinuxWindowsShares(t *testing.T) {
	host := t.TempDir()
	second := filepath.Join(host, "second")
	if err := os.Mkdir(second, 0o755); err != nil {
		t.Fatal(err)
	}
	shares, err := validateLinuxWindowsShares([]run.Share{
		{HostPath: host, Tag: "one"},
		{HostPath: second, Tag: "two", ReadOnly: true},
		{HostPath: host, Tag: "three", MountPoint: "/data/three", ReadOnly: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(shares) != 3 {
		t.Fatalf("shares = %+v", shares)
	}
	if shares[0].MountPoint != "/workspace" || shares[1].MountPoint != "/paca/two" || shares[2].MountPoint != "/data/three" || !shares[2].ReadOnly {
		t.Fatalf("mount points = %+v", shares)
	}
	for _, bad := range [][]run.Share{
		{{HostPath: host, Tag: "paca-root"}},
		{{HostPath: host, Tag: "x", MountPoint: "/proc/self"}},
		{{HostPath: host, Tag: "x", MountPoint: "/"}},
		{{HostPath: host, Tag: "x", MountPoint: "relative"}},
		{{HostPath: host, Tag: "dup"}, {HostPath: second, Tag: "dup"}},
	} {
		if _, err := validateLinuxWindowsShares(bad); err == nil {
			t.Fatalf("validateLinuxWindowsShares(%+v) was accepted", bad)
		}
	}
}

func TestWriteLinuxHCSShareSpec(t *testing.T) {
	dir := t.TempDir()
	shares := []run.Share{
		{HostPath: `C:\work`, Tag: "work", MountPoint: "/workspace"},
		{HostPath: `C:\ro`, Tag: "ro", MountPoint: "/cache", ReadOnly: true},
	}
	if err := writeLinuxHCSShareSpec(dir, shares); err != nil {
		t.Fatal(err)
	}
	var spec linuxHCSShareSpecFile
	data, err := os.ReadFile(filepath.Join(dir, "paca-shares.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &spec); err != nil {
		t.Fatal(err)
	}
	if len(spec.Shares) != 2 {
		t.Fatalf("share spec = %+v", spec)
	}
	if spec.Shares[0].Tag != "work" || spec.Shares[0].Port != 50002 || spec.Shares[0].MountPoint != "/workspace" || spec.Shares[0].ReadOnly {
		t.Fatalf("first share spec = %+v", spec.Shares[0])
	}
	if spec.Shares[1].Tag != "ro" || spec.Shares[1].Port != 50003 || spec.Shares[1].MountPoint != "/cache" || !spec.Shares[1].ReadOnly {
		t.Fatalf("second share spec = %+v", spec.Shares[1])
	}
	if err := writeLinuxHCSShareSpec(dir, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "paca-shares.json")); !os.IsNotExist(err) {
		t.Fatalf("empty share spec was not removed: %v", err)
	}
}

func TestLinuxHCSCommitCommandExcludesShares(t *testing.T) {
	command := linuxHCSCommitCommand([]run.Share{
		{Tag: "paca-root", MountPoint: "/"},
		{Tag: "work", MountPoint: "/workspace"},
		{Tag: "ro", MountPoint: "/cache/data"},
	})
	for _, want := range []string{
		"'./workspace'|'./workspace/'*", "'./cache/data'|'./cache/data/'*",
		"'./proc'|'./proc/'*", "find . -xdev -mindepth 1 -print",
		"LC_ALL=C sort", "tar --no-recursion -cf - -T -",
	} {
		if !strings.Contains(command, want) {
			t.Fatalf("commit command missing %q: %s", want, command)
		}
	}
}

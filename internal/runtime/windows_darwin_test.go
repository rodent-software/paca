//go:build darwin

package runtime

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/run"
)

func writeTestWindowsImage(t *testing.T, homeDir, name, config string, files map[string]string) {
	t.Helper()
	dir := home.ImageDir(homeDir, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	for file, contents := range files {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(contents), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCreateRejectsWindowsGuestsBeforeBoot(t *testing.T) {
	homeDir := t.TempDir()
	rawArm := `{"version":1,"os":"windows","arch":"arm64","boot":"disk","diskFormat":"raw","cpuCount":2,"memorySize":2147483648}`
	writeTestWindowsImage(t, homeDir, "win-arm", rawArm, map[string]string{
		"disk.img":   "disk",
		"nvram.bin":  "efi",
		"agent.json": `{"protocolVersion":1,"port":8080,"guestOS":"windows"}`,
	})
	vhdxArm := `{"version":1,"os":"windows","arch":"arm64","boot":"disk","diskFormat":"vhdx","cpuCount":2,"memorySize":2147483648}`
	writeTestWindowsImage(t, homeDir, "win-vhdx", vhdxArm, map[string]string{
		"disk.vhdx":  "disk",
		"agent.json": `{"protocolVersion":1,"port":8080,"guestOS":"windows"}`,
	})
	rawVTPM := `{"version":1,"os":"windows","arch":"arm64","boot":"disk","diskFormat":"raw","vtpm":true,"cpuCount":2,"memorySize":2147483648}`
	writeTestWindowsImage(t, homeDir, "win-vtpm", rawVTPM, map[string]string{
		"disk.img":   "disk",
		"nvram.bin":  "efi",
		"agent.json": `{"protocolVersion":1,"port":8080,"guestOS":"windows"}`,
	})

	if runtime.GOARCH == "arm64" {
		if _, err := Create(homeDir, "win-vhdx", CreateOptions{Name: "job"}); err == nil || !strings.Contains(err.Error(), "VHDX") {
			t.Fatalf("vhdx create = %v", err)
		}
		if _, err := Create(homeDir, "win-vtpm", CreateOptions{Name: "job"}); err == nil || !strings.Contains(err.Error(), "vTPM") {
			t.Fatalf("vtpm create = %v", err)
		}
	} else {
		if _, err := Create(homeDir, "win-arm", CreateOptions{Name: "job"}); err == nil || !strings.Contains(err.Error(), "Apple silicon") {
			t.Fatalf("arm64 create on Intel = %v", err)
		}
		if _, err := Create(homeDir, "win-vhdx", CreateOptions{Name: "job"}); err == nil || !strings.Contains(err.Error(), "Apple silicon") {
			t.Fatalf("vhdx create on Intel = %v", err)
		}
	}
	if _, err := Create(homeDir, "win-arm", CreateOptions{Name: "job", VTPM: true}); err == nil || !strings.Contains(err.Error(), "vTPM") {
		t.Fatalf("explicit vtpm create = %v", err)
	}
	if _, err := Create(homeDir, "win-arm", CreateOptions{Name: "job", Shares: []run.Share{{HostPath: "/tmp"}}}); err == nil {
		t.Fatal("Windows share create was accepted")
	}
	if _, err := os.Stat(home.RunDir(homeDir, "job")); !os.IsNotExist(err) {
		t.Fatalf("rejected Windows create left a run directory: %v", err)
	}
}

func TestRunRejectsWindowsVHDXBeforeBoot(t *testing.T) {
	homeDir := t.TempDir()
	vhdxArm := `{"version":1,"os":"windows","arch":"arm64","boot":"disk","diskFormat":"vhdx","cpuCount":2,"memorySize":2147483648}`
	writeTestWindowsImage(t, homeDir, "win-vhdx", vhdxArm, map[string]string{
		"disk.vhdx":  "disk",
		"agent.json": `{"protocolVersion":1,"port":8080,"guestOS":"windows"}`,
	})
	_, err := Run(context.Background(), homeDir, "win-vhdx", RunOptions{Name: "job", Network: "none"}, nil)
	if err == nil {
		t.Fatal("Run accepted a Windows VHDX on macOS VZ")
	}
	if _, statErr := os.Stat(filepath.Join(homeDir, "runs")); !os.IsNotExist(statErr) {
		t.Fatalf("rejected Windows run created runs directory: %v", statErr)
	}
}

func TestPrepareWindowsVHDXRejectedOnVZ(t *testing.T) {
	homeDir := t.TempDir()
	vhdxArm := `{"version":1,"os":"windows","arch":"arm64","boot":"disk","diskFormat":"vhdx","cpuCount":2,"memorySize":2147483648}`
	writeTestWindowsImage(t, homeDir, "win-vhdx", vhdxArm, map[string]string{"disk.vhdx": "disk"})
	if err := Prepare(homeDir, "win-vhdx", PrepareOptions{}); err == nil {
		t.Fatal("Prepare accepted a Windows VHDX on macOS VZ")
	}
	if _, err := os.Stat(filepath.Join(home.ImageDir(homeDir, "win-vhdx"), "agent.json")); !os.IsNotExist(err) {
		t.Fatalf("rejected Windows prepare wrote an agent marker: %v", err)
	}
}

func TestWindowsVZGuestPathHelpers(t *testing.T) {
	if got := windowsGuestPathClean(`C:/work/file.txt`); got != `C:\work\file.txt` {
		t.Fatalf("clean = %q", got)
	}
	if got := windowsGuestPathClean(`C:\work\`); got != `C:\work` {
		t.Fatalf("clean dir = %q", got)
	}
	if got := windowsGuestDir(`C:\work\file.txt`); got != `C:\work` {
		t.Fatalf("dir = %q", got)
	}
	if got := windowsGuestDir(`C:\file.txt`); got != `C:\` {
		t.Fatalf("drive root dir = %q", got)
	}
	if got := windowsGuestBase(`C:\work\file.txt`); got != `file.txt` {
		t.Fatalf("base = %q", got)
	}
}

func TestWindowsVZDiskExecRequestDefaultsAndEnv(t *testing.T) {
	img := image.Image{Config: image.Config{Process: &image.Process{
		Entrypoint: []string{"cmd.exe", "/c"},
		Cmd:        []string{"echo default"},
		WorkingDir: `C:\work`,
		Env:        []string{"A=1"},
	}}}
	request := windowsDiskExecRequest(img, RunOptions{Env: []string{"B=2", "A=3"}}, nil)
	if got := strings.Join(request.Command, " "); got != "cmd.exe /c echo default" {
		t.Fatalf("command = %q", got)
	}
	if request.Cwd != `C:\work` {
		t.Fatalf("cwd = %q", request.Cwd)
	}
	if request.Environment["A"] != "3" || request.Environment["B"] != "2" {
		t.Fatalf("environment = %#v", request.Environment)
	}
	empty := windowsDiskExecRequest(image.Image{}, RunOptions{}, nil)
	if len(empty.Command) == 0 || empty.Command[0] != "cmd.exe" {
		t.Fatalf("default command = %#v", empty.Command)
	}
}

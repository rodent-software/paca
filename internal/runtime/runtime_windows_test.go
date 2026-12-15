//go:build windows

package runtime

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/run"
)

func TestRunRejectsUnsupportedNetworkBeforeBoot(t *testing.T) {
	homeDir := t.TempDir()
	_, err := Run(context.Background(), homeDir, "missing", RunOptions{Network: "bridge"}, nil)
	if err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("Run = %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(homeDir, "runs")); !os.IsNotExist(statErr) {
		t.Fatalf("rejected run created runs directory: %v", statErr)
	}
}

func TestCreateRejectsUnsupportedFlagsBeforeBoot(t *testing.T) {
	homeDir := t.TempDir()
	if _, err := Create(homeDir, "missing", CreateOptions{Network: "bridge"}); err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("Create network = %v", err)
	}
	if _, err := Create(homeDir, "missing", CreateOptions{Shares: []run.Share{{HostPath: `C:\does-not-exist`, Tag: "x"}}}); err == nil || !strings.Contains(err.Error(), "share path") {
		t.Fatalf("Create shares = %v", err)
	}
	if _, err := Create(homeDir, "missing", CreateOptions{Kernel: "/kernel"}); err == nil || !strings.Contains(err.Error(), "Linux VMM") {
		t.Fatalf("Create kernel = %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(homeDir, "runs")); !os.IsNotExist(statErr) {
		t.Fatalf("rejected create created runs directory: %v", statErr)
	}
}

func TestWindowsExecRequestDefaultsAndEnv(t *testing.T) {
	img := image.Image{Config: image.Config{Process: &image.Process{
		Entrypoint: []string{"cmd.exe", "/c"},
		Cmd:        []string{"echo default"},
		WorkingDir: `C:\work`,
		Env:        []string{"A=1"},
	}}}
	request := windowsExecRequest(img, RunOptions{Env: []string{"B=2", "A=3"}}, nil)
	if got := strings.Join(request.Command, " "); got != "cmd.exe /c echo default" {
		t.Fatalf("command = %q", got)
	}
	if request.Cwd != `C:\work` {
		t.Fatalf("cwd = %q", request.Cwd)
	}
	if request.Environment["A"] != "3" || request.Environment["B"] != "2" {
		t.Fatalf("environment = %#v", request.Environment)
	}
	empty := windowsExecRequest(image.Image{}, RunOptions{}, nil)
	if len(empty.Command) == 0 || empty.Command[0] != "cmd.exe" {
		t.Fatalf("default command = %#v", empty.Command)
	}
}

func TestWindowsPSQuote(t *testing.T) {
	if got := windowsPSQuote(`C:\it's here`); got != `C:\it''s here` {
		t.Fatalf("quote = %q", got)
	}
}

func TestCommitRejectsMissingRun(t *testing.T) {
	homeDir := t.TempDir()
	if err := Commit(homeDir, "missing", "out", false); err == nil {
		t.Fatal("Commit accepted a missing run")
	}
}

func TestWindowsProcessAlive(t *testing.T) {
	if !windowsProcessAlive(int32(os.Getpid())) {
		t.Fatal("current process reported dead")
	}
	if windowsProcessAlive(0) {
		t.Fatal("pid 0 reported alive")
	}
}

func TestWindowsPublishValidationBeforeBoot(t *testing.T) {
	homeDir := t.TempDir()
	_, err := Run(context.Background(), homeDir, "missing", RunOptions{Publish: []string{"not-a-mapping"}}, nil)
	if err == nil || !strings.Contains(err.Error(), "invalid publish") {
		t.Fatalf("Run publish error = %v", err)
	}
	_, err = Create(homeDir, "missing", CreateOptions{Publish: []string{"8080:99999"}})
	if err == nil || !strings.Contains(err.Error(), "invalid publish") {
		t.Fatalf("Create publish error = %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(homeDir, "runs")); !os.IsNotExist(statErr) {
		t.Fatalf("rejected publish created runs directory: %v", statErr)
	}
}

func TestValidateWindowsNetwork(t *testing.T) {
	for input, want := range map[string]string{"": "none", "none": "none", "nat": "nat"} {
		got, err := validateWindowsNetwork(input)
		if err != nil || got != want {
			t.Fatalf("validateWindowsNetwork(%q) = %q, %v; want %q", input, got, err, want)
		}
	}
	if _, err := validateWindowsNetwork("bridge"); err == nil || !strings.Contains(err.Error(), "none or nat") {
		t.Fatalf("validateWindowsNetwork(bridge) = %v", err)
	}
}

func TestValidateWindowsShares(t *testing.T) {
	host := t.TempDir()
	second := filepath.Join(host, "second")
	if err := os.Mkdir(second, 0o755); err != nil {
		t.Fatal(err)
	}
	shares, err := validateWindowsShares([]run.Share{
		{HostPath: host},
		{HostPath: second, Tag: "second", MountPoint: `C:\paca\custom`, ReadOnly: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(shares) != 2 {
		t.Fatalf("shares = %+v", shares)
	}
	if shares[0].Tag != sanitizeWindowsShareTag(filepath.Base(host)) || shares[0].MountPoint != `C:\workspace` || shares[0].ReadOnly {
		t.Fatalf("first share = %+v", shares[0])
	}
	if shares[1].Tag != "second" || shares[1].MountPoint != `C:\paca\custom` || !shares[1].ReadOnly {
		t.Fatalf("second share = %+v", shares[1])
	}
	defaultSecond, err := validateWindowsShares([]run.Share{{HostPath: host}, {HostPath: second, Tag: "second"}})
	if err != nil {
		t.Fatal(err)
	}
	if defaultSecond[1].MountPoint != `C:\paca\second` {
		t.Fatalf("second default mount = %q", defaultSecond[1].MountPoint)
	}
	for name, input := range map[string][]run.Share{
		"relative host":       {{HostPath: `relative\dir`}},
		"missing host":        {{HostPath: filepath.Join(host, "missing")}},
		"root mount":          {{HostPath: host, MountPoint: `C:\`}},
		"relative mount":      {{HostPath: host, MountPoint: `workspace`}},
		"invalid tag":         {{HostPath: host, Tag: "bad/tag"}},
		"duplicate host tags": {{HostPath: host}, {HostPath: second, Tag: sanitizeWindowsShareTag(filepath.Base(host))}},
		"duplicate mounts":    {{HostPath: host, Tag: "one", MountPoint: `C:\same`}, {HostPath: second, Tag: "two", MountPoint: `C:\same`}},
	} {
		if _, err := validateWindowsShares(input); err == nil {
			t.Fatalf("validateWindowsShares accepted %s: %+v", name, input)
		}
	}
}

func TestWindowsGuestSharesScriptHidesHostPaths(t *testing.T) {
	script, err := windowsGuestSharesScript([]run.Share{{
		HostPath: `C:\secret-host-path`, Tag: "work", MountPoint: `C:\workspace`, ReadOnly: true,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(script, `C:\secret-host-path`) {
		t.Fatalf("share script leaked host path")
	}
	for _, want := range []string{"PacaVsmb", "BfSetupFilter", "LanmanWorkstation", "must be empty"} {
		if !strings.Contains(script, want) {
			t.Fatalf("share script missing %q", want)
		}
	}
	encoded, err := base64.StdEncoding.DecodeString(shareScriptBase64ForTest(script))
	if err != nil {
		t.Fatal(err)
	}
	var specs []windowsGuestShareSpec
	if err := json.Unmarshal(encoded, &specs); err != nil {
		t.Fatal(err)
	}
	if len(specs) != 1 || specs[0].Tag != "work" || specs[0].MountPath != `C:\workspace` || !specs[0].ReadOnly {
		t.Fatalf("share specs = %+v", specs)
	}
}

func shareScriptBase64ForTest(script string) string {
	const marker = "FromBase64String('"
	start := strings.Index(script, marker)
	if start < 0 {
		return ""
	}
	start += len(marker)
	end := strings.IndexByte(script[start:], '\'')
	if end < 0 {
		return ""
	}
	return script[start : start+end]
}

func TestPoolEligibleRejectsWindowsShares(t *testing.T) {
	if poolEligible(CreateOptions{Network: "none", Shares: []run.Share{{HostPath: `C:\tmp`, Tag: "x"}}}) {
		t.Fatal("shares must not be pool-eligible")
	}
}

func TestWindowsGuestNetworkScript(t *testing.T) {
	script := windowsGuestNetworkScript("192.168.42.2", "192.168.42.1", 24)
	for _, want := range []string{"$ip = '192.168.42.2'", "$prefix = 24", "$gateway = '192.168.42.1'", "New-NetIPAddress"} {
		if !strings.Contains(script, want) {
			t.Fatalf("script missing %q:\n%s", want, script)
		}
	}
}

func TestRunRejectsInvalidShareBeforeBoot(t *testing.T) {
	homeDir := t.TempDir()
	_, err := Run(context.Background(), homeDir, "missing", RunOptions{Shares: []run.Share{{HostPath: `C:\\does-not-exist`, Tag: "x"}}}, nil)
	if err == nil || !strings.Contains(err.Error(), "share path") {
		t.Fatalf("Run share error = %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(homeDir, "runs")); !os.IsNotExist(statErr) {
		t.Fatalf("rejected share run created runs directory: %v", statErr)
	}
}

func TestVTPMFlagsRejectedBeforeBoot(t *testing.T) {
	homeDir := t.TempDir()
	for name, check := range map[string]func() error{
		"run snapshot": func() error {
			_, err := Run(context.Background(), homeDir, "missing", RunOptions{VTPM: true, Snapshot: "snap"}, nil)
			return err
		},
		"create snapshot": func() error {
			_, err := Create(homeDir, "missing", CreateOptions{VTPM: true, Snapshot: "snap"})
			return err
		},
		"create pool": func() error {
			_, err := Create(homeDir, "missing", CreateOptions{VTPM: true, Pool: true})
			return err
		},
		"create cache snapshot": func() error {
			_, err := Create(homeDir, "missing", CreateOptions{VTPM: true, SnapshotDiskPath: `C:\\missing.vhdx`})
			return err
		},
	} {
		if err := check(); err == nil || !strings.Contains(err.Error(), "--vtpm") {
			t.Fatalf("%s error = %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(homeDir, "runs")); !os.IsNotExist(err) {
		t.Fatalf("rejected vTPM options created runs directory: %v", err)
	}
}

func TestImageVTPMConfigRejectsSnapshotAndPoolBeforeBoot(t *testing.T) {
	homeDir := t.TempDir()
	imageName := "win-vtpm"
	writePoolWindowsImage(t, homeDir, imageName)
	configPath := filepath.Join(home.ImageDir(homeDir, imageName), "config.json")
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	data = []byte(strings.Replace(string(data), `"diskFormat":"vhdx"`, `"diskFormat":"vhdx","vtpm":true`, 1))
	if err := os.WriteFile(configPath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Create(homeDir, imageName, CreateOptions{Snapshot: "snap"}); err == nil || !strings.Contains(err.Error(), "--vtpm") {
		t.Fatalf("snapshot error = %v", err)
	}
	if _, err := Create(homeDir, imageName, CreateOptions{Pool: true}); err == nil || !strings.Contains(err.Error(), "--vtpm") {
		t.Fatalf("pool error = %v", err)
	}
	if _, err := WindowsSnapshotCreate(context.Background(), homeDir, imageName, SnapshotCreateOptions{Name: "snap"}); err == nil || !strings.Contains(err.Error(), "vTPM") {
		t.Fatalf("snapshot create error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(homeDir, "runs")); !os.IsNotExist(err) {
		t.Fatalf("rejected vTPM image options created runs directory: %v", err)
	}
	if _, err := os.Stat(windowsSnapshotRoot(homeDir)); !os.IsNotExist(err) {
		t.Fatalf("rejected vTPM snapshot created snapshot root: %v", err)
	}
}

func TestPrepareWindowsVTPMStateFiles(t *testing.T) {
	runDir := t.TempDir()
	guest, runtimePath, err := prepareWindowsVTPM(runDir)
	if err != nil {
		t.Skipf("HCS runtime state API unavailable on this host: %v", err)
	}
	if filepath.Base(guest) != windowsVTPMGuestStateName || filepath.Base(runtimePath) != windowsVTPMRuntimeStateName {
		t.Fatalf("state paths = %q, %q", guest, runtimePath)
	}
	for _, path := range []string{guest, runtimePath} {
		info, err := os.Stat(path)
		if err != nil || info.IsDir() || info.Size() == 0 {
			t.Fatalf("state file %s: %+v, %v", path, info, err)
		}
	}
	if _, _, err := validateWindowsVTPMState(runDir); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(runtimePath); err != nil {
		t.Fatal(err)
	}
	if _, _, err := validateWindowsVTPMState(runDir); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("missing state error = %v", err)
	}
}

func TestCreateRejectsPoolWithNATBeforeBoot(t *testing.T) {
	homeDir := t.TempDir()
	if _, err := Create(homeDir, "missing", CreateOptions{Network: "nat", Pool: true}); err == nil || !strings.Contains(err.Error(), "--pool is only supported") {
		t.Fatalf("Create pool+nat = %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(homeDir, "runs")); !os.IsNotExist(statErr) {
		t.Fatalf("rejected create created runs directory: %v", statErr)
	}
}

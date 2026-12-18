package runtime

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/run"
)

func TestPrepareSecretMountsStagesOutsideRunDir(t *testing.T) {
	homeDir := t.TempDir()
	runDir := home.RunDir(homeDir, "test-run")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PACA_TEST_MOUNT_SECRET", "mounted-secret")
	specs, err := normalizeSecretSpecs([]run.SecretSpec{{ID: "token", Source: "env:PACA_TEST_MOUNT_SECRET"}}, "linux")
	if err != nil {
		t.Fatal(err)
	}
	if specs[0].Target != "/run/secrets/token" {
		t.Fatalf("default target = %q", specs[0].Target)
	}
	mounts, err := prepareSecretMounts(homeDir, runDir, specs, "linux")
	if err != nil {
		t.Fatal(err)
	}
	if len(mounts) != 1 {
		t.Fatalf("mounts = %+v", mounts)
	}
	if strings.HasPrefix(mounts[0].HostDir, runDir+string(filepath.Separator)) {
		t.Fatalf("secret staging %s is inside run directory %s", mounts[0].HostDir, runDir)
	}
	if runtime.GOOS != "windows" {
		dirInfo, err := os.Stat(mounts[0].HostDir)
		if err != nil || dirInfo.Mode().Perm() != 0o700 {
			t.Fatalf("staging dir = %v, %v", dirInfo, err)
		}
		fileInfo, err := os.Stat(filepath.Join(mounts[0].HostDir, "token"))
		if err != nil || fileInfo.Mode().Perm() != 0o600 {
			t.Fatalf("staging file = %v, %v", fileInfo, err)
		}
	}
	data, err := os.ReadFile(filepath.Join(mounts[0].HostDir, "token"))
	if err != nil || string(data) != "mounted-secret" {
		t.Fatalf("staged value = %q, %v", data, err)
	}
	script := secretTargetScript(mounts)
	if strings.Contains(script, "mounted-secret") {
		t.Fatalf("target script leaked value: %s", script)
	}
	for _, want := range []string{"/run/secrets/token", "/paca/secrets/paca-secret-token/token"} {
		if !strings.Contains(script, want) {
			t.Fatalf("target script missing %q: %s", want, script)
		}
	}
	cleanupSecretStaging(runDir)
	if _, err := os.Stat(mounts[0].HostDir); !os.IsNotExist(err) {
		t.Fatalf("staging still exists after cleanup: %v", err)
	}
}

func TestSecretTargetDefaultsAndValidation(t *testing.T) {
	win, err := normalizeSecretSpecs([]run.SecretSpec{{ID: "token", Source: "env:TOKEN"}}, "windows")
	if err != nil || win[0].Target != `C:\paca\secrets\token` {
		t.Fatalf("windows target = %+v, %v", win, err)
	}
	for _, bad := range []run.SecretSpec{
		{ID: "token", Source: "env:TOKEN", Target: "relative"},
		{ID: "token", Source: "env:TOKEN", Target: "/"},
		{ID: "token", Source: "env:TOKEN", Target: "/proc/token"},
		{ID: "token", Source: "env:TOKEN", Target: "/paca/secrets/token"},
		{ID: "paca-root", Source: "env:TOKEN"},
		{ID: "a/b", Source: "env:TOKEN"},
	} {
		if _, err := normalizeSecretSpecs([]run.SecretSpec{bad}, "linux"); err == nil {
			t.Fatalf("accepted invalid spec %+v", bad)
		}
	}
	dup, err := normalizeSecretSpecs([]run.SecretSpec{
		{ID: "token", Source: "env:A"},
		{ID: "token", Source: "env:B"},
	}, "linux")
	if err == nil || dup != nil {
		t.Fatalf("duplicate ids accepted: %+v, %v", dup, err)
	}
	winBad, err := normalizeSecretSpecs([]run.SecretSpec{{ID: "token", Source: "env:TOKEN", Target: `C:\`}}, "windows")
	if err == nil || winBad != nil {
		t.Fatalf("windows root target accepted: %+v, %v", winBad, err)
	}
}

func TestSecretTargetPowerShell(t *testing.T) {
	mounts := []secretMount{{
		ID: "token", Target: `C:\paca\secrets\token`, FileName: "token",
		GuestDir: `C:\ProgramData\Paca\Secrets\paca-secret-token`, GuestOS: "windows",
	}}
	script := secretTargetPowerShell(mounts)
	if !strings.Contains(script, `C:\paca\secrets\token`) || !strings.Contains(script, `SymbolicLink`) {
		t.Fatalf("powershell script = %s", script)
	}
}

func TestCommitExcludePathsCoversSharesSecretsAndHiddenRoot(t *testing.T) {
	paths := commitExcludePaths(
		[]run.Share{
			{Tag: "paca-root", MountPoint: "/"},
			{Tag: "work", MountPoint: "/workspace"},
		},
		[]run.SecretSpec{{ID: "token", Source: "env:T", Target: "/run/secrets/token"}},
	)
	joined := strings.Join(paths, "\n")
	for _, want := range []string{"/workspace", "/paca/secrets", "/run/secrets/token"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("exclude paths missing %q: %v", want, paths)
		}
	}
	if strings.Contains(joined, "\n/\n") || strings.HasPrefix(joined, "/\n") {
		t.Fatalf("root was excluded: %v", paths)
	}
}

func TestCleanupStaleSecretStaging(t *testing.T) {
	homeDir := t.TempDir()
	runDir := home.RunDir(homeDir, "dead")
	root := secretStagingRoot(runDir)
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	orphan := filepath.Join(homeDir, "secret-mounts", "orphan")
	if err := os.MkdirAll(orphan, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := cleanupStaleSecretStaging(homeDir, nil, false); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{root, orphan} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("stale staging %s remains: %v", path, err)
		}
	}
}

func TestSecretTargetsRejectedInsideWritableShare(t *testing.T) {
	homeDir := t.TempDir()
	runDir := home.RunDir(homeDir, "shared-secret")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	shareDir := t.TempDir()
	sentinel := filepath.Join(shareDir, "keep")
	if err := os.WriteFile(sentinel, []byte("untouched"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PACA_TEST_SHARE_SECRET", "value")

	posixShare := []run.Share{{HostPath: shareDir, Tag: "work", MountPoint: "/workspace"}}
	if _, err := prepareSecretMounts(homeDir, runDir,
		[]run.SecretSpec{{ID: "token", Source: "env:PACA_TEST_SHARE_SECRET", Target: "/workspace/secrets/token"}},
		"linux", posixShare); err == nil || !strings.Contains(err.Error(), "writable share") {
		t.Fatalf("POSIX target inside writable share error = %v", err)
	}
	if _, err := prepareSecretMounts(homeDir, runDir,
		[]run.SecretSpec{{ID: "token", Source: "env:PACA_TEST_SHARE_SECRET", Target: "/workspace"}},
		"linux", posixShare); err == nil || !strings.Contains(err.Error(), "writable share") {
		t.Fatalf("POSIX target equal to writable share error = %v", err)
	}
	winShare := []run.Share{{HostPath: shareDir, Tag: "work", MountPoint: `C:\workspace`}}
	if _, err := prepareSecretMounts(homeDir, runDir,
		[]run.SecretSpec{{ID: "token", Source: "env:PACA_TEST_SHARE_SECRET", Target: `c:\workspace\Secrets\token`}},
		"windows", winShare); err == nil || !strings.Contains(err.Error(), "writable share") {
		t.Fatalf("Windows target inside writable share error = %v", err)
	}

	readOnly := []run.Share{{HostPath: shareDir, Tag: "work", MountPoint: "/workspace", ReadOnly: true}}
	if _, err := prepareSecretMounts(homeDir, runDir,
		[]run.SecretSpec{{ID: "token", Source: "env:PACA_TEST_SHARE_SECRET", Target: "/workspace/secrets/token"}},
		"linux", readOnly); err != nil {
		t.Fatalf("read-only share target rejected: %v", err)
	}
	if data, err := os.ReadFile(sentinel); err != nil || string(data) != "untouched" {
		t.Fatalf("host share changed: %q, %v", data, err)
	}
	cleanupSecretStaging(runDir)
}

func TestSecretSourcesFileIsOwnerOnlyAndStateOmitsSource(t *testing.T) {
	homeDir := t.TempDir()
	runDir := home.RunDir(homeDir, "named")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	specs := []run.SecretSpec{{ID: "token", Source: "command:echo sensitive-command-text", Target: "/run/secrets/token"}}
	if err := saveSecretSources(runDir, specs); err != nil {
		t.Fatal(err)
	}
	sourcePath := secretSourcesPath(runDir)
	if strings.HasPrefix(sourcePath, runDir+string(filepath.Separator)) {
		t.Fatalf("secret source file %s is inside run directory %s", sourcePath, runDir)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(sourcePath)
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("secret source file mode = %v, %v", info, err)
		}
		dirInfo, err := os.Stat(filepath.Dir(sourcePath))
		if err != nil || dirInfo.Mode().Perm() != 0o700 {
			t.Fatalf("secret source dir mode = %v, %v", dirInfo, err)
		}
	}
	state := run.NewState("named", "image", "/image", runDir, 8080)
	state.Secrets = specs
	if err := state.Save(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(runDir, run.StateFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "sensitive-command-text") || strings.Contains(string(data), `"source"`) {
		t.Fatalf("run state leaked secret source: %s", data)
	}
	loaded, err := loadSecretSources(runDir, []run.SecretSpec{{ID: "token", Target: "/run/secrets/token"}})
	if err != nil || len(loaded) != 1 || loaded[0].Source != specs[0].Source {
		t.Fatalf("loadSecretSources = %+v, %v", loaded, err)
	}
	if _, err := loadSecretSources(home.RunDir(homeDir, "missing-source"), []run.SecretSpec{{ID: "token"}}); err == nil || !strings.Contains(err.Error(), "no source specification saved") {
		t.Fatalf("missing source error = %v", err)
	}
}

func TestReconcileRemovesStaleSecretStagingAndSources(t *testing.T) {
	homeDir := t.TempDir()
	liveRun := home.RunDir(homeDir, "named")
	if err := os.MkdirAll(liveRun, 0o755); err != nil {
		t.Fatal(err)
	}
	state := run.NewState("named", "image", "/image", liveRun, 8080)
	state.Secrets = []run.SecretSpec{{ID: "token", Target: "/run/secrets/token"}}
	if err := state.Save(); err != nil {
		t.Fatal(err)
	}
	if err := saveSecretSources(liveRun, []run.SecretSpec{{ID: "token", Source: "env:TOKEN"}}); err != nil {
		t.Fatal(err)
	}
	orphanStaging := filepath.Join(homeDir, "secret-mounts", "orphan")
	if err := os.MkdirAll(orphanStaging, 0o700); err != nil {
		t.Fatal(err)
	}
	orphanSource := filepath.Join(homeDir, "secret-sources", "orphan.json")
	if err := os.MkdirAll(filepath.Dir(orphanSource), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(orphanSource, []byte("[]"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := reconcileSecretState(homeDir); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{orphanStaging, orphanSource} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("stale secret state %s remains: %v", path, err)
		}
	}
	if _, err := os.Stat(secretSourcesPath(liveRun)); err != nil {
		t.Fatalf("stopped named run source file was removed: %v", err)
	}
}

func TestCleanupSecretRootfsPathsRemovesMountLinks(t *testing.T) {
	homeDir := t.TempDir()
	rootfs := filepath.Join(homeDir, "rootfs")
	if err := os.MkdirAll(filepath.Join(rootfs, "paca", "secrets", "tag"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootfs, "paca", "secrets", "tag", "token"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(rootfs, "run", "secrets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/paca/secrets/tag/token", filepath.Join(rootfs, "run", "secrets", "token")); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlink creation requires privileges on Windows: %v", err)
		}
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootfs, "run", "secrets", "keep"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	state := run.State{
		Shares:  []run.Share{{HostPath: rootfs, Tag: "paca-root", MountPoint: "/", ReadOnly: false}},
		Secrets: []run.SecretSpec{{ID: "token", Source: "env:T", Target: "/run/secrets/token"}},
	}
	cleanupSecretRootfsPaths(state)
	if _, err := os.Lstat(filepath.Join(rootfs, "paca", "secrets")); !os.IsNotExist(err) {
		t.Fatalf("hidden secret tree remains: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(rootfs, "run", "secrets", "token")); !os.IsNotExist(err) {
		t.Fatalf("secret target link remains: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(rootfs, "run", "secrets", "keep")); err != nil || string(data) != "keep" {
		t.Fatalf("ordinary rootfs file affected: %q, %v", data, err)
	}
}

package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"rodent.software/paca/internal/guest"
	"rodent.software/paca/internal/hypervisor"
	"rodent.software/paca/internal/protocol"
	"rodent.software/paca/internal/run"
	"rodent.software/paca/internal/secretstore"
)

const (
	secretStagingDirName = "secret-mounts"
	secretSourcesDirName = "secret-sources"
	// Linux and macOS guests see secret shares under a runtime-only tree.
	secretGuestRootPOSIX = "/paca/secrets"
	// Windows guests see them under ProgramData; targets are linked from there.
	secretGuestRootWindows = `C:\ProgramData\Paca\Secrets`
)

// secretMount is one materialized host-side secret share.
type secretMount struct {
	ID       string
	Source   string
	Target   string
	Tag      string
	HostDir  string
	GuestDir string
	FileName string
	GuestOS  string
}

func secretTag(id string) string { return "paca-secret-" + id }

// normalizeSecretSpecs validates specs and fills platform defaults.
func normalizeSecretSpecs(specs []run.SecretSpec, guestOS string) ([]run.SecretSpec, error) {
	if len(specs) == 0 {
		return nil, nil
	}
	seen := map[string]bool{}
	out := make([]run.SecretSpec, 0, len(specs))
	for _, spec := range specs {
		spec.ID = strings.TrimSpace(spec.ID)
		spec.Source = strings.TrimSpace(spec.Source)
		spec.Target = strings.TrimSpace(spec.Target)
		if err := secretstore.ValidateName(spec.ID); err != nil {
			return nil, err
		}
		if spec.Source == "" {
			return nil, fmt.Errorf("secret %q has no source", spec.ID)
		}
		if strings.EqualFold(spec.ID, "paca-root") {
			return nil, errors.New("secret id paca-root is reserved")
		}
		if seen[strings.ToLower(spec.ID)] {
			return nil, fmt.Errorf("duplicate secret id %q", spec.ID)
		}
		seen[strings.ToLower(spec.ID)] = true
		if spec.Target == "" {
			if guestOS == "windows" {
				spec.Target = `C:\paca\secrets\` + spec.ID
			} else {
				spec.Target = "/run/secrets/" + spec.ID
			}
		}
		cleaned, err := validateSecretTarget(spec.Target, guestOS)
		if err != nil {
			return nil, fmt.Errorf("secret %q target: %w", spec.ID, err)
		}
		spec.Target = cleaned
		out = append(out, spec)
	}
	return out, nil
}

func validateSecretTarget(target, guestOS string) (string, error) {
	if guestOS == "windows" {
		if !isWindowsAbsolutePath(target) {
			return "", fmt.Errorf("must be an absolute Windows path: %s", target)
		}
		normalized := strings.ReplaceAll(target, "/", `\`)
		if strings.Contains(normalized, `..`) {
			return "", fmt.Errorf("must not contain '..': %s", target)
		}
		trimmed := strings.TrimRight(normalized, `\`)
		if len(trimmed) <= 2 || !strings.Contains(trimmed[3:], `\`) {
			return "", fmt.Errorf("must name a path below the drive root: %s", target)
		}
		return trimmed, nil
	}
	if !strings.HasPrefix(target, "/") {
		return "", fmt.Errorf("must be an absolute path: %s", target)
	}
	for _, segment := range strings.Split(target, "/") {
		if segment == ".." {
			return "", fmt.Errorf("must not contain '..': %s", target)
		}
	}
	cleaned := path.Clean(target)
	if cleaned == "/" || cleaned == "." {
		return "", fmt.Errorf("must not be the guest root")
	}
	for _, reserved := range []string{"/proc", "/sys", "/dev"} {
		if cleaned == reserved || strings.HasPrefix(cleaned, reserved+"/") {
			return "", fmt.Errorf("%s is reserved", cleaned)
		}
	}
	if cleaned == secretGuestRootPOSIX || strings.HasPrefix(cleaned, secretGuestRootPOSIX+"/") {
		return "", fmt.Errorf("%s is reserved for the secret transport", cleaned)
	}
	return cleaned, nil
}

func isWindowsAbsolutePath(value string) bool {
	if len(value) < 3 || value[1] != ':' || !(value[2] == '\\' || value[2] == '/') {
		return false
	}
	c := value[0]
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func secretStagingRoot(runDir string) string {
	// Keep staged values outside the run directory so image/cache snapshots of
	// a run directory never include host-side secret material.
	homeDir := filepath.Dir(filepath.Dir(runDir))
	return filepath.Join(homeDir, secretStagingDirName, filepath.Base(runDir))
}

// cleanupSecretStaging removes all host-side staged secret values for a run.
func cleanupSecretStaging(runDir string) {
	_ = os.RemoveAll(secretStagingRoot(runDir))
}

type persistedSecretSource struct {
	ID     string `json:"id"`
	Source string `json:"source"`
	Target string `json:"target,omitempty"`
}

func secretSourcesRoot(homeDir string) string {
	return filepath.Join(homeDir, secretSourcesDirName)
}

func secretSourcesPath(runDir string) string {
	homeDir := filepath.Dir(filepath.Dir(runDir))
	return filepath.Join(secretSourcesRoot(homeDir), filepath.Base(runDir)+".json")
}

// saveSecretSources persists named-run secret source specifications in an
// owner-only file outside the run directory. Run state never contains raw
// source or command text.
func saveSecretSources(runDir string, specs []run.SecretSpec) error {
	if len(specs) == 0 {
		return nil
	}
	entries := make([]persistedSecretSource, 0, len(specs))
	for _, spec := range specs {
		if strings.TrimSpace(spec.Source) == "" {
			return fmt.Errorf("secret %q has no source", spec.ID)
		}
		entries = append(entries, persistedSecretSource{ID: spec.ID, Source: spec.Source, Target: spec.Target})
	}
	path := secretSourcesPath(runDir)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".sources-*")
	if err != nil {
		return err
	}
	temporary := file.Name()
	cleanup := func() {
		_ = file.Close()
		_ = os.Remove(temporary)
	}
	if err := file.Chmod(0o600); err != nil {
		cleanup()
		return err
	}
	if _, err := file.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := file.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(temporary)
		return err
	}
	if err := os.Rename(temporary, path); err != nil {
		_ = os.Remove(temporary)
		return err
	}
	return os.Chmod(path, 0o600)
}

// loadSecretSources fills in sources for a named run from the owner-only file
// saved outside the run directory. Legacy run state that still carries a source
// in memory also works.
func loadSecretSources(runDir string, specs []run.SecretSpec) ([]run.SecretSpec, error) {
	if len(specs) == 0 {
		return nil, nil
	}
	out := append([]run.SecretSpec(nil), specs...)
	byID := map[string]string{}
	data, err := os.ReadFile(secretSourcesPath(runDir))
	if err == nil {
		var entries []persistedSecretSource
		if err := json.Unmarshal(data, &entries); err != nil {
			return nil, fmt.Errorf("decode secret source specifications: %w", err)
		}
		for _, entry := range entries {
			byID[entry.ID] = entry.Source
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("load secret source specifications: %w", err)
	}
	for index := range out {
		if strings.TrimSpace(out[index].Source) == "" {
			out[index].Source = byID[out[index].ID]
		}
		if strings.TrimSpace(out[index].Source) == "" {
			return nil, fmt.Errorf("secret %q has no source specification saved for this run; remove the run and recreate it with --secret or --secret-file", out[index].ID)
		}
	}
	return out, nil
}

// cleanupSecretSourceSpecs removes the persisted source specifications for one
// run. Staging cleanup alone stays separate so a restart after stop keeps them.
func cleanupSecretSourceSpecs(runDir string) {
	_ = os.Remove(secretSourcesPath(runDir))
}

// validateSecretTargetsForShares rejects secret targets inside a writable host
// share. Writing a link there would modify the host-backed directory and couple
// host files to a secret path.
func validateSecretTargetsForShares(specs []run.SecretSpec, shares []run.Share, guestOS string) error {
	for _, spec := range specs {
		for _, share := range shares {
			if share.Tag == "paca-root" || share.MountPoint == "" || share.ReadOnly {
				continue
			}
			if secretTargetInMount(spec.Target, share.MountPoint, guestOS) {
				return fmt.Errorf("secret %q target %s is inside writable share %s mounted at %s; move the secret target outside writable shares or make the share read-only",
					spec.ID, spec.Target, share.Tag, share.MountPoint)
			}
		}
	}
	return nil
}

func secretTargetInMount(target, mount, guestOS string) bool {
	if guestOS == "windows" || isWindowsAbsolutePath(target) || isWindowsAbsolutePath(mount) {
		normalize := func(value string) string {
			value = strings.ReplaceAll(strings.TrimSpace(value), "/", `\`)
			value = strings.ToLower(value)
			for strings.Contains(value, `\\`) {
				value = strings.ReplaceAll(value, `\\`, `\`)
			}
			return strings.TrimRight(value, `\`)
		}
		target = normalize(target)
		mount = normalize(mount)
		if mount == "" {
			return false
		}
		return target == mount || strings.HasPrefix(target, mount+`\`)
	}
	target = path.Clean(target)
	mount = path.Clean(mount)
	if mount == "/" {
		return true
	}
	return target == mount || strings.HasPrefix(target, mount+"/")
}

// prepareSecretMounts resolves every secret on the host and writes values to
// a 0700/0600 staging tree that is exported read-only to the guest. Targets
// that fall inside writable shares are rejected before anything is staged.
func prepareSecretMounts(homeDir, runDir string, specs []run.SecretSpec, guestOS string, shareSets ...[]run.Share) ([]secretMount, error) {
	normalized, err := normalizeSecretSpecs(specs, guestOS)
	if err != nil {
		return nil, err
	}
	if len(normalized) == 0 {
		return nil, nil
	}
	for _, shares := range shareSets {
		if err := validateSecretTargetsForShares(normalized, shares, guestOS); err != nil {
			return nil, err
		}
	}
	root := secretStagingRoot(runDir)
	cleanupSecretStaging(runDir)
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(root, 0o700); err != nil {
		return nil, err
	}
	cleanup := func() { cleanupSecretStaging(runDir) }
	mounts := planSecretMounts(runDir, normalized, guestOS)
	for index := range mounts {
		spec := normalized[index]
		value, err := secretstore.Resolve(context.Background(), homeDir, spec.Source)
		if err != nil {
			cleanup()
			return nil, fmt.Errorf("secret %q: %w", spec.ID, err)
		}
		hostDir := mounts[index].HostDir
		if err := os.MkdirAll(hostDir, 0o700); err != nil {
			cleanup()
			return nil, err
		}
		if err := os.Chmod(hostDir, 0o700); err != nil {
			cleanup()
			return nil, err
		}
		file, err := os.CreateTemp(hostDir, ".secret-*")
		if err != nil {
			cleanup()
			return nil, err
		}
		temp := file.Name()
		if err := file.Chmod(0o600); err != nil {
			_ = file.Close()
			_ = os.Remove(temp)
			cleanup()
			return nil, err
		}
		if _, err := file.Write(value); err != nil {
			_ = file.Close()
			_ = os.Remove(temp)
			cleanup()
			return nil, err
		}
		if err := file.Close(); err != nil {
			_ = os.Remove(temp)
			cleanup()
			return nil, err
		}
		valuePath := filepath.Join(hostDir, spec.ID)
		if err := os.Rename(temp, valuePath); err != nil {
			_ = os.Remove(temp)
			cleanup()
			return nil, err
		}
		if err := os.Chmod(valuePath, 0o600); err != nil {
			cleanup()
			return nil, err
		}
	}
	return mounts, nil
}

// planSecretMounts computes the deterministic host and guest paths for specs.
// It does not read or write secret values.
func planSecretMounts(runDir string, specs []run.SecretSpec, guestOS string) []secretMount {
	mounts := make([]secretMount, 0, len(specs))
	root := secretStagingRoot(runDir)
	for _, spec := range specs {
		tag := secretTag(spec.ID)
		guestRoot := secretGuestRootPOSIX
		guestDir := path.Join(guestRoot, tag)
		if guestOS == "windows" {
			guestRoot = secretGuestRootWindows
			guestDir = guestRoot + `\` + tag
		}
		mounts = append(mounts, secretMount{
			ID:       spec.ID,
			Source:   spec.Source,
			Target:   spec.Target,
			Tag:      tag,
			HostDir:  filepath.Join(root, tag),
			GuestDir: guestDir,
			FileName: spec.ID,
			GuestOS:  guestOS,
		})
	}
	return mounts
}

// secretShareList converts secret mounts into ordinary read-only shares
// mounted under the protected hidden runtime tree.
func secretShareList(mounts []secretMount) []run.Share {
	out := make([]run.Share, 0, len(mounts))
	for _, mount := range mounts {
		out = append(out, run.Share{
			HostPath:   mount.HostDir,
			Tag:        mount.Tag,
			MountPoint: mount.GuestDir,
			ReadOnly:   true,
		})
	}
	return out
}

// secretTargetPath returns the mounted source path for one secret.
func (m secretMount) sourcePath() string {
	if m.GuestOS == "windows" {
		return m.GuestDir + `\` + m.FileName
	}
	return path.Join(m.GuestDir, m.FileName)
}

// secretTargetScript returns a POSIX shell script that links or bind-mounts
// each staged secret to its configured target without copying data.
func secretTargetScript(mounts []secretMount) string {
	var script strings.Builder
	for _, mount := range mounts {
		source := shellQuote(mount.sourcePath())
		target := shellQuote(mount.Target)
		parent := shellQuote(path.Dir(mount.Target))
		fmt.Fprintf(&script, `/bin/mkdir -p %s
if [ -e %s ] && [ ! -L %s ]; then
  /bin/mount --bind %s %s || exit 1
else
  /bin/rm -f %s
  /bin/ln -s %s %s || exit 1
fi
`, parent, target, target, source, target, target, source, target)
	}
	return script.String()
}

// secretTargetPowerShell returns a PowerShell script that creates symbolic
// links from configured guest targets to the read-only VSMB secret shares.
func secretTargetPowerShell(mounts []secretMount) string {
	var script strings.Builder
	for _, mount := range mounts {
		parent := mount.Target[:strings.LastIndex(mount.Target, `\`)]
		fmt.Fprintf(&script, `$parent = '%s'
if (-not (Test-Path -LiteralPath $parent)) { New-Item -ItemType Directory -Force -Path $parent | Out-Null }
$link = '%s'
if (Test-Path -LiteralPath $link) { Remove-Item -LiteralPath $link -Force -Recurse }
New-Item -ItemType SymbolicLink -Path $link -Target '%s' | Out-Null
`,
			strings.ReplaceAll(parent, "'", "''"),
			strings.ReplaceAll(mount.Target, "'", "''"),
			strings.ReplaceAll(mount.sourcePath(), "'", "''"))
	}
	return script.String()
}

// installSecretTargets creates the configured guest paths for secret mounts.
// The mounted source stays on the read-only share; only a symlink or bind
// mount is created inside the guest.
func installSecretTargets(ctx context.Context, machine hypervisor.Machine, port uint32, mounts []secretMount) error {
	if len(mounts) == 0 {
		return nil
	}
	// The agent protocol serves one command per connection.
	conn, err := machine.AgentConn(ctx, port, 30*time.Second)
	if err != nil {
		return fmt.Errorf("secret targets: %w", err)
	}
	agent, err := guest.Connect(conn, 10*time.Second)
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("secret targets: %w", err)
	}
	defer agent.Close()
	var request protocol.ExecRequest
	if mounts[0].GuestOS == "windows" {
		request = protocol.ExecRequest{Command: []string{"powershell.exe", "-NoProfile", "-NonInteractive", "-Command", secretTargetPowerShell(mounts)}}
	} else {
		request = protocol.ExecRequest{Command: []string{"/bin/sh", "-c", secretTargetScript(mounts)}}
	}
	var output strings.Builder
	status, err := agent.Exec(request, guest.ExecOptions{
		Timeout:  30 * time.Second,
		OnStdout: func(data []byte) { output.Write(data) },
		OnStderr: func(data []byte) { output.Write(data) },
	})
	if err != nil {
		return fmt.Errorf("secret targets: %w", err)
	}
	if status != 0 {
		return fmt.Errorf("secret targets: exit status %d: %s", status, strings.TrimSpace(output.String()))
	}
	return nil
}

// commitSecretExcludes returns guest paths that rootfs exports must exclude for
// secret mounts and their configured targets.
func commitSecretExcludes(secrets []run.SecretSpec) []string {
	paths := []string{secretGuestRootPOSIX}
	for _, spec := range secrets {
		if spec.Target != "" && strings.HasPrefix(spec.Target, "/") {
			paths = append(paths, path.Clean(spec.Target))
		}
	}
	return paths
}

// commitExcludePaths returns every guest path that a rootfs export or commit
// must skip: all non-root shares, the runtime secret transport root, and every
// configured secret target.
func commitExcludePaths(shares []run.Share, secrets []run.SecretSpec) []string {
	seen := map[string]bool{}
	add := func(value string) {
		if value == "" {
			return
		}
		cleaned := path.Clean(value)
		if cleaned == "/" || cleaned == "." || seen[cleaned] {
			return
		}
		seen[cleaned] = true
	}
	for _, share := range shares {
		if share.Tag == "paca-root" || share.MountPoint == "" {
			continue
		}
		add(share.MountPoint)
	}
	for _, value := range commitSecretExcludes(secrets) {
		add(strings.TrimPrefix(value, "/"))
	}
	if len(seen) == 0 {
		return nil
	}
	paths := make([]string, 0, len(seen))
	for value := range seen {
		paths = append(paths, "/"+value)
	}
	sort.Strings(paths)
	return paths
}

// cleanupStaleSecretStaging removes host staging directories that do not
// belong to a live run (for example after a crash or forced kill).
func cleanupStaleSecretStaging(homeDir string, states []run.State, dryRun bool) error {
	root := filepath.Join(homeDir, secretStagingDirName)
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	keep := map[string]bool{}
	for _, state := range states {
		if state.IsAlive() {
			keep[state.Name] = true
			if state.RunDirectory != "" {
				keep[filepath.Base(state.RunDirectory)] = true
			}
		}
	}
	for _, entry := range entries {
		if !entry.IsDir() || keep[entry.Name()] {
			continue
		}
		path := filepath.Join(root, entry.Name())
		if dryRun {
			fmt.Printf("would remove secret staging %s\n", entry.Name())
			continue
		}
		if err := os.RemoveAll(path); err != nil {
			return err
		}
	}
	if !dryRun {
		_ = os.Remove(root)
	}
	return nil
}

// cleanupStaleSecretSources removes owner-only source files whose run no longer
// exists. A stopped named run keeps its file so it can be booted again.
func cleanupStaleSecretSources(homeDir string, states []run.State, dryRun bool) error {
	root := secretSourcesRoot(homeDir)
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	keep := map[string]bool{}
	for _, state := range states {
		keep[state.Name] = true
		if state.RunDirectory != "" {
			keep[filepath.Base(state.RunDirectory)] = true
		}
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		name := strings.TrimSuffix(entry.Name(), ".json")
		if keep[name] {
			continue
		}
		path := filepath.Join(root, entry.Name())
		if dryRun {
			fmt.Printf("would remove secret source file %s\n", entry.Name())
			continue
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if !dryRun {
		_ = os.Remove(root)
	}
	return nil
}

// reconcileSecretState removes stale secret staging and source files during
// normal startup or run listing, so a crash or runner restart does not require
// an operator to remember `paca gc`.
func reconcileSecretState(homeDir string) error {
	states, err := run.List(filepath.Join(homeDir, "runs"))
	if err != nil {
		return err
	}
	if err := cleanupStaleSecretStaging(homeDir, states, false); err != nil {
		return err
	}
	return cleanupStaleSecretSources(homeDir, states, false)
}

// cleanupSecretTargetsScript returns a guest script that removes the links or
// bind mounts created for secret targets before the VM stops.
func cleanupSecretTargetsScript(secrets []run.SecretSpec) string {
	var script strings.Builder
	for _, spec := range secrets {
		target := shellQuote(spec.Target)
		fmt.Fprintf(&script, `/bin/umount %s 2>/dev/null || true
if [ -L %s ]; then /bin/rm -f %s; fi
`, target, target, target)
	}
	return script.String()
}

func cleanupSecretTargetsPowerShell(secrets []run.SecretSpec) string {
	var script strings.Builder
	for _, spec := range secrets {
		target := strings.ReplaceAll(spec.Target, "'", "''")
		fmt.Fprintf(&script, `$link = '%s'
if (Test-Path -LiteralPath $link) { Remove-Item -LiteralPath $link -Force -Recurse -ErrorAction SilentlyContinue }
`, target)
	}
	return script.String()
}

// cleanupGuestSecretTargets best-effort removes target links inside a running
// guest before it stops, so saved disks and rootfs copies do not keep them.
func cleanupGuestSecretTargets(homeDir, name string, state run.State) {
	if len(state.Secrets) == 0 || !state.IsReady() {
		return
	}
	windowsGuest := false
	for _, spec := range state.Secrets {
		if isWindowsAbsolutePath(spec.Target) {
			windowsGuest = true
			break
		}
	}
	var command []string
	if windowsGuest {
		command = []string{"powershell.exe", "-NoProfile", "-NonInteractive", "-Command", cleanupSecretTargetsPowerShell(state.Secrets)}
	} else {
		command = []string{"/bin/sh", "-c", cleanupSecretTargetsScript(state.Secrets)}
	}
	_, _ = Exec(homeDir, name, ExecOptions{Command: command, Timeout: 15 * time.Second})
}

// cleanupSecretRootfsPaths removes the secret transport tree and symlink
// targets from a host-visible rootfs copy after its VM has stopped. It leaves
// ordinary files that were hidden under a bind mount.
func cleanupSecretRootfsPaths(state run.State) {
	for _, share := range state.Shares {
		if share.Tag != "paca-root" || share.ReadOnly || share.HostPath == "" || len(state.Secrets) == 0 {
			continue
		}
		rootfs := share.HostPath
		for _, value := range commitSecretExcludes(state.Secrets) {
			hostPath := filepath.Join(rootfs, filepath.FromSlash(strings.TrimPrefix(value, "/")))
			if value == secretGuestRootPOSIX {
				_ = os.RemoveAll(hostPath)
				continue
			}
			if info, err := os.Lstat(hostPath); err == nil && info.Mode()&os.ModeSymlink != 0 {
				_ = os.Remove(hostPath)
			}
		}
	}
}

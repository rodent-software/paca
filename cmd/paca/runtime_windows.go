//go:build windows

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/protocol"
	"rodent.software/paca/internal/run"
)

const (
	vmhostDefaultBoot       = 60
	vmhostSupportsParentPID = true
)

func createCommand(args []string) error {
	pool := os.Getenv("PACA_POOL") != "" && os.Getenv("PACA_POOL") != "0"
	poolExplicit := false
	state, err := parseCreateArgs(args, 60, func(args []string, index *int, state *createParseState) (bool, error) {
		switch {
		case args[*index] == "--vtpm" || strings.HasPrefix(args[*index], "--vtpm="):
			value, err := optionBoolValue(args, index, "--vtpm")
			if err != nil {
				return false, err
			}
			state.Options.VTPM = value
			return true, nil
		case args[*index] == "--pool":
			state.Options.Pool = true
			poolExplicit = true
			return true, nil
		case args[*index] == "--pool-target" || strings.HasPrefix(args[*index], "--pool-target="):
			value, err := optionIntValue(args, index, "--pool-target")
			if err != nil {
				return false, err
			}
			state.Options.PoolTarget = value
			return true, nil
		case args[*index] == "--snapshot" || strings.HasPrefix(args[*index], "--snapshot="):
			value, err := optionValue(args, index, "--snapshot")
			if err != nil {
				return false, err
			}
			state.Options.Snapshot = value
			return true, nil
		}
		return false, nil
	})
	if err != nil {
		return err
	}
	if pool {
		state.Options.Pool = true
	}
	if state.Options.Snapshot != "" && !poolExplicit {
		state.Options.Pool = false
	}
	return finishCreate(state)
}

func imagePrepareCommand(args []string) {
	var (
		name, flagHome string
		guestAgent     = `C:\Program Files\Paca\paca-agent.exe`
		force          bool
		vtpm           bool
	)
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--agent":
			if i+1 >= len(args) {
				fail(errors.New("--agent needs a guest path"))
			}
			i++
			guestAgent = args[i]
		case strings.HasPrefix(args[i], "--agent="):
			guestAgent = strings.TrimPrefix(args[i], "--agent=")
		case args[i] == "--home":
			if i+1 >= len(args) {
				fail(errors.New("--home needs a value"))
			}
			i++
			flagHome = args[i]
		case strings.HasPrefix(args[i], "--home="):
			flagHome = strings.TrimPrefix(args[i], "--home=")
		case args[i] == "--force":
			force = true
		case args[i] == "--vtpm":
			vtpm = true
		case strings.HasPrefix(args[i], "-"):
			fail(fmt.Errorf("unknown option %q", args[i]))
		default:
			if name != "" {
				fail(errors.New("usage: paca image prepare <image> [--agent <guest-path>] [--force] [--vtpm]"))
			}
			name = args[i]
		}
	}
	if name == "" {
		fail(errors.New("usage: paca image prepare <image> [--agent <guest-path>] [--force] [--vtpm]"))
	}
	dir, err := homeDir(flagHome)
	if err != nil {
		fail(err)
	}
	img, err := image.Load(home.ImageDir(dir, name))
	if err != nil {
		fail(err)
	}
	if img.Config.OS != "windows" {
		fail(fmt.Errorf("%s is %s/%s, not a Windows image", name, img.Config.OS, img.Config.Arch))
	}
	if _, err := os.Stat(img.DiskPath()); err != nil {
		fail(fmt.Errorf("%s has no VHDX disk: %w", name, err))
	}
	vtpmChanged := false
	if vtpm && !img.Config.VTPM {
		img.Config.VTPM = true
		configData, err := json.MarshalIndent(img.Config, "", "  ")
		if err != nil {
			fail(err)
		}
		if err := os.WriteFile(filepath.Join(img.Dir, "config.json"), configData, 0o644); err != nil {
			fail(err)
		}
		vtpmChanged = true
	}
	if img.Agent != nil && !force {
		if vtpmChanged {
			fmt.Printf("%s is marked for vTPM and already prepared\n", name)
		} else {
			fmt.Printf("%s is already prepared; use --force\n", name)
		}
		return
	}
	marker := image.AgentMarker{
		ProtocolVersion: protocol.Version,
		Port:            protocol.DefaultPort,
		User:            "",
		InstalledAt:     time.Now().UTC().Format(time.RFC3339),
		AgentPath:       guestAgent,
		GuestOS:         "windows",
	}
	data, err := json.MarshalIndent(marker, "", "  ")
	if err != nil {
		fail(err)
	}
	if err := os.WriteFile(filepath.Join(img.Dir, "agent.json"), data, 0o644); err != nil {
		fail(err)
	}
	fmt.Printf("prepared %s (agent %s; the Windows base VHDX must already have it installed as service paca-agent)\n", name, guestAgent)
}

func parseShare(value string, index int) (run.Share, error) {
	if value == "" {
		return run.Share{}, errors.New("share value is empty")
	}
	readOnly := false
	if strings.HasSuffix(strings.ToLower(value), ":ro") {
		readOnly = true
		value = value[:len(value)-3]
	}
	if len(value) < 3 || !isWindowsDriveLetter(value[0]) || value[1] != ':' || (value[2] != '\\' && value[2] != '/') {
		return run.Share{}, fmt.Errorf("share host path must be an absolute Windows path such as C:\\dir: %s", value)
	}
	host := value
	rest := ""
	if colon := strings.IndexByte(value[2:], ':'); colon >= 0 {
		host = value[:2+colon]
		rest = value[2+colon+1:]
	}
	host = filepath.Clean(host)
	info, err := os.Stat(host)
	if err != nil || !info.IsDir() {
		return run.Share{}, fmt.Errorf("share path is not a directory: %s", host)
	}
	fields := make([]string, 0, 3)
	for rest != "" {
		colon := strings.IndexByte(rest, ':')
		if colon < 0 {
			fields = append(fields, rest)
			break
		}
		field, remaining := rest[:colon], rest[colon+1:]
		if len(field) == 1 && isWindowsDriveLetter(field[0]) && len(remaining) > 0 && (remaining[0] == '\\' || remaining[0] == '/') {
			next := strings.IndexByte(remaining, ':')
			if next < 0 {
				fields = append(fields, field+":"+remaining)
				rest = ""
			} else {
				fields = append(fields, field+":"+remaining[:next])
				rest = remaining[next+1:]
			}
			continue
		}
		fields = append(fields, field)
		rest = remaining
	}
	tag := ""
	guestPath := ""
	for _, field := range fields {
		if field == "" {
			continue
		}
		if looksLikeWindowsAbsolute(field) || strings.HasPrefix(field, "/") {
			if guestPath != "" {
				return run.Share{}, fmt.Errorf("share has more than one guest path: %s", value)
			}
			guestPath = field
			continue
		}
		if tag != "" {
			return run.Share{}, fmt.Errorf("share has more than one tag: %s", value)
		}
		tag = field
	}
	if tag == "" {
		tag = defaultWindowsShareTag(filepath.Base(host))
	}
	if !validWindowsShareTag(tag) {
		return run.Share{}, fmt.Errorf("share tag %q must contain only letters, digits, '.', '_' or '-'", tag)
	}
	if guestPath == "" {
		if index == 0 {
			guestPath = "C:\\workspace"
		} else {
			guestPath = "C:\\paca\\" + tag
		}
	}
	mount := guestPath
	if !strings.HasPrefix(guestPath, "/") {
		mount, err = cleanWindowsGuestPath(guestPath)
		if err != nil {
			return run.Share{}, fmt.Errorf("share %s: %w", tag, err)
		}
	}
	return run.Share{HostPath: host, Tag: tag, MountPoint: mount, ReadOnly: readOnly}, nil
}

func isWindowsDriveLetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func looksLikeWindowsAbsolute(value string) bool {
	return len(value) >= 3 && isWindowsDriveLetter(value[0]) && value[1] == ':' && (value[2] == '\\' || value[2] == '/')
}

func defaultWindowsShareTag(value string) string {
	var b strings.Builder
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-.")
	if out == "" {
		return "share"
	}
	return out
}

func validWindowsShareTag(value string) bool {
	if value == "" || value == "." || value == ".." || len(value) > 64 {
		return false
	}
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
		default:
			return false
		}
	}
	return true
}

func cleanWindowsGuestPath(value string) (string, error) {
	if !looksLikeWindowsAbsolute(value) {
		return "", fmt.Errorf("guest mount path must be an absolute drive path such as C:\\workspace: %s", value)
	}
	cleaned := filepath.Clean(value)
	if len(cleaned) <= 3 {
		return "", fmt.Errorf("guest mount path must not be a drive root: %s", value)
	}
	return strings.ToUpper(cleaned[:1]) + cleaned[1:], nil
}

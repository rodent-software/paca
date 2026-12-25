//go:build linux || darwin || windows

package build

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rodent.software/paca/artifact"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/pacafile"
)

func baseCachePlan(digest string) pacafile.Plan {
	return pacafile.Plan{
		Platform:      pacafile.Platform{OS: "windows", Arch: "amd64", Boot: "disk"},
		ScratchDigest: artifact.FromBytes([]byte(digest)),
	}
}

func TestBootstrapBaseKey(t *testing.T) {
	first := bootstrapBaseKey("windows", baseCachePlan("media-a"))
	if first != bootstrapBaseKey("windows", baseCachePlan("media-a")) {
		t.Fatal("bootstrapBaseKey is not deterministic")
	}
	if first == bootstrapBaseKey("macos", baseCachePlan("media-a")) {
		t.Fatal("bootstrapBaseKey ignored the kind")
	}
	if first == bootstrapBaseKey("windows", baseCachePlan("media-b")) {
		t.Fatal("bootstrapBaseKey ignored the bootstrap digest")
	}
	if first == bootstrapBaseKey("windows", baseCachePlan("media-a"), "agent-a") {
		t.Fatal("bootstrapBaseKey ignored extra inputs")
	}
	if first == bootstrapBaseKey("windows", baseCachePlan("media-a"), "agent-b") {
		t.Fatal("bootstrapBaseKey ignored the agent digest")
	}
	if len(first) != 64 || strings.Trim(first, "0123456789abcdef") != "" {
		t.Fatalf("bootstrapBaseKey = %q, want 64 hex characters", first)
	}
}

func TestMacOSInstalledBaseDir(t *testing.T) {
	homeDir := t.TempDir()
	first := macOSInstalledBaseDir(homeDir, baseCachePlan("media-a"))
	if first != macOSInstalledBaseDir(homeDir, baseCachePlan("media-a")) {
		t.Fatal("macOSInstalledBaseDir is not deterministic")
	}
	if !strings.HasPrefix(first, filepath.Join(homeDir, "cache", "base", "macos")+string(filepath.Separator)) {
		t.Fatalf("macOSInstalledBaseDir = %q, want under cache/base/macos", first)
	}
	if first == macOSInstalledBaseDir(homeDir, baseCachePlan("media-b")) {
		t.Fatal("macOSInstalledBaseDir ignored the bootstrap digest")
	}
}

func TestMacOSPreparedBaseDir(t *testing.T) {
	homeDir := t.TempDir()
	plan := baseCachePlan("media-a")
	first := macOSPreparedBaseDir(homeDir, plan, []byte("agent-a"), "admin")
	if first != macOSPreparedBaseDir(homeDir, plan, []byte("agent-a"), "admin") {
		t.Fatal("macOSPreparedBaseDir is not deterministic")
	}
	if !strings.HasPrefix(first, filepath.Join(homeDir, "cache", "base", "macos")+string(filepath.Separator)) {
		t.Fatalf("macOSPreparedBaseDir = %q, want under cache/base/macos", first)
	}
	if first == macOSInstalledBaseDir(homeDir, plan) {
		t.Fatal("macOSPreparedBaseDir collided with the installed base")
	}
	if first == macOSPreparedBaseDir(homeDir, plan, []byte("agent-b"), "admin") {
		t.Fatal("macOSPreparedBaseDir ignored the agent")
	}
	if first == macOSPreparedBaseDir(homeDir, plan, []byte("agent-a"), "other") {
		t.Fatal("macOSPreparedBaseDir ignored the guest password")
	}
	if first == macOSPreparedBaseDir(homeDir, baseCachePlan("media-b"), []byte("agent-a"), "admin") {
		t.Fatal("macOSPreparedBaseDir ignored the bootstrap digest")
	}
}

func TestWindowsScratchBaseName(t *testing.T) {
	plan := baseCachePlan("media-a")
	first := windowsScratchBaseName(plan, []byte("agent-a"))
	if first != windowsScratchBaseName(plan, []byte("agent-a")) {
		t.Fatal("windowsScratchBaseName is not deterministic")
	}
	if !strings.HasPrefix(first, ".paca-base-windows-") {
		t.Fatalf("windowsScratchBaseName = %q, want hidden base prefix", first)
	}
	if first == windowsScratchBaseName(plan, []byte("agent-b")) {
		t.Fatal("windowsScratchBaseName ignored the agent")
	}
	if first == windowsScratchBaseName(baseCachePlan("media-b"), []byte("agent-a")) {
		t.Fatal("windowsScratchBaseName ignored the bootstrap digest")
	}
}

func writeImageFiles(t *testing.T, dir string, config image.Config, agent *image.AgentMarker, files map[string][]byte) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	configData, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), configData, 0o644); err != nil {
		t.Fatal(err)
	}
	if agent != nil {
		agentData, err := json.Marshal(agent)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "agent.json"), agentData, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestValidCachedMacOSInstall(t *testing.T) {
	config := image.Config{
		Version:       1,
		OS:            "darwin",
		Arch:          "arm64",
		Boot:          "disk",
		DiskFormat:    "raw",
		HardwareModel: "hardware",
		ECID:          "ecid",
	}
	dir := t.TempDir()
	writeImageFiles(t, dir, config, nil, map[string][]byte{
		"disk.img":  []byte("installed disk"),
		"nvram.bin": []byte("nvram"),
	})
	if !validCachedMacOSInstall(dir) {
		t.Fatal("valid macOS install was rejected")
	}
	if validCachedMacOSInstall(filepath.Join(dir, "missing")) {
		t.Fatal("missing macOS install was accepted")
	}

	noNVRAM := t.TempDir()
	writeImageFiles(t, noNVRAM, config, nil, map[string][]byte{"disk.img": []byte("installed disk")})
	if validCachedMacOSInstall(noNVRAM) {
		t.Fatal("macOS install without NVRAM was accepted")
	}

	prepared := t.TempDir()
	writeImageFiles(t, prepared, config, &image.AgentMarker{GuestOS: "darwin"}, map[string][]byte{
		"disk.img":  []byte("installed disk"),
		"nvram.bin": []byte("nvram"),
	})
	if validCachedMacOSInstall(prepared) {
		t.Fatal("prepared macOS image was accepted as an installed base")
	}

	noIdentity := config
	noIdentity.ECID = ""
	bad := t.TempDir()
	writeImageFiles(t, bad, noIdentity, nil, map[string][]byte{
		"disk.img":  []byte("installed disk"),
		"nvram.bin": []byte("nvram"),
	})
	if validCachedMacOSInstall(bad) {
		t.Fatal("macOS install without ECID was accepted")
	}
}

func TestValidCachedMacOSPreparedBase(t *testing.T) {
	config := image.Config{
		Version:       1,
		OS:            "darwin",
		Arch:          "arm64",
		Boot:          "disk",
		DiskFormat:    "raw",
		HardwareModel: "hardware",
		ECID:          "ecid",
	}
	agent := &image.AgentMarker{
		ProtocolVersion: 1,
		Port:            17360,
		User:            "root",
		AgentPath:       "/usr/local/bin/paca-agent",
		GuestOS:         "darwin",
	}
	dir := t.TempDir()
	writeImageFiles(t, dir, config, agent, map[string][]byte{
		"disk.img":  []byte("prepared disk"),
		"nvram.bin": []byte("nvram"),
	})
	if !validCachedMacOSPreparedBase(dir) {
		t.Fatal("valid prepared macOS base was rejected")
	}
	if validCachedMacOSPreparedBase(filepath.Join(dir, "missing")) {
		t.Fatal("missing prepared macOS base was accepted")
	}

	installed := t.TempDir()
	writeImageFiles(t, installed, config, nil, map[string][]byte{
		"disk.img":  []byte("installed disk"),
		"nvram.bin": []byte("nvram"),
	})
	if validCachedMacOSPreparedBase(installed) {
		t.Fatal("prepared base without agent marker was accepted")
	}

	noDisk := t.TempDir()
	writeImageFiles(t, noDisk, config, agent, map[string][]byte{"nvram.bin": []byte("nvram")})
	if validCachedMacOSPreparedBase(noDisk) {
		t.Fatal("prepared base without disk was accepted")
	}

	wrongOS := *agent
	wrongOS.GuestOS = "linux"
	bad := t.TempDir()
	writeImageFiles(t, bad, config, &wrongOS, map[string][]byte{
		"disk.img":  []byte("prepared disk"),
		"nvram.bin": []byte("nvram"),
	})
	if validCachedMacOSPreparedBase(bad) {
		t.Fatal("prepared base with non-Darwin agent marker was accepted")
	}
}

func TestValidCachedWindowsBase(t *testing.T) {
	config := image.Config{
		Version:    1,
		OS:         "windows",
		Arch:       "amd64",
		Boot:       "disk",
		DiskFormat: "vhdx",
	}
	agent := &image.AgentMarker{
		ProtocolVersion: 1,
		Port:            17360,
		AgentPath:       `C:\Program Files\Paca\paca-agent.exe`,
		GuestOS:         "windows",
	}
	dir := t.TempDir()
	writeImageFiles(t, dir, config, agent, map[string][]byte{"disk.vhdx": []byte("installed disk")})
	if !validCachedWindowsBase(dir) {
		t.Fatal("valid Windows base was rejected")
	}
	if validCachedWindowsBase(filepath.Join(dir, "missing")) {
		t.Fatal("missing Windows base was accepted")
	}

	noAgent := t.TempDir()
	writeImageFiles(t, noAgent, config, nil, map[string][]byte{"disk.vhdx": []byte("installed disk")})
	if validCachedWindowsBase(noAgent) {
		t.Fatal("Windows base without agent marker was accepted")
	}

	noDisk := t.TempDir()
	writeImageFiles(t, noDisk, config, agent, nil)
	if validCachedWindowsBase(noDisk) {
		t.Fatal("Windows base without disk was accepted")
	}

	linux := config
	linux.OS = "linux"
	bad := t.TempDir()
	writeImageFiles(t, bad, linux, agent, map[string][]byte{"disk.vhdx": []byte("installed disk")})
	if validCachedWindowsBase(bad) {
		t.Fatal("Linux image was accepted as a Windows base")
	}
}

// Command windows-package builds the deterministic Windows release zip.
//
// It is invoked by scripts/build-release.sh with the version-stamped host
// binary, the Windows guest agent, and the packaging directory. Every entry
// has a fixed timestamp and mode, and entries are written in sorted order, so
// the same inputs produce identical bytes.
package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

type archiveEntry struct {
	name    string
	content []byte
	mode    os.FileMode
}

var fixedModTime = time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)

func main() {
	var (
		version   string
		pacaPath  string
		agentPath string
		packaging string
		outPath   string
	)
	flag.StringVar(&version, "version", "", "release version without the leading v")
	flag.StringVar(&pacaPath, "paca", "", "path to the version-stamped Windows paca.exe")
	flag.StringVar(&agentPath, "agent", "", "path to the Windows paca-agent.exe")
	flag.StringVar(&packaging, "packaging", "packaging", "directory containing the PowerShell scripts")
	flag.StringVar(&outPath, "out", "", "output zip path")
	flag.Parse()
	if version == "" || pacaPath == "" || agentPath == "" || outPath == "" {
		fmt.Fprintln(os.Stderr, "usage: windows-package -version <v> -paca <exe> -agent <exe> -out <zip> [-packaging dir]")
		os.Exit(2)
	}
	data, err := buildArchive(version, pacaPath, agentPath, packaging)
	if err != nil {
		fmt.Fprintln(os.Stderr, "windows-package:", err)
		os.Exit(1)
	}
	if err := writeFileAtomic(outPath, data, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "windows-package:", err)
		os.Exit(1)
	}
	sum := sha256.Sum256(data)
	fmt.Printf("built %s (%d bytes, sha256 %x)\n", outPath, len(data), sum)
}

func buildArchive(version, pacaPath, agentPath, packagingDir string) ([]byte, error) {
	if version == "" {
		return nil, errors.New("version is required")
	}
	read := func(path string, mode os.FileMode) (archiveEntry, error) {
		data, err := os.ReadFile(path)
		if err != nil {
			return archiveEntry{}, err
		}
		return archiveEntry{name: filepath.Base(path), content: data, mode: mode}, nil
	}

	paca, err := read(pacaPath, 0o755)
	if err != nil {
		return nil, fmt.Errorf("read paca binary: %w", err)
	}
	paca.name = "paca.exe"
	agent, err := read(agentPath, 0o755)
	if err != nil {
		return nil, fmt.Errorf("read agent binary: %w", err)
	}
	agent.name = "paca-agent.exe"

	entries := []archiveEntry{paca, agent}
	for _, name := range []string{"install-agent.ps1", "uninstall-agent.ps1", "LICENSE", "NOTICE"} {
		var path string
		switch name {
		case "LICENSE", "NOTICE":
			path = name
		default:
			path = filepath.Join(packagingDir, name)
		}
		entry, err := read(path, 0o644)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", name, err)
		}
		entry.name = name
		entries = append(entries, entry)
	}
	entries = append(entries, archiveEntry{
		name:    "README.txt",
		content: []byte(readme(version)),
		mode:    0o644,
	})
	sort.Slice(entries, func(i, j int) bool { return entries[i].name < entries[j].name })

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, entry := range entries {
		header := &zip.FileHeader{
			Name:     entry.name,
			Method:   zip.Deflate,
			Modified: fixedModTime,
		}
		header.SetMode(entry.mode)
		w, err := zw.CreateHeader(header)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(entry.content); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func readme(version string) string {
	return fmt.Sprintf(`Paca for Windows %s

Extract this package anywhere, or install it with the release install.ps1.
Run "paca.exe version" to check the version; no Go toolchain is needed.

Contents:
  paca.exe             host CLI for Windows 11 with Hyper-V
  paca-agent.exe       guest agent for prepared Windows 11 VHDX images
  install-agent.ps1    install/upgrade the paca-agent service inside a guest (elevated)
  uninstall-agent.ps1  remove the paca-agent service and its files (elevated)
  LICENSE, NOTICE      notices

To prepare a Windows base VHDX, copy paca-agent.exe and install-agent.ps1 into
an elevated guest PowerShell, run install-agent.ps1 (the default service path is
C:\Program Files\Paca\paca-agent.exe), then shut the guest down and run:

  paca.exe image import <name> --os windows --arch amd64 --disk base.vhdx
  paca.exe image prepare <name>

See docs/windows.md and docs/install.md for the full workflow.
`, version)
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".paca-windows-package-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

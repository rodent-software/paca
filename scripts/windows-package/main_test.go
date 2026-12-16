package main

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFixture(t *testing.T) (paca, agent, packaging string) {
	t.Helper()
	dir := t.TempDir()
	paca = filepath.Join(dir, "paca.exe")
	agent = filepath.Join(dir, "paca-agent-windows-amd64.exe")
	if err := os.WriteFile(paca, []byte("MZ paca"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(agent, []byte("MZ agent"), 0o755); err != nil {
		t.Fatal(err)
	}
	packaging = filepath.Join(dir, "packaging")
	if err := os.MkdirAll(packaging, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"install-agent.ps1":   "# install\r\n",
		"uninstall-agent.ps1": "# uninstall\r\n",
	} {
		if err := os.WriteFile(filepath.Join(packaging, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range map[string]string{"LICENSE": "Apache-2.0\n", "NOTICE": "Rodent Software\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(dir)
	return paca, agent, packaging
}

func TestBuildArchiveDeterministic(t *testing.T) {
	paca, agent, packaging := writeFixture(t)
	first, err := buildArchive("0.1.0-rc1", paca, agent, packaging)
	if err != nil {
		t.Fatal(err)
	}
	second, err := buildArchive("0.1.0-rc1", paca, agent, packaging)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, second) {
		t.Fatal("two builds with the same inputs differ")
	}

	zr, err := zip.NewReader(bytes.NewReader(first), int64(len(first)))
	if err != nil {
		t.Fatal(err)
	}
	wantNames := []string{
		"LICENSE",
		"NOTICE",
		"README.txt",
		"install-agent.ps1",
		"paca-agent.exe",
		"paca.exe",
		"uninstall-agent.ps1",
	}
	if len(zr.File) != len(wantNames) {
		t.Fatalf("archive has %d entries, want %d", len(zr.File), len(wantNames))
	}
	for i, want := range wantNames {
		file := zr.File[i]
		if file.Name != want {
			t.Errorf("entry %d = %q, want %q", i, file.Name, want)
		}
		if !file.Modified.Equal(fixedModTime) {
			t.Errorf("%s modified = %v, want %v", file.Name, file.Modified, fixedModTime)
		}
		if file.Name == "paca.exe" || file.Name == "paca-agent.exe" {
			if file.Mode().Perm()&0o111 == 0 {
				t.Errorf("%s is not executable: %v", file.Name, file.Mode())
			}
		}
	}
	readmeFile, err := zr.Open("README.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer readmeFile.Close()
	var readmeBytes bytes.Buffer
	if _, err := readmeBytes.ReadFrom(readmeFile); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(readmeBytes.String(), "Paca for Windows 0.1.0-rc1") {
		t.Fatalf("README does not carry the version:\n%s", readmeBytes.String())
	}
}

func TestBuildArchiveRequiresInputs(t *testing.T) {
	paca, agent, packaging := writeFixture(t)
	if _, err := buildArchive("", paca, agent, packaging); err == nil {
		t.Fatal("empty version was accepted")
	}
	if _, err := buildArchive("0.1.0", filepath.Join(t.TempDir(), "missing.exe"), agent, packaging); err == nil {
		t.Fatal("missing paca binary was accepted")
	}
	if _, err := buildArchive("0.1.0", paca, agent, filepath.Join(t.TempDir(), "missing-packaging")); err == nil {
		t.Fatal("missing packaging directory was accepted")
	}
}

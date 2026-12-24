package main

import (
	"strings"
	"testing"

	baseimages "rodent.software/paca/images"
	"rodent.software/paca/pacafile"
)

func TestDefaultInitCatalog(t *testing.T) {
	entry, err := defaultInitCatalog("linux", "amd64")
	if err != nil || entry.Name != "ubuntu-24.04.5-amd64" {
		t.Fatalf("linux/amd64 default = %+v, %v", entry, err)
	}
	entry, err = defaultInitCatalog("darwin", "amd64")
	if err != nil || entry.Name != "ubuntu-24.04.5-amd64" {
		t.Fatalf("darwin/amd64 default = %+v, %v", entry, err)
	}
	entry, err = defaultInitCatalog("darwin", "arm64")
	if err != nil || entry.Name != "macos-27.3.1-arm64" {
		t.Fatalf("darwin/arm64 default = %+v, %v", entry, err)
	}
	entry, err = defaultInitCatalog("windows", "amd64")
	if err != nil || entry.Name != "windows-11-enterprise-eval-amd64" {
		t.Fatalf("windows/amd64 default = %+v, %v", entry, err)
	}
	if _, err := defaultInitCatalog("plan9", "mips"); err == nil {
		t.Fatal("unsupported host got a default catalog")
	}
}

func TestScratchInitTemplateParses(t *testing.T) {
	entry := baseimages.CatalogEntry{
		Name: "macos-27.3.1-arm64", OS: "macos", Arch: "arm64", Kind: "macos",
		DiskSize: "64GiB", Run: "sw_vers",
	}
	text := scratchInitTemplate("Pacafile", "demo", entry)
	if !strings.Contains(text, "bootstrap: macos-27.3.1-arm64\n") {
		t.Fatalf("template does not use the catalog shorthand:\n%s", text)
	}
	if strings.Contains(text, "\nfrom:") {
		t.Fatalf("template should omit redundant from:\n%s", text)
	}
	file, err := pacafile.Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if !file.IsScratch() || file.Name != "demo" || file.Bootstrap == nil || file.Bootstrap.MacOS == nil {
		t.Fatalf("parsed scratch template = %+v", file)
	}
	if file.Bootstrap.MacOS.RestoreImage.Catalog != entry.Name {
		t.Fatalf("restore image = %+v", file.Bootstrap.MacOS.RestoreImage)
	}
	if file.Platform == nil || file.Platform.OS != "macos" || file.Platform.Arch != "arm64" {
		t.Fatalf("inferred platform = %+v", file.Platform)
	}
	if _, err := pacafile.Resolve(file, "darwin", "arm64"); err != nil {
		t.Fatal(err)
	}
	entry = baseimages.CatalogEntry{
		Name: "windows-11-enterprise-eval-amd64", OS: "windows", Arch: "amd64", Kind: "windows",
		DiskSize: "64GiB", ImageIndex: 1, Shell: "powershell.exe -NoProfile -Command", Run: "ver",
	}
	if _, err := pacafile.Parse([]byte(scratchInitTemplate("Pacafile", "demo", entry))); err != nil {
		t.Fatal(err)
	}
}

func TestDefaultInitName(t *testing.T) {
	if got := defaultInitName("/tmp/my-app/Pacafile"); got != "my-app" {
		t.Fatalf("defaultInitName dir = %q", got)
	}
	if got := defaultInitName("/tmp/My Build.yaml"); got != "my-build" {
		t.Fatalf("defaultInitName file = %q", got)
	}
}

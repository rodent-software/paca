package main

import (
	"strings"
	"testing"

	"rodent.software/paca/internal/image"
	"rodent.software/paca/pacafile"
)

func TestChooseInitBase(t *testing.T) {
	if _, err := chooseInitBase(nil); err == nil || !strings.Contains(err.Error(), "--from") {
		t.Fatalf("no images error = %v", err)
	}
	one := image.Image{Name: "alpine", Config: image.Config{OS: "linux", Arch: "amd64"}}
	chosen, err := chooseInitBase([]image.Image{one})
	if err != nil || chosen.Name != "alpine" {
		t.Fatalf("single choice = %+v, %v", chosen, err)
	}
	quick := image.Image{Name: "paca-quickstart", Config: image.Config{OS: "linux", Arch: "amd64"}}
	chosen, err = chooseInitBase([]image.Image{one, quick})
	if err != nil || chosen.Name != "paca-quickstart" {
		t.Fatalf("quickstart preference = %+v, %v", chosen, err)
	}
	_, err = chooseInitBase([]image.Image{one, {Name: "debian"}})
	if err == nil || !strings.Contains(err.Error(), "paca://local/alpine:latest") || !strings.Contains(err.Error(), "paca://local/debian:latest") {
		t.Fatalf("ambiguous choices error = %v", err)
	}
}

func TestInitTemplateParsesAndRuns(t *testing.T) {
	text := initTemplate("Pacafile", "demo", "paca://local/base:latest", initPlatform(image.Image{Config: image.Config{OS: "darwin", Arch: "arm64"}}))
	if !strings.Contains(text, "platform:\n  os: macos\n  arch: arm64\n") {
		t.Fatalf("template = %s", text)
	}
	file, err := pacafile.Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if file.Name != "demo" || file.From != "paca://local/base:latest" {
		t.Fatalf("parsed template = %+v", file)
	}
	if _, err := pacafile.Resolve(file, "darwin", "arm64"); err != nil {
		t.Fatal(err)
	}
}

package image

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"rodent.software/paca/internal/run"
)

func TestPruneOnlyMaterializedUnreferencedImages(t *testing.T) {
	home := t.TempDir()
	old := time.Now().Add(-48 * time.Hour)
	base := writeSourceImage(t, home, "tahoe-base", false, old)
	pulled := writeSourceImage(t, home, "vole-old", true, old)
	kept := writeSourceImage(t, home, "vole-kept", true, old)

	runs := filepath.Join(home, "runs")
	if err := os.MkdirAll(runs, 0o755); err != nil {
		t.Fatal(err)
	}
	runDir := filepath.Join(runs, "job")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	state := run.NewState("job", "vole-kept", kept, runDir, 1024)
	if err := state.Save(); err != nil {
		t.Fatal(err)
	}

	result, err := Prune(context.Background(), home, PruneOptions{Images: true, Age: 24 * time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Images) != 1 || result.Images[0] != "vole-old" {
		t.Fatalf("removed images = %v", result.Images)
	}
	for _, dir := range []string{base, kept} {
		if _, err := os.Stat(dir); err != nil {
			t.Fatalf("kept image %s: %v", dir, err)
		}
	}
	if _, err := os.Stat(pulled); !os.IsNotExist(err) {
		t.Fatalf("pruned image still exists: %v", err)
	}
}

func TestPrunePreservesImportedLocalBase(t *testing.T) {
	home := t.TempDir()
	source := t.TempDir()
	disk := filepath.Join(source, "disk.img")
	nvram := filepath.Join(source, "nvram.bin")
	write(t, disk, "disk")
	write(t, nvram, "nvram")
	img, err := Import(home, ImportOptions{
		Name:  "tahoe-base",
		OS:    "darwin",
		Arch:  "arm64",
		Disk:  disk,
		NVRAM: nvram,
	})
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(img.Dir, "agent.json"), `{"protocolVersion":1,"port":8080,"guestOS":"darwin"}`)
	old := time.Now().Add(-48 * time.Hour).UTC().Format(time.RFC3339)
	sourceData := `{"name":"tahoe-base","reference":"import","assembledAt":"` + old + `"}`
	write(t, filepath.Join(img.Dir, "source.json"), sourceData)
	if err := os.Chtimes(img.Dir, time.Now().Add(-48*time.Hour), time.Now().Add(-48*time.Hour)); err != nil {
		t.Fatal(err)
	}

	result, err := Prune(context.Background(), home, PruneOptions{Images: true, Age: 24 * time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Images) != 0 {
		t.Fatalf("removed imported local base: %v", result.Images)
	}
	loaded, err := Load(img.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Source == nil || loaded.Source.Reference != ImportReference {
		t.Fatalf("import source = %+v", loaded.Source)
	}
}

func TestPruneDryRunKeepsImages(t *testing.T) {
	home := t.TempDir()
	old := time.Now().Add(-48 * time.Hour)
	dir := writeSourceImage(t, home, "vole-old", true, old)
	result, err := Prune(context.Background(), home, PruneOptions{Images: true, Age: time.Hour, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if result.ImageBytes == 0 {
		t.Fatal("dry run reported no image bytes")
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("dry run removed the image: %v", err)
	}
}

func writeSourceImage(t *testing.T, home, name string, materialized bool, modTime time.Time) string {
	t.Helper()
	dir := filepath.Join(home, "vms", name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "config.json"), `{"os":"darwin","arch":"arm64","cpuCount":2,"memorySize":4294967296,"macAddress":"02:00:00:00:00:01"}`)
	write(t, filepath.Join(dir, "disk.img"), "disk")
	if materialized {
		write(t, filepath.Join(dir, "source.json"), `{"name":"`+name+`","reference":"`+name+`","definition":"`+name+`","digest":"sha256:abc","assembledAt":"`+modTime.UTC().Format(time.RFC3339)+`","builtAt":"`+modTime.UTC().Format(time.RFC3339)+`"}`)
	}
	if err := os.Chtimes(dir, modTime, modTime); err != nil {
		t.Fatal(err)
	}
	return dir
}

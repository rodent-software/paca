package image

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rodent.software/paca/artifact"
)

func TestSaveAndMaterializeRootfs(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "source")
	if err := os.MkdirAll(filepath.Join(dir, "rootfs", "etc"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "config.json"), `{"version":1,"os":"linux","arch":"amd64","boot":"rootfs","diskFormat":"rootfs","cpuCount":2,"memorySize":536870912,"macAddress":"02:00:00:00:00:01"}`)
	write(t, filepath.Join(dir, "rootfs", "etc", "os-release"), "Paca")
	img, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	store, err := artifact.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ref, _ := artifact.ParseReference("paca://example/test:latest")
	digest, err := Save(ctx, img, ref, store, nil)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := store.Resolve(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.Digest != digest {
		t.Fatalf("resolved = %s, want %s", resolved.Digest, digest)
	}
	out := filepath.Join(t.TempDir(), "out")
	if _, err := Materialize(ctx, resolved, "out", out, false, store, nil); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(out, "rootfs", "etc", "os-release"))
	if err != nil || string(data) != "Paca" {
		t.Fatalf("rootfs = %q, %v", data, err)
	}
}

func TestSaveAndMaterializeDisk(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "source")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "config.json"), `{"version":1,"os":"macos","arch":"arm64","boot":"disk","diskFormat":"raw","cpuCount":2,"memorySize":4294967296,"macAddress":"02:00:00:00:00:01"}`)
	write(t, filepath.Join(dir, "disk.img"), "disk")
	write(t, filepath.Join(dir, "nvram.bin"), "nvram")
	write(t, filepath.Join(dir, "agent.json"), `{"protocolVersion":1,"port":1024,"guestOS":"darwin"}`)
	img, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	store, err := artifact.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ref, _ := artifact.ParseReference("paca://example/mac:latest")
	if _, err := Save(ctx, img, ref, store, nil); err != nil {
		t.Fatal(err)
	}
	resolved, err := store.Resolve(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "out")
	if _, err := Materialize(ctx, resolved, "out", out, false, store, nil); err != nil {
		t.Fatal(err)
	}
	disk, err := os.ReadFile(filepath.Join(out, "disk.img"))
	if err != nil || string(disk) != "disk" {
		t.Fatalf("disk = %q, %v", disk, err)
	}
	nvram, err := os.ReadFile(filepath.Join(out, "nvram.bin"))
	if err != nil || string(nvram) != "nvram" {
		t.Fatalf("nvram = %q, %v", nvram, err)
	}
	agent, err := os.ReadFile(filepath.Join(out, "agent.json"))
	if err != nil || string(agent) != `{"protocolVersion":1,"port":1024,"guestOS":"darwin"}` {
		t.Fatalf("agent = %q, %v", agent, err)
	}
}

func TestSaveRootfsIgnoresMtime(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "source")
	if err := os.MkdirAll(filepath.Join(dir, "rootfs", "etc"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "config.json"), `{"version":1,"os":"linux","arch":"amd64","boot":"rootfs","diskFormat":"rootfs","cpuCount":2,"memorySize":536870912,"macAddress":"02:00:00:00:00:01"}`)
	write(t, filepath.Join(dir, "rootfs", "etc", "os-release"), "Paca")
	img, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	store, err := artifact.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ref, _ := artifact.ParseReference("paca://example/test:latest")
	first, err := Save(ctx, img, ref, store, nil)
	if err != nil {
		t.Fatal(err)
	}
	setTreeMtime(t, filepath.Join(dir, "rootfs"), time.Unix(1_600_000_000, 0))
	second, err := Save(ctx, img, ref, store, nil)
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatalf("rootfs mtimes changed the artifact: first %s, second %s", first, second)
	}
}

func setTreeMtime(t *testing.T, root string, when time.Time) {
	t.Helper()
	if err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		return os.Chtimes(path, when, when)
	}); err != nil {
		t.Fatal(err)
	}
}

func TestSaveWithAgentOverride(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "source")
	if err := os.MkdirAll(filepath.Join(dir, "rootfs"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "config.json"), `{"version":1,"os":"linux","arch":"amd64","boot":"rootfs","diskFormat":"rootfs"}`)
	write(t, filepath.Join(dir, "agent.json"), `{"protocolVersion":1,"port":1024,"user":"root","installedAt":"2026-12-07T00:00:00Z","guestOS":"linux"}`)
	write(t, filepath.Join(dir, "rootfs", "hello"), "hello")
	img, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	store, err := artifact.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ref, _ := artifact.ParseReference("paca://example/agent:latest")
	marker := *img.Agent
	marker.InstalledAt = ""
	digest, err := SaveWithOptions(ctx, img, ref, store, SaveOptions{Agent: &marker})
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := store.GetManifest(ctx, digest)
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "out")
	if _, err := Materialize(ctx, manifest, "out", out, false, store, nil); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(out, "agent.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "2026-12-07T00:00:00Z") {
		t.Fatalf("agent timestamp was not overridden: %s", data)
	}
}

func TestSaveWithReferenceOverride(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "source")
	if err := os.MkdirAll(filepath.Join(dir, "rootfs"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "config.json"), `{"version":1,"os":"linux","arch":"amd64","boot":"rootfs","diskFormat":"rootfs"}`)
	write(t, filepath.Join(dir, "rootfs", "hello"), "hello")
	img, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	store, err := artifact.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	storeRef, _ := artifact.ParseReference("paca://images/hello:latest")
	manifestRef, _ := artifact.ParseReference("paca://forge.example.com/paca/acme/images/hello:latest")
	digest, err := SaveWithOptions(ctx, img, storeRef, store, SaveOptions{Reference: &manifestRef})
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := store.GetManifest(ctx, digest)
	if err != nil {
		t.Fatal(err)
	}
	if got := manifest.Annotations["org.paca.reference"]; got != manifestRef.String() {
		t.Fatalf("reference annotation = %q, want %q", got, manifestRef.String())
	}
}

func TestSaveAndMaterializeDefaultPolicy(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "source")
	if err := os.MkdirAll(filepath.Join(dir, "rootfs", "etc"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "config.json"), `{"version":1,"os":"linux","arch":"amd64","boot":"rootfs","diskFormat":"rootfs","cpuCount":2,"memorySize":536870912,"macAddress":"02:00:00:00:00:01"}`)
	write(t, filepath.Join(dir, "rootfs", "etc", "os-release"), "Paca")
	policy := "version: 1\ndefault: deny\nrules: []\n"
	write(t, filepath.Join(dir, "policy.yaml"), policy)
	img, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if string(img.Policy) != policy || img.PolicyDigest() != artifact.FromBytes([]byte(policy)).String() {
		t.Fatalf("loaded policy = %q/%s", img.Policy, img.PolicyDigest())
	}
	store, err := artifact.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ref, _ := artifact.ParseReference("paca://example/policy:latest")
	digest, err := Save(ctx, img, ref, store, nil)
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := store.GetManifest(ctx, digest)
	if err != nil {
		t.Fatal(err)
	}
	policyDigest := artifact.FromBytes([]byte(policy))
	if manifest.Annotations[artifact.AnnotationPolicy] != policyDigest.String() {
		t.Fatalf("policy annotation = %q, want %s", manifest.Annotations[artifact.AnnotationPolicy], policyDigest)
	}
	found := false
	for _, blob := range manifest.Blobs {
		if blob.MediaType == artifact.MediaTypePolicy {
			found = blob.Digest == policyDigest
		}
	}
	if !found {
		t.Fatalf("manifest has no policy blob: %+v", manifest.Blobs)
	}
	out := filepath.Join(t.TempDir(), "out")
	if _, err := Materialize(ctx, manifest, "out", out, false, store, nil); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(out, "policy.yaml"))
	if err != nil || string(got) != policy {
		t.Fatalf("materialized policy = %q, %v", got, err)
	}
	reloaded, err := Load(out)
	if err != nil || string(reloaded.Policy) != policy {
		t.Fatalf("reloaded policy = %q, %v", reloaded.Policy, err)
	}
	if got := reloaded.Summary().PolicyDigest; got != policyDigest.String() {
		t.Fatalf("summary policy digest = %q, want %s", got, policyDigest)
	}
}

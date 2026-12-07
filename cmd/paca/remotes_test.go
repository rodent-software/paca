package main

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"rodent.software/paca/artifact"
	"rodent.software/paca/internal/image"
)

func TestRemoteSpecsFromFile(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "remotes.json")
	if err := os.WriteFile(path, []byte(`{"remotes":{"forge.example.com/paca/base":"ssh://git@forge.example.com/paca/base.git","forge.example.com/paca/acme":"ssh://git@forge.example.com/paca/acme.git"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(remoteURLEnv, "")
	specs, err := remoteSpecs(home, "", "")
	if err != nil {
		t.Fatal(err)
	}
	sort.Slice(specs, func(i, j int) bool { return specs[i].Prefix < specs[j].Prefix })
	if len(specs) != 2 || specs[0].Prefix != "forge.example.com/paca/acme" || specs[1].Prefix != "forge.example.com/paca/base" {
		t.Fatalf("specs = %+v", specs)
	}
}

func TestRemoteSpecsExplicitAndEnv(t *testing.T) {
	home := t.TempDir()
	t.Setenv(remoteURLEnv, "")
	specs, err := remoteSpecs(home, "ssh://git@forge.example.com/paca/acme.git", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(specs) != 1 || specs[0].Prefix != "forge.example.com/paca/acme" {
		t.Fatalf("explicit specs = %+v", specs)
	}
	t.Setenv(remoteURLEnv, "ssh://git@forge.example.com/paca/base.git")
	t.Setenv(remotePrefixEnv, "base")
	specs, err = remoteSpecs(home, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(specs) != 1 || specs[0].Prefix != "base" {
		t.Fatalf("env specs = %+v", specs)
	}
}

func TestRemoteStoreForRewritesReference(t *testing.T) {
	home := t.TempDir()
	ref, _ := artifact.ParseReference("paca://forge.example.com/paca/acme/images/linux:latest")
	store, rewritten, err := remoteStoreFor(ref, home, "ssh://git@forge.example.com/paca/acme.git", "")
	if err != nil {
		t.Fatal(err)
	}
	if store == nil {
		t.Fatal("store is nil")
	}
	if rewritten.Name != "images/linux" || rewritten.Tag != "latest" {
		t.Fatalf("rewritten = %s", rewritten.String())
	}
}

func TestIsLocalReference(t *testing.T) {
	for _, input := range []string{"paca://local/base:latest", "paca://local/images/base:latest", "file:///tmp/base"} {
		ref, err := artifact.ParseReference(input)
		if err != nil {
			t.Fatal(err)
		}
		if !isLocalReference(ref) {
			t.Errorf("%s is not local", input)
		}
	}
	ref, _ := artifact.ParseReference("paca://forge.example.com/paca/acme/images/linux:latest")
	if isLocalReference(ref) {
		t.Fatal("remote reference treated as local")
	}
}

func TestDefaultPushReference(t *testing.T) {
	home := t.TempDir()
	t.Setenv(remoteURLEnv, "")
	ref, err := defaultPushReference(home, "ci-linux", "ssh://git@forge.example.com/paca/acme.git", "")
	if err != nil {
		t.Fatal(err)
	}
	if ref != "paca://forge.example.com/paca/acme/ci-linux:latest" {
		t.Fatalf("ref = %s", ref)
	}
	if err := os.WriteFile(filepath.Join(home, "remotes.json"), []byte(`{"remotes":{"one":"ssh://git@forge.example.com/paca/one.git","two":"ssh://git@forge.example.com/paca/two.git"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := defaultPushReference(home, "ci-linux", "", ""); err == nil {
		t.Fatal("multiple remotes chose a default")
	}
}

func TestPushBuildOutputRejectsLocalReference(t *testing.T) {
	ref, _ := artifact.ParseReference("paca://local/base:latest")
	if _, err := pushBuildOutput(context.Background(), t.TempDir(), image.Image{}, ref, image.SaveOptions{}); err == nil {
		t.Fatal("push accepted a local reference")
	}
}

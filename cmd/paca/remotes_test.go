package main

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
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
	specs, err := remoteSpecs(home, "")
	if err != nil {
		t.Fatal(err)
	}
	sort.Slice(specs, func(i, j int) bool { return specs[i].Prefix < specs[j].Prefix })
	if len(specs) != 2 || specs[0].Prefix != "forge.example.com/paca/acme" || specs[1].Prefix != "forge.example.com/paca/base" {
		t.Fatalf("specs = %+v", specs)
	}
}

func TestRemoteSpecsFromEnv(t *testing.T) {
	home := t.TempDir()
	t.Setenv(remoteURLEnv, "ssh://git@forge.example.com/paca/base.git")
	t.Setenv(remotePrefixEnv, "base")
	specs, err := remoteSpecs(home, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(specs) != 1 || specs[0].Prefix != "base" || specs[0].URL != "ssh://git@forge.example.com/paca/base.git" {
		t.Fatalf("env specs = %+v", specs)
	}
	t.Setenv(remotePrefixEnv, "")
	specs, err = remoteSpecs(home, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(specs) != 1 || specs[0].Prefix != "forge.example.com/paca/base" {
		t.Fatalf("derived env specs = %+v", specs)
	}
}

func TestRemoteStoreForRewritesReference(t *testing.T) {
	home := t.TempDir()
	t.Setenv(remoteURLEnv, "ssh://git@forge.example.com/paca/acme.git")
	t.Setenv(remotePrefixEnv, "")
	ref, _ := artifact.ParseReference("paca://forge.example.com/paca/acme/images/linux:latest")
	store, rewritten, err := remoteStoreFor(ref, home, "")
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

func TestParseDirectLocator(t *testing.T) {
	const digest = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	cases := []struct {
		name       string
		input      string
		wantURL    string
		wantPrefix string
		wantRef    string
	}{
		{
			name:       "ssh",
			input:      "ssh://git@rodent.software/paca.git/images/alpine:3.22.8-amd64",
			wantURL:    "ssh://git@rodent.software/paca.git",
			wantPrefix: "rodent.software/paca",
			wantRef:    "paca://rodent.software/paca/images/alpine:3.22.8-amd64",
		},
		{
			name:       "ssh nested group and port",
			input:      "ssh://git@gitlab.example.com:2299/group/sub/paca.git/team/images/alpine:latest",
			wantURL:    "ssh://git@gitlab.example.com:2299/group/sub/paca.git",
			wantPrefix: "gitlab.example.com/group/sub/paca",
			wantRef:    "paca://gitlab.example.com/group/sub/paca/team/images/alpine:latest",
		},
		{
			name:       "https",
			input:      "https://github.com/acme/paca-images.git/images/alpine:latest",
			wantURL:    "https://github.com/acme/paca-images.git",
			wantPrefix: "github.com/acme/paca-images",
			wantRef:    "paca://github.com/acme/paca-images/images/alpine:latest",
		},
		{
			name:       "https port and digest",
			input:      "https://forge.example.com:8443/group/repo.git/images/alpine@" + digest,
			wantURL:    "https://forge.example.com:8443/group/repo.git",
			wantPrefix: "forge.example.com/group/repo",
			wantRef:    "paca://forge.example.com/group/repo/images/alpine@" + digest,
		},
		{
			name:       "scp shorthand",
			input:      "git@forge.example.com:paca/acme.git/images/linux:latest",
			wantURL:    "git@forge.example.com:paca/acme.git",
			wantPrefix: "forge.example.com/paca/acme",
			wantRef:    "paca://forge.example.com/paca/acme/images/linux:latest",
		},
		{
			name:       "embedded credentials",
			input:      "https://user:s3cret@forge.example.com/group/repo.git/images/linux:latest",
			wantURL:    "https://user:s3cret@forge.example.com/group/repo.git",
			wantPrefix: "forge.example.com/group/repo",
			wantRef:    "paca://forge.example.com/group/repo/images/linux:latest",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			locator, ok, err := parseDirectLocator(c.input)
			if err != nil {
				t.Fatal(err)
			}
			if !ok {
				t.Fatal("locator was not recognized")
			}
			if locator.Spec.URL != c.wantURL || locator.Spec.Prefix != c.wantPrefix {
				t.Fatalf("spec = %+v, want URL %q prefix %q", locator.Spec, c.wantURL, c.wantPrefix)
			}
			if got := locator.Ref.String(); got != c.wantRef {
				t.Fatalf("ref = %q, want %q", got, c.wantRef)
			}
		})
	}
}

func TestParseDirectLocatorLeavesLogicalReferencesAlone(t *testing.T) {
	for _, input := range []string{
		"paca://rodent.software/paca/images/alpine:latest",
		"paca://local/alpine:latest",
		"file:///tmp/alpine",
		"alpine:latest",
		"alpine@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
	} {
		if _, ok, err := parseDirectLocator(input); err != nil || ok {
			t.Errorf("parseDirectLocator(%q) = ok %v, err %v; want a logical reference", input, ok, err)
		}
	}
}

func TestParseDirectLocatorErrors(t *testing.T) {
	cases := []struct {
		name   string
		input  string
		want   string
		forbid string
	}{
		{name: "ssh without boundary", input: "ssh://git@forge.example.com/paca/images/alpine:latest", want: ".git/"},
		{name: "https without boundary", input: "https://forge.example.com/paca/images/alpine:latest", want: ".git/"},
		{name: "unsupported scheme", input: "ftp://forge.example.com/paca.git/images/alpine:latest", want: "unsupported remote locator scheme"},
		{name: "missing image", input: "https://forge.example.com/paca.git/", want: "has no image key"},
		{name: "bad image tag", input: "https://forge.example.com/paca.git/images/alpine:", want: "empty tag"},
		{name: "bad digest", input: "https://forge.example.com/paca.git/images/alpine@sha256:short", want: "invalid reference digest"},
		{
			name:   "credentials redacted",
			input:  "https://user:s3cret@forge.example.com/paca/images/alpine:latest",
			want:   "xxxxx",
			forbid: "s3cret",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, ok, err := parseDirectLocator(c.input)
			if err == nil {
				t.Fatalf("parseDirectLocator(%q) succeeded", c.input)
			}
			if !ok {
				_ = ok // error result does not carry the handled flag
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error = %q, want %q", err, c.want)
			}
			if c.forbid != "" && strings.Contains(err.Error(), c.forbid) {
				t.Fatalf("error leaked credentials: %q", err)
			}
		})
	}
}

func TestDirectStoreForRewritesReference(t *testing.T) {
	home := t.TempDir()
	locator, ok, err := parseDirectLocator("ssh://git@forge.example.com/paca/acme.git/images/linux:latest")
	if err != nil || !ok {
		t.Fatalf("parse = ok %v, err %v", ok, err)
	}
	store, rewritten, err := directStoreFor(locator, home)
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
	t.Setenv(remoteURLEnv, "ssh://git@forge.example.com/paca/acme.git")
	t.Setenv(remotePrefixEnv, "")
	ref, err := defaultPushReference(home, "ci-linux", "")
	if err != nil {
		t.Fatal(err)
	}
	if ref != "paca://forge.example.com/paca/acme/ci-linux:latest" {
		t.Fatalf("ref = %s", ref)
	}
	t.Setenv(remoteURLEnv, "")
	if err := os.WriteFile(filepath.Join(home, "remotes.json"), []byte(`{"remotes":{"one":"ssh://git@forge.example.com/paca/one.git","two":"ssh://git@forge.example.com/paca/two.git"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := defaultPushReference(home, "ci-linux", ""); err == nil {
		t.Fatal("multiple remotes chose a default")
	}
}

func TestPushBuildOutputRejectsLocalReference(t *testing.T) {
	ref, _ := artifact.ParseReference("paca://local/base:latest")
	if _, err := pushBuildOutput(context.Background(), t.TempDir(), image.Image{}, ref, image.SaveOptions{}); err == nil {
		t.Fatal("push accepted a local reference")
	}
}

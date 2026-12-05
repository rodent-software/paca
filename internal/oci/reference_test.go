package oci

import (
	"strings"
	"testing"
)

func TestReferenceParse(t *testing.T) {
	tests := []struct {
		input, registry, repository, tag, digest, apiHost, referenceOrTag, description string
	}{
		{
			input:    "ghcr.io/cirruslabs/macos-tahoe-base:latest",
			registry: "ghcr.io", repository: "cirruslabs/macos-tahoe-base", tag: "latest",
			apiHost: "ghcr.io", referenceOrTag: "latest",
			description: "ghcr.io/cirruslabs/macos-tahoe-base:latest",
		},
		{
			input: "ubuntu", registry: "docker.io", repository: "library/ubuntu",
			apiHost: "registry-1.docker.io", referenceOrTag: "latest",
			description: "docker.io/library/ubuntu",
		},
		{
			input: "docker.io/library/ubuntu:24.04", registry: "docker.io",
			repository: "library/ubuntu", tag: "24.04", apiHost: "registry-1.docker.io",
			referenceOrTag: "24.04", description: "docker.io/library/ubuntu:24.04",
		},
		{
			input: "localhost:5000/team/image", registry: "localhost:5000",
			repository: "team/image", apiHost: "localhost:5000", referenceOrTag: "latest",
			description: "localhost:5000/team/image",
		},
		{
			input:    "ghcr.io/foo/bar@" + "sha256:" + strings.Repeat("a", 64),
			registry: "ghcr.io", repository: "foo/bar", digest: "sha256:" + strings.Repeat("a", 64),
			apiHost: "ghcr.io", referenceOrTag: "sha256:" + strings.Repeat("a", 64),
			description: "ghcr.io/foo/bar@sha256:" + strings.Repeat("a", 64),
		},
		{
			input:    "ghcr.io/foo/bar:v1@" + "sha256:" + strings.Repeat("b", 64),
			registry: "ghcr.io", repository: "foo/bar", tag: "v1",
			digest: "sha256:" + strings.Repeat("b", 64), apiHost: "ghcr.io",
			referenceOrTag: "sha256:" + strings.Repeat("b", 64),
			description:    "ghcr.io/foo/bar:v1@sha256:" + strings.Repeat("b", 64),
		},
		{
			input: "ghcr.io/foo/bar/", registry: "ghcr.io", repository: "foo/bar",
			apiHost: "ghcr.io", referenceOrTag: "latest", description: "ghcr.io/foo/bar",
		},
	}
	for _, tt := range tests {
		ref, err := ParseReference(tt.input)
		if err != nil {
			t.Fatalf("ParseReference(%q): %v", tt.input, err)
		}
		if ref.Registry != tt.registry || ref.Repository != tt.repository || ref.Tag != tt.tag {
			t.Errorf("ParseReference(%q) = %+v", tt.input, ref)
		}
		if got := digestString(ref.Digest); got != tt.digest {
			t.Errorf("digest = %q, want %q", got, tt.digest)
		}
		if ref.APIHost() != tt.apiHost || ref.ReferenceOrTag() != tt.referenceOrTag {
			t.Errorf("ParseReference(%q) APIHost/ReferenceOrTag = %q/%q", tt.input, ref.APIHost(), ref.ReferenceOrTag())
		}
		if ref.String() != tt.description {
			t.Errorf("String() = %q, want %q", ref.String(), tt.description)
		}
	}
}

func TestReferenceInvalid(t *testing.T) {
	for _, input := range []string{
		"",
		"https://ghcr.io/foo/bar:latest",
		"ghcr.io/foo/bar:bad tag",
		"@sha256:" + strings.Repeat("a", 64),
		"ghcr.io/foo/bar@sha256:short",
		"ghcr.io/foo/bar@md5:" + strings.Repeat("a", 32),
		"ghcr.io",
		"example.com",
	} {
		if _, err := ParseReference(input); err == nil {
			t.Errorf("ParseReference(%q) succeeded", input)
		}
	}
}

func TestDefaultImageName(t *testing.T) {
	ref, err := ParseReference("alpine:3.22")
	if err != nil {
		t.Fatal(err)
	}
	if got := DefaultImageName(ref); got != "alpine-3.22" {
		t.Fatalf("DefaultImageName = %q", got)
	}
}

func digestString(d *Digest) string {
	if d == nil {
		return ""
	}
	return d.String()
}

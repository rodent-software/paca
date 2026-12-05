package oci

import "testing"

func TestDigestKnownSHA256(t *testing.T) {
	got := FromBytes([]byte("hello"))
	want := "sha256:2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"
	if got.String() != want {
		t.Fatalf("digest = %s, want %s", got, want)
	}
	if !got.Matches([]byte("hello")) || got.Matches([]byte("hellp")) {
		t.Fatal("Matches returned the wrong answer")
	}
}

func TestDigestParse(t *testing.T) {
	hex := "0000000000000000000000000000000000000000000000000000000000000000"
	if got, err := ParseDigest("SHA256:" + hex); err != nil || got.String() != "sha256:"+hex {
		t.Fatalf("ParseDigest = %v, %v", got, err)
	}
	for _, input := range []string{
		hex,
		"sha256:short",
		"sha512:" + hex,
		"sha256:" + "g000000000000000000000000000000000000000000000000000000000000000",
	} {
		if _, err := ParseDigest(input); err == nil {
			t.Fatalf("ParseDigest(%q) succeeded", input)
		}
	}
}

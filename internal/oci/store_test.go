package oci

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestContentStoreRoundTrip(t *testing.T) {
	root := t.TempDir()
	store, err := NewContentStore(root)
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte("manifest bytes")
	digest, err := store.Put(payload)
	if err != nil {
		t.Fatal(err)
	}
	if !store.Contains(digest) {
		t.Fatal("stored digest is missing")
	}
	got, err := store.Data(digest)
	if err != nil || string(got) != string(payload) {
		t.Fatalf("Data = %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(root, "oci-layout")); err != nil {
		t.Fatal("oci-layout is missing")
	}
	second, err := store.Put(payload)
	if err != nil || second != digest {
		t.Fatalf("dedupe = %s, %v", second, err)
	}
	digests, err := store.AllDigests()
	if err != nil || len(digests) != 1 {
		t.Fatalf("AllDigests = %v, %v", digests, err)
	}
	if total, err := store.TotalBytes(); err != nil || total != int64(len(payload)) {
		t.Fatalf("TotalBytes = %d, %v", total, err)
	}
}

func TestContentStoreRejectsWrongDigest(t *testing.T) {
	store, err := NewContentStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	wrong := FromBytes([]byte("other"))
	if _, err := store.PutExpecting([]byte("payload"), wrong); err == nil {
		t.Fatal("PutExpecting accepted the wrong digest")
	} else {
		var mismatch MismatchError
		if !errors.As(err, &mismatch) {
			t.Fatalf("error = %T %v", err, err)
		}
	}
	if store.Contains(wrong) {
		t.Fatal("wrong digest was stored")
	}
}

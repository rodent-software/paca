package images

import (
	"strings"
	"testing"
)

func TestCatalogEntriesAreValidAndUnique(t *testing.T) {
	t.Parallel()
	entries := Entries()
	if len(entries) == 0 {
		t.Fatal("the built-in catalog is empty")
	}
	seen := map[string]bool{}
	platforms := map[string]bool{}
	for _, entry := range entries {
		if entry.Name == "" || strings.TrimSpace(entry.Name) != entry.Name {
			t.Errorf("invalid catalog name %q", entry.Name)
		}
		if seen[entry.Name] {
			t.Errorf("duplicate catalog entry %q", entry.Name)
		}
		seen[entry.Name] = true
		if entry.OS == "" || entry.Arch == "" || entry.Kind == "" {
			t.Errorf("%s: missing os, arch or kind: %+v", entry.Name, entry)
		}
		if !strings.HasPrefix(entry.URL, "https://") {
			t.Errorf("%s: URL %q is not https", entry.Name, entry.URL)
		}
		if len(entry.SHA256) != 64 || strings.Trim(entry.SHA256, "0123456789abcdef") != "" {
			t.Errorf("%s: SHA256 %q is not a lowercase hex digest", entry.Name, entry.SHA256)
		}
		platforms[entry.OS+"/"+entry.Arch] = true
	}
	for _, want := range []string{"linux/amd64", "linux/arm64", "macos/arm64", "windows/amd64"} {
		if !platforms[want] {
			t.Errorf("catalog has no %s installation media", want)
		}
	}
}

func TestCatalogLookupAndCopy(t *testing.T) {
	t.Parallel()
	entries := Entries()
	first := entries[0]
	if got, ok := Lookup("  " + first.Name + "  "); !ok || got.Name != first.Name {
		t.Fatalf("Lookup(%q) = %+v, %v", first.Name, got, ok)
	}
	if _, ok := Lookup("definitely-not-a-catalog-entry"); ok {
		t.Fatal("Lookup found an unknown entry")
	}
	entries[0].Name = "mutated"
	if got, ok := Lookup(first.Name); !ok || got.Name != first.Name {
		t.Fatal("mutating the Entries slice changed the catalog")
	}
}

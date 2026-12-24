// Package images exposes the built-in catalog of official OS installation media
// used by from-scratch Pacafiles and `paca image bootstrap`.
package images

import (
	_ "embed"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// CatalogEntry describes one known installation media source. Only metadata is
// kept in Paca; the media is downloaded by the user's machine and verified by
// the pinned SHA-256.
type CatalogEntry struct {
	Name       string `yaml:"name"`
	OS         string `yaml:"os"`
	Arch       string `yaml:"arch"`
	Kind       string `yaml:"kind"`
	URL        string `yaml:"url"`
	SHA256     string `yaml:"sha256"`
	DiskSize   string `yaml:"diskSize,omitempty"`
	ImageIndex int    `yaml:"imageIndex,omitempty"`
	Shell      string `yaml:"shell,omitempty"`
	Run        string `yaml:"run,omitempty"`
}

//go:embed catalog.yaml
var catalogYAML []byte

var catalogEntries []CatalogEntry

func init() {
	var doc struct {
		Entries []CatalogEntry `yaml:"entries"`
	}
	if err := yaml.Unmarshal(catalogYAML, &doc); err != nil {
		panic(fmt.Sprintf("parse images/catalog.yaml: %v", err))
	}
	seen := map[string]bool{}
	for _, entry := range doc.Entries {
		name := strings.TrimSpace(entry.Name)
		if name == "" || entry.OS == "" || entry.Arch == "" || entry.Kind == "" || entry.URL == "" || entry.SHA256 == "" {
			panic(fmt.Sprintf("invalid base image catalog entry %q", entry.Name))
		}
		if seen[name] {
			panic(fmt.Sprintf("duplicate base image catalog entry %q", name))
		}
		seen[name] = true
		entry.Name = name
		catalogEntries = append(catalogEntries, entry)
	}
}

// Entries returns the catalog in declaration order.
func Entries() []CatalogEntry {
	return append([]CatalogEntry(nil), catalogEntries...)
}

// Lookup finds a catalog entry by name.
func Lookup(name string) (CatalogEntry, bool) {
	name = strings.TrimSpace(name)
	for _, entry := range catalogEntries {
		if entry.Name == name {
			return entry, true
		}
	}
	return CatalogEntry{}, false
}

package gitlfs

import (
	"fmt"
	"sort"
	"strings"

	"rodent.software/paca/internal/artifact"
)

// Resolver maps Paca reference names to repository-scoped Git LFS stores.
//
// Prefixes are Paca reference names such as "forge.example.com/paca/acme".
// The longest matching prefix wins, so nested repositories do not depend on
// map iteration order. The remainder after the prefix is the image key inside
// the repository.
type Resolver struct {
	Prefixes map[string]Repository
}

// StoreFor returns the repository-scoped store and the reference rewritten to
// the image key. For example, with prefix "forge.example.com/paca/acme":
//
//	paca://forge.example.com/paca/acme/images/alpha:latest
//
// becomes repository "forge.example.com/paca/acme" and image key
// "images/alpha".
func (r Resolver) StoreFor(ref artifact.Reference) (*Store, artifact.Reference, error) {
	if ref.Scheme != "paca" {
		return nil, artifact.Reference{}, fmt.Errorf("Git LFS store requires a paca:// reference, got %s://", ref.Scheme)
	}
	if ref.Name == "" {
		return nil, artifact.Reference{}, fmt.Errorf("reference has no name")
	}
	prefix, repository, ok := r.match(ref.Name)
	if !ok {
		return nil, artifact.Reference{}, fmt.Errorf("no Git LFS repository configured for %q", ref.Name)
	}
	image := strings.TrimPrefix(ref.Name, prefix)
	image = strings.TrimPrefix(image, "/")
	if image == "" {
		return nil, artifact.Reference{}, fmt.Errorf("reference %q names a repository but no image", ref.Name)
	}
	rewritten := ref
	rewritten.Name = image
	return New(repository), rewritten, nil
}

func (r Resolver) match(name string) (string, Repository, bool) {
	prefixes := make([]string, 0, len(r.Prefixes))
	for prefix := range r.Prefixes {
		prefixes = append(prefixes, prefix)
	}
	sort.Slice(prefixes, func(i, j int) bool {
		if len(prefixes[i]) != len(prefixes[j]) {
			return len(prefixes[i]) > len(prefixes[j])
		}
		return prefixes[i] < prefixes[j]
	})
	for _, prefix := range prefixes {
		if prefix == "" {
			continue
		}
		if name == prefix || strings.HasPrefix(name, prefix+"/") {
			return prefix, r.Prefixes[prefix], true
		}
	}
	return "", nil, false
}

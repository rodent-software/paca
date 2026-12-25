package runtime

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"

	"rodent.software/paca/internal/image"
)

// windowsRunDiskParents returns the ordered parent chain for a new Windows run
// disk. The returned list starts with the oldest image parent and ends with the
// immediate parent of the new run disk.
func windowsRunDiskParents(img image.Image, snapshotPath string, snapshotDisks []string) ([]string, error) {
	if err := img.Chain.Validate(img.DiskPath(), true); err != nil {
		return nil, fmt.Errorf("image %s disk chain: %w", img.Name, err)
	}
	parents := append([]string(nil), img.Chain.Parents...)
	parents = append(parents, img.DiskPath())
	if len(snapshotDisks) > 0 {
		last := snapshotDisks[len(snapshotDisks)-1]
		if snapshotPath != "" && !sameWindowsDiskPath(last, snapshotPath) {
			return nil, fmt.Errorf("snapshot disk chain ends with %s, not %s", last, snapshotPath)
		}
		parents = append(parents, snapshotDisks...)
	} else if snapshotPath != "" {
		parents = append(parents, snapshotPath)
	}
	chain := image.DiskChain{Version: image.DiskChainVersion, Parents: parents}
	if err := chain.ValidateParents(true); err != nil {
		return nil, err
	}
	return parents, nil
}

func sameWindowsDiskPath(first, second string) bool {
	a := filepath.Clean(first)
	b := filepath.Clean(second)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func windowsRunDiskParent(parents []string) (string, error) {
	if len(parents) == 0 {
		return "", fmt.Errorf("run disk chain has no parent")
	}
	return parents[len(parents)-1], nil
}

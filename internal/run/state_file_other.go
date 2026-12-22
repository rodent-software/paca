//go:build !windows

package run

import "os"

func readStateFile(path string) ([]byte, error) {
	return os.ReadFile(path)
}

//go:build !darwin || !cgo

package image

import "fmt"

func decodeAppleLZ4([]byte, int) ([]byte, error) {
	return nil, fmt.Errorf("Apple LZ4 image chunks are not supported on this host")
}

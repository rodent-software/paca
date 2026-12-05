//go:build darwin && cgo

package image

/*
#cgo LDFLAGS: -lcompression
#include <stdint.h>
#include <stddef.h>
#include <compression.h>

static size_t paca_decode_lz4(uint8_t *dst, size_t dst_size,
                              const uint8_t *src, size_t src_size) {
  return compression_decode_buffer(dst, dst_size, src, src_size, NULL, COMPRESSION_LZ4);
}
*/
import "C"

import (
	"fmt"
	"unsafe"
)

// decodeAppleLZ4 decodes the LZ4 framing used by Apple's Compression
// framework, which is what Tart image chunks use. It is not a standard LZ4
// frame; the header begins with "bv41".
func decodeAppleLZ4(data []byte, expected int) ([]byte, error) {
	if expected < 0 {
		return nil, fmt.Errorf("negative uncompressed size %d", expected)
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("empty compressed chunk")
	}
	out := make([]byte, expected)
	if expected == 0 {
		return out, nil
	}
	n := C.paca_decode_lz4(
		(*C.uint8_t)(unsafe.Pointer(&out[0])),
		C.size_t(len(out)),
		(*C.uint8_t)(unsafe.Pointer(&data[0])),
		C.size_t(len(data)),
	)
	if uint64(n) != uint64(expected) {
		return nil, fmt.Errorf("Apple LZ4 decoded %d bytes, expected %d", uint64(n), expected)
	}
	return out, nil
}

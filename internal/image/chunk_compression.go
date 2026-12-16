package image

import (
	"bytes"
	"compress/gzip"
	"io"
	"time"
)

// compressChunk gzip-compresses one uncompressed chunk with deterministic
// headers so repeated content keeps the same digest.
func compressChunk(data []byte) ([]byte, error) {
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	writer.Header.ModTime = time.Time{}
	writer.Header.OS = 255
	if _, err := writer.Write(data); err != nil {
		_ = writer.Close()
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return compressed.Bytes(), nil
}

// decompressChunk inflates one gzip-compressed chunk.
func decompressChunk(data []byte) ([]byte, error) {
	reader, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	reader.Multistream(false)
	defer reader.Close()
	return io.ReadAll(reader)
}

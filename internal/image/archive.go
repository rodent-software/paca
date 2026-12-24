package image

import (
	"bufio"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/ulikunitz/xz"
)

var xzMagic = []byte{0xfd, 0x37, 0x7a, 0x58, 0x5a, 0x00}

// decompressTar detects gzip, xz or plain tar input and returns a reader over
// the uncompressed tar stream. The caller closes the returned closer when it
// is non-nil.
func decompressTar(reader *bufio.Reader) (io.Reader, io.Closer, error) {
	magic, _ := reader.Peek(6)
	if len(magic) >= 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, err := gzip.NewReader(reader)
		if err != nil {
			return nil, nil, fmt.Errorf("open gzip rootfs: %w", err)
		}
		return gz, gz, nil
	}
	if len(magic) >= len(xzMagic) && string(magic[:len(xzMagic)]) == string(xzMagic) {
		xzr, err := xz.NewReader(reader)
		if err != nil {
			return nil, nil, fmt.Errorf("open xz rootfs: %w", err)
		}
		return xzr, nil, nil
	}
	if len(magic) >= 4 && string(magic[:4]) == "PK\x03\x04" {
		return nil, nil, errors.New("zip rootfs archives are not supported; use a tar, tar.gz or tar.xz archive")
	}
	return reader, nil, nil
}

type archiveReader struct {
	reader  io.Reader
	closers []io.Closer
}

func (a *archiveReader) Read(p []byte) (int, error) { return a.reader.Read(p) }

func (a *archiveReader) Close() error {
	var firstErr error
	for _, closer := range a.closers {
		if err := closer.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func openRootfsArchive(path string) (io.ReadCloser, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	reader, closer, err := decompressTar(bufio.NewReader(file))
	if err != nil {
		file.Close()
		return nil, err
	}
	result := &archiveReader{reader: reader}
	if closer != nil {
		result.closers = append(result.closers, closer)
	}
	result.closers = append(result.closers, file)
	return result, nil
}

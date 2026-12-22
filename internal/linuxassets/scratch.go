package linuxassets

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
)

// The scratch disk template is an 8 GiB sparse ext4 filesystem whose metadata
// occupies only a small number of blocks. Shipping it uncompressed in a tar
// stream would transfer 8 GiB of zeros, and compressing the whole file would
// still read every hole. The sparse encoding records only non-zero blocks:
//
//	magic[8] size(uint64) blockSize(uint32)
//	repeated: offset(uint64) length(uint32) data[length]
//	terminator: offset = ^uint64(0)
//
// The installer recreates the file with writes at each offset and a final
// truncate, so the template keeps its holes on macOS, Linux, and any other
// filesystem that supports sparse files.
const (
	scratchBlockSize = 4096
	scratchMagicText = "PACASPR1"
)

var errBadSparseScratch = errors.New("invalid sparse scratch template")

// EncodeSparseFile reads path and returns its sparse encoding.
func EncodeSparseFile(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	size := info.Size()
	if size < 0 {
		return nil, fmt.Errorf("%s: negative size", path)
	}
	var out bytes.Buffer
	out.WriteString(scratchMagicText)
	var fixed [12]byte
	binary.BigEndian.PutUint64(fixed[0:8], uint64(size))
	binary.BigEndian.PutUint32(fixed[8:12], scratchBlockSize)
	out.Write(fixed[:])
	block := make([]byte, scratchBlockSize)
	var offset int64
	for offset < size {
		want := int64(scratchBlockSize)
		if remaining := size - offset; remaining < want {
			want = remaining
		}
		n, err := io.ReadFull(file, block[:want])
		if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, err
		}
		if n == 0 {
			break
		}
		if !allZero(block[:n]) {
			var record [12]byte
			binary.BigEndian.PutUint64(record[0:8], uint64(offset))
			binary.BigEndian.PutUint32(record[8:12], uint32(n))
			out.Write(record[:])
			out.Write(block[:n])
		}
		offset += int64(n)
	}
	var terminator [8]byte
	binary.BigEndian.PutUint64(terminator[:], ^uint64(0))
	out.Write(terminator[:])
	return out.Bytes(), nil
}

func allZero(data []byte) bool {
	for _, b := range data {
		if b != 0 {
			return false
		}
	}
	return true
}

// DecodeSparseFile writes a sparse-encoded scratch template to path.
func DecodeSparseFile(data []byte, path string) error {
	if len(data) < len(scratchMagicText)+12 || string(data[:len(scratchMagicText)]) != scratchMagicText {
		return errBadSparseScratch
	}
	reader := bytes.NewReader(data[len(scratchMagicText):])
	var fixed [12]byte
	if _, err := io.ReadFull(reader, fixed[:]); err != nil {
		return errBadSparseScratch
	}
	size := int64(binary.BigEndian.Uint64(fixed[0:8]))
	blockSize := binary.BigEndian.Uint32(fixed[8:12])
	if size < 0 || blockSize == 0 || blockSize > 1<<20 {
		return errBadSparseScratch
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		if !ok {
			file.Close()
			os.Remove(path)
		}
	}()
	for {
		var raw [8]byte
		if _, err := io.ReadFull(reader, raw[:]); err != nil {
			return errBadSparseScratch
		}
		offset := binary.BigEndian.Uint64(raw[:])
		if offset == ^uint64(0) {
			break
		}
		var lengthRaw [4]byte
		if _, err := io.ReadFull(reader, lengthRaw[:]); err != nil {
			return errBadSparseScratch
		}
		length := binary.BigEndian.Uint32(lengthRaw[:])
		if length == 0 || length > blockSize {
			return errBadSparseScratch
		}
		if offset > uint64(size) || uint64(length) > uint64(size)-offset {
			return errBadSparseScratch
		}
		block := make([]byte, length)
		if _, err := io.ReadFull(reader, block); err != nil {
			return errBadSparseScratch
		}
		if int64(offset) > size {
			return errBadSparseScratch
		}
		if _, err := file.WriteAt(block, int64(offset)); err != nil {
			return err
		}
	}
	if _, err := reader.Seek(0, io.SeekCurrent); err != nil {
		return err
	}
	if err := file.Truncate(size); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	ok = true
	return nil
}

package image

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"time"

	"rodent.software/paca/artifact"
)

const (
	// RootfsChunkMinSize, RootfsChunkAvgSize, and RootfsChunkMaxSize define the
	// content-defined chunk boundaries for rootfs tar streams. The values are
	// part of RootfsChunkingAlgorithm; changing them requires a new version.
	RootfsChunkMinSize = 256 << 10
	RootfsChunkAvgSize = 1 << 20
	RootfsChunkMaxSize = 4 << 20

	RootfsChunkingAlgorithm = "fastcdc-v1(min=262144,avg=1048576,max=4194304)"

	rootfsChunkMaskBeforeAvg = (1 << 21) - 1
	rootfsChunkMaskAfterAvg  = (1 << 19) - 1
)

// rootfsGearTable is a deterministic Gear-hash table for content-defined
// chunking. It is generated once so chunk boundaries stay stable across builds.
var rootfsGearTable = newRootfsGearTable()

func newRootfsGearTable() [256]uint64 {
	var table [256]uint64
	state := uint64(0x9e3779b97f4a7c15)
	for index := range table {
		state += 0x9e3779b97f4a7c15
		value := state
		value = (value ^ (value >> 30)) * 0xbf58476d1ce4e5b9
		value = (value ^ (value >> 27)) * 0x94d049bb133111eb
		table[index] = value ^ (value >> 31)
	}
	return table
}

type rootfsChunkWriter struct {
	ctx         context.Context
	store       artifact.Store
	mediaType   artifact.MediaType
	layer       int
	log         func(string)
	buf         []byte
	hash        uint64
	offset      int64
	descriptors []artifact.Descriptor
	closed      bool
}

func newRootfsChunkWriter(ctx context.Context, store artifact.Store, mediaType artifact.MediaType, layer int, log func(string)) *rootfsChunkWriter {
	return &rootfsChunkWriter{
		ctx:       ctx,
		store:     store,
		mediaType: mediaType,
		layer:     layer,
		log:       log,
		buf:       make([]byte, 0, RootfsChunkMaxSize),
	}
}

func (w *rootfsChunkWriter) Write(p []byte) (int, error) {
	if w.closed {
		return 0, errors.New("write to closed rootfs chunker")
	}
	total := len(p)
	for len(p) > 0 {
		value := p[0]
		w.buf = append(w.buf, value)
		w.hash = (w.hash << 1) + rootfsGearTable[value]
		p = p[1:]
		size := len(w.buf)
		if size >= RootfsChunkMaxSize || (size >= RootfsChunkMinSize && w.shouldCut(size)) {
			if err := w.emit(); err != nil {
				return total - len(p), err
			}
		}
	}
	return total, nil
}

func (w *rootfsChunkWriter) shouldCut(size int) bool {
	if size < RootfsChunkAvgSize {
		return w.hash&rootfsChunkMaskBeforeAvg == 0
	}
	return w.hash&rootfsChunkMaskAfterAvg == 0
}

func (w *rootfsChunkWriter) Close() error {
	if w.closed {
		return nil
	}
	w.closed = true
	if len(w.buf) > 0 {
		if err := w.emit(); err != nil {
			return err
		}
	}
	if len(w.descriptors) == 0 {
		return errors.New("rootfs layer produced no chunks")
	}
	if w.log != nil {
		var compressed int64
		for _, descriptor := range w.descriptors {
			compressed += descriptor.Size
		}
		w.log(fmt.Sprintf("rootfs layer %d: %d chunks (%d compressed bytes)", w.layer+1, len(w.descriptors), compressed))
	}
	return nil
}

func (w *rootfsChunkWriter) emit() error {
	if len(w.buf) == 0 {
		return nil
	}
	var compressed bytes.Buffer
	gz := gzip.NewWriter(&compressed)
	gz.Header.ModTime = time.Time{}
	gz.Header.OS = 255
	if _, err := gz.Write(w.buf); err != nil {
		_ = gz.Close()
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}
	data := compressed.Bytes()
	digest := artifact.FromBytes(data)
	if _, err := w.store.Put(w.ctx, digest, int64(len(data)), bytes.NewReader(data)); err != nil {
		return err
	}
	uncompressedDigest := artifact.FromBytes(w.buf)
	w.descriptors = append(w.descriptors, artifact.Descriptor{
		MediaType: w.mediaType,
		Digest:    digest,
		Size:      int64(len(data)),
		Annotations: map[string]string{
			artifact.AnnotationLayer:              strconv.Itoa(w.layer),
			artifact.AnnotationOffset:             strconv.FormatInt(w.offset, 10),
			artifact.AnnotationUncompressedSize:   strconv.Itoa(len(w.buf)),
			artifact.AnnotationUncompressedDigest: uncompressedDigest.String(),
		},
	})
	w.offset += int64(len(w.buf))
	w.buf = w.buf[:0]
	w.hash = 0
	return nil
}

// WriteRootfsChunks reads an uncompressed tar stream and stores it as
// content-defined gzip chunk blobs. The chunk descriptors are returned in
// stream order.
func WriteRootfsChunks(ctx context.Context, store artifact.Store, source io.Reader, mediaType artifact.MediaType, layer int, log func(string)) ([]artifact.Descriptor, error) {
	if store == nil {
		return nil, errors.New("rootfs chunker has no artifact store")
	}
	if source == nil {
		return nil, errors.New("rootfs chunker has no source")
	}
	return writeRootfsChunks(ctx, store, mediaType, layer, log, func(writer io.Writer) error {
		_, err := io.Copy(writer, source)
		return err
	})
}

func writeRootfsChunks(ctx context.Context, store artifact.Store, mediaType artifact.MediaType, layer int, log func(string), write func(io.Writer) error) ([]artifact.Descriptor, error) {
	writer := newRootfsChunkWriter(ctx, store, mediaType, layer, log)
	if err := write(writer); err != nil {
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return writer.descriptors, nil
}

func openRootfsTarStream(path string) (io.ReadCloser, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	buffered := bufio.NewReader(file)
	magic, _ := buffered.Peek(2)
	if len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, err := gzip.NewReader(buffered)
		if err != nil {
			file.Close()
			return nil, err
		}
		return &compoundReadCloser{reader: gz, closers: []io.Closer{gz, file}}, nil
	}
	return &compoundReadCloser{reader: buffered, closers: []io.Closer{file}}, nil
}

type compoundReadCloser struct {
	reader  io.Reader
	closers []io.Closer
}

func (c *compoundReadCloser) Read(p []byte) (int, error) { return c.reader.Read(p) }

func (c *compoundReadCloser) Close() error {
	var firstErr error
	for _, closer := range c.closers {
		if err := closer.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// RootfsLayer is one logical rootfs tar layer, either a legacy monolithic
// blob or a set of content-defined chunk blobs.
type RootfsLayer struct {
	Index      int
	Descriptor *artifact.Descriptor
	Chunks     []artifact.Descriptor
}

// IsChunked reports whether the layer is stored as chunk blobs.
func (l RootfsLayer) IsChunked() bool { return l.Descriptor == nil && len(l.Chunks) > 0 }

// CompressedSize returns the total compressed size of the logical layer.
func (l RootfsLayer) CompressedSize() int64 {
	if l.Descriptor != nil {
		return l.Descriptor.Size
	}
	var total int64
	for _, chunk := range l.Chunks {
		total += chunk.Size
	}
	return total
}

// Open returns a compressed gzip/tar stream for the logical layer. For
// chunked layers the individually compressed gzip members are concatenated in
// offset order, which is a valid multi-member gzip stream.
func (l RootfsLayer) Open(ctx context.Context, store artifact.BlobStore) (io.ReadCloser, error) {
	if l.Descriptor != nil {
		return store.Open(ctx, l.Descriptor.Digest, 0, -1)
	}
	if len(l.Chunks) == 0 {
		return nil, fmt.Errorf("rootfs layer %d has no blobs", l.Index)
	}
	return &rootfsChunkReader{ctx: ctx, store: store, chunks: l.Chunks}, nil
}

// CollectRootfsLayers groups monolithic and chunked rootfs blobs into logical
// layers. Blobs of other media types are returned unchanged so callers can
// validate or ignore them according to their image kind.
func CollectRootfsLayers(manifest artifact.Manifest, monolithic, chunked artifact.MediaType) ([]RootfsLayer, []artifact.Descriptor, error) {
	var layers []*RootfsLayer
	var others []artifact.Descriptor
	for index := range manifest.Blobs {
		descriptor := manifest.Blobs[index]
		switch descriptor.MediaType {
		case monolithic:
			layers = append(layers, &RootfsLayer{Index: len(layers), Descriptor: &descriptor})
		case chunked:
			// Chunks are grouped below after monolithic layers are placed.
		default:
			others = append(others, descriptor)
		}
	}
	type pendingChunk struct {
		descriptor   artifact.Descriptor
		offset       int64
		uncompressed int64
	}
	chunksByLayer := map[int][]pendingChunk{}
	for index := range manifest.Blobs {
		descriptor := manifest.Blobs[index]
		if descriptor.MediaType != chunked {
			continue
		}
		layerText, ok := descriptor.Annotations[artifact.AnnotationLayer]
		if !ok {
			return nil, nil, fmt.Errorf("rootfs chunk %d has no layer annotation", index)
		}
		layerIndex, err := strconv.Atoi(layerText)
		if err != nil || layerIndex < 0 {
			return nil, nil, fmt.Errorf("rootfs chunk %d has invalid layer %q", index, layerText)
		}
		offsetText, ok := descriptor.Annotations[artifact.AnnotationOffset]
		if !ok {
			return nil, nil, fmt.Errorf("rootfs chunk %d has no offset annotation", index)
		}
		offset, err := strconv.ParseInt(offsetText, 10, 64)
		if err != nil || offset < 0 {
			return nil, nil, fmt.Errorf("rootfs chunk %d has invalid offset %q", index, offsetText)
		}
		sizeText, ok := descriptor.Annotations[artifact.AnnotationUncompressedSize]
		if !ok {
			return nil, nil, fmt.Errorf("rootfs chunk %d has no uncompressed size annotation", index)
		}
		uncompressed, err := strconv.ParseInt(sizeText, 10, 64)
		if err != nil || uncompressed <= 0 {
			return nil, nil, fmt.Errorf("rootfs chunk %d has invalid uncompressed size %q", index, sizeText)
		}
		if digestText := descriptor.Annotations[artifact.AnnotationUncompressedDigest]; digestText != "" {
			if _, err := artifact.ParseDigest(digestText); err != nil {
				return nil, nil, fmt.Errorf("rootfs chunk %d: %w", index, err)
			}
		}
		chunksByLayer[layerIndex] = append(chunksByLayer[layerIndex], pendingChunk{
			descriptor: descriptor, offset: offset, uncompressed: uncompressed,
		})
	}
	for layerIndex, pending := range chunksByLayer {
		if layerIndex < len(layers) && layers[layerIndex].Descriptor != nil {
			return nil, nil, fmt.Errorf("rootfs layer %d mixes monolithic and chunked blobs", layerIndex)
		}
		for len(layers) <= layerIndex {
			layers = append(layers, &RootfsLayer{Index: len(layers)})
		}
		sort.SliceStable(pending, func(i, j int) bool {
			if pending[i].offset != pending[j].offset {
				return pending[i].offset < pending[j].offset
			}
			return pending[i].descriptor.Digest < pending[j].descriptor.Digest
		})
		var expectedOffset int64
		for _, chunk := range pending {
			if chunk.offset != expectedOffset {
				return nil, nil, fmt.Errorf("rootfs layer %d chunk offset %d, want %d", layerIndex, chunk.offset, expectedOffset)
			}
			expectedOffset += chunk.uncompressed
		}
		layers[layerIndex].Chunks = make([]artifact.Descriptor, len(pending))
		for index, chunk := range pending {
			layers[layerIndex].Chunks[index] = chunk.descriptor
		}
	}
	result := make([]RootfsLayer, 0, len(layers))
	for _, layer := range layers {
		if layer.Descriptor == nil && len(layer.Chunks) == 0 {
			return nil, nil, fmt.Errorf("rootfs layer %d has no blobs", layer.Index)
		}
		result = append(result, *layer)
	}
	return result, others, nil
}

type rootfsChunkReader struct {
	ctx     context.Context
	store   artifact.BlobStore
	chunks  []artifact.Descriptor
	next    int
	current *bytes.Reader
}

func (r *rootfsChunkReader) Read(p []byte) (int, error) {
	for {
		if r.current != nil {
			n, err := r.current.Read(p)
			if errors.Is(err, io.EOF) {
				r.current = nil
				if n > 0 {
					return n, nil
				}
				continue
			}
			return n, err
		}
		if r.next >= len(r.chunks) {
			return 0, io.EOF
		}
		index := r.next
		r.next++
		descriptor := r.chunks[index]
		data, err := artifact.ReadAll(r.ctx, r.store, descriptor.Digest, descriptor.Size)
		if err != nil {
			return 0, fmt.Errorf("rootfs chunk %d (%s): %w", index, descriptor.Digest, err)
		}
		r.current = bytes.NewReader(data)
	}
}

func (r *rootfsChunkReader) Close() error {
	r.current = nil
	return nil
}

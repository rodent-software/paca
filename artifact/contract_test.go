package artifact

import "testing"

func TestMediaTypeContract(t *testing.T) {
	want := map[MediaType]string{
		MediaTypeManifest:               "application/vnd.paca.image.v1+json",
		MediaTypeConfig:                 "application/vnd.paca.config.v1+json",
		MediaTypeRootfsLayer:            "application/vnd.paca.rootfs.layer.v1.tar+gzip",
		MediaTypeRootfsChunk:            "application/vnd.paca.rootfs.chunk.v1+gzip",
		MediaTypeRootfsIncremental:      "application/vnd.paca.rootfs.incremental.v1.tar+gzip",
		MediaTypeRootfsIncrementalChunk: "application/vnd.paca.rootfs.incremental.chunk.v1+gzip",
		MediaTypeCacheSnar:              "application/vnd.paca.cache.snar",
		MediaTypeDiskChunk:              "application/vnd.paca.disk.chunk.v1",
		MediaTypeDiskChunkGzip:          "application/vnd.paca.disk.chunk.v1+gzip",
		MediaTypeNVRAM:                  "application/vnd.paca.nvram.v1",
		MediaTypeAgent:                  "application/vnd.paca.agent.v1+json",
		MediaTypePolicy:                 "application/vnd.paca.policy.v1+yaml",
		MediaTypeVHDXChunk:              "application/vnd.paca.vhdx.chunk.v1",
		MediaTypeVHDXChunkGzip:          "application/vnd.paca.vhdx.chunk.v1+gzip",
	}
	for mediaType, expected := range want {
		if string(mediaType) != expected {
			t.Fatalf("media type = %q, want %q", mediaType, expected)
		}
	}
}

func TestAnnotationContract(t *testing.T) {
	want := map[string]string{
		AnnotationRole:               "org.paca.role",
		AnnotationDisk:               "org.paca.disk",
		AnnotationOffset:             "org.paca.offset",
		AnnotationLayer:              "org.paca.layer",
		AnnotationChunking:           "org.paca.chunking",
		AnnotationDiskSize:           "org.paca.disk-size",
		AnnotationUncompressedSize:   "org.paca.uncompressed-size",
		AnnotationUncompressedDigest: "org.paca.uncompressed-digest",
		AnnotationSnapshotKind:       "org.paca.snapshot.kind",
		AnnotationSnapshotParent:     "org.paca.snapshot.parent",
		AnnotationSnapshotSnar:       "org.paca.snapshot.snar",
		AnnotationPacafile:           "org.paca.pacafile",
		AnnotationBuilder:            "org.paca.builder",
		AnnotationBuilderVersion:     "org.paca.builder-version",
		AnnotationBase:               "org.paca.base",
		AnnotationContext:            "org.paca.context",
		AnnotationPolicy:             "org.paca.policy",
	}
	for got, expected := range want {
		if got != expected {
			t.Fatalf("annotation = %q, want %q", got, expected)
		}
	}
}

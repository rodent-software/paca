package image

import (
	"context"
	"fmt"

	"rodent.software/paca/internal/oci"
)

// BlobUploader is the registry side of a push.
type BlobUploader interface {
	UploadBlob(ctx context.Context, digest oci.Digest, data []byte) (bool, error)
	PutManifest(ctx context.Context, data []byte, name, mediaType string) (oci.Digest, error)
}

// PushOutcome reports what an image push did.
type PushOutcome struct {
	Digest   oci.Digest
	Uploaded int
	Skipped  int
	Bytes    int64
}

// Push uploads a local image's blobs and manifest. The store must already have
// every referenced blob; image assembly leaves them there.
func Push(ctx context.Context, img Image, target oci.Reference, store *oci.ContentStore, remote BlobUploader, log func(string)) (PushOutcome, error) {
	if img.Manifest == nil || len(img.ManifestBytes) == 0 {
		return PushOutcome{}, fmt.Errorf("image %s has no manifest.json", img.Name)
	}
	if log == nil {
		log = func(string) {}
	}
	digest := oci.FromBytes(img.ManifestBytes)
	if pinned := target.Digest; pinned != nil && *pinned != digest {
		return PushOutcome{}, oci.MismatchError{Expected: *pinned, Actual: digest}
	}
	descriptors := make([]oci.Descriptor, 0, 1+len(img.Manifest.Layers))
	if img.Manifest.Config != nil {
		descriptors = append(descriptors, *img.Manifest.Config)
	}
	descriptors = append(descriptors, img.Manifest.Layers...)

	seen := make(map[oci.Digest]bool)
	outcome := PushOutcome{}
	for index, descriptor := range descriptors {
		blobDigest, err := oci.ParseDigest(descriptor.Digest)
		if err != nil {
			return PushOutcome{}, fmt.Errorf("invalid blob digest %s: %w", descriptor.Digest, err)
		}
		if seen[blobDigest] {
			continue
		}
		seen[blobDigest] = true
		data, err := store.Data(blobDigest)
		if err != nil {
			return PushOutcome{}, err
		}
		if data == nil {
			return PushOutcome{}, fmt.Errorf("blob %s is missing locally", blobDigest)
		}
		if actual := oci.FromBytes(data); actual != blobDigest {
			return PushOutcome{}, oci.MismatchError{Expected: blobDigest, Actual: actual}
		}
		sent, err := remote.UploadBlob(ctx, blobDigest, data)
		if err != nil {
			return PushOutcome{}, err
		}
		if sent {
			outcome.Uploaded++
			outcome.Bytes += int64(len(data))
		} else {
			outcome.Skipped++
		}
		log(fmt.Sprintf("blob %d/%d %s %s", index+1, len(descriptors), blobDigest,
			map[bool]string{true: "uploaded", false: "already present"}[sent]))
	}
	mediaType := img.Manifest.MediaType
	if mediaType == "" {
		mediaType = oci.MediaTypeOCIManifest
	}
	name := target.ReferenceOrTag()
	pushed, err := remote.PutManifest(ctx, img.ManifestBytes, name, mediaType)
	if err != nil {
		return PushOutcome{}, err
	}
	outcome.Digest = pushed
	return outcome, nil
}

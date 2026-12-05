package oci

import (
	"context"
	"fmt"
)

// BlobSource returns the bytes of one blob.
type BlobSource interface {
	Blob(ctx context.Context, digest Digest, size int64) ([]byte, error)
}

// BlobFetcher downloads a blob when it is not already local.
type BlobFetcher interface {
	FetchBlob(ctx context.Context, digest Digest, expectedSize int64) ([]byte, error)
}

// CachingBlobSource prefers the local content store and caches registry
// downloads. Every path verifies the digest.
type CachingBlobSource struct {
	Store  *ContentStore
	Remote BlobFetcher
}

func (s *CachingBlobSource) Blob(ctx context.Context, digest Digest, size int64) ([]byte, error) {
	if s.Store != nil {
		if data, err := s.Store.Data(digest); err != nil {
			return nil, err
		} else if data != nil {
			return data, nil
		}
	}
	if s.Remote == nil {
		return nil, fmt.Errorf("blob %s is not local and there is no remote", digest)
	}
	data, err := s.Remote.FetchBlob(ctx, digest, size)
	if err != nil {
		return nil, err
	}
	if s.Store != nil {
		if _, err := s.Store.PutExpecting(data, digest); err != nil {
			return nil, err
		}
	}
	return data, nil
}

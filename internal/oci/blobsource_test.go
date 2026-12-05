package oci

import (
	"context"
	"testing"
)

type countingFetcher struct {
	data  []byte
	calls int
}

func (f *countingFetcher) FetchBlob(context.Context, Digest, int64) ([]byte, error) {
	f.calls++
	return f.data, nil
}

func TestCachingBlobSource(t *testing.T) {
	store, err := NewContentStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte("cached")
	fetcher := &countingFetcher{data: payload}
	source := &CachingBlobSource{Store: store, Remote: fetcher}
	digest := FromBytes(payload)
	for i := 0; i < 2; i++ {
		got, err := source.Blob(context.Background(), digest, int64(len(payload)))
		if err != nil || string(got) != string(payload) {
			t.Fatalf("Blob = %q, %v", got, err)
		}
	}
	if fetcher.calls != 1 {
		t.Fatalf("fetcher calls = %d, want 1", fetcher.calls)
	}
	if !store.Contains(digest) {
		t.Fatal("downloaded blob was not cached")
	}
}

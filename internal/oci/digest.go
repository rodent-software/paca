// Package oci contains the portable OCI image model and content store.
package oci

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"strings"
)

// Digest is a content digest. Paca currently understands sha256 only.
type Digest struct {
	Algorithm string
	Hex       string
}

// ParseDigest parses sha256:<64 lowercase hex>. The algorithm is
// case-insensitive; the encoded value is normalized to lowercase.
func ParseDigest(text string) (Digest, error) {
	algorithm, encoded, ok := strings.Cut(strings.TrimSpace(text), ":")
	if !ok {
		return Digest{}, fmt.Errorf("invalid digest %q: missing algorithm", text)
	}
	algorithm = strings.ToLower(algorithm)
	encoded = strings.ToLower(encoded)
	if algorithm != "sha256" {
		return Digest{}, fmt.Errorf("unsupported digest algorithm %q", algorithm)
	}
	if len(encoded) != 64 {
		return Digest{}, fmt.Errorf("invalid sha256 digest %q: want 64 hex characters", text)
	}
	if _, err := hex.DecodeString(encoded); err != nil {
		return Digest{}, fmt.Errorf("invalid sha256 digest %q: %w", text, err)
	}
	return Digest{Algorithm: algorithm, Hex: encoded}, nil
}

// FromBytes hashes data as sha256.
func FromBytes(data []byte) Digest {
	sum := sha256.Sum256(data)
	return Digest{Algorithm: "sha256", Hex: hex.EncodeToString(sum[:])}
}

// FromReader hashes a stream as sha256.
func FromReader(r io.Reader) (Digest, error) {
	h := sha256.New()
	if _, err := io.Copy(h, r); err != nil {
		return Digest{}, err
	}
	return Digest{Algorithm: "sha256", Hex: hex.EncodeToString(h.Sum(nil))}, nil
}

// FromFile hashes a file without loading it into memory.
func FromFile(path string) (Digest, error) {
	f, err := os.Open(path)
	if err != nil {
		return Digest{}, err
	}
	defer f.Close()
	return FromReader(f)
}

func (d Digest) String() string { return d.Algorithm + ":" + d.Hex }

// Matches reports whether data hashes to d.
func (d Digest) Matches(data []byte) bool { return FromBytes(data) == d }

// Empty reports whether d is the zero digest.
func (d Digest) Empty() bool { return d.Algorithm == "" && d.Hex == "" }

// MismatchError reports a digest verification failure.
type MismatchError struct {
	Expected Digest
	Actual   Digest
}

func (e MismatchError) Error() string {
	return fmt.Sprintf("digest mismatch: expected %s, got %s", e.Expected, e.Actual)
}

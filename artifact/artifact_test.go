package artifact

import (
	"errors"
	"strings"
	"testing"
)

func TestDigestRoundTripAndValidation(t *testing.T) {
	t.Parallel()
	const hexDigest = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	digest := FromBytes([]byte("hello"))
	if digest.String() != "sha256:"+digest.Hex() {
		t.Fatalf("String/Hex disagree: %q %q", digest.String(), digest.Hex())
	}
	if digest.Hex() == hexDigest {
		t.Fatal("unexpected digest of hello")
	}
	if got := FromBytes([]byte("hello")); got != digest {
		t.Fatalf("FromBytes is not deterministic: %q != %q", got, digest)
	}
	fromReader, err := FromReader(strings.NewReader("hello"))
	if err != nil || fromReader != digest {
		t.Fatalf("FromReader = %q, %v; want %q", fromReader, err, digest)
	}
	if _, err := FromReader(errorReader{}); err == nil {
		t.Fatal("FromReader accepted a failing reader")
	}
	if got, err := ParseDigest("sha256:" + hexDigest); err != nil || got.Hex() != hexDigest {
		t.Fatalf("ParseDigest valid = %q, %v", got, err)
	}
	for _, bad := range []string{
		"",
		hexDigest,
		"sha512:" + hexDigest,
		"sha256:abc",
		"sha256:" + strings.Repeat("z", 64),
		"sha256:" + hexDigest + "00",
	} {
		if _, err := ParseDigest(bad); err == nil {
			t.Errorf("ParseDigest(%q) accepted an invalid digest", bad)
		}
	}
	if got := (Digest("sha256:" + hexDigest)).Hex(); got != hexDigest {
		t.Fatalf("Hex = %q", got)
	}
}

type errorReader struct{}

func (errorReader) Read([]byte) (int, error) { return 0, errors.New("read failed") }

func TestValidateName(t *testing.T) {
	t.Parallel()
	for _, valid := range []string{
		"alpine-3.22.8",
		"my_image.v1",
		"A",
		"0",
		strings.Repeat("a", 128),
	} {
		if err := ValidateName(valid); err != nil {
			t.Errorf("ValidateName(%q) = %v", valid, err)
		}
	}
	for _, invalid := range []string{
		"",
		strings.Repeat("a", 129),
		"has space",
		"has/slash",
		"has:colon",
		"@tag",
		"-leading",
		".leading",
		"_leading",
		"caf\u00e9",
		"with\nnewline",
	} {
		if err := ValidateName(invalid); err == nil {
			t.Errorf("ValidateName(%q) accepted invalid name", invalid)
		}
	}
}

func TestConfigDiskFormatAndPlatform(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		cfg  Config
		want string
	}{
		{"explicit wins", Config{OS: "windows", DiskFormat: "raw"}, "raw"},
		{"windows default", Config{OS: "windows"}, "vhdx"},
		{"linux default", Config{OS: "linux"}, "rootfs"},
		{"darwin default", Config{OS: "darwin"}, "raw"},
		{"unknown default", Config{OS: "plan9"}, "raw"},
	} {
		if got := tc.cfg.EffectiveDiskFormat(); got != tc.want {
			t.Errorf("%s: EffectiveDiskFormat = %q, want %q", tc.name, got, tc.want)
		}
	}
	if !(Config{OS: "darwin"}).IsMacOS() || (Config{OS: "linux"}).IsMacOS() {
		t.Fatal("IsMacOS does not match Config.OS")
	}
	platform := Platform{OS: "linux", Arch: "arm64"}
	if platform.String() != "linux/arm64" {
		t.Fatalf("Platform.String = %q", platform.String())
	}
	if (Display{Width: 1280, Height: 800}).Width != 1280 {
		t.Fatal("Display field lost")
	}
}

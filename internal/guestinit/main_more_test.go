//go:build linux

package guestinit

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestSplitLayersAndDefaultPrefix(t *testing.T) {
	got := splitLayers(" base.tar.gz, ,overlay.tar.gz,  ")
	if !reflect.DeepEqual(got, []string{"base.tar.gz", "overlay.tar.gz"}) {
		t.Fatalf("splitLayers = %#v", got)
	}
	if got := splitLayers(" , "); len(got) != 0 {
		t.Fatalf("empty splitLayers = %#v", got)
	}
	if got := withDefaultPrefix("192.168.127.2"); got != "192.168.127.2/24" {
		t.Fatalf("withDefaultPrefix = %q", got)
	}
	if got := withDefaultPrefix("192.168.127.2/16"); got != "192.168.127.2/16" {
		t.Fatalf("withDefaultPrefix kept slash wrong: %q", got)
	}
}

func TestCmdlineHelpers(t *testing.T) {
	data := "console=ttyS0 paca.agent=1 paca.net=1 paca.vsock_port=2048 paca.empty="
	if got := cmdlineStringFrom(data, "paca.agent", "0"); got != "1" {
		t.Fatalf("cmdlineStringFrom = %q", got)
	}
	if got := cmdlineStringFrom(data, "paca.missing", "fallback"); got != "fallback" {
		t.Fatalf("cmdlineStringFrom fallback = %q", got)
	}
	if got := cmdlineStringFrom(data, "paca.empty", "fallback"); got != "" {
		t.Fatalf("cmdlineStringFrom empty = %q", got)
	}
	if got := cmdlineIntFrom(data, "paca.vsock_port", 1024); got != 2048 {
		t.Fatalf("cmdlineIntFrom = %d", got)
	}
	for _, value := range []string{"", "0", "-1", "nan"} {
		if got := cmdlineIntFrom("paca.vsock_port="+value, "paca.vsock_port", 1024); got != 1024 {
			t.Errorf("cmdlineIntFrom(%q) = %d, want fallback", value, got)
		}
	}
	if got := cmdlineString("paca.missing_key_for_test", "fallback"); got != "fallback" {
		t.Fatalf("cmdlineString = %q", got)
	}
	if got := cmdlineInt("paca.missing_key_for_test", 7); got != 7 {
		t.Fatalf("cmdlineInt = %d", got)
	}
}

func TestResolvConfContent(t *testing.T) {
	got := resolvConfContent(" 192.168.127.1 , , 8.8.8.8 ")
	want := "nameserver 192.168.127.1\nnameserver 8.8.8.8\n"
	if got != want {
		t.Fatalf("resolvConfContent = %q, want %q", got, want)
	}
	if got := resolvConfContent(" , "); got != "" {
		t.Fatalf("empty resolvConfContent = %q", got)
	}
}

func TestHasExt4Superblock(t *testing.T) {
	dir := t.TempDir()
	if hasExt4Superblock(filepath.Join(dir, "missing")) {
		t.Fatal("missing device reported an ext4 superblock")
	}
	short := filepath.Join(dir, "short")
	if err := os.WriteFile(short, []byte("short"), 0o644); err != nil {
		t.Fatal(err)
	}
	if hasExt4Superblock(short) {
		t.Fatal("short file reported an ext4 superblock")
	}
	device := filepath.Join(dir, "scratch.ext4")
	data := make([]byte, 1024+58)
	data[1024+56] = 0x53
	data[1024+57] = 0xEF
	if err := os.WriteFile(device, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if !hasExt4Superblock(device) {
		t.Fatal("ext4 magic was not recognized")
	}
	data[1024+57] = 0
	if err := os.WriteFile(device, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if hasExt4Superblock(device) {
		t.Fatal("wrong magic was accepted")
	}
}

func TestMountArchivedSharesValidation(t *testing.T) {
	share := t.TempDir()
	root := t.TempDir()
	if err := mountArchivedShares(share, root); err != nil {
		t.Fatalf("missing share spec = %v", err)
	}
	spec := filepath.Join(share, plan9ShareSpecName)
	if err := os.WriteFile(spec, []byte("{not-json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := mountArchivedShares(share, root); err == nil {
		t.Fatal("invalid JSON was accepted")
	}
	for name, content := range map[string]string{
		"bad mount": `{"shares":[{"tag":"data","port":1,"mountPoint":"relative"}]}`,
		"no tag":    `{"shares":[{"port":1,"mountPoint":"/cache"}]}`,
		"no port":   `{"shares":[{"tag":"data","port":0,"mountPoint":"/cache"}]}`,
	} {
		if err := os.WriteFile(spec, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := mountArchivedShares(share, root); err == nil {
			t.Errorf("%s: invalid spec was accepted", name)
		}
	}
}

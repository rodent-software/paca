//go:build darwin && cgo

package vz

import (
	"context"
	"strings"
	"testing"
)

func TestInstallMacOSValidatesInputs(t *testing.T) {
	if _, err := InstallMacOS(context.Background(), InstallMacOSOptions{}); err == nil ||
		!strings.Contains(err.Error(), "required") {
		t.Fatalf("missing paths error = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := InstallMacOS(ctx, InstallMacOSOptions{
		RestoreImagePath: "/tmp/restore.ipsw",
		DiskPath:         "/tmp/disk.img",
		NVRAMPath:        "/tmp/nvram.bin",
	}); err != context.Canceled {
		t.Fatalf("cancelled install error = %v", err)
	}
}

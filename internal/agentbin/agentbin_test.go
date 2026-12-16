package agentbin

import (
	"errors"
	"strings"
	"testing"
)

func TestPlatforms(t *testing.T) {
	if len(All()) != 5 || Darwin.Filename() != "paca-agent" || Windows.Filename() != "paca-agent.exe" || WindowsARM64.Filename() != "paca-agent.exe" {
		t.Fatalf("platforms = %+v", All())
	}
	if err := LinuxAMD64.Validate(); err != nil {
		t.Fatalf("linux/amd64 was rejected: %v", err)
	}
	if err := WindowsARM64.Validate(); err != nil {
		t.Fatalf("windows/arm64 was rejected: %v", err)
	}
	if err := (Platform{OS: "linux", Arch: "riscv64"}).Validate(); err == nil {
		t.Fatal("linux/riscv64 agent was accepted")
	}
}

func TestStubWhenNotEmbedded(t *testing.T) {
	if Available() {
		t.Skip("test binary was built with embedded agents")
	}
	_, err := Darwin.Binary()
	if !errors.Is(err, ErrNotEmbedded) || !strings.Contains(err.Error(), "not embedded") {
		t.Fatalf("error = %v", err)
	}
}

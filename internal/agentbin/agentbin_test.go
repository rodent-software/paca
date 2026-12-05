package agentbin

import (
	"errors"
	"strings"
	"testing"
)

func TestPlatforms(t *testing.T) {
	if len(All()) != 2 || Darwin.Filename() != "paca-agent" || Windows.Filename() != "paca-agent.exe" {
		t.Fatalf("platforms = %+v", All())
	}
	if err := (Platform{OS: "linux", Arch: "amd64"}).Validate(); err == nil {
		t.Fatal("linux agent was accepted")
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

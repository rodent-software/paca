// Package agentbin exposes the guest agents embedded in a release build.
//
// Embedding is opt-in so a plain `go build` and `go test ./...` work from a
// clean checkout. Release builds run Scripts/build-agents.sh, which creates the
// binaries and builds the host with the paca_embedded_agents tag.
package agentbin

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Platform identifies one guest agent.
type Platform struct {
	OS   string
	Arch string
}

var (
	Darwin  = Platform{OS: "darwin", Arch: "arm64"}
	Windows = Platform{OS: "windows", Arch: "amd64"}
)

// All returns the embedded guest-agent platforms.
func All() []Platform { return []Platform{Darwin, Windows} }

// ErrNotEmbedded means this binary was built without the guest agents.
var ErrNotEmbedded = errors.New("guest agents are not embedded in this build")

// Filename is the guest-visible agent name.
func (p Platform) Filename() string {
	if p.OS == "windows" {
		return "paca-agent.exe"
	}
	return "paca-agent"
}

func (p Platform) String() string { return p.OS + "/" + p.Arch }

// Validate rejects platforms Paca does not ship agents for.
func (p Platform) Validate() error {
	if p != Darwin && p != Windows {
		return fmt.Errorf("unsupported guest agent platform %s", p)
	}
	return nil
}

// Binary returns the embedded agent bytes.
func (p Platform) Binary() ([]byte, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	return binary(p)
}

// Extract writes the embedded agent to path with executable permissions.
func (p Platform) Extract(path string) error {
	data, err := p.Binary()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	temp, err := os.CreateTemp(dir, ".paca-agent-*")
	if err != nil {
		return err
	}
	tempName := temp.Name()
	defer os.Remove(tempName)
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Chmod(0o755); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	_ = os.Remove(path)
	return os.Rename(tempName, path)
}

// Available reports whether this build carries the agents.
func Available() bool { return available() }

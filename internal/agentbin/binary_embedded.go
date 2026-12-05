//go:build paca_embedded_agents

package agentbin

import _ "embed"

//go:embed bin/paca-agent-darwin-arm64
var darwinAgent []byte

//go:embed bin/paca-agent-windows-amd64.exe
var windowsAgent []byte

func binary(platform Platform) ([]byte, error) {
	switch platform {
	case Darwin:
		return darwinAgent, nil
	case Windows:
		return windowsAgent, nil
	default:
		return nil, platform.Validate()
	}
}

func available() bool { return true }

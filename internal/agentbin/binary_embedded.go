//go:build paca_embedded_agents

package agentbin

import _ "embed"

//go:embed bin/paca-agent-darwin-arm64
var darwinAgent []byte

//go:embed bin/paca-agent-windows-amd64.exe
var windowsAgent []byte

//go:embed bin/paca-agent-linux-amd64
var linuxAMD64Agent []byte

//go:embed bin/paca-agent-linux-arm64
var linuxARM64Agent []byte

func binary(platform Platform) ([]byte, error) {
	switch platform {
	case Darwin:
		return darwinAgent, nil
	case Windows:
		return windowsAgent, nil
	case LinuxAMD64:
		return linuxAMD64Agent, nil
	case LinuxARM64:
		return linuxARM64Agent, nil
	default:
		return nil, platform.Validate()
	}
}

func available() bool { return true }

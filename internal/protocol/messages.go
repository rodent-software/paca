package protocol

type Hello struct {
	ProtocolVersion int    `json:"protocolVersion"`
	Service         string `json:"service"`
	UID             uint32 `json:"uid"`
	PID             int32  `json:"pid"`
}

type ExecRequest struct {
	Command     []string          `json:"command"`
	Cwd         string            `json:"cwd,omitempty"`
	Environment map[string]string `json:"environment,omitempty"`
	Stdin       bool              `json:"stdin,omitempty"`
	User        string            `json:"user,omitempty"`
}

type SignalMessage struct {
	Signal int32 `json:"signal"`
}

// DialRequest asks the guest agent to connect to a loopback TCP port.
type DialRequest struct {
	Port uint16 `json:"port"`
}

type StatusMessage struct {
	Name      string  `json:"name"`
	Image     string  `json:"image"`
	PID       int32   `json:"pid"`
	AgentPort uint32  `json:"agentPort"`
	Running   bool    `json:"running"`
	Ready     bool    `json:"ready"`
	GuestIP   *string `json:"guestIP,omitempty"`
}

type PIDMessage struct {
	PID int32 `json:"pid"`
}

type StartMessage struct {
	Command     []string          `json:"command"`
	Cwd         string            `json:"cwd,omitempty"`
	Environment map[string]string `json:"environment,omitempty"`
	Stdout      string            `json:"stdout"`
	Stderr      string            `json:"stderr"`
	User        string            `json:"user,omitempty"`
}

type StartedMessage struct {
	PID *int32 `json:"pid"`
}

type NetworkMessage struct {
	Address *string  `json:"address"`
	Errors  []string `json:"errors,omitempty"`
}

type ExitMessage struct {
	Status int32 `json:"status"`
}

type ErrorMessage struct {
	Message string `json:"message"`
}

// SnapshotMessage asks a Windows VM host to save paused HCS state and stop.
type SnapshotMessage struct {
	StatePath string `json:"statePath"`
}

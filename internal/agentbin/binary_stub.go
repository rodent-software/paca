//go:build !paca_embedded_agents

package agentbin

func binary(Platform) ([]byte, error) { return nil, ErrNotEmbedded }

func linuxInitAMD64Binary() ([]byte, error) { return nil, ErrNotEmbedded }

func linuxNetAMD64Binary() ([]byte, error) { return nil, ErrNotEmbedded }

func available() bool { return false }

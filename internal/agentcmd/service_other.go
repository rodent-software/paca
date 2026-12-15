//go:build !windows

package agentcmd

func maybeRunService(uint32, bool) (bool, error) { return false, nil }

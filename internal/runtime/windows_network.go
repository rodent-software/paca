//go:build windows

package runtime

import (
	"fmt"
	"strings"
	"time"

	"rodent.software/paca/internal/hcn"
)

func validateWindowsNetwork(network string) (string, error) {
	switch network {
	case "", "none":
		return "none", nil
	case "nat":
		return "nat", nil
	default:
		return "", fmt.Errorf("network %q is not supported for Windows guests; use none or nat", network)
	}
}

func newWindowsMACAddress() (string, error) {
	return hcn.NewMACAddress()
}

func prepareWindowsNATEndpoint(homeDir, runName, mac string) (hcn.EndpointInfo, error) {
	endpoint, err := hcn.CreateNATEndpoint(homeDir, runName, mac)
	if err != nil {
		return hcn.EndpointInfo{}, fmt.Errorf("create NAT endpoint: %w", err)
	}
	return endpoint, nil
}

func deleteWindowsRunEndpoint(endpointID, networkID string) error {
	if strings.TrimSpace(networkID) != "" {
		var lastErr error
		for attempt := 0; attempt < 50; attempt++ {
			if err := hcn.DeletePolicyNATEndpoint(endpointID, networkID); err != nil {
				lastErr = err
				time.Sleep(100 * time.Millisecond)
				continue
			}
			return nil
		}
		return lastErr
	}
	return deleteWindowsNATEndpoint(endpointID)
}

func deleteWindowsNATEndpoint(endpointID string) error {
	if strings.TrimSpace(endpointID) == "" {
		return nil
	}
	var lastErr error
	for attempt := 0; attempt < 50; attempt++ {
		if err := hcn.DeleteNATEndpoint(endpointID); err != nil {
			lastErr = err
			time.Sleep(100 * time.Millisecond)
			continue
		}
		return nil
	}
	return lastErr
}

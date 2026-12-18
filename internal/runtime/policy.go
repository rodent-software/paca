package runtime

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/netpolicy"
	"rodent.software/paca/internal/run"
)

const (
	policySnapshotName = "network-policy.json"
	networkLogName     = "network.jsonl"
)

// preparePolicy loads and snapshots a run's effective policy before boot.
func preparePolicy(sources []string, network, runDir string) (*netpolicy.Policy, error) {
	if len(sources) == 0 {
		return nil, nil
	}
	if network != "nat" {
		return nil, errors.New("--policy requires --network nat; --network none has no network")
	}
	policy, err := netpolicy.Load(sources)
	if err != nil {
		return nil, err
	}
	if err := policy.SaveSnapshot(filepath.Join(runDir, policySnapshotName)); err != nil {
		return nil, fmt.Errorf("save network policy: %w", err)
	}
	return policy, nil
}

// loadRunPolicy reads the policy snapshot recorded for a named run.
func loadRunPolicy(runDir string, state run.State) (*netpolicy.Policy, error) {
	path := filepath.Join(runDir, policySnapshotName)
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			if state.NetworkPolicy != "" {
				return nil, errors.New("run network policy snapshot is missing")
			}
			return nil, nil
		}
		return nil, err
	}
	policy, err := netpolicy.LoadSnapshot(path)
	if err != nil {
		return nil, err
	}
	if state.NetworkPolicy != "" && state.NetworkPolicy != policy.Digest {
		return nil, errors.New("run network policy does not match its state digest")
	}
	return policy, nil
}

func applyPolicyState(state *run.State, policy *netpolicy.Policy, runDir string) {
	if policy == nil {
		return
	}
	state.NetworkPolicy = policy.Digest
	state.NetworkLog = filepath.Join(runDir, networkLogName)
}

// preserveNetworkLog keeps the policy log of a one-shot run after its temporary
// run directory is removed.
func preserveNetworkLog(homeDir, runDir, runName string, logf func(string)) {
	source := filepath.Join(runDir, networkLogName)
	data, err := os.ReadFile(source)
	if err != nil {
		return
	}
	dir := home.AuditNetwork(homeDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	destination := filepath.Join(dir, runName+".jsonl")
	if err := os.WriteFile(destination, data, 0o600); err != nil {
		return
	}
	if logf != nil {
		logf("network log " + destination)
	}
}

// NetworkLogPath returns the decision log path of a named run.
func NetworkLogPath(homeDir, name string) (string, error) {
	state, err := run.Find(home.Runs(homeDir), name)
	if err != nil {
		return "", err
	}
	if state.NetworkLog != "" {
		return state.NetworkLog, nil
	}
	path := filepath.Join(state.RunDirectory, networkLogName)
	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	return "", fmt.Errorf("run %s has no network log (no --policy was used)", name)
}

package runtime

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/netpolicy"
	"rodent.software/paca/internal/run"
)

const (
	policySnapshotName = "network-policy.json"
	networkLogName     = "network.jsonl"
)

// preparePolicy loads and snapshots a run's explicit policy before boot. It
// keeps the no-image default used by callers that have no image yet.
func preparePolicy(sources []string, network, runDir string) (*netpolicy.Policy, error) {
	return preparePolicyForImage(image.Image{}, sources, network, runDir, false)
}

// preparePolicyForImage resolves the effective policy for a run. An image's
// embedded default policy is the lowest-precedence layer and applies whenever
// networking is enabled; explicit --policy sources are layered above it. Deny
// rules and restrictive defaults in any layer remain binding.
func preparePolicyForImage(img image.Image, sources []string, network, runDir string, noImagePolicy bool) (*netpolicy.Policy, error) {
	if network != "nat" {
		if len(sources) > 0 {
			return nil, errors.New("--policy requires --network nat; --network none has no network")
		}
		return nil, nil
	}
	var policies []*netpolicy.Policy
	if !noImagePolicy && len(img.Policy) > 0 {
		imagePolicy, err := netpolicy.LoadData(img.Policy, "image:"+img.PolicyDigest())
		if err != nil {
			return nil, fmt.Errorf("image default policy: %w", err)
		}
		policies = append(policies, imagePolicy)
	}
	if len(sources) > 0 {
		explicit, err := netpolicy.Load(sources)
		if err != nil {
			return nil, err
		}
		policies = append(policies, explicit)
	}
	if len(policies) == 0 {
		return nil, nil
	}
	policy := netpolicy.Merge(policies...)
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

package build

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/secretstore"
	"rodent.software/paca/pacafile"
)

// Preflight validates the host-side Pacafile inputs before a build touches the
// artifact store or boots a VM. `paca build --check` uses it directly; normal
// builds call the same checks from their builders.
func Preflight(plan pacafile.Plan, secretSources map[string]string, homeDir string) error {
	if err := pacafile.CheckFiles(plan.File); err != nil {
		return err
	}
	return validateSecretInputs(plan, secretSources, homeDir)
}

func preflightBuild(plan pacafile.Plan, secretSources map[string]string, homeDir string) error {
	return Preflight(plan, secretSources, homeDir)
}

func validateSecretInputs(plan pacafile.Plan, secretSources map[string]string, homeDir string) error {
	declared := make(map[string]bool, len(plan.File.Build.Secrets))
	for _, secret := range plan.File.Build.Secrets {
		declared[secret.ID] = true
	}
	unknown := make([]string, 0)
	for id := range secretSources {
		if !declared[id] {
			unknown = append(unknown, id)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return fmt.Errorf("unknown --secret id %q: declare it under build.secrets first", unknown[0])
	}
	for _, secret := range plan.File.Build.Secrets {
		spec, ok := secretSources[secret.ID]
		if !ok || strings.TrimSpace(spec) == "" {
			return fmt.Errorf("secret %q has no --secret source", secret.ID)
		}
		if err := checkSecretSource(spec, homeDir); err != nil {
			return fmt.Errorf("secret %q: %w", secret.ID, err)
		}
	}
	return nil
}

// checkSecretSource validates that a declared secret source is usable without
// executing command sources. Runtime staging resolves the value when the guest
// starts.
func checkSecretSource(spec string, homeDirs ...string) error {
	homeDir := ""
	if len(homeDirs) > 0 {
		homeDir = strings.TrimSpace(homeDirs[0])
	}
	if homeDir == "" {
		var err error
		homeDir, err = home.Dir()
		if err != nil {
			return err
		}
	}
	if err := secretstore.ValidateSource(context.Background(), homeDir, spec); err != nil {
		return fmt.Errorf("secret source: %w", err)
	}
	return nil
}

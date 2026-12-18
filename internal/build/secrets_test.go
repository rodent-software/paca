package build

import (
	"testing"

	"rodent.software/paca/pacafile"
)

func TestBuildSecretSpecsAndStageIsNoCopy(t *testing.T) {
	plan := pacafile.Plan{}
	plan.File.Build.Secrets = []pacafile.Secret{{ID: "token", Target: "/run/secrets/token"}}
	specs, err := buildSecretSpecs(plan, map[string]string{"token": "store:token"})
	if err != nil || len(specs) != 1 || specs[0].Source != "store:token" || specs[0].Target != "/run/secrets/token" {
		t.Fatalf("buildSecretSpecs = %+v, %v", specs, err)
	}
	if _, err := buildSecretSpecs(plan, nil); err == nil {
		t.Fatal("missing source accepted")
	}
	cleanup, err := stageSecrets(t.TempDir(), "missing-guest", []string{"token"}, map[string]string{"token": "/run/secrets/token"}, map[string]string{"token": "env:SHOULD_NOT_BE_READ"}, nil)
	if err != nil || cleanup != nil {
		t.Fatalf("stageSecrets cleanup=%v, err=%v", cleanup != nil, err)
	}
	if _, err := stageSecrets(t.TempDir(), "missing-guest", []string{"unknown"}, nil, nil, nil); err == nil {
		t.Fatal("unknown secret id accepted")
	}
}

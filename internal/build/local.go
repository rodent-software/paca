package build

import (
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"rodent.software/paca/artifact"
	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/pacafile"
)

// loadLocalBase opens the already-built host-local image named by from. Every
// image is defined by a PacaFile and built on the host; there is no remote
// fetch here.
func loadLocalBase(plan pacafile.Plan, homeDir string) (string, image.Image, artifact.Digest, error) {
	name := plan.File.From
	img, err := image.Load(home.ImageDir(homeDir, name))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", image.Image{}, "", fmt.Errorf("base image %q is not built locally; build its PacaFile on this host first (for example `paca build -f %s.Pacafile`)", name, name)
		}
		return "", image.Image{}, "", fmt.Errorf("load base image %s: %w", name, err)
	}
	return name, img, img.Identity(), nil
}

// applyImageDefaults records the Pacafile image: block in the built image's
// config. These are runtime defaults, not build-step settings.
func applyImageDefaults(config *image.Config, defaults pacafile.Image) error {
	if len(defaults.Env) == 0 && defaults.Workdir == "" && defaults.User == "" &&
		len(defaults.Entrypoint) == 0 && len(defaults.Cmd) == 0 {
		return nil
	}
	process := config.Process
	if process == nil {
		process = &artifact.Process{}
		config.Process = process
	}
	if len(defaults.Env) > 0 {
		merged := map[string]string{}
		for _, entry := range process.Env {
			if key, value, ok := strings.Cut(entry, "="); ok {
				merged[key] = value
			}
		}
		for key, value := range defaults.Env {
			merged[key] = value
		}
		keys := make([]string, 0, len(merged))
		for key := range merged {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		process.Env = make([]string, 0, len(keys))
		for _, key := range keys {
			process.Env = append(process.Env, key+"="+merged[key])
		}
	}
	if defaults.Workdir != "" {
		process.WorkingDir = defaults.Workdir
	}
	if defaults.User != "" {
		process.User = defaults.User
	}
	if len(defaults.Entrypoint) > 0 {
		process.Entrypoint = append([]string(nil), defaults.Entrypoint...)
	}
	if len(defaults.Cmd) > 0 {
		process.Cmd = append([]string(nil), defaults.Cmd...)
	}
	return nil
}

// publishBuild writes the build result into <home>/vms/<target> directly and
// returns the image identity digest and target name.
func publishBuild(plan pacafile.Plan, homeDir string, built image.Image, policyData []byte, baseDigest, contextDigest artifact.Digest, log io.Writer) (string, artifact.Digest, error) {
	if log == nil {
		log = io.Discard
	}
	config := built.Config
	if err := applyImageDefaults(&config, plan.File.Image); err != nil {
		return "", "", err
	}
	policyDigest := ""
	if len(policyData) > 0 {
		policyDigest = artifact.FromBytes(policyData).String()
	}
	builder, builderVersion := builderProvenance(plan)
	source := image.Source{
		Name:             plan.Target,
		Definition:       plan.File.Name,
		DefinitionDigest: plan.File.Digest.String(),
		Base:             lockBase(plan, baseDigest),
		Builder:          builder,
		BuilderVersion:   builderVersion,
		Context:          "",
		PolicyDigest:     policyDigest,
		BuiltAt:          time.Now().UTC().Format(time.RFC3339),
	}
	if contextDigest != "" {
		source.Context = contextDigest.String()
	}
	// Use the agent marker without a volatile install time when the build did
	// not intentionally change it.
	agent := outputAgent(built)
	_, digest, err := image.Publish(homeDir, built, image.PublishOptions{
		Config: &config,
		Agent:  agent,
		Policy: policyData,
		Source: source,
	})
	if err != nil {
		return "", "", fmt.Errorf("publish image %s: %w", plan.Target, err)
	}
	return plan.Target, digest, nil
}

func outputPolicy(plan pacafile.Plan, built image.Image) ([]byte, artifact.Digest, error) {
	data, _, err := pacafile.ResolvePolicy(plan.File)
	if err != nil {
		return nil, "", err
	}
	if data == nil && len(built.Policy) > 0 {
		data = built.Policy
	}
	var digest artifact.Digest
	if len(data) > 0 {
		digest = artifact.FromBytes(data)
	}
	return data, digest, nil
}

func outputAgent(img image.Image) *image.AgentMarker {
	if img.Agent == nil {
		return nil
	}
	marker := *img.Agent
	marker.InstalledAt = ""
	return &marker
}

func lockBase(plan pacafile.Plan, digest artifact.Digest) string {
	if plan.File.IsScratch() {
		return "scratch:" + digest.String()
	}
	return digest.String()
}

func builderProvenance(plan pacafile.Plan) (name, version string) {
	switch plan.Backend {
	case "linux-rootfs":
		if plan.HostOS == "windows" {
			return plan.Backend, windowsHCSLinuxBuilderVersion
		}
		return plan.Backend, linuxBuilderVersion
	case "macos-vz":
		return plan.Backend, macosBuilderVersion
	case "windows-hcs":
		return plan.Backend, windowsBuilderVersion
	default:
		return plan.Backend, "unknown"
	}
}

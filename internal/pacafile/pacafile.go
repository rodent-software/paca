// Package pacafile parses and validates Paca image definitions.
package pacafile

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"

	"gopkg.in/yaml.v3"

	"rodent.software/paca/internal/artifact"
)

// APIVersion is the only Pacafile schema Paca accepts.
const APIVersion = "paca.dev/v1alpha1"

// File is one Pacafile document.
type File struct {
	APIVersion string   `yaml:"apiVersion"`
	Kind       string   `yaml:"kind"`
	Metadata   Metadata `yaml:"metadata"`
	Spec       Spec     `yaml:"spec"`

	Raw    []byte          `yaml:"-"`
	Digest artifact.Digest `yaml:"-"`
}

type Metadata struct {
	Name   string            `yaml:"name"`
	Labels map[string]string `yaml:"labels,omitempty"`
}

type Spec struct {
	Platform  Platform  `yaml:"platform"`
	From      From      `yaml:"from"`
	Resources Resources `yaml:"resources,omitempty"`
	Context   Context   `yaml:"context,omitempty"`
	Build     Build     `yaml:"build"`
	Image     Image     `yaml:"image,omitempty"`
	Output    Output    `yaml:"output"`
}

type Platform struct {
	OS         string `yaml:"os"`
	Arch       string `yaml:"arch"`
	Boot       string `yaml:"boot,omitempty"`
	DiskFormat string `yaml:"diskFormat,omitempty"`
}

type From struct {
	Image string `yaml:"image"`
}

type Resources struct {
	CPU    int    `yaml:"cpu,omitempty"`
	Memory string `yaml:"memory,omitempty"`
	Disk   string `yaml:"disk,omitempty"`
}

type Context struct {
	Dir    string `yaml:"dir,omitempty"`
	Ignore string `yaml:"ignore,omitempty"`
}

type Build struct {
	Workdir string            `yaml:"workdir,omitempty"`
	User    string            `yaml:"user,omitempty"`
	Shell   string            `yaml:"shell,omitempty"`
	Network string            `yaml:"network,omitempty"`
	Timeout string            `yaml:"timeout,omitempty"`
	Cache   bool              `yaml:"cache,omitempty"`
	Env     map[string]string `yaml:"env,omitempty"`
	Secrets []Secret          `yaml:"secrets,omitempty"`
	Caches  []Cache           `yaml:"caches,omitempty"`
	Steps   []Step            `yaml:"steps"`
}

type Secret struct {
	ID     string `yaml:"id"`
	Target string `yaml:"target"`
}

type Cache struct {
	ID     string `yaml:"id"`
	Target string `yaml:"target"`
}

// Step is exactly one of run, copy or reboot, plus modifiers.
type Step struct {
	Run     *string           `yaml:"run,omitempty"`
	Copy    *CopyStep         `yaml:"copy,omitempty"`
	Reboot  *RebootStep       `yaml:"reboot,omitempty"`
	Cwd     string            `yaml:"cwd,omitempty"`
	User    string            `yaml:"user,omitempty"`
	Shell   string            `yaml:"shell,omitempty"`
	Timeout string            `yaml:"timeout,omitempty"`
	Cache   bool              `yaml:"cache,omitempty"`
	Env     map[string]string `yaml:"env,omitempty"`
	Secrets []string          `yaml:"secrets,omitempty"`
	Caches  []string          `yaml:"caches,omitempty"`
}

type CopyStep struct {
	From  string `yaml:"from"`
	To    string `yaml:"to"`
	Mode  string `yaml:"mode,omitempty"`
	Owner string `yaml:"owner,omitempty"`
}

type RebootStep struct {
	Timeout string `yaml:"timeout,omitempty"`
}

type Image struct {
	Env         map[string]string `yaml:"env,omitempty"`
	WorkingDir  string            `yaml:"workingDir,omitempty"`
	User        string            `yaml:"user,omitempty"`
	Entrypoint  []string          `yaml:"entrypoint,omitempty"`
	Cmd         []string          `yaml:"cmd,omitempty"`
	Annotations map[string]string `yaml:"annotations,omitempty"`
}

type Output struct {
	Type string `yaml:"type"`
	Ref  string `yaml:"ref"`
}

// Plan is a validated Pacafile resolved for the current host.
type Plan struct {
	File         File
	Backend      string
	HostOS       string
	HostArch     string
	FloatingBase bool
}

// ResolveOptions control how a Pacafile is resolved.
type ResolveOptions struct {
	// AllowFloating permits a mutable tag or path as the base image. It is for
	// local development only; normal builds require a digest-pinned base.
	AllowFloating bool
}

// Load reads and validates one Pacafile.
func Load(path string) (File, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return File{}, err
	}
	return Parse(data)
}

// Parse decodes exactly one YAML document with strict fields.
func Parse(data []byte) (File, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	var file File
	if err := decoder.Decode(&file); err != nil {
		return File{}, fmt.Errorf("parse Pacafile: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return File{}, errors.New("parse Pacafile: more than one YAML document")
		}
		return File{}, fmt.Errorf("parse Pacafile: %w", err)
	}
	if err := Validate(file); err != nil {
		return File{}, err
	}
	file.Raw = append([]byte(nil), data...)
	file.Digest = artifact.FromBytes(data)
	return file, nil
}

// Validate checks the schema and static capabilities.
func Validate(file File) error {
	if file.APIVersion != APIVersion {
		return fmt.Errorf("unsupported apiVersion %q; want %s", file.APIVersion, APIVersion)
	}
	if file.Kind != "Image" {
		return fmt.Errorf("unsupported kind %q; want Image", file.Kind)
	}
	if strings.TrimSpace(file.Metadata.Name) == "" {
		return errors.New("metadata.name is required")
	}
	if err := validatePlatform(file.Spec.Platform); err != nil {
		return err
	}
	if file.Spec.From.Image == "" {
		return errors.New("spec.from.image is required")
	}
	from, err := artifact.ParseReference(file.Spec.From.Image)
	if err != nil {
		return fmt.Errorf("spec.from.image: %w", err)
	}
	if from.Scheme == "oci" {
		return errors.New("spec.from.image: OCI references are not supported")
	}
	if file.Spec.Output.Type != "paca" {
		return fmt.Errorf("spec.output.type must be paca, got %q", file.Spec.Output.Type)
	}
	if file.Spec.Output.Ref == "" {
		return errors.New("spec.output.ref is required")
	}
	if _, err := artifact.ParseReference(file.Spec.Output.Ref); err != nil {
		return fmt.Errorf("spec.output.ref: %w", err)
	}
	if file.Spec.Build.Network != "" && file.Spec.Build.Network != "none" && file.Spec.Build.Network != "nat" {
		return fmt.Errorf("spec.build.network must be none or nat, got %q", file.Spec.Build.Network)
	}
	if len(file.Spec.Build.Steps) == 0 {
		return errors.New("spec.build.steps must not be empty")
	}
	secretIDs := map[string]string{}
	for _, secret := range file.Spec.Build.Secrets {
		if secret.ID == "" || secret.Target == "" {
			return errors.New("spec.build.secrets entries need id and target")
		}
		if _, exists := secretIDs[secret.ID]; exists {
			return fmt.Errorf("duplicate secret id %q", secret.ID)
		}
		secretIDs[secret.ID] = secret.Target
	}
	cacheIDs := map[string]string{}
	for _, cache := range file.Spec.Build.Caches {
		if cache.ID == "" || cache.Target == "" {
			return errors.New("spec.build.caches entries need id and target")
		}
		if _, exists := cacheIDs[cache.ID]; exists {
			return fmt.Errorf("duplicate cache id %q", cache.ID)
		}
		cacheIDs[cache.ID] = cache.Target
	}
	for index, step := range file.Spec.Build.Steps {
		if err := validateStep(file, index, step, secretIDs, cacheIDs); err != nil {
			return err
		}
	}
	return nil
}

func validatePlatform(platform Platform) error {
	switch platform.OS {
	case "linux", "macos", "windows":
	default:
		return fmt.Errorf("spec.platform.os must be linux, macos or windows, got %q", platform.OS)
	}
	switch platform.Arch {
	case "amd64", "arm64":
	default:
		return fmt.Errorf("spec.platform.arch must be amd64 or arm64, got %q", platform.Arch)
	}
	boot := platform.Boot
	if boot == "" {
		boot = "rootfs"
		if platform.OS != "linux" {
			boot = "disk"
		}
	}
	if boot != "rootfs" && boot != "disk" {
		return fmt.Errorf("spec.platform.boot must be rootfs or disk, got %q", effectiveBoot(platform))
	}
	if platform.OS != "linux" && boot != "disk" {
		return fmt.Errorf("%s guests must use boot: disk", platform.OS)
	}
	return nil
}

func effectiveBoot(platform Platform) string {
	if platform.Boot != "" {
		return platform.Boot
	}
	return "rootfs"
}

func validateStep(file File, index int, step Step, secretIDs, cacheIDs map[string]string) error {
	count := 0
	if step.Run != nil {
		count++
		if strings.TrimSpace(*step.Run) == "" {
			return fmt.Errorf("step %d: run command is empty", index)
		}
		shell := step.Shell
		if shell == "" {
			shell = file.Spec.Build.Shell
		}
		if shell == "" {
			return fmt.Errorf("step %d: run needs shell at build or step level", index)
		}
	}
	if step.Copy != nil {
		count++
		if step.Copy.From == "" || step.Copy.To == "" {
			return fmt.Errorf("step %d: copy needs from and to", index)
		}
	}
	if step.Reboot != nil {
		count++
		boot := file.Spec.Platform.Boot
		if boot == "" {
			boot = "rootfs"
			if file.Spec.Platform.OS != "linux" {
				boot = "disk"
			}
		}
		if boot != "disk" {
			return fmt.Errorf("step %d: reboot is only valid for disk-backed guests", index)
		}
	}
	if count != 1 {
		return fmt.Errorf("step %d: exactly one of run, copy or reboot is required", index)
	}
	if step.Cache && step.Reboot != nil {
		return fmt.Errorf("step %d: reboot cannot be cached", index)
	}
	for _, id := range step.Secrets {
		if _, ok := secretIDs[id]; !ok {
			return fmt.Errorf("step %d: unknown secret %q", index, id)
		}
	}
	for _, id := range step.Caches {
		if _, ok := cacheIDs[id]; !ok {
			return fmt.Errorf("step %d: unknown cache %q", index, id)
		}
	}
	return nil
}

// Resolve validates that the host can build this definition and returns a plan.
// A mutable base reference is rejected; use ResolveWithOptions to opt in to a
// development build.
func Resolve(file File, hostOS, hostArch string) (Plan, error) {
	return ResolveWithOptions(file, hostOS, hostArch, ResolveOptions{})
}

// ResolveWithOptions validates and resolves a Pacafile with explicit policy.
func ResolveWithOptions(file File, hostOS, hostArch string, options ResolveOptions) (Plan, error) {
	if err := Validate(file); err != nil {
		return Plan{}, err
	}
	from, err := artifact.ParseReference(file.Spec.From.Image)
	if err != nil {
		return Plan{}, fmt.Errorf("spec.from.image: %w", err)
	}
	floating := from.Digest == ""
	if floating && !options.AllowFloating {
		return Plan{}, fmt.Errorf("spec.from.image %q is not digest-pinned; use @sha256:... or pass --allow-floating for a development build", file.Spec.From.Image)
	}
	plan := Plan{File: file, HostOS: hostOS, HostArch: hostArch, FloatingBase: floating}
	switch file.Spec.Platform.OS {
	case "linux":
		plan.Backend = "linux-rootfs"
		if hostOS != "linux" {
			return Plan{}, fmt.Errorf("linux guest builds require a linux host, host is %s/%s", hostOS, hostArch)
		}
		if hostArch != file.Spec.Platform.Arch {
			return Plan{}, fmt.Errorf("linux guest is %s, host is %s", file.Spec.Platform.Arch, hostArch)
		}
	case "macos":
		plan.Backend = "macos-vz"
		if hostOS != "darwin" || hostArch != "arm64" {
			return Plan{}, fmt.Errorf("macos guest builds require Apple silicon, host is %s/%s", hostOS, hostArch)
		}
		if file.Spec.Platform.Arch != "arm64" {
			return Plan{}, fmt.Errorf("macos guests must be arm64, got %s", file.Spec.Platform.Arch)
		}
	case "windows":
		plan.Backend = "windows-hcs"
		if hostOS != "windows" {
			return Plan{}, fmt.Errorf("windows guest builds require a windows host, host is %s/%s", hostOS, hostArch)
		}
	}
	return plan, nil
}

// HostPlatform returns the current runtime platform.
func HostPlatform() (string, string) {
	return runtime.GOOS, runtime.GOARCH
}

// Lock is the reproducibility record written after a successful build.
type Lock struct {
	APIVersion     string `yaml:"apiVersion"`
	Base           string `yaml:"base"`
	Output         string `yaml:"output"`
	Builder        string `yaml:"builder,omitempty"`
	BuilderVersion string `yaml:"builderVersion,omitempty"`
	Context        string `yaml:"context,omitempty"`
	BuiltAt        string `yaml:"builtAt"`
}

// WriteLock writes a Pacafile lock file.
func WriteLock(path string, lock Lock) error {
	data, err := yaml.Marshal(lock)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

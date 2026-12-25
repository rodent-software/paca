// Package pacafile parses and validates Paca image definitions.
package pacafile

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"rodent.software/paca/artifact"
	baseimages "rodent.software/paca/images"
	"rodent.software/paca/internal/netpolicy"
)

// Version is the current Pacafile schema version. It is optional in a file;
// omitting it means the current version.
const Version = "v1alpha2"

// APIVersion is the lockfile schema marker written to Pacafile.lock.
const APIVersion = "paca.dev/" + Version

// File is one Pacafile document.
//
// The schema is flat on purpose: a Pacafile is one image definition, not a
// Kubernetes-style resource. `platform` is optional and defaults to the host.
// Where the image is published is not part of the file; pass `-t`.
type File struct {
	Version   string     `yaml:"version,omitempty"`
	Name      string     `yaml:"name"`
	From      string     `yaml:"from,omitempty"`
	Bootstrap *Bootstrap `yaml:"bootstrap,omitempty"`
	Platform  *Platform  `yaml:"platform,omitempty"`
	Resources Resources  `yaml:"resources,omitempty"`
	Context   Context    `yaml:"context,omitempty"`
	Build     Build      `yaml:"build"`
	Image     Image      `yaml:"image,omitempty"`

	Raw     []byte          `yaml:"-"`
	Digest  artifact.Digest `yaml:"-"`
	BaseDir string          `yaml:"-"`
}

// Platform identifies the guest. Every field is optional; the values are
// derived from the host when omitted. Boot is derived from OS and is not part
// of the file.
type Platform struct {
	OS   string `yaml:"os,omitempty"`
	Arch string `yaml:"arch,omitempty"`
	Boot string `yaml:"-"`
}

// Bootstrap describes the installation media an image is built from. In the
// short form it is a catalog source name such as `bootstrap: ubuntu-24.04.5-amd64`,
// which also supplies the platform. The long form selects one platform
// explicitly for custom media URLs.
type Bootstrap struct {
	Linux   *LinuxBootstrap   `yaml:"linux,omitempty"`
	MacOS   *MacOSBootstrap   `yaml:"macos,omitempty"`
	Windows *WindowsBootstrap `yaml:"windows,omitempty"`
}

// UnmarshalYAML accepts either a built-in catalog name or the explicit
// linux/macos/windows mapping.
func (b *Bootstrap) UnmarshalYAML(node *yaml.Node) error {
	switch node.Kind {
	case yaml.ScalarNode:
		if node.Tag == "!!null" {
			return errors.New("bootstrap must name a catalog source or set linux, macos or windows")
		}
		name := strings.TrimSpace(node.Value)
		if name == "" {
			return errors.New("bootstrap must name a catalog source or set linux, macos or windows")
		}
		entry, ok := baseimages.Lookup(name)
		if !ok {
			return fmt.Errorf("bootstrap: unknown catalog source %q; run `paca image bootstrap --list` to see available sources", name)
		}
		source := Source{Catalog: entry.Name}
		switch entry.Kind {
		case "linux":
			*b = Bootstrap{Linux: &LinuxBootstrap{Rootfs: source}}
		case "macos":
			*b = Bootstrap{MacOS: &MacOSBootstrap{RestoreImage: source, DiskSize: entry.DiskSize}}
		case "windows":
			index := entry.ImageIndex
			if index == 0 {
				index = 1
			}
			*b = Bootstrap{Windows: &WindowsBootstrap{ISO: source, DiskSize: entry.DiskSize, ImageIndex: index}}
		default:
			return fmt.Errorf("bootstrap: catalog source %q has unsupported kind %q", name, entry.Kind)
		}
		return nil
	case yaml.MappingNode:
		if err := checkKeys(node, keySet("linux", "macos", "windows"), "bootstrap"); err != nil {
			return err
		}
		if err := checkKeys(mappingValue(node, "linux"), keySet("rootfs"), "bootstrap.linux"); err != nil {
			return err
		}
		if err := checkKeys(mappingValue(node, "macos"), keySet("restoreImage", "diskSize"), "bootstrap.macos"); err != nil {
			return err
		}
		if err := checkKeys(mappingValue(node, "windows"), keySet("iso", "diskSize", "imageIndex", "productKey"), "bootstrap.windows"); err != nil {
			return err
		}
		type plain Bootstrap
		var decoded plain
		if err := node.Decode(&decoded); err != nil {
			return err
		}
		*b = Bootstrap(decoded)
		return nil
	default:
		return errors.New("bootstrap must be a catalog source name or a mapping with linux, macos or windows")
	}
}

// Source is an installation image fetched by URL and verified by SHA-256.
// https:// and http:// are downloaded into Paca's source cache; file://
// references a host-local path and is verified in place. A scalar (or catalog:)
// names a built-in official-media catalog entry instead of spelling out a URL
// and digest in every Pacafile.
type Source struct {
	URL     string `yaml:"url,omitempty"`
	SHA256  string `yaml:"sha256,omitempty"`
	Catalog string `yaml:"catalog,omitempty"`
}

func (s *Source) UnmarshalYAML(node *yaml.Node) error {
	switch node.Kind {
	case yaml.ScalarNode:
		if node.Tag == "!!null" {
			*s = Source{}
			return nil
		}
		*s = Source{Catalog: strings.TrimSpace(node.Value)}
		return nil
	case yaml.MappingNode:
		if err := checkKeys(node, keySet("url", "sha256", "catalog"), "source"); err != nil {
			return err
		}
		var fields struct {
			URL     string `yaml:"url"`
			SHA256  string `yaml:"sha256"`
			Catalog string `yaml:"catalog"`
		}
		if err := node.Decode(&fields); err != nil {
			return err
		}
		*s = Source{URL: fields.URL, SHA256: fields.SHA256, Catalog: fields.Catalog}
		return nil
	default:
		return errors.New("source must be a catalog name or a mapping with url and sha256")
	}
}

// LinuxBootstrap creates a Linux rootfs image from a rootfs tar archive.
type LinuxBootstrap struct {
	Rootfs Source `yaml:"rootfs"`
}

// MacOSBootstrap creates a macOS disk and NVRAM pair from an Apple restore
// image (IPSW) using Virtualization.framework.
type MacOSBootstrap struct {
	RestoreImage Source `yaml:"restoreImage"`
	DiskSize     string `yaml:"diskSize,omitempty"`
}

// WindowsBootstrap creates a Windows VHDX from a Windows installation ISO with
// an unattended answer file and the Paca guest agent.
type WindowsBootstrap struct {
	ISO        Source `yaml:"iso"`
	DiskSize   string `yaml:"diskSize,omitempty"`
	ImageIndex int    `yaml:"imageIndex,omitempty"`
	ProductKey string `yaml:"productKey,omitempty"`
}

type Resources struct {
	CPU    int    `yaml:"cpu,omitempty"`
	Memory Memory `yaml:"memory,omitempty"`
}

// Memory is a size such as 512MiB or 8GiB. A bare number is MiB, and an
// integer YAML scalar is accepted.
type Memory string

func (m *Memory) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.ScalarNode {
		return errors.New("memory must be a scalar such as 8GiB")
	}
	*m = Memory(strings.TrimSpace(node.Value))
	return nil
}

// Context is the build context. `context: .` is shorthand for `dir: .`.
type Context struct {
	Dir string
}

func (c *Context) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		if node.Tag == "!!null" {
			*c = Context{}
			return nil
		}
		*c = Context{Dir: strings.TrimSpace(node.Value)}
		return nil
	}
	if node.Kind != yaml.MappingNode {
		return errors.New("context must be a path or a mapping with dir")
	}
	if err := checkKeys(node, keySet("dir"), "context"); err != nil {
		return err
	}
	var fields struct {
		Dir string `yaml:"dir"`
	}
	if err := node.Decode(&fields); err != nil {
		return err
	}
	*c = Context{Dir: fields.Dir}
	return nil
}

type Build struct {
	Workdir string            `yaml:"workdir,omitempty"`
	User    string            `yaml:"user,omitempty"`
	Shell   string            `yaml:"shell,omitempty"`
	Network string            `yaml:"network,omitempty"`
	VTPM    bool              `yaml:"vtpm,omitempty"`
	Timeout string            `yaml:"timeout,omitempty"`
	Env     map[string]string `yaml:"env,omitempty"`
	Secrets Secrets           `yaml:"secrets,omitempty"`
	Caches  Caches            `yaml:"caches,omitempty"`
	Steps   []Step            `yaml:"steps"`
}

// Image is the runtime configuration recorded for the built image. Vole reads
// Env as the job environment (for example to opt in to /cache).
type Image struct {
	Env        map[string]string `yaml:"env,omitempty"`
	Workdir    string            `yaml:"workdir,omitempty"`
	User       string            `yaml:"user,omitempty"`
	Entrypoint []string          `yaml:"entrypoint,omitempty"`
	Cmd        []string          `yaml:"cmd,omitempty"`
	// Policy names a built-in preset or a YAML/JSON policy file embedded in
	// the image artifact as its default egress policy.
	Policy string `yaml:"policy,omitempty"`
}

type Secret struct {
	ID     string `yaml:"id"`
	Target string `yaml:"target"`
}

type Cache struct {
	ID     string `yaml:"id"`
	Target string `yaml:"target"`
}

// Secrets accepts either a mapping of id to target or a list of
// id/target objects. The slice is sorted by id so cache keys stay stable.
type Secrets []Secret

func (s *Secrets) UnmarshalYAML(node *yaml.Node) error {
	list, err := unmarshalMounts(node, "secrets")
	if err != nil {
		return err
	}
	converted := make(Secrets, 0, len(list))
	for _, item := range list {
		converted = append(converted, Secret(item))
	}
	*s = converted
	return nil
}

// Caches is the cache equivalent of Secrets.
type Caches []Cache

func (c *Caches) UnmarshalYAML(node *yaml.Node) error {
	list, err := unmarshalMounts(node, "caches")
	if err != nil {
		return err
	}
	converted := make(Caches, 0, len(list))
	for _, item := range list {
		converted = append(converted, Cache(item))
	}
	*c = converted
	return nil
}

type mount struct {
	ID     string `yaml:"id"`
	Target string `yaml:"target"`
}

func unmarshalMounts(node *yaml.Node, field string) ([]mount, error) {
	var list []mount
	switch node.Kind {
	case yaml.ScalarNode:
		if node.Tag == "!!null" {
			return nil, nil
		}
		return nil, fmt.Errorf("%s must be a map of id to target or a list of id/target entries", field)
	case yaml.MappingNode:
		var mapping map[string]string
		if err := node.Decode(&mapping); err != nil {
			return nil, err
		}
		for id, target := range mapping {
			list = append(list, mount{ID: id, Target: target})
		}
	case yaml.SequenceNode:
		for _, item := range node.Content {
			if item.Kind != yaml.MappingNode {
				return nil, fmt.Errorf("%s entries must be mappings or a map of id to target", field)
			}
			if err := checkKeys(item, keySet("id", "target"), field); err != nil {
				return nil, err
			}
		}
		if err := node.Decode(&list); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("%s must be a map of id to target or a list of id/target entries", field)
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	return list, nil
}

// Step is exactly one of run, copy or reboot, plus modifiers.
type Step struct {
	Run     *string           `yaml:"run,omitempty"`
	Copy    *CopyStep         `yaml:"copy,omitempty"`
	Reboot  *RebootStep       `yaml:"reboot,omitempty"`
	Workdir string            `yaml:"workdir,omitempty"`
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

var (
	stepKeys   = keySet("run", "copy", "reboot", "workdir", "user", "shell", "timeout", "cache", "env", "secrets", "caches")
	copyKeys   = keySet("from", "to", "mode", "owner")
	rebootKeys = keySet("timeout")
)

func keySet(keys ...string) map[string]bool {
	set := make(map[string]bool, len(keys))
	for _, key := range keys {
		set[key] = true
	}
	return set
}

// UnmarshalYAML decodes a step and records a bare `- reboot` as a reboot step.
// KnownFields does not reach a custom unmarshaller, so the known keys are
// checked here.
func (s *Step) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		if node.Value == "reboot" {
			*s = Step{Reboot: &RebootStep{}}
			return nil
		}
		return fmt.Errorf("step %q: use a mapping with run, copy or reboot", node.Value)
	}
	if node.Kind != yaml.MappingNode {
		return errors.New("step must be a mapping with run, copy or reboot")
	}
	if err := checkKeys(node, stepKeys, "step"); err != nil {
		return err
	}
	if err := checkKeys(mappingValue(node, "copy"), copyKeys, "copy"); err != nil {
		return err
	}
	if err := checkKeys(mappingValue(node, "reboot"), rebootKeys, "reboot"); err != nil {
		return err
	}
	var fields struct {
		Run     *string           `yaml:"run"`
		Copy    *CopyStep         `yaml:"copy"`
		Reboot  *RebootStep       `yaml:"reboot"`
		Workdir string            `yaml:"workdir"`
		User    string            `yaml:"user"`
		Shell   string            `yaml:"shell"`
		Timeout string            `yaml:"timeout"`
		Cache   bool              `yaml:"cache"`
		Env     map[string]string `yaml:"env"`
		Secrets []string          `yaml:"secrets"`
		Caches  []string          `yaml:"caches"`
	}
	if err := node.Decode(&fields); err != nil {
		return err
	}
	*s = Step{
		Run:     fields.Run,
		Copy:    fields.Copy,
		Reboot:  fields.Reboot,
		Workdir: fields.Workdir,
		User:    fields.User,
		Shell:   fields.Shell,
		Timeout: fields.Timeout,
		Cache:   fields.Cache,
		Env:     fields.Env,
		Secrets: fields.Secrets,
		Caches:  fields.Caches,
	}
	if keyPresent(node, "reboot") && s.Reboot == nil {
		s.Reboot = &RebootStep{}
	}
	return nil
}

func checkKeys(node *yaml.Node, allowed map[string]bool, prefix string) error {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	for index := 0; index+1 < len(node.Content); index += 2 {
		key := node.Content[index].Value
		if !allowed[key] {
			return fmt.Errorf("%s: field %s not found%s", prefix, key, fieldSuggestion(key, sortedKeys(allowed)))
		}
	}
	return nil
}

func mappingValue(node *yaml.Node, key string) *yaml.Node {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	for index := 0; index+1 < len(node.Content); index += 2 {
		if node.Content[index].Value == key {
			return node.Content[index+1]
		}
	}
	return nil
}

func keyPresent(node *yaml.Node, key string) bool {
	return mappingValue(node, key) != nil
}

// Plan is a validated Pacafile resolved for the current host.
type Plan struct {
	File     File
	Platform Platform
	Target   string
	Backend  string
	HostOS   string
	HostArch string
	// ScratchDigest is the canonical digest of the bootstrap inputs
	// (platform and source declarations).
	ScratchDigest artifact.Digest
}

// DefaultTarget is the local image name a build writes when no -t is given.
func DefaultTarget(name string) string {
	return name
}

// IsScratch reports whether the Pacafile builds from installation media.
// Every PacaFile is a complete image definition, so this is always true for a
// valid file; it remains for callers that used the old layered form.
func (f File) IsScratch() bool {
	from := strings.TrimSpace(f.From)
	return from == "" || from == "scratch"
}

// ResolveOptions control how a Pacafile is resolved.
type ResolveOptions struct {
	// Target overrides the local image name the build writes. Empty means
	// DefaultTarget(name).
	Target string
}

// Load reads and validates one Pacafile. Relative context, copy and policy
// paths are resolved against the Pacafile's directory.
func Load(path string) (File, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return File{}, err
	}
	file, err := Parse(data)
	if err != nil {
		return File{}, err
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return File{}, err
	}
	file.BaseDir = filepath.Dir(absolute)
	return file, nil
}

// ContextDir returns the absolute build context directory when the file was
// loaded from disk, falling back to the current directory for parsed files.
func (f File) ContextDir() string {
	if f.Context.Dir == "" {
		if f.BaseDir != "" {
			return f.BaseDir
		}
		return "."
	}
	if filepath.IsAbs(f.Context.Dir) {
		return f.Context.Dir
	}
	if f.BaseDir != "" {
		return filepath.Join(f.BaseDir, f.Context.Dir)
	}
	return f.Context.Dir
}

// ResolveCopySource resolves a copy step's from path against the context
// directory. Absolute paths are returned unchanged.
func (f File) ResolveCopySource(source string) string {
	if filepath.IsAbs(source) {
		return source
	}
	return filepath.Join(f.ContextDir(), source)
}

// ResolvePolicyPath resolves a relative policy path against the context
// directory. Absolute paths are returned unchanged.
func (f File) ResolvePolicyPath(source string) string {
	if filepath.IsAbs(source) {
		return source
	}
	return filepath.Join(f.ContextDir(), source)
}

// Parse decodes exactly one YAML document with strict fields.
func Parse(data []byte) (File, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	var file File
	if err := decoder.Decode(&file); err != nil {
		if hint := legacyShapeHint(data); hint != "" {
			return File{}, errors.New(hint)
		}
		return File{}, fmt.Errorf("parse Pacafile: %w", annotateKnownField(err))
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return File{}, errors.New("parse Pacafile: more than one YAML document")
		}
		return File{}, fmt.Errorf("parse Pacafile: %w", err)
	}
	file = normalize(file)
	if err := Validate(file); err != nil {
		return File{}, err
	}
	file.Raw = append([]byte(nil), data...)
	file.Digest = artifact.FromBytes(data)
	return file, nil
}

// legacyShapeHint explains a document that still uses the nested
// apiVersion/kind/spec envelope or a removed field.
func legacyShapeHint(data []byte) string {
	var probe struct {
		APIVersion string `yaml:"apiVersion"`
		Kind       string `yaml:"kind"`
		Spec       any    `yaml:"spec"`
		Output     any    `yaml:"output"`
	}
	if err := yaml.Unmarshal(data, &probe); err != nil {
		return ""
	}
	if probe.Output != nil {
		return "parse Pacafile: the output field was removed; a Pacafile declares an image, " +
			"and where it is published is an invocation argument. Pass `paca build -t <reference>`"
	}
	if probe.APIVersion == "" && probe.Kind == "" && probe.Spec == nil {
		return ""
	}
	return "parse Pacafile: this file uses the old apiVersion/kind/spec envelope; " +
		"use the flat schema: top-level name, bootstrap and build (see `paca build --schema`)"
}

// ValidateImageName reports whether name is a valid local image name.
func ValidateImageName(name string) error {
	return artifact.ValidateName(name)
}

// Validate checks the schema and static capabilities.
func Validate(file File) error {
	file = normalize(file)
	if file.Version != Version {
		return fmt.Errorf("unsupported version %q; want %s", file.Version, Version)
	}
	if strings.TrimSpace(file.Name) == "" {
		return errors.New("name is required")
	}
	if err := artifact.ValidateName(file.Name); err != nil {
		return fmt.Errorf("name: %w", err)
	}
	if strings.ContainsAny(file.Name, ":@ \t\n") {
		return fmt.Errorf("name %q must not contain ':', '@' or whitespace", file.Name)
	}
	if _, err := ParseMemoryMiB(string(file.Resources.Memory)); err != nil {
		return fmt.Errorf("resources.memory: %w", err)
	}
	if _, err := ParseTimeout(file.Build.Timeout); err != nil {
		return fmt.Errorf("build.timeout: %w", err)
	}
	if file.Platform != nil {
		if err := validatePlatform(*file.Platform); err != nil {
			return err
		}
	}
	if from := strings.TrimSpace(file.From); from != "" && from != "scratch" {
		return fmt.Errorf("from %q is not supported: consider removing from (or setting from: scratch); every PacaFile is a complete image definition built from its bootstrap media, not another local image", file.From)
	}
	if err := validateBootstrap(file); err != nil {
		return err
	}
	if file.Build.Network != "" && file.Build.Network != "none" && file.Build.Network != "nat" {
		return fmt.Errorf("build.network must be none or nat, got %q", file.Build.Network)
	}
	if err := validateEnvMap("build.env", file.Build.Env); err != nil {
		return err
	}
	if err := validateEnvMap("image.env", file.Image.Env); err != nil {
		return err
	}
	secretIDs := map[string]string{}
	for _, secret := range file.Build.Secrets {
		if secret.ID == "" || secret.Target == "" {
			return errors.New("build.secrets entries need id and target")
		}
		if err := validateMountID("secret", secret.ID); err != nil {
			return err
		}
		if _, exists := secretIDs[secret.ID]; exists {
			return fmt.Errorf("duplicate secret id %q", secret.ID)
		}
		secretIDs[secret.ID] = secret.Target
	}
	cacheIDs := map[string]string{}
	for _, cache := range file.Build.Caches {
		if cache.ID == "" || cache.Target == "" {
			return errors.New("build.caches entries need id and target")
		}
		if err := validateMountID("cache", cache.ID); err != nil {
			return err
		}
		if _, exists := cacheIDs[cache.ID]; exists {
			return fmt.Errorf("duplicate cache id %q", cache.ID)
		}
		cacheIDs[cache.ID] = cache.Target
	}
	for index, step := range file.Build.Steps {
		if err := validateStep(index, step, secretIDs, cacheIDs); err != nil {
			return err
		}
	}
	return nil
}

func validateBootstrap(file File) error {
	if file.Bootstrap == nil {
		return errors.New("bootstrap is required: add `bootstrap: <catalog-source>` or an explicit linux/macos/windows bootstrap for this image")
	}
	count := 0
	if file.Bootstrap.Linux != nil {
		count++
		if err := validateSource("bootstrap.linux.rootfs", "linux", file.Bootstrap.Linux.Rootfs); err != nil {
			return err
		}
	}
	if file.Bootstrap.MacOS != nil {
		count++
		if err := validateSource("bootstrap.macos.restoreImage", "macos", file.Bootstrap.MacOS.RestoreImage); err != nil {
			return err
		}
		if err := validateDiskSize("bootstrap.macos.diskSize", file.Bootstrap.MacOS.DiskSize); err != nil {
			return err
		}
	}
	if file.Bootstrap.Windows != nil {
		count++
		if err := validateSource("bootstrap.windows.iso", "windows", file.Bootstrap.Windows.ISO); err != nil {
			return err
		}
		if err := validateDiskSize("bootstrap.windows.diskSize", file.Bootstrap.Windows.DiskSize); err != nil {
			return err
		}
		if file.Bootstrap.Windows.ImageIndex < 0 {
			return errors.New("bootstrap.windows.imageIndex must be >= 1")
		}
		if strings.ContainsAny(file.Bootstrap.Windows.ProductKey, "\r\n") {
			return errors.New("bootstrap.windows.productKey must be one line")
		}
	}
	if count != 1 {
		return errors.New("bootstrap must contain exactly one of linux, macos or windows")
	}
	if file.Platform != nil && file.Platform.OS != "" {
		if err := validateBootstrapPlatform(file, *file.Platform); err != nil {
			return err
		}
	}
	return nil
}

func validateBootstrapPlatform(file File, platform Platform) error {
	var source Source
	switch platform.OS {
	case "linux":
		if file.Bootstrap == nil || file.Bootstrap.Linux == nil {
			return errors.New("bootstrap.linux is required for a linux scratch build")
		}
		source = file.Bootstrap.Linux.Rootfs
	case "macos":
		if file.Bootstrap == nil || file.Bootstrap.MacOS == nil {
			return errors.New("bootstrap.macos is required for a macos scratch build")
		}
		source = file.Bootstrap.MacOS.RestoreImage
	case "windows":
		if file.Bootstrap == nil || file.Bootstrap.Windows == nil {
			return errors.New("bootstrap.windows is required for a windows scratch build")
		}
		source = file.Bootstrap.Windows.ISO
	default:
		return fmt.Errorf("scratch bootstrap is not supported for platform %s", platform.OS)
	}
	if catalog := strings.TrimSpace(source.Catalog); catalog != "" {
		entry, _ := baseimages.Lookup(catalog)
		if entry.OS != platform.OS || entry.Arch != platform.Arch {
			return fmt.Errorf("catalog source %q is for %s/%s, not %s/%s", catalog, entry.OS, entry.Arch, platform.OS, platform.Arch)
		}
	}
	return nil
}

func validateSource(prefix, kind string, source Source) error {
	catalog := strings.TrimSpace(source.Catalog)
	if catalog != "" {
		if strings.TrimSpace(source.URL) != "" || strings.TrimSpace(source.SHA256) != "" {
			return fmt.Errorf("%s: catalog and url/sha256 are mutually exclusive", prefix)
		}
		entry, ok := baseimages.Lookup(catalog)
		if !ok {
			return fmt.Errorf("%s: unknown catalog source %q; run `paca image bootstrap --list` to see available sources", prefix, catalog)
		}
		if entry.Kind != kind {
			return fmt.Errorf("%s: catalog source %q is for %s, not %s", prefix, catalog, entry.Kind, kind)
		}
		return nil
	}
	if strings.TrimSpace(source.URL) == "" {
		return fmt.Errorf("%s.url is required", prefix)
	}
	parsed, err := url.Parse(source.URL)
	if err != nil {
		return fmt.Errorf("%s.url: %w", prefix, err)
	}
	switch parsed.Scheme {
	case "https", "http", "file":
	default:
		return fmt.Errorf("%s.url must use https://, http:// or file://, got %q", prefix, parsed.Scheme)
	}
	if parsed.Scheme == "file" && parsed.Path == "" {
		return fmt.Errorf("%s.url has no file path", prefix)
	}
	if _, err := ParseSourceDigest(source.SHA256); err != nil {
		return fmt.Errorf("%s.sha256: %w", prefix, err)
	}
	return nil
}

func validateDiskSize(prefix, value string) error {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	if _, err := ParseSizeBytes(value); err != nil {
		return fmt.Errorf("%s: %w", prefix, err)
	}
	return nil
}

// ParseSourceDigest parses a SHA-256 source checksum with or without the
// sha256: prefix.
func ParseSourceDigest(value string) (artifact.Digest, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", errors.New("sha256 is required")
	}
	if !strings.HasPrefix(value, "sha256:") {
		value = "sha256:" + value
	}
	return artifact.ParseDigest(value)
}

func validateEnvMap(prefix string, env map[string]string) error {
	for key := range env {
		if strings.TrimSpace(key) == "" || strings.ContainsAny(key, "= \t\n") {
			return fmt.Errorf("%s: %q is not an environment variable name", prefix, key)
		}
	}
	return nil
}

func validateMountID(kind, id string) error {
	if len(id) > 128 {
		return fmt.Errorf("%s id %q must be 1-128 characters", kind, id)
	}
	for index, r := range id {
		valid := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-'
		if !valid || (index == 0 && (r == '.' || r == '-')) {
			return fmt.Errorf("%s id %q must use letters, digits, '.', '_' or '-' and must not start with '.' or '-'", kind, id)
		}
	}
	return nil
}

func validateMountTargets(file File, guestOS string) error {
	for _, secret := range file.Build.Secrets {
		if err := validateMountTarget("secret", secret.ID, secret.Target, guestOS); err != nil {
			return err
		}
	}
	seen := map[string]string{}
	for _, cache := range file.Build.Caches {
		if err := validateMountTarget("cache", cache.ID, cache.Target, guestOS); err != nil {
			return err
		}
		normalized := cache.Target
		if guestOS == "windows" {
			normalized = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(normalized), "/", `\`))
		} else {
			normalized = path.Clean(strings.TrimSpace(normalized))
		}
		if previous, exists := seen[normalized]; exists {
			return fmt.Errorf("duplicate cache target %s (caches %q and %q)", cache.Target, previous, cache.ID)
		}
		seen[normalized] = cache.ID
	}
	return nil
}

func validateMountTarget(kind, id, target, guestOS string) error {
	target = strings.TrimSpace(target)
	if target == "" {
		return fmt.Errorf("%s %q needs a target", kind, id)
	}
	if guestOS == "windows" {
		if len(target) < 3 || target[1] != ':' || (target[2] != '\\' && target[2] != '/') {
			return fmt.Errorf("%s %q target must be an absolute Windows path: %s", kind, id, target)
		}
		drive := target[0]
		if (drive < 'a' || drive > 'z') && (drive < 'A' || drive > 'Z') {
			return fmt.Errorf("%s %q target must be an absolute Windows path: %s", kind, id, target)
		}
		normalized := strings.ReplaceAll(target, "/", `\`)
		for _, segment := range strings.Split(normalized, `\`) {
			if segment == ".." {
				return fmt.Errorf("%s %q target must not contain '..': %s", kind, id, target)
			}
		}
		if strings.TrimRight(normalized, `\`) == "" || len(strings.TrimRight(normalized, `\`)) <= 2 {
			return fmt.Errorf("%s %q target must be below the drive root: %s", kind, id, target)
		}
		return nil
	}
	if !strings.HasPrefix(target, "/") {
		return fmt.Errorf("%s %q target must be an absolute path: %s", kind, id, target)
	}
	for _, segment := range strings.Split(target, "/") {
		if segment == ".." {
			return fmt.Errorf("%s %q target must not contain '..': %s", kind, id, target)
		}
	}
	cleaned := path.Clean(target)
	if cleaned == "/" || cleaned == "." {
		return fmt.Errorf("%s %q target must not be the guest root", kind, id)
	}
	reserved := []string{"/proc", "/sys", "/dev"}
	if kind == "cache" {
		reserved = append(reserved, "/run")
	}
	if kind == "secret" {
		reserved = append(reserved, "/paca/secrets")
	}
	for _, root := range reserved {
		if cleaned == root || strings.HasPrefix(cleaned, root+"/") {
			return fmt.Errorf("%s %q target %s is reserved", kind, id, cleaned)
		}
	}
	return nil
}

func validatePlatform(platform Platform) error {
	switch platform.OS {
	case "", "linux", "macos", "windows":
	default:
		return fmt.Errorf("platform.os must be linux, macos or windows, got %q", platform.OS)
	}
	switch platform.Arch {
	case "", "amd64", "arm64":
	default:
		return fmt.Errorf("platform.arch must be amd64 or arm64, got %q", platform.Arch)
	}
	return nil
}

func validateStep(index int, step Step, secretIDs, cacheIDs map[string]string) error {
	stepNumber := index + 1
	count := 0
	if step.Run != nil {
		count++
		if strings.TrimSpace(*step.Run) == "" {
			return fmt.Errorf("step %d: run command is empty", stepNumber)
		}
	}
	if step.Copy != nil {
		count++
		if step.Copy.From == "" || step.Copy.To == "" {
			return fmt.Errorf("step %d: copy needs from and to", stepNumber)
		}
		if step.Copy.Mode != "" {
			if _, err := ParseMode(step.Copy.Mode); err != nil {
				return fmt.Errorf("step %d: copy.mode: %w", stepNumber, err)
			}
		}
		if strings.ContainsAny(step.Copy.Owner, " \t\n") {
			return fmt.Errorf("step %d: copy.owner %q must not contain whitespace", stepNumber, step.Copy.Owner)
		}
	}
	if step.Reboot != nil {
		count++
		if step.Reboot.Timeout != "" {
			if _, err := ParseTimeout(step.Reboot.Timeout); err != nil {
				return fmt.Errorf("step %d: reboot.timeout: %w", stepNumber, err)
			}
		}
	}
	if count != 1 {
		return fmt.Errorf("step %d: exactly one of run, copy or reboot is required", stepNumber)
	}
	if step.Timeout != "" {
		if _, err := ParseTimeout(step.Timeout); err != nil {
			return fmt.Errorf("step %d: timeout: %w", stepNumber, err)
		}
	}
	if step.Cache && step.Reboot != nil {
		return fmt.Errorf("step %d: reboot cannot be cached", stepNumber)
	}
	if step.Run == nil {
		action := "copy"
		if step.Reboot != nil {
			action = "reboot"
		}
		for _, modifier := range []struct {
			name string
			set  bool
		}{
			{"workdir", step.Workdir != ""},
			{"user", step.User != ""},
			{"shell", step.Shell != ""},
			{"timeout", step.Timeout != ""},
			{"env", len(step.Env) > 0},
			{"secrets", len(step.Secrets) > 0},
			{"caches", len(step.Caches) > 0},
		} {
			if modifier.set {
				return fmt.Errorf("step %d: %s is not valid on a %s step", stepNumber, modifier.name, action)
			}
		}
	}
	for _, id := range step.Secrets {
		if _, ok := secretIDs[id]; !ok {
			return fmt.Errorf("step %d: unknown secret %q", stepNumber, id)
		}
	}
	for _, id := range step.Caches {
		if _, ok := cacheIDs[id]; !ok {
			return fmt.Errorf("step %d: unknown cache %q", stepNumber, id)
		}
	}
	return nil
}

// Resolve validates that the host can build this definition and returns a plan.
// The bootstrap digest is recorded in the lockfile.
func Resolve(file File, hostOS, hostArch string) (Plan, error) {
	return ResolveWithOptions(file, hostOS, hostArch, ResolveOptions{})
}

// ResolveWithOptions validates and resolves a Pacafile with explicit policy.
func ResolveWithOptions(file File, hostOS, hostArch string, options ResolveOptions) (Plan, error) {
	file = normalize(file)
	if err := Validate(file); err != nil {
		return Plan{}, err
	}
	platform := effectivePlatform(file, hostOS, hostArch)
	if err := validateMountTargets(file, platform.OS); err != nil {
		return Plan{}, err
	}
	boot := platform.Boot
	for index, step := range file.Build.Steps {
		if step.Reboot != nil && boot != "disk" {
			return Plan{}, fmt.Errorf("step %d: reboot is only valid for disk-backed guests", index+1)
		}
	}
	if file.Build.Shell == "" {
		file.Build.Shell = defaultShell(platform.OS)
	}
	if err := validateBootstrapPlatform(file, platform); err != nil {
		return Plan{}, err
	}
	digest, err := scratchBootstrapDigest(file, platform)
	if err != nil {
		return Plan{}, err
	}
	scratchDigest := digest
	target := options.Target
	if target == "" {
		target = DefaultTarget(file.Name)
	}
	if err := artifact.ValidateName(target); err != nil {
		return Plan{}, fmt.Errorf("target: %w", err)
	}
	plan := Plan{File: file, Platform: platform, Target: target, HostOS: hostOS, HostArch: hostArch, ScratchDigest: scratchDigest}
	switch platform.OS {
	case "linux":
		plan.Backend = "linux-rootfs"
		if hostOS == "windows" {
			if hostArch != "amd64" || platform.Arch != "amd64" {
				return Plan{}, fmt.Errorf("linux guests on Windows HCS are amd64 only, guest is %s and host is %s", platform.Arch, hostArch)
			}
		} else {
			if hostOS != "linux" && hostOS != "darwin" {
				return Plan{}, fmt.Errorf("linux guest builds require a linux host, macOS VZ, or Windows HCS, host is %s/%s", hostOS, hostArch)
			}
			if hostArch != platform.Arch {
				return Plan{}, fmt.Errorf("linux guest is %s, host is %s", platform.Arch, hostArch)
			}
		}
	case "macos":
		plan.Backend = "macos-vz"
		if hostOS != "darwin" || hostArch != "arm64" {
			return Plan{}, fmt.Errorf("macos guest builds require Apple silicon, host is %s/%s", hostOS, hostArch)
		}
		if platform.Arch != "arm64" {
			return Plan{}, fmt.Errorf("macos guests must be arm64, got %s", platform.Arch)
		}
	case "windows":
		plan.Backend = "windows-hcs"
		if hostOS != "windows" {
			return Plan{}, fmt.Errorf("windows guest builds require a windows host, host is %s/%s", hostOS, hostArch)
		}
		if hostArch != platform.Arch {
			return Plan{}, fmt.Errorf("windows guest is %s, host is %s", platform.Arch, hostArch)
		}
	}
	if file.Build.VTPM && platform.OS != "windows" {
		return Plan{}, fmt.Errorf("build.vtpm is only supported for Windows guests, got %s", platform.OS)
	}
	return plan, nil
}

func scratchBootstrapDigest(file File, platform Platform) (artifact.Digest, error) {
	bootstrap, err := resolvedBootstrap(file.Bootstrap)
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(struct {
		Platform  string     `json:"platform"`
		Bootstrap *Bootstrap `json:"bootstrap"`
	}{
		Platform:  platform.OS + "/" + platform.Arch,
		Bootstrap: bootstrap,
	})
	if err != nil {
		return "", fmt.Errorf("bootstrap: %w", err)
	}
	return artifact.FromBytes(data), nil
}

// ResolvedBootstrap returns a copy of the Pacafile bootstrap with any catalog
// aliases replaced by their pinned media URL and SHA-256. It is used for
// provenance/cache identity and by platform bootstrappers.
func (f File) ResolvedBootstrap() (*Bootstrap, error) {
	return resolvedBootstrap(f.Bootstrap)
}

func resolvedBootstrap(in *Bootstrap) (*Bootstrap, error) {
	if in == nil {
		return nil, nil
	}
	out := &Bootstrap{}
	if in.Linux != nil {
		source, err := resolveSource(in.Linux.Rootfs, "linux")
		if err != nil {
			return nil, err
		}
		out.Linux = &LinuxBootstrap{Rootfs: source}
	}
	if in.MacOS != nil {
		source, err := resolveSource(in.MacOS.RestoreImage, "macos")
		if err != nil {
			return nil, err
		}
		diskSize := in.MacOS.DiskSize
		if strings.TrimSpace(diskSize) == "" && strings.TrimSpace(in.MacOS.RestoreImage.Catalog) != "" {
			if entry, ok := baseimages.Lookup(in.MacOS.RestoreImage.Catalog); ok {
				diskSize = entry.DiskSize
			}
		}
		out.MacOS = &MacOSBootstrap{RestoreImage: source, DiskSize: diskSize}
	}
	if in.Windows != nil {
		source, err := resolveSource(in.Windows.ISO, "windows")
		if err != nil {
			return nil, err
		}
		diskSize := in.Windows.DiskSize
		imageIndex := in.Windows.ImageIndex
		if strings.TrimSpace(in.Windows.ISO.Catalog) != "" {
			if entry, ok := baseimages.Lookup(in.Windows.ISO.Catalog); ok {
				if strings.TrimSpace(diskSize) == "" {
					diskSize = entry.DiskSize
				}
				if imageIndex == 0 {
					imageIndex = entry.ImageIndex
				}
			}
		}
		out.Windows = &WindowsBootstrap{ISO: source, DiskSize: diskSize, ImageIndex: imageIndex, ProductKey: in.Windows.ProductKey}
	}
	return out, nil
}

func resolveSource(source Source, kind string) (Source, error) {
	if catalog := strings.TrimSpace(source.Catalog); catalog != "" {
		entry, ok := baseimages.Lookup(catalog)
		if !ok {
			return Source{}, fmt.Errorf("bootstrap: unknown catalog source %q", catalog)
		}
		if entry.Kind != kind {
			return Source{}, fmt.Errorf("bootstrap: catalog source %q is for %s, not %s", catalog, entry.Kind, kind)
		}
		return Source{URL: entry.URL, SHA256: entry.SHA256}, nil
	}
	return Source{URL: strings.TrimSpace(source.URL), SHA256: strings.TrimSpace(source.SHA256)}, nil
}

func normalize(file File) File {
	if file.Version == "" {
		file.Version = Version
	}
	if file.Platform != nil {
		platform := *file.Platform
		platform.OS = canonicalOS(platform.OS)
		platform.Arch = canonicalArch(platform.Arch)
		file.Platform = &platform
	}
	inferPlatformFromBootstrap(&file)
	return file
}

// inferPlatformFromBootstrap fills an omitted platform from a catalog
// bootstrap source. A short `bootstrap: ubuntu-24.04.5-amd64` therefore names
// the guest without repeating platform or from.
func inferPlatformFromBootstrap(file *File) {
	if file.Bootstrap == nil {
		return
	}
	var source Source
	switch {
	case file.Bootstrap.Linux != nil:
		source = file.Bootstrap.Linux.Rootfs
	case file.Bootstrap.MacOS != nil:
		source = file.Bootstrap.MacOS.RestoreImage
	case file.Bootstrap.Windows != nil:
		source = file.Bootstrap.Windows.ISO
	default:
		return
	}
	catalog := strings.TrimSpace(source.Catalog)
	if catalog == "" {
		return
	}
	entry, ok := baseimages.Lookup(catalog)
	if !ok {
		return
	}
	if file.Platform == nil {
		file.Platform = &Platform{}
	}
	platform := *file.Platform
	if platform.OS == "" {
		platform.OS = entry.OS
	}
	if platform.Arch == "" {
		platform.Arch = entry.Arch
	}
	file.Platform = &platform
}

// canonicalOS accepts the names people type for a guest OS.
func canonicalOS(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "darwin", "mac", "osx", "macos":
		return "macos"
	case "linux":
		return "linux"
	case "windows", "win":
		return "windows"
	default:
		return strings.ToLower(strings.TrimSpace(value))
	}
}

// canonicalArch accepts the names people type for a guest architecture.
func canonicalArch(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "x86_64", "x86-64", "x64", "amd64":
		return "amd64"
	case "aarch64", "arm64v8", "arm64":
		return "arm64"
	default:
		return strings.ToLower(strings.TrimSpace(value))
	}
}

// effectivePlatform fills an omitted platform from the host. Every currently
// supported build runs a guest for the host platform, so the host is the right
// default and a mismatch is caught below.
func effectivePlatform(file File, hostOS, hostArch string) Platform {
	var platform Platform
	if file.Platform != nil {
		platform = *file.Platform
	}
	if platform.OS == "" {
		platform.OS = guestOS(hostOS)
	}
	if platform.Arch == "" {
		platform.Arch = hostArch
	}
	platform.Boot = defaultBoot(platform.OS)
	return platform
}

func guestOS(hostOS string) string {
	if hostOS == "darwin" {
		return "macos"
	}
	return hostOS
}

func defaultBoot(os string) string {
	if os == "linux" {
		return "rootfs"
	}
	return "disk"
}

func defaultShell(os string) string {
	if os == "windows" {
		return "cmd /c"
	}
	return "/bin/sh -ec"
}

// ParseTimeout validates a duration such as 10m or 1h30m. An empty value means
// no timeout. Invalid values are errors so a typo cannot silently disable a
// timeout.
func ParseTimeout(value string) (time.Duration, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return 0, nil
	}
	duration, err := time.ParseDuration(trimmed)
	if err != nil || duration <= 0 {
		return 0, fmt.Errorf("invalid duration %q; use a value such as 10m or 1h30m", value)
	}
	return duration, nil
}

// ParseMemoryMiB parses a memory size. A bare number is MiB. Suffixes g, gb,
// gib, m, mb, mib, t, tb and tib are accepted in any case.
func ParseMemoryMiB(value string) (int, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return 0, nil
	}
	lower := strings.ToLower(trimmed)
	multiplier := 1
	for _, suffix := range []struct {
		text       string
		multiplier int
	}{
		{"tib", 1024 * 1024}, {"tb", 1024 * 1024}, {"ti", 1024 * 1024}, {"t", 1024 * 1024},
		{"gib", 1024}, {"gb", 1024}, {"gi", 1024}, {"g", 1024},
		{"mib", 1}, {"mb", 1}, {"mi", 1}, {"m", 1},
	} {
		if strings.HasSuffix(lower, suffix.text) {
			multiplier = suffix.multiplier
			lower = strings.TrimSuffix(lower, suffix.text)
			break
		}
	}
	number, err := strconv.Atoi(strings.TrimSpace(lower))
	if err != nil || number <= 0 {
		return 0, fmt.Errorf("invalid memory %q; use a size such as 512MiB or 8GiB", value)
	}
	return number * multiplier, nil
}

// ParseSizeBytes parses a disk or memory size into bytes. Bare numbers are
// MiB, matching ParseMemoryMiB.
func ParseSizeBytes(value string) (uint64, error) {
	mib, err := ParseMemoryMiB(value)
	if err != nil {
		return 0, errors.New(strings.ReplaceAll(err.Error(), "memory", "size"))
	}
	return uint64(mib) << 20, nil
}

// ParseMode parses a copy mode such as 0755 or 0o755.
func ParseMode(value string) (uint32, error) {
	trimmed := strings.TrimSpace(value)
	trimmed = strings.TrimPrefix(trimmed, "0o")
	trimmed = strings.TrimPrefix(trimmed, "0O")
	parsed, err := strconv.ParseUint(trimmed, 8, 32)
	if err != nil || parsed > 0o7777 {
		return 0, fmt.Errorf("invalid mode %q; use octal such as 0755", value)
	}
	return uint32(parsed), nil
}

var knownFields = []string{
	"version", "name", "from", "bootstrap", "platform", "resources", "context", "build",
	"os", "arch", "cpu", "memory", "dir",
	"workdir", "user", "shell", "network", "timeout", "env", "secrets", "caches", "steps",
	"run", "copy", "reboot", "cache", "to", "mode", "owner", "id", "target",
	"image", "entrypoint", "cmd", "policy",
	"linux", "macos", "windows", "rootfs", "restoreImage", "diskSize", "iso", "imageIndex", "productKey", "url", "sha256",
}

// typeFields narrows a field suggestion to the struct that produced the error.
var typeFields = map[string][]string{
	"File":             {"version", "name", "from", "bootstrap", "platform", "resources", "context", "build"},
	"Platform":         {"os", "arch"},
	"Resources":        {"cpu", "memory"},
	"Build":            {"workdir", "user", "shell", "network", "timeout", "env", "secrets", "caches", "steps"},
	"Context":          {"dir"},
	"Image":            {"env", "workdir", "user", "entrypoint", "cmd", "policy"},
	"Step":             {"run", "copy", "reboot", "workdir", "user", "shell", "timeout", "cache", "env", "secrets", "caches"},
	"CopyStep":         {"from", "to", "mode", "owner"},
	"RebootStep":       {"timeout"},
	"Bootstrap":        {"linux", "macos", "windows"},
	"LinuxBootstrap":   {"rootfs"},
	"MacOSBootstrap":   {"restoreImage", "diskSize"},
	"WindowsBootstrap": {"iso", "diskSize", "imageIndex", "productKey"},
	"Source":           {"url", "sha256"},
}

var fieldRenames = map[string]string{
	"cwd":    "workdir",
	"docker": "build",
}

func fieldSuggestion(field string, candidates []string) string {
	if replacement, ok := fieldRenames[field]; ok {
		return "; did you mean " + replacement + "?"
	}
	limit := 2
	if len(field) <= 3 {
		limit = 1
	}
	best, bestDistance := "", limit+1
	for _, candidate := range candidates {
		if distance := editDistance(field, candidate); distance < bestDistance {
			best, bestDistance = candidate, distance
		}
	}
	if best == "" || best == field {
		return ""
	}
	return "; did you mean " + best + "?"
}

func sortedKeys(set map[string]bool) []string {
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func annotateKnownField(err error) error {
	message := err.Error()
	if strings.Contains(message, "did you mean") {
		return err
	}
	start := strings.Index(message, "field ")
	if start < 0 {
		return err
	}
	rest := message[start+len("field "):]
	end := strings.Index(rest, " not found")
	if end <= 0 {
		return err
	}
	candidates := knownFields
	if marker := strings.Index(message, "in type pacafile."); marker >= 0 {
		name := message[marker+len("in type pacafile."):]
		for index, character := range name {
			if character != '_' && (character < 'a' || character > 'z') && (character < 'A' || character > 'Z') && (character < '0' || character > '9') {
				name = name[:index]
				break
			}
		}
		if fields, ok := typeFields[name]; ok {
			candidates = fields
		}
	}
	if suggestion := fieldSuggestion(rest[:end], candidates); suggestion != "" {
		return errors.New(message + suggestion)
	}
	return err
}

// editDistance is the Levenshtein distance between two short field names.
func editDistance(a, b string) int {
	previous := make([]int, len(b)+1)
	current := make([]int, len(b)+1)
	for j := range previous {
		previous[j] = j
	}
	for i := 1; i <= len(a); i++ {
		current[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			current[j] = min(previous[j]+1, current[j-1]+1, previous[j-1]+cost)
		}
		previous, current = current, previous
	}
	return previous[len(b)]
}

func min(values ...int) int {
	smallest := values[0]
	for _, value := range values[1:] {
		if value < smallest {
			smallest = value
		}
	}
	return smallest
}

// PolicyUsesContext reports whether image.policy names a relative policy file
// and therefore makes the build context an input to the image artifact.
func PolicyUsesContext(file File) bool {
	source := strings.TrimSpace(file.Image.Policy)
	if source == "" || netpolicy.IsPreset(source) {
		return false
	}
	return !filepath.IsAbs(source)
}

// ResolvePolicy reads and validates the default policy declared by
// image.policy. A preset name resolves to the built-in document, and a file
// path is resolved relative to the build context directory (or the current
// directory when context is unset), matching copy sources.
func ResolvePolicy(file File) ([]byte, string, error) {
	source := strings.TrimSpace(file.Image.Policy)
	if source == "" {
		return nil, "", nil
	}
	var data []byte
	var err error
	if netpolicy.IsPreset(source) {
		data, err = netpolicy.SourceData(source)
	} else {
		data, err = os.ReadFile(file.ResolvePolicyPath(source))
	}
	if err != nil {
		return nil, "", fmt.Errorf("image.policy %q: %w", source, err)
	}
	if _, err := netpolicy.LoadData(data, source); err != nil {
		return nil, "", fmt.Errorf("image.policy %q: %w", source, err)
	}
	return data, source, nil
}

// CheckFiles verifies the parts of a Pacafile that touch the host filesystem:
// the context directory, default policy and every copy source. Run it after
// Validate for a `--check` that fails before booting a VM.
func CheckFiles(file File) error {
	if file.Context.Dir != "" {
		contextDir := file.ContextDir()
		info, err := os.Stat(contextDir)
		if err != nil {
			return fmt.Errorf("context %s: %w", contextDir, err)
		}
		if !info.IsDir() {
			return fmt.Errorf("context %s is not a directory", contextDir)
		}
	}
	if _, _, err := ResolvePolicy(file); err != nil {
		return err
	}
	for index, step := range file.Build.Steps {
		if step.Copy == nil {
			continue
		}
		source := file.ResolveCopySource(step.Copy.From)
		if _, err := os.Stat(source); err != nil {
			return fmt.Errorf("step %d: copy source %s (%s): %w", index+1, step.Copy.From, source, err)
		}
	}
	return nil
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
	Policy         string `yaml:"policy,omitempty"`
	Builder        string `yaml:"builder,omitempty"`
	BuilderVersion string `yaml:"builderVersion,omitempty"`
	Context        string `yaml:"context,omitempty"`
	BuiltAt        string `yaml:"builtAt"`
}

// ReadLock reads an existing Pacafile lock file.
func ReadLock(path string) (Lock, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Lock{}, err
	}
	var lock Lock
	if err := yaml.Unmarshal(data, &lock); err != nil {
		return Lock{}, fmt.Errorf("parse %s: %w", path, err)
	}
	return lock, nil
}

// LockDifferences returns human-readable field differences between an existing
// lock and a newly computed one. BuiltAt is deliberately ignored: the timestamp
// records when the inputs or output last changed, not every invocation.
func LockDifferences(existing, desired Lock) []string {
	fields := []struct {
		name     string
		existing string
		desired  string
	}{
		{"apiVersion", existing.APIVersion, desired.APIVersion},
		{"base", existing.Base, desired.Base},
		{"output", existing.Output, desired.Output},
		{"policy", existing.Policy, desired.Policy},
		{"builder", existing.Builder, desired.Builder},
		{"builderVersion", existing.BuilderVersion, desired.BuilderVersion},
		{"context", existing.Context, desired.Context},
	}
	var differences []string
	for _, field := range fields {
		if field.existing != field.desired {
			differences = append(differences, fmt.Sprintf("%s: lockfile %q, current %q", field.name, field.existing, field.desired))
		}
	}
	return differences
}

// WriteLock writes a Pacafile lock file. When every recorded input and output
// matches the existing lock, the existing file and its builtAt timestamp are
// kept so identical rebuilds do not churn the working tree.
func WriteLock(path string, lock Lock) error {
	if existing, err := ReadLock(path); err == nil && len(LockDifferences(existing, lock)) == 0 {
		return nil
	}
	data, err := yaml.Marshal(lock)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

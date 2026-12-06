package image

import (
	"context"
	"fmt"
	"strings"

	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/oci"
)

// PullOptions control a registry pull.
type PullOptions struct {
	Name        string
	Force       bool
	Credentials *oci.Credentials
	Agent       []byte // optional Linux guest agent to install into a rootfs
	Log         func(string)
}

// Pull resolves and materializes an OCI image under <homeDir>/vms/<name>. Tart
// disk images and Linux rootfs images are recognized by their layer layout.
func Pull(ctx context.Context, homeDir, reference string, options PullOptions) (Image, error) {
	ref, err := oci.ParseReference(reference)
	if err != nil {
		return Image{}, err
	}
	name := options.Name
	if name == "" {
		name = oci.DefaultImageName(ref)
	}
	if !validImageName(name) {
		return Image{}, fmt.Errorf("invalid local image name %q", name)
	}
	client := oci.NewRegistryClient(ref, options.Credentials)
	resolved, err := client.Resolve(ctx)
	if err != nil {
		return Image{}, err
	}
	store, err := oci.NewContentStore(home.Store(homeDir))
	if err != nil {
		return Image{}, err
	}
	blobs := &oci.CachingBlobSource{Store: store, Remote: client}
	target := home.ImageDir(homeDir, name)
	log := options.Log
	if log == nil {
		log = func(string) {}
	}

	switch {
	case len(resolved.Manifest.Layers) == 0:
		return Image{}, fmt.Errorf("image %s has no layers", reference)
	case resolved.Manifest.Layers[0].MediaType == oci.TartConfig:
		_, err = Assemble(ctx, resolved, name, target, options.Force, blobs, log)
	case strings.Contains(resolved.Manifest.Layers[0].MediaType, "tar"):
		_, err = UnpackRootfs(ctx, resolved, name, target, options.Force, blobs, log)
		if err == nil && len(options.Agent) > 0 {
			err = InstallLinuxAgent(target, options.Agent, 0)
		}
	default:
		err = fmt.Errorf("unsupported image layout: first layer is %s", resolved.Manifest.Layers[0].MediaType)
	}
	if err != nil {
		return Image{}, err
	}
	return Load(target)
}

func validImageName(name string) bool {
	if name == "" || len(name) > 128 {
		return false
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z') && !(r >= 'A' && r <= 'Z') &&
			!(r >= '0' && r <= '9') && r != '.' && r != '_' && r != '-' {
			return false
		}
	}
	return true
}

package image

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"rodent.software/paca/artifact"
	"rodent.software/paca/internal/home"
)

// PublishOptions control how a built image replaces its host-local image
// directory. Config, Agent and Policy override the corresponding files read
// from the built image when set.
type PublishOptions struct {
	Config *Config
	Agent  *AgentMarker
	Policy []byte
	Source Source
}

// Publish writes a completed build directly to <home>/vms/<name>, replacing any
// previous image with that name. There is no intermediate chunk or artifact
// store: the host keeps one native image directory (a Linux rootfs tree or
// layer archive, a raw macOS disk plus NVRAM, or a Windows VHDX).
func Publish(homeDir string, built Image, options PublishOptions) (Image, artifact.Digest, error) {
	if err := artifact.ValidateName(options.Source.Name); err != nil {
		return Image{}, "", err
	}
	name := options.Source.Name
	target := home.ImageDir(homeDir, name)
	parent := filepath.Dir(target)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return Image{}, "", err
	}
	staging, err := os.MkdirTemp(parent, "."+name+".publish-*")
	if err != nil {
		return Image{}, "", err
	}
	committed := false
	defer func() {
		if !committed {
			_ = os.RemoveAll(staging)
		}
	}()

	config := built.Config
	if options.Config != nil {
		config = *options.Config
	}
	configData, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return Image{}, "", err
	}
	if err := os.WriteFile(filepath.Join(staging, "config.json"), configData, 0o644); err != nil {
		return Image{}, "", err
	}

	agent := built.Agent
	if options.Agent != nil {
		agent = options.Agent
	}
	if agent != nil {
		data, err := json.MarshalIndent(agent, "", "  ")
		if err != nil {
			return Image{}, "", err
		}
		if err := os.WriteFile(filepath.Join(staging, "agent.json"), data, 0o644); err != nil {
			return Image{}, "", err
		}
	}

	policy := built.Policy
	if options.Policy != nil {
		policy = options.Policy
	}
	if len(policy) > 0 {
		if err := os.WriteFile(filepath.Join(staging, "policy.yaml"), policy, 0o644); err != nil {
			return Image{}, "", err
		}
	}

	rootfs := config.OS == "linux" && (config.Boot == "rootfs" || config.DiskFormat == "rootfs" ||
		(config.Boot == "" && config.DiskFormat == ""))
	if rootfs {
		moved := false
		for _, dir := range []string{"rootfs", RootfsLayersDirectory} {
			source := filepath.Join(built.Dir, dir)
			if _, statErr := os.Stat(source); statErr != nil {
				if errors.Is(statErr, os.ErrNotExist) {
					continue
				}
				return Image{}, "", statErr
			}
			if err := moveTree(source, filepath.Join(staging, dir)); err != nil {
				return Image{}, "", fmt.Errorf("publish %s: %w", dir, err)
			}
			moved = true
		}
		if !moved {
			return Image{}, "", fmt.Errorf("built image %s has no rootfs", built.Dir)
		}
	} else {
		diskName := "disk.img"
		if config.EffectiveDiskFormat() == "vhdx" {
			diskName = "disk.vhdx"
		}
		chain := built.Chain
		loaded, chainErr := LoadDiskChain(built.Dir)
		if chainErr != nil {
			return Image{}, "", fmt.Errorf("publish disk chain: %w", chainErr)
		}
		if len(loaded.Parents) > 0 || loaded.Version != 0 {
			chain = loaded
		}
		sourceDisk := built.DiskPath()
		if err := chain.Validate(sourceDisk, true); err != nil {
			return Image{}, "", fmt.Errorf("publish disk chain: %w", err)
		}
		if err := moveFile(sourceDisk, filepath.Join(staging, diskName)); err != nil {
			return Image{}, "", fmt.Errorf("publish disk: %w", err)
		}
		if len(chain.Parents) > 0 {
			if err := WriteDiskChain(staging, chain); err != nil {
				return Image{}, "", fmt.Errorf("publish disk chain: %w", err)
			}
		}
		nvramSource := filepath.Join(built.Dir, "nvram.bin")
		if _, err := os.Stat(nvramSource); err == nil {
			if err := moveFile(nvramSource, filepath.Join(staging, "nvram.bin")); err != nil {
				return Image{}, "", fmt.Errorf("publish nvram: %w", err)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return Image{}, "", err
		}
	}

	now := time.Now().UTC().Format(time.RFC3339)
	source := options.Source
	source.Name = name
	if source.AssembledAt == "" {
		source.AssembledAt = now
	}
	if source.Reference == "" {
		source.Reference = name
	}
	digest := identityDigest(config, agent, policy, source)
	source.Digest = digest.String()
	source.Directory = target
	sourceData, err := json.MarshalIndent(source, "", "  ")
	if err != nil {
		return Image{}, "", err
	}
	if err := os.WriteFile(filepath.Join(staging, "source.json"), sourceData, 0o644); err != nil {
		return Image{}, "", err
	}
	if existing, loadErr := Load(target); loadErr == nil {
		referencedBy, err := DiskChainReferences(homeDir, existing.DiskPath(), name)
		if err != nil {
			return Image{}, "", err
		}
		if referencedBy != "" {
			return Image{}, "", fmt.Errorf("image %q is a disk parent of image %q; remove the dependent image first", name, referencedBy)
		}
	}
	if err := replaceDirectory(staging, target); err != nil {
		return Image{}, "", err
	}
	committed = true
	published, err := Load(target)
	if err != nil {
		return Image{}, "", err
	}
	return published, digest, nil
}

func replaceDirectory(staging, target string) error {
	backup := ""
	if _, err := os.Stat(target); err == nil {
		parent := filepath.Dir(target)
		old, err := os.MkdirTemp(parent, "."+filepath.Base(target)+".old-*")
		if err != nil {
			return err
		}
		if err := os.Remove(old); err != nil {
			return err
		}
		if err := os.Rename(target, old); err != nil {
			return err
		}
		backup = old
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(staging, target); err != nil {
		if backup != "" {
			_ = os.Rename(backup, target)
		}
		return err
	}
	if backup != "" {
		_ = os.RemoveAll(backup)
	}
	return nil
}

func moveTree(source, target string) error {
	if err := os.Rename(source, target); err == nil {
		return nil
	}
	info, err := os.Stat(source)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return moveFile(source, target)
	}
	if err := os.MkdirAll(target, info.Mode().Perm()); err != nil {
		return err
	}
	if err := copyTree(source, target); err != nil {
		return err
	}
	return os.RemoveAll(source)
}

func moveFile(source, target string) error {
	if err := os.Rename(source, target); err == nil {
		return nil
	}
	if err := copyFile(source, target); err != nil {
		return err
	}
	return os.Remove(source)
}

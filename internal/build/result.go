package build

import (
	"context"
	"fmt"
	"io"
	"path"
	"strings"

	"rodent.software/paca/artifact"
	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/image"
)

// isLocalBuildTarget reports whether ref names an image saved in the local
// artifact store rather than a remote store. Builders materialize local targets
// so the result can be passed to `paca run` or `paca create` immediately.
func isLocalBuildTarget(ref artifact.Reference) bool {
	return ref.Scheme == "file" || ref.Name == "local" || strings.HasPrefix(ref.Name, "local/")
}

// localTargetImageName returns the materialized local image name for a local
// target, matching `paca image pull`'s default naming.
func localTargetImageName(ref artifact.Reference) string {
	return path.Base(ref.Name)
}

// materializeBuildTarget extracts a newly saved local target into the local
// image directory used by `paca run` and `paca create`. Remote targets have no
// local directory and return an empty name.
func materializeBuildTarget(ctx context.Context, homeDir string, store artifact.Store, ref artifact.Reference, digest artifact.Digest, log io.Writer) (string, error) {
	if !isLocalBuildTarget(ref) {
		return "", nil
	}
	name := localTargetImageName(ref)
	if name == "" || name == "." || name == "/" {
		return "", fmt.Errorf("cannot derive a local image name from %s", ref.String())
	}
	manifest, err := store.GetManifest(ctx, digest)
	if err != nil {
		return "", fmt.Errorf("load built manifest: %w", err)
	}
	target := home.ImageDir(homeDir, name)
	if _, err := image.MaterializeLocal(ctx, manifest, name, target, true, store, func(message string) {
		fmt.Fprintln(log, message)
	}); err != nil {
		return "", fmt.Errorf("materialize local image %s: %w", name, err)
	}
	return name, nil
}

// reportBuildResult prints the saved reference, digest, and an actionable next
// command for local builds.
func reportBuildResult(out io.Writer, ref artifact.Reference, digest artifact.Digest, localName string) {
	fmt.Fprintf(out, "built %s (%s)\n", ref.String(), digest)
	if localName != "" {
		fmt.Fprintf(out, "run: paca run %s -- <command>\n", localName)
	}
}

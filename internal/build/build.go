// Package build executes Pacafile builds against the local runtime and image store.
package build

import (
	"context"
	"errors"
	"io"

	"rodent.software/paca/artifact"
	"rodent.software/paca/internal/image"
)

// Options configure output and optional remote publication for a build.
type Options struct {
	// Log receives build progress. Nil discards it.
	Log io.Writer
	// Output receives the final digest lines. Nil discards them.
	Output io.Writer
	// PushOutput publishes a built image when --push is set.
	PushOutput func(context.Context, image.Image, artifact.Reference, image.SaveOptions) (artifact.Digest, error)
	// Keep retains a failed builder VM for inspection.
	Keep bool
	// Locked makes the build fail if Pacafile.lock is missing or would change.
	Locked bool
}

func (o Options) logWriter() io.Writer {
	if o.Log != nil {
		return o.Log
	}
	return io.Discard
}

func (o Options) outputWriter() io.Writer {
	if o.Output != nil {
		return o.Output
	}
	return io.Discard
}

func (o Options) push(ctx context.Context, built image.Image, ref artifact.Reference, options image.SaveOptions) (artifact.Digest, error) {
	if o.PushOutput == nil {
		return "", errors.New("build push is not configured")
	}
	options.Reference = &ref
	return o.PushOutput(ctx, built, ref, options)
}

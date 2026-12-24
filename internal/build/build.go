// Package build executes Pacafile builds directly into host-local images.
package build

import (
	"io"
)

// Options configure output and inspection for a build.
type Options struct {
	// Log receives build progress. Nil discards it.
	Log io.Writer
	// Output receives the final image lines. Nil discards them.
	Output io.Writer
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

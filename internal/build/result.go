package build

import (
	"fmt"
	"io"

	"rodent.software/paca/artifact"
)

// reportBuildResult prints the local image name, identity digest, and the next
// command.
func reportBuildResult(out io.Writer, name string, digest artifact.Digest) {
	fmt.Fprintf(out, "built %s (%s)\n", name, digest)
	fmt.Fprintf(out, "run: paca run %s -- <command>\n", name)
}

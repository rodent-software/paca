//go:build darwin

package runtime

import "context"

// Run boots a Linux rootfs image on macOS VZ and runs one command. macOS disk
// images use create/exec instead; Windows guests are not supported on macOS.
func Run(ctx context.Context, homeDir, target string, options RunOptions, command []string) (int32, error) {
	return runLinux(ctx, homeDir, target, options, command)
}

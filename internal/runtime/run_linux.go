//go:build linux

package runtime

import "context"

// Run boots a Linux Paca image on KVM and runs one command.
func Run(ctx context.Context, homeDir, target string, options RunOptions, command []string) (int32, error) {
	return runLinux(ctx, homeDir, target, options, command)
}

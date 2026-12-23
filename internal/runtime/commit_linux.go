//go:build linux

package runtime

// Commit creates a new local image from a Linux rootfs run on KVM.
func Commit(homeDir, runName, imageName string, force bool) error {
	return commitRootfs(homeDir, runName, imageName, force)
}

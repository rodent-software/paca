//go:build !windows

package secretstore

import (
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
)

// readSecretFile opens the path once with no-follow semantics and validates the
// opened descriptor, so a symlink cannot be substituted between validation and
// reading.
func readSecretFile(path string) ([]byte, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		switch {
		case errors.Is(err, syscall.ELOOP):
			return nil, errors.New("secret file must not be a symlink")
		case errors.Is(err, syscall.ENOENT):
			return nil, errors.New("secret file does not exist")
		default:
			return nil, fmt.Errorf("open secret file: %w", err)
		}
	}
	file := os.NewFile(uintptr(fd), path)
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, fmt.Errorf("stat secret file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("secret file must be a regular file")
	}
	if perm := info.Mode().Perm(); perm&0o077 != 0 {
		return nil, fmt.Errorf("secret file permissions %04o allow group or other access; use 0600", perm)
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); ok && int(stat.Uid) != os.Geteuid() {
		return nil, errors.New("secret file must be owned by the current user")
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return nil, fmt.Errorf("read secret file: %w", err)
	}
	return data, nil
}

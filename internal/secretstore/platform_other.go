//go:build !windows

package secretstore

// newCredentialManagerStore is only available on Windows.
func newCredentialManagerStore(homeDir string) Store { return nil }

package secretstore

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

const keychainService = "paca-secrets"

// keychainStore uses the macOS login Keychain through the security CLI.
type keychainStore struct {
	homeDir string
}

func newKeychainStore(homeDir string) Store {
	if runtime.GOOS != "darwin" || !hasCommand("security") {
		return nil
	}
	return newIndexedStore(homeDir, &keychainStore{homeDir: homeDir})
}

func (s *keychainStore) Get(name string) (string, error) {
	if err := ValidateName(name); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := runHostCommand(ctx, nil, "security", "find-generic-password", "-s", keychainService, "-a", name, "-w")
	if err != nil {
		return "", fmt.Errorf("secret %q is not in the keychain", name)
	}
	return trimOneNewline(out), nil
}

func (s *keychainStore) Set(name, value string) error {
	if err := ValidateName(name); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err := runHostCommand(ctx, nil, "security", "add-generic-password", "-U", "-s", keychainService, "-a", name, "-w", value)
	return err
}

func (s *keychainStore) Delete(name string) error {
	if err := ValidateName(name); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err := runHostCommand(ctx, nil, "security", "delete-generic-password", "-s", keychainService, "-a", name)
	if err != nil && strings.Contains(err.Error(), "exit status 44") {
		return nil
	}
	return err
}

// secretServiceStore uses the Linux Secret Service through secret-tool.
type secretServiceStore struct {
	homeDir string
}

func newSecretServiceStore(homeDir string) Store {
	if runtime.GOOS != "linux" || !hasCommand("secret-tool") {
		return nil
	}
	return newIndexedStore(homeDir, &secretServiceStore{homeDir: homeDir})
}

func (s *secretServiceStore) Get(name string) (string, error) {
	if err := ValidateName(name); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := runHostCommand(ctx, nil, "secret-tool", "lookup", "service", keychainService, "account", name)
	if err != nil {
		return "", fmt.Errorf("secret %q is not in the secret service", name)
	}
	return trimOneNewline(out), nil
}

func (s *secretServiceStore) Set(name, value string) error {
	if err := ValidateName(name); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err := runHostCommand(ctx, []byte(value), "secret-tool", "store", "--label", "Paca secret "+name, "service", keychainService, "account", name)
	return err
}

func (s *secretServiceStore) Delete(name string) error {
	if err := ValidateName(name); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err := runHostCommand(ctx, nil, "secret-tool", "clear", "service", keychainService, "account", name)
	if errors.Is(err, exec.ErrNotFound) {
		return nil
	}
	return err
}

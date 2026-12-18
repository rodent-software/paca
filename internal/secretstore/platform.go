package secretstore

import (
	"fmt"
	"os/exec"
	"strings"
)

func platformStore(homeDir string) Store {
	if store := newKeychainStore(homeDir); store != nil {
		return store
	}
	if store := newSecretServiceStore(homeDir); store != nil {
		return store
	}
	if store := newCredentialManagerStore(homeDir); store != nil {
		return store
	}
	return nil
}

func namedPlatformStore(homeDir, kind string) (Store, error) {
	switch kind {
	case "keychain":
		if store := newKeychainStore(homeDir); store != nil {
			return store, nil
		}
		return nil, fmt.Errorf("keychain store is not available on this host")
	case "secret-service":
		if store := newSecretServiceStore(homeDir); store != nil {
			return store, nil
		}
		return nil, fmt.Errorf("secret-service store is not available on this host")
	case "credential-manager":
		if store := newCredentialManagerStore(homeDir); store != nil {
			return store, nil
		}
		return nil, fmt.Errorf("credential-manager store is not available on this host")
	default:
		return nil, fmt.Errorf("unknown secret store %q", kind)
	}
}

func hasCommand(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func trimOneNewline(data []byte) string {
	value := string(data)
	value = strings.TrimSuffix(value, "\n")
	value = strings.TrimSuffix(value, "\r")
	return value
}

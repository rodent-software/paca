package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"rodent.software/paca/internal/secretstore"
)

func secretCommand(args []string) error {
	homePath := ""
	var values []string
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--home" || strings.HasPrefix(args[i], "--home="):
			value, err := optionValue(args, &i, "--home")
			if err != nil {
				return err
			}
			homePath = value
		case strings.HasPrefix(args[i], "-"):
			return fmt.Errorf("unknown option %q", args[i])
		default:
			values = append(values, args[i])
		}
	}
	if len(values) == 0 {
		return errors.New("usage: paca secret set <name> | ls | rm <name>")
	}
	dir, err := homeDir(homePath)
	if err != nil {
		return err
	}
	store, err := secretstore.Open(dir)
	if err != nil {
		return err
	}
	switch values[0] {
	case "set":
		if len(values) != 2 {
			return errors.New("usage: paca secret set <name>")
		}
		name := values[1]
		if err := secretstore.ValidateName(name); err != nil {
			return err
		}
		value, err := readSecretValue()
		if err != nil {
			return err
		}
		if err := store.Set(name, value); err != nil {
			return err
		}
		return nil
	case "ls", "list":
		if len(values) != 1 {
			return errors.New("usage: paca secret ls")
		}
		names, err := store.List()
		if err != nil {
			return err
		}
		for _, name := range names {
			fmt.Println(name)
		}
		return nil
	case "rm", "remove", "delete":
		if len(values) != 2 {
			return errors.New("usage: paca secret rm <name>")
		}
		return store.Delete(values[1])
	default:
		return errors.New("usage: paca secret set <name> | ls | rm <name>")
	}
}

// readSecretFileLines reads secret declarations from a file or standard input
// (`-`). Blank lines and lines starting with '#' are ignored. Source
// specifications therefore stay out of process arguments and logs.
func readSecretFileLines(path string) ([]string, error) {
	var data []byte
	var err error
	if path == "-" {
		data, err = io.ReadAll(os.Stdin)
	} else {
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return nil, fmt.Errorf("read secret file: %w", err)
	}
	var lines []string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		lines = append(lines, line)
	}
	return lines, nil
}

func appendBuildSecretFile(path string, secrets map[string]string) error {
	lines, err := readSecretFileLines(path)
	if err != nil {
		return err
	}
	for _, line := range lines {
		id, source, _, err := secretstore.ParseMountSpec(line)
		if err != nil {
			return errors.New("secret file lines need id=source")
		}
		secrets[id] = source
	}
	return nil
}

func readSecretValue() (string, error) {
	if terminalStdin() {
		fmt.Fprint(os.Stderr, "secret value: ")
		reader := bufio.NewReader(os.Stdin)
		line, err := reader.ReadString('\n')
		fmt.Fprintln(os.Stderr)
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		return strings.TrimRight(line, "\r\n"), nil
	}
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(strings.TrimSuffix(string(data), "\n"), "\r"), nil
}

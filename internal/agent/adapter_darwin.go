//go:build darwin

package agent

import (
	"fmt"
	"os"
	"os/user"
	"strconv"
	"strings"
	"syscall"

	"rodent.software/paca/internal/protocol"
)

func prepareUnixCommand(request protocol.ExecRequest) ([]string, *syscall.Credential, error) {
	userName, err := resolveDarwinUser(request.User)
	if err != nil {
		return nil, nil, err
	}
	command := append([]string(nil), request.Command...)
	if userName != "" && userName != "root" {
		if _, err := os.Stat("/usr/bin/sudo"); err != nil {
			return nil, nil, fmt.Errorf("guest image has no /usr/bin/sudo for --user")
		}
		// -E keeps the request environment, -H derives HOME from the target
		// user, and -n never prompts because the agent runs as root.
		command = append([]string{"/usr/bin/sudo", "-n", "-E", "-H", "-u", userName}, command...)
	}
	return command, nil, nil
}

func resolveDarwinUser(text string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", nil
	}
	if text == "0" {
		return "root", nil
	}
	if uid, err := strconv.ParseUint(text, 10, 32); err == nil {
		account, err := user.LookupId(strconv.FormatUint(uid, 10))
		if err != nil {
			return "", fmt.Errorf("no guest user with uid %d", uid)
		}
		return account.Username, nil
	}
	if _, err := user.Lookup(text); err != nil {
		return "", fmt.Errorf("no guest user %q", text)
	}
	return text, nil
}

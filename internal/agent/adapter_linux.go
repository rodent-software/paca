//go:build linux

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
	credential, err := resolveLinuxUser(request.User)
	if err != nil {
		return nil, nil, err
	}
	if credential != nil && os.Geteuid() != 0 {
		return nil, nil, fmt.Errorf("guest user selection requires the agent to run as root")
	}
	return request.Command, credential, nil
}

func resolveLinuxUser(text string) (*syscall.Credential, error) {
	text = strings.TrimSpace(text)
	if text == "" || text == "0" || text == "root" {
		return nil, nil
	}

	var account *user.User
	var err error
	if uid, parseErr := strconv.ParseUint(text, 10, 32); parseErr == nil {
		account, err = user.LookupId(strconv.FormatUint(uid, 10))
		if err != nil {
			return nil, fmt.Errorf("no guest user with uid %d", uid)
		}
	} else {
		account, err = user.Lookup(text)
		if err != nil {
			return nil, fmt.Errorf("no guest user %q", text)
		}
	}

	uid, err := strconv.ParseUint(account.Uid, 10, 32)
	if err != nil {
		return nil, fmt.Errorf("user %q has invalid uid", text)
	}
	gid, err := strconv.ParseUint(account.Gid, 10, 32)
	if err != nil {
		return nil, fmt.Errorf("user %q has invalid gid", text)
	}
	var groups []uint32
	if ids, err := account.GroupIds(); err == nil {
		for _, id := range ids {
			group, err := strconv.ParseUint(id, 10, 32)
			if err == nil && uint32(group) != uint32(gid) {
				groups = append(groups, uint32(group))
			}
		}
	}
	return &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid), Groups: groups}, nil
}

//go:build linux

package agent

import (
	"os/exec"
	"syscall"
)

const credentialsSupported = true

func setCredential(cmd *exec.Cmd, u *RunUser) error {
	if u == nil {
		return nil
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Credential = &syscall.Credential{Uid: u.UID, Gid: u.GID, Groups: u.Groups}
	return nil
}

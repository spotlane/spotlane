//go:build unix

package agent

import (
	"os/exec"
	"syscall"
)

type processGroup struct{ cmd *exec.Cmd }

func newProcessGroup(cmd *exec.Cmd) (*processGroup, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return &processGroup{cmd: cmd}, nil
}

func (g *processGroup) start() error { return g.cmd.Start() }

func (g *processGroup) terminate() { _ = syscall.Kill(-g.cmd.Process.Pid, syscall.SIGTERM) }

func (g *processGroup) kill() { _ = syscall.Kill(-g.cmd.Process.Pid, syscall.SIGKILL) }

func (g *processGroup) close() {}

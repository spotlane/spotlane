//go:build !unix && !windows

package agent

import "os/exec"

type processGroup struct{ cmd *exec.Cmd }

func newProcessGroup(cmd *exec.Cmd) (*processGroup, error) { return &processGroup{cmd: cmd}, nil }

func (g *processGroup) start() error { return g.cmd.Start() }

func (g *processGroup) terminate() { g.kill() }

func (g *processGroup) kill() { _ = g.cmd.Process.Kill() }

func (g *processGroup) close() {}

package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"time"
)

type ExecSpec struct {
	Path   string
	Args   []string
	Dir    string
	Env    []string
	Stdout io.Writer
	Stderr io.Writer
	User   *RunUser
}

type Executor interface {
	Run(ctx context.Context, spec ExecSpec) (int, error)
}

type OSExecutor struct {
	Grace time.Duration
}

func (e OSExecutor) Run(ctx context.Context, spec ExecSpec) (int, error) {
	grace := e.Grace
	if grace <= 0 {
		grace = 10 * time.Second
	}
	cmd := exec.Command(spec.Path, spec.Args...)
	cmd.Dir = spec.Dir
	cmd.Env = spec.Env
	cmd.Stdout = spec.Stdout
	cmd.Stderr = spec.Stderr
	cmd.WaitDelay = grace
	group, err := newProcessGroup(cmd)
	if err != nil {
		return -1, err
	}
	defer group.close()
	if err := setCredential(cmd, spec.User); err != nil {
		return -1, err
	}
	if err := group.start(); err != nil {
		return -1, fmt.Errorf("agent: start runner: %w", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err = <-done:
	case <-ctx.Done():
		group.terminate()
		t := time.NewTimer(grace)
		select {
		case err = <-done:
		case <-t.C:
			group.kill()
			err = <-done
		}
		t.Stop()
	}
	return exitCode(cmd, err), nil
}

func exitCode(cmd *exec.Cmd, err error) int {
	if cmd.ProcessState != nil {
		return cmd.ProcessState.ExitCode()
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	return -1
}

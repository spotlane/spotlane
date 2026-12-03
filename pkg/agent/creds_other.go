//go:build !linux

package agent

import (
	"fmt"
	"os/exec"
	"runtime"
)

const credentialsSupported = false

func setCredential(_ *exec.Cmd, u *RunUser) error {
	if u == nil {
		return nil
	}
	return fmt.Errorf("%w: switching to %q is not supported on %s", ErrRunAs, u.Name, runtime.GOOS)
}

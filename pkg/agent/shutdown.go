package agent

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
)

type Shutdowner interface {
	Shutdown(ctx context.Context) error
}

type NoopShutdowner struct{}

func (NoopShutdowner) Shutdown(context.Context) error { return nil }

type OSShutdowner struct{}

func (OSShutdowner) Shutdown(ctx context.Context) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.CommandContext(ctx, "shutdown", "/s", "/f", "/t", "0")
	case "linux":
		cmd = exec.CommandContext(ctx, "systemctl", "poweroff")
		if _, err := exec.LookPath("systemctl"); err != nil {
			cmd = exec.CommandContext(ctx, "shutdown", "-h", "now")
		}
	default:
		cmd = exec.CommandContext(ctx, "shutdown", "-h", "now")
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("agent: shutdown: %w: %s", err, out)
	}
	return nil
}

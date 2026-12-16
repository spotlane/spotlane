//go:build windows

package agent

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestOSExecutorWindowsExitCode(t *testing.T) {
	code, err := OSExecutor{}.Run(context.Background(), ExecSpec{Path: "cmd.exe", Args: []string{"/c", "exit 7"}})
	if err != nil || code != 7 {
		t.Fatalf("code = %d, err = %v", code, err)
	}
}

func TestOSExecutorWindowsKillsTree(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var out strings.Builder
	script := `$p = Start-Process ping -ArgumentList '-n','600','127.0.0.1' -PassThru -NoNewWindow -RedirectStandardOutput NUL; $p.Id; Start-Sleep 600`
	if _, err := (OSExecutor{Grace: time.Second}).Run(ctx, ExecSpec{Path: "powershell.exe", Args: []string{"-NoProfile", "-Command", script}, Stdout: &out}); err != nil {
		t.Fatal(err)
	}
	pid := strings.TrimSpace(out.String())
	if _, err := strconv.Atoi(pid); err != nil {
		t.Fatalf("no child pid in %q", out.String())
	}
	b, _ := exec.Command("tasklist", "/FI", "PID eq "+pid, "/NH").CombinedOutput()
	if strings.Contains(string(b), pid) {
		t.Errorf("child %s survived: %s", pid, b)
	}
}

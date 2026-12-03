//go:build linux

package agent

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestRunAsSwitchesUserWhenRoot(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	u, err := ResolveRunAs("nobody", 0, OSUsers{})
	if err != nil || u == nil {
		t.Fatalf("resolve nobody: %+v %v", u, err)
	}
	dir, err := os.MkdirTemp("", "runas")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	if err := chownTree(dir, int(u.UID), int(u.GID)); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	code, err := OSExecutor{}.Run(context.Background(), ExecSpec{
		Path:   "/bin/sh",
		Args:   []string{"-c", "id -u; id -g; id -G; touch ok"},
		Dir:    dir,
		Env:    userEnv(nil, u),
		Stdout: &out,
		Stderr: &out,
		User:   u,
	})
	if err != nil || code != 0 {
		t.Fatalf("run: code=%d err=%v out=%s", code, err, out.String())
	}
	lines := strings.Fields(out.String())
	if len(lines) < 3 || lines[0] != fmt.Sprint(u.UID) || lines[1] != fmt.Sprint(u.GID) {
		t.Fatalf("ids = %q, want uid %d gid %d", out.String(), u.UID, u.GID)
	}
	for _, g := range lines[2:] {
		if g == "0" {
			t.Fatalf("root group leaked into supplementary groups: %q", out.String())
		}
	}
}

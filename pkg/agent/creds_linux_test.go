//go:build linux

package agent

import (
	"os/exec"
	"slices"
	"testing"
)

func TestSetCredentialKeepsProcessGroup(t *testing.T) {
	cmd := exec.Command("true")
	if _, err := newProcessGroup(cmd); err != nil {
		t.Fatal(err)
	}
	if err := setCredential(cmd, &RunUser{Name: "runner", UID: 1001, GID: 1001, Groups: []uint32{1001, 988}}); err != nil {
		t.Fatal(err)
	}
	c := cmd.SysProcAttr.Credential
	if !cmd.SysProcAttr.Setpgid || c == nil || c.Uid != 1001 || c.Gid != 1001 || !slices.Equal(c.Groups, []uint32{1001, 988}) || c.NoSetGroups {
		t.Fatalf("sysprocattr = %+v cred = %+v", cmd.SysProcAttr, c)
	}
	plain := exec.Command("true")
	if err := setCredential(plain, nil); err != nil || plain.SysProcAttr != nil {
		t.Fatalf("nil user changed command: %+v %v", plain.SysProcAttr, err)
	}
}

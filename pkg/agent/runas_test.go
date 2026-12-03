package agent

import (
	"context"
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/spotlane/spotlane/pkg/agentapi"
)

type fakeUsers map[string]*user.User

func (f fakeUsers) Lookup(name string) (*user.User, error) {
	if u, ok := f[name]; ok {
		return u, nil
	}
	return nil, user.UnknownUserError(name)
}

func (f fakeUsers) GroupIDs(u *user.User) ([]string, error) {
	if u.Username == "runner" {
		return []string{"1001", "988"}, nil
	}
	return []string{u.Gid}, nil
}

var testUsers = fakeUsers{
	"root":   {Uid: "0", Gid: "0", Username: "root", HomeDir: "/root"},
	"runner": {Uid: "1001", Gid: "1001", Username: "runner", HomeDir: "/home/runner"},
	"broken": {Uid: "x", Gid: "1", Username: "broken"},
}

func TestResolveRunAsDefaultsToRunnerUnderRoot(t *testing.T) {
	u, err := ResolveRunAs("", 0, testUsers)
	if err != nil {
		t.Fatal(err)
	}
	if u == nil || u.Name != "runner" || u.UID != 1001 || u.GID != 1001 || u.Home != "/home/runner" || !slices.Equal(u.Groups, []uint32{1001, 988}) {
		t.Fatalf("user = %+v", u)
	}
}

func TestResolveRunAsFailsClosedWithoutRunner(t *testing.T) {
	_, err := ResolveRunAs("", 0, fakeUsers{"root": testUsers["root"]})
	if !errors.Is(err, ErrRunAs) || !strings.Contains(err.Error(), EnvRunAs+"=root") {
		t.Fatalf("err = %v", err)
	}
}

func TestResolveRunAsCases(t *testing.T) {
	cases := []struct {
		name    string
		runAs   string
		euid    int
		wantNil bool
		wantErr bool
	}{
		{"non-root default keeps identity", "", 1000, true, false},
		{"explicit root opts in", "root", 0, true, false},
		{"explicit missing user", "nobody-here", 0, false, true},
		{"non-root already that user", "runner", 1001, true, false},
		{"non-root cannot switch", "runner", 1000, false, true},
		{"unparsable uid", "broken", 0, false, true},
		{"no euid concept", "", -1, true, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			u, err := ResolveRunAs(c.runAs, c.euid, testUsers)
			if c.wantErr {
				if !errors.Is(err, ErrRunAs) {
					t.Fatalf("err = %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if (u == nil) != c.wantNil {
				t.Fatalf("user = %+v", u)
			}
		})
	}
}

func TestUserEnvOverridesIdentityVariables(t *testing.T) {
	got := userEnv([]string{"HOME=/root", "USER=root", "LOGNAME=root", "PATH=/usr/bin"}, &RunUser{Name: "runner", Home: "/home/runner"})
	want := []string{"PATH=/usr/bin", "HOME=/home/runner", "USER=runner", "LOGNAME=runner"}
	if !slices.Equal(got, want) {
		t.Fatalf("env = %v", got)
	}
	env := buildEnv(got, map[string]string{"HOME": "/job"})
	if !slices.Contains(env, "HOME=/job") || slices.Contains(env, "HOME=/home/runner") {
		t.Fatalf("bootstrap env does not win: %v", env)
	}
}

func TestWalkRootStaysInsideAndSkipsSymlinkTargets(t *testing.T) {
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "runner", "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "runner", "bin", "run.sh"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "escape")); err != nil {
		t.Fatal(err)
	}
	var seen []string
	err := walkRoot(dir, func(r *os.Root, name string) error {
		seen = append(seen, filepath.ToSlash(name))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(seen)
	want := []string{".", "escape", "runner", "runner/bin", "runner/bin/run.sh"}
	if !slices.Equal(seen, want) {
		t.Fatalf("visited %v want %v", seen, want)
	}
	if err := chownTree(dir, os.Getuid(), os.Getgid()); err != nil {
		t.Fatalf("chown to own ids: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outside, "secret")); err != nil {
		t.Fatal(err)
	}
}

func TestWalkRootPropagatesErrors(t *testing.T) {
	boom := errors.New("boom")
	err := walkRoot(t.TempDir(), func(*os.Root, string) error { return boom })
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
}

func TestRunFailsClosedWhenRunnerUserMissing(t *testing.T) {
	h := newHarness(t, bootstrapFor(t, "exit:0"))
	h.agent.Geteuid = func() int { return 0 }
	h.agent.Users = fakeUsers{"root": testUsers["root"]}
	code, err := h.agent.Run(context.Background())
	if !errors.Is(err, ErrRunAs) || code == 0 {
		t.Fatalf("code=%d err=%v", code, err)
	}
	if got := h.cp.kinds(); len(got) != 1 || got[0] != agentapi.EventFinished {
		t.Fatalf("events = %v", got)
	}
	if fin := h.cp.last(); *fin.ExitCode != agentapi.ExitNotStarted || !strings.HasPrefix(fin.Reason, agentapi.ReasonSetup) {
		t.Fatalf("finished = %+v", fin)
	}
	if strings.Contains(h.out.String(), "helper") {
		t.Fatal("runner started")
	}
}

func TestRunAsCurrentUserRunsUnchanged(t *testing.T) {
	h := newHarness(t, bootstrapFor(t, "exit:0"))
	uid := os.Getuid()
	h.agent.Geteuid = func() int { return uid }
	h.agent.Config.RunAs = "self"
	h.agent.Users = fakeUsers{"self": {Uid: strconv.Itoa(uid), Gid: strconv.Itoa(os.Getgid()), Username: "self"}}
	code, err := h.agent.Run(context.Background())
	if err != nil || code != 0 {
		t.Fatalf("code=%d err=%v", code, err)
	}
}

func TestRunAsUnsupportedPlatformFails(t *testing.T) {
	if credentialsSupported {
		t.Skip("credentials are supported on this platform")
	}
	h := newHarness(t, bootstrapFor(t, "exit:0"))
	h.agent.Geteuid = func() int { return 0 }
	h.agent.Users = testUsers
	code, err := h.agent.Run(context.Background())
	if !errors.Is(err, ErrRunAs) || code == 0 {
		t.Fatalf("code=%d err=%v", code, err)
	}
}

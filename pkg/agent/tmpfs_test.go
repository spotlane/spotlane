package agent

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spotlane/spotlane/pkg/agentapi"
)

type fakeSystem struct {
	calls  []string
	active []string
	fail   func(call string) bool
}

func (f *fakeSystem) run(_ context.Context, name string, args ...string) (string, error) {
	call := strings.Join(append([]string{name}, args...), " ")
	if name == "systemctl" && args[0] == "is-active" {
		if slices.Contains(f.active, args[2]) {
			return "", nil
		}
		return "", errors.New("exit status 3")
	}
	f.calls = append(f.calls, call)
	if f.fail != nil && f.fail(call) {
		return "", errors.New("fake failure: " + call)
	}
	return "", nil
}

func (f *fakeSystem) count(prefix string) int {
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func tmpfsFixture(t *testing.T) (*Tmpfs, *fakeSystem, string, string) {
	t.Helper()
	base := t.TempDir()
	docker := filepath.Join(base, "docker")
	if err := os.Mkdir(docker, 0o710); err != nil {
		t.Fatal(err)
	}
	sys := &fakeSystem{active: []string{dockerSocket}}
	return &Tmpfs{Run: sys.run, GOOS: "linux", Root: filepath.Join(base, "tmpfs"), TempDir: filepath.Join(base, "tmp"),
		DockerDirs: []string{docker, filepath.Join(base, "absent")}}, sys, filepath.Join(base, "work"), docker
}

const ram16 = 16 << 30

func TestTmpfsMountsInOrder(t *testing.T) {
	tm, sys, work, docker := tmpfsFixture(t)
	if w := tm.Mount(context.Background(), work, ram16); len(w) != 0 {
		t.Fatal(w)
	}
	want := []string{
		"mount -t tmpfs -o size=8589934592,mode=0755 spotlane " + tm.Root,
		"cp -a " + work + "/. " + tm.slot(work) + "/",
		"mount --bind " + tm.slot(work) + " " + work,
		"mount --bind " + tm.slot(tm.TempDir) + " " + tm.TempDir,
		"systemctl stop docker.socket docker.service",
		"cp -a " + docker + "/. " + tm.slot(docker) + "/",
		"mount --bind " + tm.slot(docker) + " " + docker,
		"systemctl start docker.socket docker.service",
	}
	if !slices.Equal(sys.calls, want) {
		t.Fatalf("calls:\n%s\nwant:\n%s", strings.Join(sys.calls, "\n"), strings.Join(want, "\n"))
	}
	fi, err := os.Stat(tm.slot(tm.TempDir))
	if err != nil || fi.Mode()&os.ModeSticky == 0 || fi.Mode().Perm() != 0o777 {
		t.Errorf("temp dir mode %v %v", fi.Mode(), err)
	}
}

func TestTmpfsFallsBackToDisk(t *testing.T) {
	for name, tt := range map[string]struct {
		fail    string
		once    bool
		warn    string
		umounts int
		starts  int
	}{
		"tmpfs mount":  {fail: "mount -t tmpfs", warn: "job runs on disk"},
		"work copy":    {fail: "cp -a", warn: "job runs on disk", umounts: 1},
		"docker stop":  {fail: "systemctl stop", warn: "Docker data stays on disk", starts: 1},
		"docker start": {fail: "systemctl start", once: true, warn: "Docker data stays on disk", umounts: 1, starts: 2},
	} {
		t.Run(name, func(t *testing.T) {
			tm, sys, work, _ := tmpfsFixture(t)
			sys.fail = func(c string) bool { return strings.HasPrefix(c, tt.fail) && (!tt.once || sys.count(tt.fail) == 1) }
			w := tm.Mount(context.Background(), work, ram16)
			if len(w) != 1 || !strings.Contains(w[0], tt.warn) {
				t.Fatalf("warnings %q", w)
			}
			if sys.count("umount") != tt.umounts || sys.count("systemctl start") != tt.starts {
				t.Errorf("calls %q", sys.calls)
			}
		})
	}
}

func TestTmpfsKeepsLargeBakedImagesOnDisk(t *testing.T) {
	tm, sys, work, docker := tmpfsFixture(t)
	f, err := os.Create(filepath.Join(docker, "layer"))
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(f.Truncate(3<<30), f.Close()); err != nil {
		t.Fatal(err)
	}
	w := tm.Mount(context.Background(), work, ram16)
	if len(w) != 1 || !strings.Contains(w[0], "already holds 3.0 GiB") || sys.count("systemctl start") != 1 || sys.count("umount") != 0 {
		t.Fatalf("%q %q", w, sys.calls)
	}
}

func TestTmpfsRefusals(t *testing.T) {
	tm, sys, work, _ := tmpfsFixture(t)
	if w := tm.Mount(context.Background(), work, 2<<30); len(w) != 1 || !strings.Contains(w[0], "too small") {
		t.Errorf("small: %q", w)
	}
	tm.GOOS = "windows"
	if w := tm.Mount(context.Background(), work, ram16); len(w) != 1 || !strings.Contains(w[0], "needs Linux") {
		t.Errorf("windows: %q", w)
	}
	uid := 0
	a := &Agent{Tmpfs: *tm, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Geteuid: func() int { return uid },
		Host: func(context.Context, string) HostFacts { return HostFacts{MemBytes: ram16} }}
	a.Config.WorkDir = work
	b := &agentapi.Bootstrap{Tmpfs: true, Sticky: &agentapi.StickyDisk{}}
	a.mountTmpfs(context.Background(), b)
	uid = 1000
	b.Sticky = nil
	a.mountTmpfs(context.Background(), b)
	b.Tmpfs = false
	a.mountTmpfs(context.Background(), b)
	if b.Info == nil || len(b.Info.Warnings) != 2 || !strings.Contains(b.Info.Warnings[0], "sticky") || !strings.Contains(b.Info.Warnings[1], "not root") {
		t.Errorf("info %+v", b.Info)
	}
	if len(sys.calls) != 0 {
		t.Errorf("calls %q", sys.calls)
	}
	a.Tmpfs.GOOS, uid, b = "linux", 0, &agentapi.Bootstrap{Tmpfs: true}
	a.mountTmpfs(context.Background(), b)
	if b.Info != nil || sys.count("mount") != 4 {
		t.Errorf("info %+v calls %q", b.Info, sys.calls)
	}
}

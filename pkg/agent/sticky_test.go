package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spotlane/spotlane/pkg/agentapi"
)

type exitError int

func (e exitError) Error() string { return fmt.Sprintf("exit status %d", int(e)) }
func (e exitError) ExitCode() int { return int(e) }

type fakeHost struct {
	mu       sync.Mutex
	root     string
	fsType   string
	label    string
	lsblk    string
	used     int64
	docker   bool
	active   map[string]bool
	mounts   []string
	calls    []string
	fail     map[string]int
	ps, vols string
	onCall   func(cmd string)
}

func newFakeHost(t *testing.T) *fakeHost {
	return &fakeHost{root: t.TempDir(), docker: true, active: map[string]bool{"docker.socket": true}, fail: map[string]int{}, used: 10}
}

func (h *fakeHost) strip(s string) string { return strings.ReplaceAll(s, h.root, "") }

func (h *fakeHost) run(_ context.Context, name string, args ...string) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	cmd := h.strip(strings.Join(append([]string{name}, args...), " "))
	h.calls = append(h.calls, cmd)
	if h.onCall != nil {
		h.onCall(cmd)
	}
	for prefix, n := range h.fail {
		if strings.HasPrefix(cmd, prefix) && n != 0 {
			h.fail[prefix] = n - 1
			return "", exitError(1)
		}
	}
	last := h.strip(args[len(args)-1])
	switch name {
	case "blkid":
		if h.fsType == "" {
			return "", exitError(blkidNothingFound)
		}
		return "DEVNAME=/dev/x\nTYPE=" + h.fsType + "\nLABEL=" + h.label + "\n", nil
	case "mkfs.ext4":
		h.fsType, h.label, h.used = "ext4", stickyLabel, 1
	case "mount":
		h.mounts = append(h.mounts, last)
	case "umount":
		if i := slices.Index(h.mounts, last); i >= 0 {
			h.mounts = slices.Delete(h.mounts, i, i+1)
			return "", nil
		}
		return "", exitError(32)
	case "df":
		return fmt.Sprintf("   1B-blocks     Avail\n100000 %d\n", (100-h.used)*1000), nil
	case "du":
		return "100\t" + last + "\n", nil
	case "stat":
		return "0:0\n", nil
	case "lsblk":
		return h.lsblk, nil
	case "docker":
		switch args[0] {
		case "ps":
			return h.ps, nil
		case "volume":
			if args[1] == "ls" {
				return h.vols, nil
			}
		}
	case "systemctl":
		switch args[0] {
		case "cat":
			if !h.docker {
				return "", exitError(1)
			}
		case "is-active":
			if !h.active[last] {
				return "", exitError(3)
			}
		case "stop":
			h.active = map[string]bool{}
		case "start":
			h.active[last] = true
		}
	}
	return "", nil
}

func (h *fakeHost) called(prefix string) int {
	n := 0
	for _, c := range h.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func (h *fakeHost) link(t *testing.T, p string) {
	t.Helper()
	f := filepath.Join(h.root, p)
	if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f, nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

const gcpDevice = "/dev/disk/by-id/google-spotlane-sticky"

func stickyFor(t *testing.T, h *fakeHost, d agentapi.StickyDisk) *stickyDisk {
	t.Helper()
	root, err := filepath.EvalSymlinks(h.root)
	if err != nil {
		t.Fatal(err)
	}
	h.root = root
	return &stickyDisk{
		disk: d, run: h.run, log: slog.New(slog.NewTextHandler(io.Discard, nil)), root: h.root, goos: "linux",
		wait: func(context.Context, time.Duration) error { return nil },
	}
}

func TestStickyMountBlank(t *testing.T) {
	h := newFakeHost(t)
	h.link(t, gcpDevice)
	h.link(t, "/var/lib/docker/engine-id")
	s := stickyFor(t, h, agentapi.StickyDisk{Name: "go", SizeGiB: 20, Device: gcpDevice, Save: true})
	if err := s.mount(context.Background(), &RunUser{UID: 1001, GID: 1001}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []string{
		"mkfs.ext4", "mount -t ext4 -o noatime " + gcpDevice + " " + StickyMount,
		"cp -a /var/lib/docker " + StickyMount + "/docker",
		"mount --bind " + StickyMount + "/docker /var/lib/docker", "mount --bind " + StickyMount + "/containerd /var/lib/containerd",
		"chown -R 1001:1001 " + StickyMount + "/cache", "systemctl start docker.service",
	} {
		if h.called(c) != 1 {
			t.Errorf("%q ran %d times in %q", c, h.called(c), h.calls)
		}
	}
	if h.called("resize2fs") != 0 || len(s.warnings) != 0 {
		t.Errorf("calls %q warnings %v", h.calls, s.warnings)
	}
}

func TestStickyMountRestored(t *testing.T) {
	h := newFakeHost(t)
	h.fsType, h.label = "ext4", stickyLabel
	h.link(t, gcpDevice)
	h.link(t, "/var/lib/docker/engine-id")
	s := stickyFor(t, h, agentapi.StickyDisk{Name: "go", SizeGiB: 20, Device: gcpDevice, Restored: true})
	if err := s.mount(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if h.called("mkfs.ext4") != 0 || h.called("cp") != 0 || h.called("resize2fs "+gcpDevice) != 1 || len(s.warnings) != 0 || len(h.mounts) != 3 {
		t.Fatalf("calls %q warnings %v", h.calls, s.warnings)
	}
}

func TestStickyRestoredContentsUnusable(t *testing.T) {
	for name, set := range map[string]func(*fakeHost){
		"full":           func(h *fakeHost) { h.used = 95 },
		"mount fails":    func(h *fakeHost) { h.fail["mount -t ext4"] = 1 },
		"resize fails":   func(h *fakeHost) { h.fail["resize2fs"] = 1 },
		"docker refuses": func(h *fakeHost) { h.fail["systemctl start docker.service"] = 1 },
	} {
		t.Run(name, func(t *testing.T) {
			h := newFakeHost(t)
			h.fsType, h.label = "ext4", stickyLabel
			h.link(t, gcpDevice)
			set(h)
			s := stickyFor(t, h, agentapi.StickyDisk{Name: "go", SizeGiB: 20, Device: gcpDevice, Restored: true})
			if err := s.mount(context.Background(), nil); err != nil {
				t.Fatal(err)
			}
			if h.called("mkfs.ext4") != 1 || len(s.warnings) != 1 || len(h.mounts) != 3 {
				t.Fatalf("calls %q warnings %v mounts %v", h.calls, s.warnings, h.mounts)
			}
		})
	}
}

func TestStickyRefusesForeignFilesystem(t *testing.T) {
	for _, fs := range [][2]string{{"ext4", "cloudimg-rootfs"}, {"xfs", stickyLabel}} {
		h := newFakeHost(t)
		h.fsType, h.label = fs[0], fs[1]
		h.link(t, gcpDevice)
		s := stickyFor(t, h, agentapi.StickyDisk{Device: gcpDevice, SizeGiB: 20})
		if err := s.mount(context.Background(), nil); !errors.Is(err, errStickyForeign) {
			t.Fatalf("%v: %v", fs, err)
		}
		if h.called("mkfs.ext4")+h.called("mount") != 0 {
			t.Fatalf("touched a foreign disk: %q", h.calls)
		}
	}
	h := newFakeHost(t)
	h.fail["blkid"] = 1
	h.link(t, gcpDevice)
	s := stickyFor(t, h, agentapi.StickyDisk{Device: gcpDevice, SizeGiB: 20})
	if err := s.mount(context.Background(), nil); err == nil || h.called("mkfs.ext4") != 0 {
		t.Fatal("formatted a disk that could not be probed")
	}
}

func TestStickyMountFailureRestoresDocker(t *testing.T) {
	for _, fail := range []string{"mount --bind", "systemctl start docker.service", "mkfs.ext4", "mount -t ext4", "chown"} {
		h := newFakeHost(t)
		h.fail[fail] = -1
		h.link(t, gcpDevice)
		s := stickyFor(t, h, agentapi.StickyDisk{Device: gcpDevice, SizeGiB: 20})
		if err := s.mount(context.Background(), &RunUser{UID: 1, GID: 1}); err == nil {
			t.Fatalf("%s: no error", fail)
		}
		if len(h.mounts) != 0 || !h.active["docker.socket"] {
			t.Errorf("%s: mounts %v active %v", fail, h.mounts, h.active)
		}
	}
}

func TestStickySeedFailureLeavesEmptyDocker(t *testing.T) {
	h := newFakeHost(t)
	h.fail["cp"] = -1
	h.link(t, gcpDevice)
	h.link(t, "/var/lib/docker/engine-id")
	s := stickyFor(t, h, agentapi.StickyDisk{Name: "go", Device: gcpDevice, SizeGiB: 20})
	if err := s.mount(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if len(s.warnings) != 1 || len(h.mounts) != 3 {
		t.Fatalf("warnings %v mounts %v", s.warnings, h.mounts)
	}
}

func TestStickyWithoutDocker(t *testing.T) {
	h := newFakeHost(t)
	h.docker = false
	h.link(t, gcpDevice)
	s := stickyFor(t, h, agentapi.StickyDisk{Device: gcpDevice, SizeGiB: 20, Save: true})
	if err := s.mount(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if err := s.release(context.Background()); err != nil || len(h.mounts) != 0 || h.called("docker") != 0 {
		t.Fatalf("%v %q", err, h.calls)
	}
}

func TestStickyFindDevice(t *testing.T) {
	const gib20 = "21474836480"
	dev := func(path, size, typ, model, rest string) string {
		return fmt.Sprintf(`{"path":%q,"size":%s,"type":%q,"model":%q,"mountpoint":null%s}`, path, size, typ, model, rest)
	}
	rootDisk := dev("/dev/nvme0n1", gib20, "disk", ebsModel, `,"children":[{"path":"/dev/nvme0n1p1"}]`)
	instanceStore := dev("/dev/nvme2n1", gib20, "disk", "Amazon EC2 NVMe Instance Storage", "")
	data := dev("/dev/nvme1n1", gib20, "disk", ebsModel, "")
	for name, tc := range map[string]struct {
		device string
		links  []string
		disks  []string
		want   string
	}{
		"gcp link":       {gcpDevice, []string{gcpDevice}, nil, gcpDevice},
		"xen":            {"/dev/sdf", []string{"/dev/xvdf"}, nil, "/dev/xvdf"},
		"nitro":          {"/dev/sdf", nil, []string{rootDisk, instanceStore, data}, "/dev/nvme1n1"},
		"string size":    {"/dev/sdf", nil, []string{dev("/dev/nvme1n1", `"`+gib20+`"`, "disk", ebsModel, "")}, "/dev/nvme1n1"},
		"two matches":    {"/dev/sdf", nil, []string{data, dev("/dev/nvme3n1", gib20, "disk", ebsModel, "")}, ""},
		"wrong size":     {"/dev/sdf", nil, []string{dev("/dev/nvme1n1", "1", "disk", ebsModel, "")}, ""},
		"azure scsi":     {"lun:0", []string{"/dev/disk/azure/scsi1/lun0"}, nil, "/dev/disk/azure/scsi1/lun0"},
		"azure nvme":     {"lun:0", []string{"/dev/disk/azure/data/by-lun/0"}, nil, "/dev/disk/azure/data/by-lun/0"},
		"azure fallback": {"lun:0", nil, []string{dev("/dev/nvme0n2", gib20, "disk", "MSFT NVMe Accelerator v1.0", "")}, "/dev/nvme0n2"},
		"bad hint":       {"/dev/../etc/passwd", []string{"/etc/passwd"}, nil, ""},
	} {
		t.Run(name, func(t *testing.T) {
			h := newFakeHost(t)
			for _, l := range tc.links {
				h.link(t, l)
			}
			h.lsblk = `{"blockdevices":[` + strings.Join(tc.disks, ",") + `]}`
			s := stickyFor(t, h, agentapi.StickyDisk{Device: tc.device, SizeGiB: 20})
			got, err := s.findDevice(context.Background())
			if h.strip(got) != tc.want || (err == nil) != (tc.want != "") {
				t.Fatalf("%q %v", got, err)
			}
		})
	}
}

func TestStickyRelease(t *testing.T) {
	h := newFakeHost(t)
	h.link(t, gcpDevice)
	h.ps, h.vols = "c1\nc2\n", "db\nbuildx_buildkit_b0_state\n"
	s := stickyFor(t, h, agentapi.StickyDisk{Device: gcpDevice, SizeGiB: 20, Save: true})
	if err := s.mount(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	h.calls = nil
	h.fail["umount"] = 2
	if err := s.release(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(h.mounts) != 0 || h.active["docker.service"] {
		t.Fatalf("mounts %v active %v", h.mounts, h.active)
	}
	for _, c := range []string{"docker rm -fv c1 c2", "docker volume rm -f db", "fstrim"} {
		if h.called(c) != 1 {
			t.Errorf("%q missing in %q", c, h.calls)
		}
	}
	if slices.ContainsFunc(h.calls, func(c string) bool { return strings.Contains(c, "rm") && strings.Contains(c, "buildx_buildkit") }) {
		t.Error("buildx state removed")
	}
	if last := h.calls[len(h.calls)-1]; last != "umount "+StickyMount {
		t.Errorf("last call %q", last)
	}
}

func TestStickyReleaseFailures(t *testing.T) {
	for _, fail := range []string{"docker ps", "docker rm", "docker volume rm", "systemctl stop", "umount"} {
		h := newFakeHost(t)
		h.link(t, gcpDevice)
		h.ps, h.vols = "c1", "db"
		s := stickyFor(t, h, agentapi.StickyDisk{Device: gcpDevice, SizeGiB: 20, Save: true})
		if err := s.mount(context.Background(), nil); err != nil {
			t.Fatal(err)
		}
		h.fail[fail] = -1
		if err := s.release(context.Background()); err == nil {
			t.Errorf("%s: release reported clean", fail)
		}
	}
}

func TestStickyUnsupportedHosts(t *testing.T) {
	h := newFakeHost(t)
	s := stickyFor(t, h, agentapi.StickyDisk{Device: gcpDevice, SizeGiB: 20})
	s.goos = "windows"
	if err := s.mount(context.Background(), nil); err == nil || !strings.Contains(err.Error(), "windows") {
		t.Fatal(err)
	}
	s.goos, s.euid = "linux", 1000
	if err := s.mount(context.Background(), nil); err == nil || !strings.Contains(err.Error(), "root") {
		t.Fatal(err)
	}
	if len(h.calls) != 0 {
		t.Fatalf("%q", h.calls)
	}
}

func stickyAgent(t *testing.T, mode string, save bool) (*harness, *fakeHost) {
	b := bootstrapFor(t, mode)
	b.Sticky = &agentapi.StickyDisk{Name: "go", SizeGiB: 20, Device: gcpDevice, Save: save}
	a := newHarness(t, b)
	h := newFakeHost(t)
	root, err := filepath.EvalSymlinks(h.root)
	if err != nil {
		t.Fatal(err)
	}
	h.root = root
	h.link(t, gcpDevice)
	a.agent.Command, a.agent.stickyRoot, a.agent.stickyGOOS = h.run, root, "linux"
	a.agent.Geteuid = func() int { return 0 }
	a.agent.Config.RunAs = "root"
	a.agent.Users = rootUser{}
	return a, h
}

type rootUser struct{}

func (rootUser) Lookup(name string) (*user.User, error) {
	return &user.User{Username: name, Uid: "0", Gid: "0", HomeDir: "/root"}, nil
}

func (rootUser) GroupIDs(*user.User) ([]string, error) { return []string{"0"}, nil }

func TestRunReportsStickyClean(t *testing.T) {
	for name, tc := range map[string]struct {
		mode  string
		save  bool
		set   func(a *harness, h *fakeHost)
		clean bool
	}{
		"saved":      {"exit:0", true, nil, true},
		"failed job": {"exit:3", true, nil, true},
		"read only":  {"exit:0", false, nil, false},
		"unclean":    {"exit:0", true, func(_ *harness, h *fakeHost) { h.fail["docker ps"] = -1 }, false},
		"no disk":    {"exit:0", true, func(_ *harness, h *fakeHost) { h.fail["mkfs"] = -1 }, false},
		"interrupted": {"sleep:500ms", true, func(a *harness, _ *fakeHost) {
			a.cp.onEvent = func(ev agentapi.Event) {
				if ev.Kind == agentapi.EventStarted {
					close(a.provider.fire)
				}
			}
		}, false},
		"interrupted while releasing": {"exit:0", true, func(a *harness, h *fakeHost) {
			h.onCall = func(cmd string) {
				if cmd == "docker ps -aq" {
					a.agent.wasInterrupted.Store(true)
				}
			}
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			a, h := stickyAgent(t, tc.mode, tc.save)
			if tc.set != nil {
				tc.set(a, h)
			}
			if _, err := a.agent.Run(context.Background()); err != nil {
				t.Fatal(err)
			}
			ev := a.cp.last()
			if ev.Kind != agentapi.EventFinished || ev.StickyClean != tc.clean {
				t.Fatalf("%+v calls %q", ev, h.calls)
			}
		})
	}
}

func TestStickyFailureKeepsJobRunning(t *testing.T) {
	a, h := stickyAgent(t, "exit:0", true)
	h.fail["mkfs"] = -1
	a.agent.defaults()
	b := bootstrapFor(t, "exit:0")
	b.Sticky = &agentapi.StickyDisk{Name: "go", SizeGiB: 20, Device: gcpDevice, Save: true}
	spec, err := a.agent.prepare(context.Background(), &b)
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(spec.Env, func(kv string) bool { return strings.HasPrefix(kv, EnvStickyDir+"=") }) {
		t.Error("sticky dir advertised without a disk")
	}
	if b.Info == nil || len(b.Info.Warnings) != 1 || !strings.Contains(b.Info.Warnings[0], "normal disk") {
		t.Fatalf("%+v", b.Info)
	}
	if g := BuildSetupInfo(SetupInput{Job: *b.Info}); len(g) == 0 || g[0].Group != "Spotlane warnings" {
		t.Fatalf("%+v", g)
	}
}

func TestStickyDirIsExported(t *testing.T) {
	a, _ := stickyAgent(t, "exit:0", true)
	a.agent.defaults()
	b := bootstrapFor(t, "exit:0")
	b.Sticky = &agentapi.StickyDisk{Name: "go", SizeGiB: 20, Device: gcpDevice, Save: true}
	spec, err := a.agent.prepare(context.Background(), &b)
	if err != nil || !slices.ContainsFunc(spec.Env, func(kv string) bool {
		return strings.HasPrefix(kv, EnvStickyDir+"=") && strings.HasSuffix(kv, StickyMount+"/cache")
	}) {
		t.Fatalf("%v %v", err, spec.Env)
	}
}

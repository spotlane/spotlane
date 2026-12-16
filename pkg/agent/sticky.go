package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spotlane/spotlane/pkg/agentapi"
)

const (
	EnvStickyDir = "SPOTLANE_STICKY_DIR"

	StickyMount = "/var/lib/spotlane/sticky"

	stickyLabel        = "spotlane-sticky"
	stickyMaxUsedPct   = 90
	stickySeedMaxPct   = 50
	stickyMountTimeout = 3 * time.Minute
	stickySeedTimeout  = 90 * time.Second
	stickySaveTimeout  = 90 * time.Second
	stickyDeviceTries  = 15
	stickyUmountTries  = 5

	ebsModel = "Amazon Elastic Block Store"

	blkidNothingFound = 2
)

var (
	errStickyForeign = errors.New("agent: the data disk holds a filesystem Spotlane did not create")

	stickyBinds = [][2]string{{"docker", "/var/lib/docker"}, {"containerd", "/var/lib/containerd"}}
	dockerUnits = []string{"docker.socket", "docker.service", "containerd.service"}
)

type CommandRunner func(ctx context.Context, name string, args ...string) (string, error)

func runCommand(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	cmd.WaitDelay = 5 * time.Second
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		return out.String(), fmt.Errorf("agent: %s: %w: %s", name, err, clean(stderr.String()))
	}
	return out.String(), nil
}

type stickyDisk struct {
	disk agentapi.StickyDisk
	run  CommandRunner
	log  *slog.Logger
	root string
	goos string
	euid int
	wait func(ctx context.Context, d time.Duration) error

	device   string
	mounted  bool
	bound    []string
	docker   bool
	active   []string
	warnings []string
}

func sleepContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (a *Agent) mountSticky(ctx context.Context, b *agentapi.Bootstrap, ru *RunUser) []string {
	if b.Sticky == nil {
		return nil
	}
	s := &stickyDisk{disk: *b.Sticky, run: a.Command, log: a.Logger, root: a.stickyRoot, goos: a.stickyGOOS, euid: a.Geteuid(), wait: sleepContext}
	if s.run == nil {
		s.run = runCommand
	}
	if s.goos == "" {
		s.goos = runtime.GOOS
	}
	mctx, cancel := context.WithTimeout(ctx, stickyMountTimeout)
	defer cancel()
	err := s.mount(mctx, ru)
	if err != nil {
		a.Logger.Warn("sticky disk unavailable", "name", b.Sticky.Name, "err", err)
		s.warn("sticky disk %q is not used, the job runs on the normal disk: %v", b.Sticky.Name, err)
	}
	if len(s.warnings) > 0 {
		if b.Info == nil {
			b.Info = &agentapi.JobInfo{}
		}
		b.Info.Warnings = append(b.Info.Warnings, s.warnings...)
	}
	if err != nil {
		return nil
	}
	a.sticky = s
	a.Logger.Info("sticky disk mounted", "name", b.Sticky.Name, "device", s.device, "restored", b.Sticky.Restored, "docker", s.docker)
	return []string{EnvStickyDir + "=" + s.cacheDir()}
}

func (a *Agent) releaseSticky(ctx context.Context, reason string) bool {
	if a.sticky == nil || !a.sticky.disk.Save || reason != "" || a.wasInterrupted.Load() {
		return false
	}
	rctx, cancel := context.WithTimeout(ctx, stickySaveTimeout)
	defer cancel()
	if err := a.sticky.release(rctx); err != nil {
		a.Logger.Warn("sticky disk will not be saved", "name", a.sticky.disk.Name, "err", err)
		return false
	}
	return true
}

func (s *stickyDisk) path(p string) string {
	if s.root == "" {
		return p
	}
	return filepath.Join(s.root, p)
}

func (s *stickyDisk) dir() string { return s.path(StickyMount) }

func (s *stickyDisk) cacheDir() string { return filepath.Join(s.dir(), "cache") }

func (s *stickyDisk) warn(format string, args ...any) {
	s.warnings = append(s.warnings, fmt.Sprintf(format, args...))
}

func (s *stickyDisk) mount(ctx context.Context, ru *RunUser) error {
	if s.goos != "linux" {
		return fmt.Errorf("agent: sticky disks are not supported on %s", s.goos)
	}
	if s.euid != 0 {
		return errors.New("agent: mounting a sticky disk needs an agent that runs as root")
	}
	dev, err := s.findDevice(ctx)
	if err != nil {
		return err
	}
	s.device = dev
	blank, err := s.isBlank(ctx)
	if err != nil {
		return err
	}
	if blank && s.disk.Restored {
		s.warn("sticky disk %q was restored from a snapshot without a filesystem and starts empty", s.disk.Name)
	}
	if !blank {
		err := s.attach(ctx, ru, false)
		if err == nil {
			return nil
		}
		s.undo(ctx)
		if ctx.Err() != nil {
			return err
		}
		s.log.Warn("restored sticky disk unusable, formatting it", "err", err)
		s.warn("sticky disk %q starts empty: its saved contents could not be used (%v)", s.disk.Name, err)
	}
	if err := s.attach(ctx, ru, true); err != nil {
		s.undo(ctx)
		return err
	}
	return nil
}

func (s *stickyDisk) attach(ctx context.Context, ru *RunUser, format bool) error {
	if format {
		if _, err := s.run(ctx, "mkfs.ext4", "-q", "-F", "-m", "0", "-L", stickyLabel, s.device); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(s.dir(), 0o755); err != nil {
		return fmt.Errorf("agent: sticky mount point: %w", err)
	}
	if _, err := s.run(ctx, "mount", "-t", "ext4", "-o", "noatime", s.device, s.dir()); err != nil {
		return err
	}
	s.mounted = true
	if !format {
		if _, err := s.run(ctx, "resize2fs", s.device); err != nil {
			return err
		}
		_, used, err := s.usage(ctx)
		if err != nil {
			return err
		}
		if used >= stickyMaxUsedPct {
			return fmt.Errorf("agent: the disk is %d%% full", used)
		}
	}
	if err := s.prepareCache(ctx, ru); err != nil {
		return err
	}
	return s.attachDocker(ctx, format)
}

func (s *stickyDisk) prepareCache(ctx context.Context, ru *RunUser) error {
	if err := os.MkdirAll(s.cacheDir(), 0o755); err != nil {
		return fmt.Errorf("agent: sticky cache dir: %w", err)
	}
	if ru == nil {
		return nil
	}
	owner, err := s.run(ctx, "stat", "-c", "%u:%g", s.cacheDir())
	if err != nil {
		return err
	}
	want := fmt.Sprintf("%d:%d", ru.UID, ru.GID)
	if strings.TrimSpace(owner) == want {
		return nil
	}
	_, err = s.run(ctx, "chown", "-R", want, s.cacheDir())
	return err
}

func (s *stickyDisk) attachDocker(ctx context.Context, seed bool) error {
	if _, err := s.run(ctx, "systemctl", "cat", "docker.service"); err != nil {
		s.log.Info("docker is not installed, the sticky disk only holds the cache directory")
		return nil
	}
	s.active = nil
	for _, u := range dockerUnits {
		if _, err := s.run(ctx, "systemctl", "is-active", "--quiet", u); err == nil {
			s.active = append(s.active, u)
		}
	}
	if _, err := s.run(ctx, "systemctl", append([]string{"stop"}, dockerUnits...)...); err != nil {
		return err
	}
	s.docker = true
	if seed {
		s.seedDocker(ctx)
	}
	for _, b := range stickyBinds {
		src, dst := filepath.Join(s.dir(), b[0]), s.path(b[1])
		for _, d := range []string{src, dst} {
			if err := os.MkdirAll(d, 0o711); err != nil {
				return fmt.Errorf("agent: docker data dir: %w", err)
			}
		}
		if _, err := s.run(ctx, "mount", "--bind", src, dst); err != nil {
			return err
		}
		s.bound = append(s.bound, dst)
	}
	if _, err := s.run(ctx, "systemctl", "start", "docker.service"); err != nil {
		return fmt.Errorf("agent: docker does not start on the sticky disk: %w", err)
	}
	return nil
}

func (s *stickyDisk) seedDocker(ctx context.Context) {
	sctx, cancel := context.WithTimeout(ctx, stickySeedTimeout)
	defer cancel()
	err := func() error {
		size, _, err := s.usage(sctx)
		if err != nil {
			return err
		}
		var total int64
		var srcs [][2]string
		for _, b := range stickyBinds {
			src := s.path(b[1])
			if entries, err := os.ReadDir(src); err != nil || len(entries) == 0 {
				continue
			}
			out, err := s.run(sctx, "du", "-sxB1", src)
			if err != nil {
				return err
			}
			field, _, _ := strings.Cut(strings.TrimSpace(out), "\t")
			n, err := strconv.ParseInt(field, 10, 64)
			if err != nil {
				return fmt.Errorf("agent: du: %w", err)
			}
			total += n
			srcs = append(srcs, [2]string{src, filepath.Join(s.dir(), b[0])})
		}
		if total > size/100*stickySeedMaxPct {
			return fmt.Errorf("agent: they need %d GiB", total>>30)
		}
		for _, c := range srcs {
			if _, err := s.run(sctx, "cp", "-a", c[0], c[1]); err != nil {
				return err
			}
		}
		return nil
	}()
	if err == nil {
		return
	}
	s.log.Warn("docker data of the runner image not copied", "err", err)
	s.warn("the Docker images of the runner image are not available on sticky disk %q: %v", s.disk.Name, err)
	for _, b := range stickyBinds {
		if err := os.RemoveAll(filepath.Join(s.dir(), b[0])); err != nil {
			s.log.Warn("partial docker copy not removed", "err", err)
		}
	}
}

func (s *stickyDisk) usage(ctx context.Context) (size int64, usedPct int, err error) {
	out, err := s.run(ctx, "df", "-B1", "--output=size,avail", s.dir())
	if err != nil {
		return 0, 0, err
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	f := strings.Fields(lines[len(lines)-1])
	if len(f) != 2 {
		return 0, 0, fmt.Errorf("agent: unexpected df output %q", clean(out))
	}
	size, err1 := strconv.ParseInt(f[0], 10, 64)
	avail, err2 := strconv.ParseInt(f[1], 10, 64)
	if err := errors.Join(err1, err2); err != nil || size <= 0 {
		return 0, 0, fmt.Errorf("agent: unexpected df output %q", clean(out))
	}
	return size, int((size - avail) * 100 / size), nil
}

func (s *stickyDisk) undo(ctx context.Context) {
	uctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	if s.docker {
		if _, err := s.run(uctx, "systemctl", append([]string{"stop"}, dockerUnits...)...); err != nil {
			s.log.Warn("docker not stopped", "err", err)
		}
	}
	if err := s.unmountAll(uctx); err != nil {
		s.log.Warn("sticky disk not unmounted", "err", err)
	}
	if !s.docker {
		return
	}
	s.docker = false
	for _, u := range slices.Backward(s.active) {
		if _, err := s.run(uctx, "systemctl", "start", u); err != nil {
			s.log.Warn("docker unit not restarted", "unit", u, "err", err)
			s.warn("%s could not be restarted on the normal disk", u)
		}
	}
}

func (s *stickyDisk) unmountAll(ctx context.Context) error {
	for len(s.bound) > 0 {
		last := s.bound[len(s.bound)-1]
		if err := s.unmount(ctx, last); err != nil {
			return err
		}
		s.bound = s.bound[:len(s.bound)-1]
	}
	if !s.mounted {
		return nil
	}
	if err := s.unmount(ctx, s.dir()); err != nil {
		return err
	}
	s.mounted = false
	return nil
}

func (s *stickyDisk) unmount(ctx context.Context, target string) error {
	var err error
	for i := range stickyUmountTries {
		if _, err = s.run(ctx, "umount", target); err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return err
		}
		if i > 0 {
			_, _ = s.run(ctx, "fuser", "-k", "-m", target)
		}
		if werr := s.wait(ctx, time.Second); werr != nil {
			return errors.Join(err, werr)
		}
	}
	return err
}

func (s *stickyDisk) release(ctx context.Context) error {
	if s.docker {
		if err := s.cleanDocker(ctx); err != nil {
			return err
		}
		if _, err := s.run(ctx, "systemctl", append([]string{"stop"}, dockerUnits...)...); err != nil {
			return err
		}
	}
	if _, err := s.run(ctx, "fstrim", s.dir()); err != nil {
		s.log.Debug("sticky disk not trimmed", "err", err)
	}
	return s.unmountAll(ctx)
}

func (s *stickyDisk) cleanDocker(ctx context.Context) error {
	out, err := s.run(ctx, "docker", "ps", "-aq")
	if err != nil {
		return err
	}
	if ids := strings.Fields(out); len(ids) > 0 {
		if _, err := s.run(ctx, "docker", append([]string{"rm", "-fv"}, ids...)...); err != nil {
			return err
		}
	}
	if _, err := s.run(ctx, "docker", "network", "prune", "-f"); err != nil {
		return err
	}
	out, err = s.run(ctx, "docker", "volume", "ls", "-q")
	if err != nil {
		return err
	}
	vols := slices.DeleteFunc(strings.Fields(out), func(v string) bool { return strings.HasPrefix(v, "buildx_buildkit_") })
	if len(vols) == 0 {
		return nil
	}
	_, err = s.run(ctx, "docker", append([]string{"volume", "rm", "-f"}, vols...)...)
	return err
}

func (s *stickyDisk) isBlank(ctx context.Context) (bool, error) {
	out, err := s.run(ctx, "blkid", "-p", "-o", "export", s.device)
	if err != nil {
		var ee interface{ ExitCode() int }
		if errors.As(err, &ee) && ee.ExitCode() == blkidNothingFound {
			return true, nil
		}
		return false, err
	}
	tags := map[string]string{}
	for line := range strings.Lines(out) {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			tags[k] = v
		}
	}
	if tags["TYPE"] == "ext4" && tags["LABEL"] == stickyLabel {
		return false, nil
	}
	return false, fmt.Errorf("%w (%s)", errStickyForeign, first(tags["TYPE"], tags["PTTYPE"], "unknown"))
}

func (s *stickyDisk) findDevice(ctx context.Context) (string, error) {
	var err error
	for i := range stickyDeviceTries {
		if i > 0 {
			if werr := s.wait(ctx, time.Second); werr != nil {
				return "", errors.Join(err, werr)
			}
		}
		var dev string
		if dev, err = s.lookupDevice(ctx); err == nil {
			return dev, nil
		}
	}
	return "", err
}

func (s *stickyDisk) deviceLinks() []string {
	d := s.disk.Device
	if lun, ok := strings.CutPrefix(d, "lun:"); ok {
		if _, err := strconv.Atoi(lun); err != nil {
			return nil
		}
		return []string{"/dev/disk/azure/data/by-lun/" + lun, "/dev/disk/azure/scsi1/lun" + lun}
	}
	if !strings.HasPrefix(d, "/dev/") || filepath.Clean(d) != d {
		return nil
	}
	if sd, ok := strings.CutPrefix(d, "/dev/sd"); ok {
		return []string{d, "/dev/xvd" + sd}
	}
	return []string{d}
}

type blockDevice struct {
	Path       string            `json:"path"`
	Size       json.RawMessage   `json:"size"`
	Type       string            `json:"type"`
	Model      *string           `json:"model"`
	Mountpoint *string           `json:"mountpoint"`
	Children   []json.RawMessage `json:"children"`
}

func (s *stickyDisk) lookupDevice(ctx context.Context) (string, error) {
	for _, l := range s.deviceLinks() {
		if p, err := filepath.EvalSymlinks(s.path(l)); err == nil {
			return p, nil
		}
	}
	out, err := s.run(ctx, "lsblk", "-J", "-b", "-o", "PATH,SIZE,TYPE,MODEL,MOUNTPOINT")
	if err != nil {
		return "", err
	}
	var list struct {
		Devices []blockDevice `json:"blockdevices"`
	}
	if err := json.Unmarshal([]byte(out), &list); err != nil {
		return "", fmt.Errorf("agent: lsblk: %w", err)
	}
	ebs := strings.HasPrefix(s.disk.Device, "/dev/sd")
	want := strconv.FormatInt(int64(s.disk.SizeGiB)<<30, 10)
	var found []string
	for _, d := range list.Devices {
		if d.Type != "disk" || len(d.Children) > 0 || d.Mountpoint != nil || strings.Trim(string(d.Size), `"`) != want {
			continue
		}
		if ebs && (d.Model == nil || strings.TrimSpace(*d.Model) != ebsModel) {
			continue
		}
		found = append(found, d.Path)
	}
	if len(found) != 1 {
		return "", fmt.Errorf("agent: %d unused disks of %d GiB, want 1", len(found), s.disk.SizeGiB)
	}
	return found[0], nil
}

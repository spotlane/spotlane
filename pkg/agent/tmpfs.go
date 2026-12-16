package agent

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spotlane/spotlane/pkg/agentapi"
)

const (
	tmpfsMinBytes    = 2 << 30
	tmpfsSeedShare   = 4
	tmpfsStepTimeout = 2 * time.Minute
)

func runTmpfsCommand(ctx context.Context, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, tmpfsStepTimeout)
	defer cancel()
	out, err := runCommand(ctx, name, args...)
	return strings.TrimSpace(out), err
}

type Tmpfs struct {
	Run  CommandRunner
	GOOS string

	Root       string
	TempDir    string
	DockerDirs []string
}

func (t *Tmpfs) defaults() {
	if t.Run == nil {
		t.Run = runTmpfsCommand
	}
	if t.GOOS == "" {
		t.GOOS = runtime.GOOS
	}
	if t.Root == "" {
		t.Root = "/mnt/spotlane-tmpfs"
	}
	if t.TempDir == "" {
		t.TempDir = "/tmp"
	}
	if t.DockerDirs == nil {
		t.DockerDirs = []string{"/var/lib/docker", "/var/lib/containerd"}
	}
}

func (a *Agent) mountTmpfs(ctx context.Context, b *agentapi.Bootstrap) {
	if !b.Tmpfs {
		return
	}
	var warnings []string
	switch {
	case b.Sticky != nil:
		warnings = []string{"extras=tmpfs is ignored: the job also has a sticky disk"}
	case a.Geteuid() != 0:
		warnings = []string{"extras=tmpfs is ignored: the agent is not root; the job runs on disk"}
	default:
		hctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		mem := a.Host(hctx, "/").MemBytes
		cancel()
		t := a.Tmpfs
		warnings = t.Mount(ctx, a.Config.WorkDir, mem)
	}
	if len(warnings) == 0 {
		a.Logger.Info("work dir, temp dir and docker data are on tmpfs")
		return
	}
	if b.Info == nil {
		b.Info = &agentapi.JobInfo{}
	}
	for _, w := range warnings {
		a.Logger.Warn("tmpfs", "warning", w)
	}
	b.Info.Warnings = append(b.Info.Warnings, warnings...)
}

func (t *Tmpfs) Mount(ctx context.Context, workDir string, memBytes uint64) []string {
	t.defaults()
	if t.GOOS != "linux" {
		return []string{"extras=tmpfs is ignored: it needs Linux; the job runs on disk"}
	}
	size := memBytes / 2
	if size < tmpfsMinBytes {
		return []string{fmt.Sprintf("extras=tmpfs is ignored: half of the machine's %.1f GiB of RAM is too small for a job; the job runs on disk", float64(memBytes)/(1<<30))}
	}
	onDisk := func(err error) []string {
		return []string{"extras=tmpfs failed and the job runs on disk: " + err.Error()}
	}
	for _, d := range []string{t.Root, workDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return onDisk(err)
		}
	}
	if _, err := t.Run(ctx, "mount", "-t", "tmpfs", "-o", "size="+strconv.FormatUint(size, 10)+",mode=0755", "spotlane", t.Root); err != nil {
		return onDisk(err)
	}
	if err := t.bind(ctx, []string{workDir}, size); err != nil {
		return onDisk(errors.Join(err, t.umount(ctx, t.Root)))
	}
	var warnings []string
	if err := t.bindTemp(ctx); err != nil {
		warnings = append(warnings, "extras=tmpfs: "+t.TempDir+" stays on disk: "+err.Error())
	}
	if err := t.bindDocker(ctx, size); err != nil {
		warnings = append(warnings, "extras=tmpfs: Docker data stays on disk: "+err.Error())
	}
	return warnings
}

func (t *Tmpfs) slot(dir string) string {
	return filepath.Join(t.Root, strings.ReplaceAll(strings.Trim(filepath.ToSlash(dir), "/"), "/", "-"))
}

func (t *Tmpfs) bindTemp(ctx context.Context) error {
	src := t.slot(t.TempDir)
	if err := os.Mkdir(src, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(src, 0o777|os.ModeSticky); err != nil {
		return err
	}
	_, err := t.Run(ctx, "mount", "--bind", src, t.TempDir)
	return err
}

func (t *Tmpfs) bind(ctx context.Context, dirs []string, size uint64) error {
	var total uint64
	for _, d := range dirs {
		n, err := dirBytes(d)
		if err != nil {
			return err
		}
		total += n
	}
	if total > size/tmpfsSeedShare {
		return fmt.Errorf("the image already holds %.1f GiB there, more than a quarter of the %.1f GiB tmpfs", float64(total)/(1<<30), float64(size)/(1<<30))
	}
	var done []string
	for _, d := range dirs {
		src := t.slot(d)
		err := os.Mkdir(src, 0o711)
		if err == nil {
			_, err = t.Run(ctx, "cp", "-a", d+"/.", src+"/")
		}
		if err == nil {
			_, err = t.Run(ctx, "mount", "--bind", src, d)
		}
		if err != nil {
			return errors.Join(err, t.umount(ctx, done...))
		}
		done = append(done, d)
	}
	return nil
}

func (t *Tmpfs) umount(ctx context.Context, dirs ...string) error {
	ctx = context.WithoutCancel(ctx)
	var errs []error
	for i := len(dirs) - 1; i >= 0; i-- {
		_, err := t.Run(ctx, "umount", dirs[i])
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

const (
	dockerSocket      = "docker.socket"
	dockerService     = "docker.service"
	containerdService = "containerd.service"
)

func (t *Tmpfs) bindDocker(ctx context.Context, size uint64) error {
	var dirs []string
	for _, d := range t.DockerDirs {
		if fi, err := os.Stat(d); err == nil && fi.IsDir() {
			dirs = append(dirs, d)
		}
	}
	if len(dirs) == 0 {
		return nil
	}
	var units []string
	for _, u := range []string{containerdService, dockerSocket, dockerService} {
		if _, err := t.Run(ctx, "systemctl", "is-active", "--quiet", u); err == nil {
			units = append(units, u)
		}
	}
	if slices.Contains(units, dockerSocket) && !slices.Contains(units, dockerService) {
		units = append(units, dockerService)
	}
	if err := t.systemctl(ctx, "stop", units); err != nil {
		return errors.Join(err, t.systemctl(ctx, "start", units))
	}
	if err := t.bind(ctx, dirs, size); err != nil {
		return errors.Join(err, t.systemctl(ctx, "start", units))
	}
	if err := t.systemctl(ctx, "start", units); err != nil {
		return errors.Join(err, t.systemctl(ctx, "stop", units), t.umount(ctx, dirs...), t.systemctl(ctx, "start", units))
	}
	return nil
}

func (t *Tmpfs) systemctl(ctx context.Context, verb string, units []string) error {
	if len(units) == 0 {
		return nil
	}
	_, err := t.Run(context.WithoutCancel(ctx), "systemctl", append([]string{verb}, units...)...)
	return err
}

func dirBytes(root string) (uint64, error) {
	var n uint64
	err := filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			fi, err := d.Info()
			if err != nil {
				return err
			}
			n += uint64(fi.Size())
		}
		return nil
	})
	return n, err
}

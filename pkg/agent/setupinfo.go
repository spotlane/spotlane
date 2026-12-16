package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/mem"

	"github.com/spotlane/spotlane/pkg/agent/cloud"
	"github.com/spotlane/spotlane/pkg/agentapi"
	"github.com/spotlane/spotlane/pkg/ci"
)

const SetupInfoFile = ".setup_info"

func DefaultImageInfoPath() string {
	if runtime.GOOS == "windows" {
		return `C:\spotlane\image.json`
	}
	return "/etc/spotlane/image.json"
}

type SetupGroup struct {
	Group  string `json:"group"`
	Detail string `json:"detail"`
}

type HostFacts struct {
	VCPU      int
	MemBytes  uint64
	DiskBytes uint64
	Arch      string
}

type ImageInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Built   string `json:"built"`
	Ubuntu  string `json:"ubuntu"`
	Windows string `json:"windows,omitempty"`
	GPU     string `json:"gpuDriver,omitempty"`
	Kernel  string `json:"kernel"`
}

type SetupInput struct {
	Job          agentapi.JobInfo
	Instance     cloud.Instance
	Host         HostFacts
	Image        ImageInfo
	AgentVersion string
	Now          time.Time
}

func HostFactsFor(ctx context.Context, diskPath string) HostFacts {
	h := HostFacts{VCPU: runtime.NumCPU(), Arch: archName(runtime.GOARCH)}
	if vm, err := mem.VirtualMemoryWithContext(ctx); err == nil {
		h.MemBytes = vm.Total
	}
	if du, err := disk.UsageWithContext(ctx, diskPath); err == nil {
		h.DiskBytes = du.Total
	}
	return h
}

func archName(goarch string) string {
	if goarch == "amd64" {
		return "x64"
	}
	return goarch
}

func ReadImageInfo(path string) (ImageInfo, error) {
	var im ImageInfo
	b, err := os.ReadFile(path)
	if err != nil {
		return im, err
	}
	err = json.Unmarshal(b, &im)
	return im, err
}

func BuildSetupInfo(in SetupInput) []SetupGroup {
	j := in.Job
	inst := in.Instance
	var warnings, runner, job, image detail
	for _, w := range j.Warnings {
		warnings.add("Warning", w)
	}

	cloudName := first(inst.Cloud, j.Cloud)
	region := first(inst.Region, j.Region)
	zone := first(inst.Zone, j.Zone)
	where := strings.TrimSpace(cloudName + " " + region)
	if zone != "" && zone != region {
		where += " (zone " + zone + ")"
	}
	runner.add("Cloud", where)

	spot := j.Spot
	if inst.Spot != nil {
		spot = inst.Spot
	}
	market := ""
	if spot != nil {
		market = "on-demand"
		if *spot {
			market = "spot"
		}
	}
	itype := first(inst.InstanceType, j.InstanceType)
	instance := itype
	if market != "" {
		instance = strings.TrimSpace(instance + " (" + market + ")")
	}
	if inst.InstanceID != "" {
		instance = strings.TrimSpace(instance + ", id " + inst.InstanceID)
	}
	runner.add("Instance", instance)

	var hw []string
	vcpu := in.Host.VCPU
	if vcpu == 0 {
		vcpu = j.VCPU
	}
	if vcpu > 0 {
		hw = append(hw, strconv.Itoa(vcpu)+" vCPU")
	}
	if in.Host.MemBytes > 0 {
		hw = append(hw, gib(float64(in.Host.MemBytes)/(1<<30))+" GiB RAM")
	} else if j.RAMGiB > 0 {
		hw = append(hw, gib(j.RAMGiB)+" GiB RAM")
	}
	if a := first(in.Host.Arch, j.Arch); a != "" {
		hw = append(hw, a)
	}
	if in.Host.DiskBytes > 0 {
		hw = append(hw, strconv.FormatInt(int64(math.Round(float64(in.Host.DiskBytes)/(1<<30))), 10)+" GiB disk")
	} else if j.DiskGiB > 0 {
		hw = append(hw, strconv.Itoa(j.DiskGiB)+" GiB disk")
	}
	runner.add("Hardware", strings.Join(hw, ", "))

	if j.PricePerHour > 0 {
		price := usd(j.PricePerHour) + "/hour"
		if market != "" {
			price += " " + market
		}
		runner.add("Price", price)
		if j.EstSeconds > 0 {
			est := time.Duration(j.EstSeconds) * time.Second
			cost := j.PricePerHour * est.Hours()
			runner.add("Est. job cost", "~"+usd(cost)+" for an expected "+short(est)+" run")
		}
	}

	job.add("Spec", j.Spec)
	for i, r := range j.Reasons {
		k := ""
		if i == 0 {
			k = "Why this runner"
		}
		job.add(k, r)
	}
	if j.Attempt > 1 {
		job.add("Attempt", strconv.Itoa(j.Attempt))
	}
	if !j.QueuedAt.IsZero() && !in.Now.IsZero() && in.Now.After(j.QueuedAt) {
		job.add("Queue to runner", short(in.Now.Sub(j.QueuedAt).Round(time.Second)))
	}
	job.add("Details", j.JobURL)

	image.add("Image", first(in.Image.Name, j.Image))
	v := in.Image.Version
	if v != "" && in.Image.Built != "" {
		v += " (built " + in.Image.Built + ")"
	}
	image.add("Version", v)
	var osParts []string
	if in.Image.Ubuntu != "" {
		osParts = append(osParts, "Ubuntu "+in.Image.Ubuntu)
	}
	if in.Image.Windows != "" {
		osParts = append(osParts, "Windows "+in.Image.Windows)
	}
	if in.Image.Kernel != "" {
		osParts = append(osParts, "kernel "+in.Image.Kernel)
	}
	image.add("OS", strings.Join(osParts, ", "))
	image.add("GPU driver", in.Image.GPU)
	if in.AgentVersion != "" {
		image.add("Spotlane agent", in.AgentVersion)
	}

	var out []SetupGroup
	for _, g := range []struct {
		name string
		d    detail
	}{{"Spotlane warnings", warnings}, {"Spotlane runner", runner}, {"Spotlane job", job}, {"Spotlane image", image}} {
		if s := g.d.String(); s != "" {
			out = append(out, SetupGroup{Group: g.name, Detail: s})
		}
	}
	return out
}

type detail struct{ lines [][2]string }

func (d *detail) add(k, v string) {
	v = clean(v)
	if v == "" {
		return
	}
	d.lines = append(d.lines, [2]string{clean(k), v})
}

func (d detail) String() string {
	w := 0
	for _, l := range d.lines {
		w = max(w, len(l[0]))
	}
	var b strings.Builder
	for _, l := range d.lines {
		if l[0] == "" {
			b.WriteString(strings.Repeat(" ", w+2))
		} else {
			b.WriteString(l[0] + ":" + strings.Repeat(" ", w-len(l[0])+1))
		}
		b.WriteString(l[1])
		b.WriteByte('\n')
	}
	return b.String()
}

func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	return strings.TrimSpace(s)
}

func first(vs ...string) string {
	for _, v := range vs {
		if v != "" {
			return v
		}
	}
	return ""
}

func gib(v float64) string {
	return strconv.FormatFloat(math.Round(v*10)/10, 'f', -1, 64)
}

func usd(v float64) string {
	if v < 1 {
		return fmt.Sprintf("$%.4f", v)
	}
	return fmt.Sprintf("$%.2f", v)
}

func short(d time.Duration) string {
	d = d.Round(time.Second)
	if d >= time.Hour {
		return d.Truncate(time.Minute).String()
	}
	if d >= time.Minute {
		m := d / time.Minute
		s := (d % time.Minute) / time.Second
		if s == 0 {
			return fmt.Sprintf("%dm", m)
		}
		return fmt.Sprintf("%dm%ds", m, s)
	}
	return d.String()
}

func WriteSetupInfo(root string, groups []SetupGroup) error {
	b, err := json.MarshalIndent(groups, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(root, SetupInfoFile+".*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(root, SetupInfoFile))
}

func githubRunnerRoot(command string) string {
	dir := filepath.Dir(command)
	for _, d := range []string{dir, filepath.Dir(dir)} {
		for _, name := range []string{"Runner.Listener", "Runner.Listener.exe"} {
			if fi, err := os.Stat(filepath.Join(d, "bin", name)); err == nil && fi.Mode().IsRegular() {
				return d
			}
		}
	}
	return ""
}

func (a *Agent) setupInfo(ctx context.Context, b *agentapi.Bootstrap, command string) {
	if b.CI != ci.GitHub {
		return
	}
	root := githubRunnerRoot(command)
	if root == "" {
		a.Logger.Debug("setup info skipped: runner root not found", "command", command)
		return
	}
	in := SetupInput{AgentVersion: a.Version, Now: a.Clock.Now()}
	if b.Info != nil {
		in.Job = *b.Info
	}
	if d, ok := a.provider.(cloud.Describer); ok {
		dctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		inst, err := d.Describe(dctx)
		cancel()
		if err != nil {
			a.Logger.Warn("instance metadata unavailable for setup info", "err", err)
		}
		in.Instance = inst
	}
	hctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	in.Host = a.Host(hctx, a.Config.WorkDir)
	cancel()
	if im, err := ReadImageInfo(a.ImageInfoPath); err == nil {
		in.Image = im
	} else if !os.IsNotExist(err) {
		a.Logger.Warn("image info unreadable", "path", a.ImageInfoPath, "err", err)
	}
	if err := WriteSetupInfo(root, BuildSetupInfo(in)); err != nil {
		a.Logger.Warn("setup info not written", "root", root, "err", err)
	}
}

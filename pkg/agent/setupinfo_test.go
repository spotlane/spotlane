package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spotlane/spotlane/pkg/agent/cloud"
	"github.com/spotlane/spotlane/pkg/agentapi"
	"github.com/spotlane/spotlane/pkg/ci"
)

func sampleInput() SetupInput {
	spot, onDemand := true, false
	queued := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	return SetupInput{
		Job: agentapi.JobInfo{
			Spec:         "spotlane=9876543210/size=auto/cpu=2-4/ram=8+/arch=arm64/image=ubuntu24-full-arm64/spot=preferred",
			AutoSize:     true,
			Cloud:        "aws",
			Region:       "us-east-1",
			InstanceType: "m7g.large",
			Spot:         &onDemand,
			PricePerHour: 0.0331,
			EstSeconds:   600,
			Image:        "ubuntu24-full-arm64",
			Reasons:      []string{"lowest expected cost of 14 matching offers (spot, interruption risk 0.4%)"},
			Warnings:     []string{"size=auto has no effect", `label "ram=16" has no effect`},
			JobURL:       "https://spotlane.example.com/jobs/acme/github/123",
			Attempt:      2,
			QueuedAt:     queued,
		},
		Instance:     cloud.Instance{Cloud: "aws", Region: "us-east-1", Zone: "us-east-1b", InstanceType: "m7g.large", InstanceID: "i-0abc123", Spot: &spot},
		Host:         HostFacts{VCPU: 2, MemBytes: 8 << 30, DiskBytes: 75 << 30, Arch: "arm64"},
		Image:        ImageInfo{Name: "ubuntu24-full-arm64", Version: "20261209120000", Built: "2026-12-09T12:00:00Z", Ubuntu: "24.04", Kernel: "6.8.0-1019-aws"},
		AgentVersion: "0.3.0",
		Now:          queued.Add(42 * time.Second),
	}
}

func TestBuildSetupInfo(t *testing.T) {
	got := BuildSetupInfo(sampleInput())
	want := []SetupGroup{
		{Group: "Spotlane warnings", Detail: "" +
			"Warning: size=auto has no effect\n" +
			"Warning: label \"ram=16\" has no effect\n"},
		{Group: "Spotlane runner", Detail: "" +
			"Cloud:         aws us-east-1 (zone us-east-1b)\n" +
			"Instance:      m7g.large (spot), id i-0abc123\n" +
			"Hardware:      2 vCPU, 8 GiB RAM, arm64, 75 GiB disk\n" +
			"Price:         $0.0331/hour spot\n" +
			"Est. job cost: ~$0.0055 for an expected 10m run\n"},
		{Group: "Spotlane job", Detail: "" +
			"Spec:            spotlane=9876543210/size=auto/cpu=2-4/ram=8+/arch=arm64/image=ubuntu24-full-arm64/spot=preferred\n" +
			"Why this runner: lowest expected cost of 14 matching offers (spot, interruption risk 0.4%)\n" +
			"Attempt:         2\n" +
			"Queue to runner: 42s\n" +
			"Details:         https://spotlane.example.com/jobs/acme/github/123\n"},
		{Group: "Spotlane image", Detail: "" +
			"Image:          ubuntu24-full-arm64\n" +
			"Version:        20261209120000 (built 2026-12-09T12:00:00Z)\n" +
			"OS:             Ubuntu 24.04, kernel 6.8.0-1019-aws\n" +
			"Spotlane agent: 0.3.0\n"},
	}
	if len(got) != len(want) {
		t.Fatalf("groups = %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("group %d =\n%s%s\nwant\n%s%s", i, got[i].Group+"\n", got[i].Detail, want[i].Group+"\n", want[i].Detail)
		}
	}
}

func TestBuildSetupInfoFallsBackToControlPlane(t *testing.T) {
	in := sampleInput()
	in.Instance, in.Host, in.Image = cloud.Instance{}, HostFacts{}, ImageInfo{}
	in.Job.VCPU, in.Job.RAMGiB, in.Job.DiskGiB, in.Job.Zone, in.Job.Arch = 4, 15.5, 100, "us-east-1a", "arm64"
	got := BuildSetupInfo(in)
	runner := got[1].Detail
	for _, s := range []string{"aws us-east-1 (zone us-east-1a)", "m7g.large (on-demand)", "4 vCPU, 15.5 GiB RAM, arm64, 100 GiB disk", "$0.0331/hour on-demand"} {
		if !strings.Contains(runner, s) {
			t.Errorf("runner group missing %q:\n%s", s, runner)
		}
	}
	if img := got[3].Detail; img != "Image:          ubuntu24-full-arm64\nSpotlane agent: 0.3.0\n" {
		t.Errorf("image group = %q", img)
	}
}

func TestBuildSetupInfoEmpty(t *testing.T) {
	if got := BuildSetupInfo(SetupInput{}); len(got) != 0 {
		t.Fatalf("groups = %+v", got)
	}
}

func TestBuildSetupInfoStripsControlCharacters(t *testing.T) {
	in := SetupInput{Job: agentapi.JobInfo{Spec: "spotlane=1/image=x\n##[endgroup]\r\n::stop-commands::", Reasons: []string{"a\nb"}}}
	for _, g := range BuildSetupInfo(in) {
		for _, line := range strings.Split(strings.TrimSuffix(g.Detail, "\n"), "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "##[") || strings.HasPrefix(strings.TrimSpace(line), "::") || strings.ContainsRune(line, '\r') {
				t.Fatalf("unsafe line %q", line)
			}
		}
	}
}

func TestSetupInfoKeepsSecretsOut(t *testing.T) {
	b, err := json.Marshal(BuildSetupInfo(sampleInput()))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"tok", "JIT", "signature", "accountId"} {
		if strings.Contains(string(b), s) {
			t.Fatalf("setup info contains %q: %s", s, b)
		}
	}
}

func fakeRunnerRoot(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bin", "Runner.Listener"), nil, 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestGitHubRunnerRoot(t *testing.T) {
	dir := t.TempDir()
	if got := githubRunnerRoot(filepath.Join(dir, "run.sh")); got != "" {
		t.Fatalf("root without runner = %q", got)
	}
	fakeRunnerRoot(t, dir)
	if got := githubRunnerRoot(filepath.Join(dir, "run.sh")); got != dir {
		t.Fatalf("root from run.sh = %q", got)
	}
	if got := githubRunnerRoot(filepath.Join(dir, "bin", "Runner.Listener")); got != dir {
		t.Fatalf("root from bin = %q", got)
	}
}

type describingProvider struct {
	*fakeProvider
	inst cloud.Instance
}

func (d describingProvider) Describe(context.Context) (cloud.Instance, error) { return d.inst, nil }

func TestRunWritesSetupInfoBeforeRunner(t *testing.T) {
	boot := bootstrapFor(t, "")
	h := newHarness(t, boot)
	work := h.agent.Config.WorkDir
	fakeRunnerRoot(t, work)
	if err := os.Symlink(selfPath(t), filepath.Join(work, "run.sh")); err != nil {
		t.Fatal(err)
	}
	info := filepath.Join(work, SetupInfoFile)
	h.cp.boot.Command = []string{"./run.sh"}
	h.cp.boot.Env["HELPER_MODE"] = "file:" + info
	spot := true
	h.cp.boot.Info = &agentapi.JobInfo{Spec: "spotlane=1/cpu=2", PricePerHour: 0.05, JobURL: "https://cp.example/jobs/o/github/1"}
	dp := describingProvider{fakeProvider: h.provider, inst: cloud.Instance{Cloud: "aws", Region: "eu-west-1", InstanceType: "c7g.large", Spot: &spot}}
	h.agent.Detect = func(context.Context) (cloud.Provider, error) { return dp, nil }
	h.agent.Host = func(context.Context, string) HostFacts { return HostFacts{VCPU: 2, MemBytes: 4 << 30, Arch: "arm64"} }
	img := filepath.Join(t.TempDir(), "image.json")
	if err := os.WriteFile(img, []byte(`{"name":"ubuntu24-full-arm64","version":"v1"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	h.agent.ImageInfoPath = img

	code, err := h.agent.Run(context.Background())
	if err != nil || code != 0 {
		t.Fatalf("code=%d err=%v out=%s", code, err, h.out.String())
	}
	raw, err := os.ReadFile(info)
	if err != nil {
		t.Fatal(err)
	}
	var groups []SetupGroup
	if err := json.Unmarshal(raw, &groups); err != nil {
		t.Fatal(err)
	}
	all := string(raw)
	for _, s := range []string{"c7g.large (spot)", "eu-west-1", "spotlane=1/cpu=2", "https://cp.example/jobs/o/github/1", "ubuntu24-full-arm64", "Spotlane agent: test", "$0.0500/hour spot"} {
		if !strings.Contains(all, s) {
			t.Errorf("setup info missing %q: %s", s, all)
		}
	}
	if strings.Contains(all, "tok") {
		t.Fatalf("setup info leaks token: %s", all)
	}
	fi, err := os.Stat(info)
	if err != nil || fi.Mode().Perm() != 0o644 {
		t.Fatalf("mode = %v err=%v", fi.Mode(), err)
	}
}

func TestSetupInfoSkippedForOtherCI(t *testing.T) {
	work := t.TempDir()
	fakeRunnerRoot(t, work)
	a := &Agent{Config: Config{WorkDir: work}}
	a.defaults()
	a.setupInfo(context.Background(), &agentapi.Bootstrap{CI: ci.GitLab}, filepath.Join(work, "run.sh"))
	if _, err := os.Stat(filepath.Join(work, SetupInfoFile)); !os.IsNotExist(err) {
		t.Fatalf("setup info written for gitlab: %v", err)
	}
}

func TestBuildSetupInfoPlatformImages(t *testing.T) {
	for _, c := range []struct {
		im   ImageInfo
		want string
	}{
		{ImageInfo{Name: "windows25-full-x64", Windows: "Server 2025", Kernel: "10.0.26100"},
			"Image: windows25-full-x64\nOS:    Windows Server 2025, kernel 10.0.26100\n"},
		{ImageInfo{Name: "ubuntu24-gpu-x64", Ubuntu: "24.04", GPU: "580.196.11"},
			"Image:      ubuntu24-gpu-x64\nOS:         Ubuntu 24.04\nGPU driver: 580.196.11\n"},
	} {
		got := BuildSetupInfo(SetupInput{Image: c.im})
		if len(got) != 1 || got[0].Detail != c.want {
			t.Errorf("setup info = %+v, want %q", got, c.want)
		}
	}
}

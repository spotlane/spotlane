package agent

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spotlane/spotlane/pkg/agent/clock"
	"github.com/spotlane/spotlane/pkg/agent/cloud"
	"github.com/spotlane/spotlane/pkg/agentapi"
	"github.com/spotlane/spotlane/pkg/ci"
)

const helperEnv = "SPOTLANE_AGENT_TEST_HELPER"

func TestMain(m *testing.M) {
	if os.Getenv(helperEnv) == "1" {
		os.Exit(helper(os.Getenv("HELPER_MODE")))
	}
	os.Exit(m.Run())
}

func helper(mode string) int {
	kind, arg, _ := strings.Cut(mode, ":")
	switch kind {
	case "exit":
		fmt.Println("helper exiting with", arg)
		n, _ := strconv.Atoi(arg)
		return n
	case "sleep":
		d, _ := time.ParseDuration(arg)
		time.Sleep(d)
		return 0
	case "env":
		if os.Getenv("SPOTLANE_TOKEN") != "" || os.Getenv("JOB_VAR") != "from-bootstrap" {
			return 42
		}
		return 0
	case "file":
		if _, err := os.Stat(arg); err != nil {
			return 7
		}
		return 0
	}
	return 99
}

type fakeCP struct {
	t           *testing.T
	mu          sync.Mutex
	boot        agentapi.Bootstrap
	bootFail    int
	bootStatus  int
	bootCalls   int
	events      []agentapi.Event
	telemetry   []agentapi.Telemetry
	identities  []string
	badAuth     int
	runner      []byte
	onEvent     func(agentapi.Event)
	eventFail   int
	eventStatus int
}

func (f *fakeCP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/runner.tar.gz" {
		if r.Header.Get("Authorization") != "" {
			f.t.Error("token leaked to runner download")
		}
		w.Write(f.runner)
		return
	}
	f.mu.Lock()
	if r.Header.Get("Authorization") != "Bearer tok" {
		f.badAuth++
		f.mu.Unlock()
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	f.identities = append(f.identities, r.Header.Get(agentapi.HeaderIdentity))
	switch r.URL.Path {
	case agentapi.PathBootstrap:
		f.bootCalls++
		if f.bootFail > 0 {
			f.bootFail--
			status := f.bootStatus
			if status == 0 {
				status = http.StatusServiceUnavailable
			}
			f.mu.Unlock()
			w.WriteHeader(status)
			json.NewEncoder(w).Encode(agentapi.Error{Code: "unavailable", Message: "try later"})
			return
		}
		b := f.boot
		f.mu.Unlock()
		json.NewEncoder(w).Encode(b)
	case agentapi.PathEvents:
		var ev agentapi.Event
		if err := json.NewDecoder(r.Body).Decode(&ev); err != nil || ev.Validate() != nil {
			f.mu.Unlock()
			http.Error(w, "bad event", http.StatusBadRequest)
			return
		}
		if f.eventFail > 0 {
			f.eventFail--
			f.mu.Unlock()
			w.WriteHeader(f.eventStatus)
			return
		}
		f.events = append(f.events, ev)
		cb := f.onEvent
		f.mu.Unlock()
		if cb != nil {
			cb(ev)
		}
		w.WriteHeader(http.StatusNoContent)
	case agentapi.PathTelemetry:
		var tm agentapi.Telemetry
		if err := json.NewDecoder(r.Body).Decode(&tm); err != nil || tm.Validate() != nil {
			f.mu.Unlock()
			http.Error(w, "bad telemetry", http.StatusBadRequest)
			return
		}
		f.telemetry = append(f.telemetry, tm)
		f.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	default:
		f.mu.Unlock()
		http.NotFound(w, r)
	}
}

func (f *fakeCP) snapshot() ([]agentapi.Event, []agentapi.Telemetry, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]agentapi.Event(nil), f.events...), append([]agentapi.Telemetry(nil), f.telemetry...), append([]string(nil), f.identities...)
}

func (f *fakeCP) kinds() []agentapi.EventKind {
	evs, _, _ := f.snapshot()
	var out []agentapi.EventKind
	for _, e := range evs {
		out = append(out, e.Kind)
	}
	return out
}

func (f *fakeCP) last() agentapi.Event {
	evs, _, _ := f.snapshot()
	if len(evs) == 0 {
		f.t.Fatal("no events")
	}
	return evs[len(evs)-1]
}

type fakeProvider struct {
	fire   chan struct{}
	idHits atomic.Int32
}

func (p *fakeProvider) Name() string { return cloud.AWS }

func (p *fakeProvider) Identity(context.Context, string) (agentapi.Identity, error) {
	p.idHits.Add(1)
	return agentapi.Identity{Cloud: cloud.AWS, Document: `{"instanceId":"i-0"}`, Signature: "sig"}, nil
}

func (p *fakeProvider) WatchInterruption(ctx context.Context, notify func(cloud.Notice)) {
	select {
	case <-ctx.Done():
		return
	case <-p.fire:
	}
	notify(cloud.Notice{Cloud: cloud.AWS, Kind: "spot-terminate", Detail: "test"})
	notify(cloud.Notice{Cloud: cloud.AWS, Kind: "spot-terminate", Detail: "test again"})
	<-ctx.Done()
}

type fakeShutdown struct{ n atomic.Int32 }

func (f *fakeShutdown) Shutdown(context.Context) error { f.n.Add(1); return nil }

type fakeSampler struct{ n atomic.Int32 }

func (f *fakeSampler) Sample(context.Context) (agentapi.Sample, error) {
	f.n.Add(1)
	return agentapi.Sample{CPUPct: 12.5, MemBytes: 1, MemTotal: 2}, nil
}

func selfPath(t *testing.T) string {
	t.Helper()
	p, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func bootstrapFor(t *testing.T, mode string) agentapi.Bootstrap {
	return agentapi.Bootstrap{
		CI:             ci.GitHub,
		JobKey:         "octocat/hello#1",
		Command:        []string{selfPath(t)},
		Env:            map[string]string{helperEnv: "1", "HELPER_MODE": mode, "JOB_VAR": "from-bootstrap"},
		TimeoutSeconds: 3600,
	}
}

type harness struct {
	cp       *fakeCP
	srv      *httptest.Server
	agent    *Agent
	provider *fakeProvider
	shutdown *fakeShutdown
	out      *syncBuffer
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func newHarness(t *testing.T, boot agentapi.Bootstrap) *harness {
	t.Helper()
	cp := &fakeCP{t: t, boot: boot}
	srv := httptest.NewServer(cp)
	t.Cleanup(srv.Close)
	h := &harness{cp: cp, srv: srv, provider: &fakeProvider{fire: make(chan struct{})}, shutdown: &fakeShutdown{}, out: &syncBuffer{}}
	h.agent = &Agent{
		Config:     Config{URL: srv.URL, Token: "tok", Cloud: cloud.AWS, WorkDir: t.TempDir(), Shutdown: true},
		Version:    "test",
		HTTP:       srv.Client(),
		Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
		Detect:     func(context.Context) (cloud.Provider, error) { return h.provider, nil },
		Executor:   OSExecutor{Grace: 2 * time.Second},
		Sampler:    &fakeSampler{},
		Shutdowner: h.shutdown,
		Stdout:     h.out,
		Stderr:     h.out,
		Environ:    func() []string { return append(os.Environ(), "SPOTLANE_TOKEN=tok", "SPOTLANE_TOKEN_FILE=/x") },
		Geteuid:    func() int { return 1000 },
	}
	return h
}

func TestRunSuccessPostsStartedAndFinished(t *testing.T) {
	h := newHarness(t, bootstrapFor(t, "env"))
	code, err := h.agent.Run(context.Background())
	if err != nil || code != 0 {
		t.Fatalf("code=%d err=%v out=%s", code, err, h.out.String())
	}
	evs, _, ids := h.cp.snapshot()
	if got := h.cp.kinds(); len(got) != 2 || got[0] != agentapi.EventStarted || got[1] != agentapi.EventFinished {
		t.Fatalf("events = %v", got)
	}
	if *evs[1].ExitCode != 0 || evs[1].Reason != "" || evs[0].Seq >= evs[1].Seq {
		t.Fatalf("finished = %+v", evs[1])
	}
	for _, id := range ids {
		got, err := agentapi.DecodeIdentity(id)
		if err != nil || got.Cloud != cloud.AWS || got.Signature != "sig" {
			t.Fatalf("identity header %q: %v", id, err)
		}
	}
	if len(ids) != 3 {
		t.Fatalf("identity sent on %d calls, want bootstrap+2 events", len(ids))
	}
	if h.provider.idHits.Load() != 1 {
		t.Fatalf("identity fetched %d times, want cached", h.provider.idHits.Load())
	}
	if h.shutdown.n.Load() != 0 {
		t.Fatal("shutdown on success")
	}
}

func TestExitCodePropagation(t *testing.T) {
	h := newHarness(t, bootstrapFor(t, "exit:3"))
	code, err := h.agent.Run(context.Background())
	if err != nil || code != 3 {
		t.Fatalf("code=%d err=%v", code, err)
	}
	if fin := h.cp.last(); fin.Kind != agentapi.EventFinished || *fin.ExitCode != 3 {
		t.Fatalf("finished = %+v", fin)
	}
	if !strings.Contains(h.out.String(), "helper exiting with 3") {
		t.Fatalf("runner output not streamed: %q", h.out.String())
	}
}

func TestTimeoutKillsRunnerAndShutsDown(t *testing.T) {
	boot := bootstrapFor(t, "sleep:30s")
	boot.TimeoutSeconds = 1
	h := newHarness(t, boot)
	start := time.Now()
	code, err := h.agent.Run(context.Background())
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("err = %v", err)
	}
	if time.Since(start) > 10*time.Second {
		t.Fatal("runner was not killed promptly")
	}
	fin := h.cp.last()
	if fin.Kind != agentapi.EventFinished || fin.Reason != agentapi.ReasonTimeout || *fin.ExitCode != code || code == 0 {
		t.Fatalf("finished = %+v code=%d", fin, code)
	}
	if h.shutdown.n.Load() != 1 {
		t.Fatalf("shutdown called %d times", h.shutdown.n.Load())
	}
}

func TestTimeoutWithoutShutdownConfigured(t *testing.T) {
	boot := bootstrapFor(t, "sleep:30s")
	boot.TimeoutSeconds = 1
	h := newHarness(t, boot)
	h.agent.Config.Shutdown = false
	if _, err := h.agent.Run(context.Background()); !errors.Is(err, ErrTimeout) {
		t.Fatal(err)
	}
	if h.shutdown.n.Load() != 0 {
		t.Fatal("shutdown called although disabled")
	}
}

func TestSIGTERMStopsRunner(t *testing.T) {
	h := newHarness(t, bootstrapFor(t, "sleep:30s"))
	ctx, cancel := context.WithCancel(context.Background())
	h.cp.onEvent = func(ev agentapi.Event) {
		if ev.Kind == agentapi.EventStarted {
			go func() { time.Sleep(100 * time.Millisecond); cancel() }()
		}
	}
	_, err := h.agent.Run(ctx)
	if !errors.Is(err, ErrTerminated) {
		t.Fatalf("err = %v", err)
	}
	if fin := h.cp.last(); fin.Kind != agentapi.EventFinished || fin.Reason != agentapi.ReasonTerminated {
		t.Fatalf("finished = %+v", fin)
	}
	if h.shutdown.n.Load() != 0 {
		t.Fatal("shutdown on SIGTERM")
	}
}

func TestInterruptionPostsSingleEvent(t *testing.T) {
	h := newHarness(t, bootstrapFor(t, "sleep:500ms"))
	h.cp.onEvent = func(ev agentapi.Event) {
		if ev.Kind == agentapi.EventStarted {
			close(h.provider.fire)
		}
	}
	code, err := h.agent.Run(context.Background())
	if err != nil || code != 0 {
		t.Fatalf("code=%d err=%v", code, err)
	}
	got := h.cp.kinds()
	n := 0
	for _, k := range got {
		if k == agentapi.EventInterrupted {
			n++
		}
	}
	if n != 1 || got[len(got)-1] != agentapi.EventFinished {
		t.Fatalf("events = %v", got)
	}
	evs, _, _ := h.cp.snapshot()
	seen := map[int64]bool{}
	for _, e := range evs {
		if seen[e.Seq] {
			t.Fatalf("duplicate seq in %+v", evs)
		}
		seen[e.Seq] = true
	}
}

func makeTarGz(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg})
		tw.Write([]byte(body))
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func TestRunnerDownloadVerifiedAndExtracted(t *testing.T) {
	h := newHarness(t, bootstrapFor(t, "file:runner/marker.txt"))
	h.cp.runner = makeTarGz(t, map[string]string{"runner/marker.txt": "ok"})
	sum := sha256.Sum256(h.cp.runner)
	h.cp.boot.RunnerURL = h.srv.URL + "/runner.tar.gz"
	h.cp.boot.RunnerSHA256 = strings.ToUpper(hex.EncodeToString(sum[:]))
	code, err := h.agent.Run(context.Background())
	if err != nil || code != 0 {
		t.Fatalf("code=%d err=%v", code, err)
	}
}

func TestChecksumMismatchRejected(t *testing.T) {
	h := newHarness(t, bootstrapFor(t, "exit:0"))
	h.cp.runner = makeTarGz(t, map[string]string{"marker.txt": "ok"})
	h.cp.boot.RunnerURL = h.srv.URL + "/runner.tar.gz"
	h.cp.boot.RunnerSHA256 = strings.Repeat("0", 64)
	code, err := h.agent.Run(context.Background())
	if !errors.Is(err, ErrChecksumMismatch) || code == 0 {
		t.Fatalf("code=%d err=%v", code, err)
	}
	if _, err := os.Stat(h.agent.Config.WorkDir + "/marker.txt"); err == nil {
		t.Fatal("unverified archive extracted")
	}
	got := h.cp.kinds()
	if len(got) != 1 || got[0] != agentapi.EventFinished {
		t.Fatalf("events = %v", got)
	}
	if fin := h.cp.last(); *fin.ExitCode != agentapi.ExitNotStarted || !strings.HasPrefix(fin.Reason, agentapi.ReasonSetup) {
		t.Fatalf("finished = %+v", fin)
	}
}

func TestBootstrapRetryWithBackoff(t *testing.T) {
	h := newHarness(t, bootstrapFor(t, "exit:0"))
	h.cp.bootFail = 3
	c := clock.NewFake(time.Now())
	h.agent.Clock = c
	code, err := h.agent.Run(context.Background())
	if err != nil || code != 0 {
		t.Fatalf("code=%d err=%v", code, err)
	}
	if h.cp.bootCalls != 4 {
		t.Fatalf("bootstrap calls = %d", h.cp.bootCalls)
	}
	sleeps := c.Sleeps()
	if len(sleeps) != 3 {
		t.Fatalf("sleeps = %v", sleeps)
	}
	ceil := 500 * time.Millisecond
	for i, d := range sleeps {
		if d < ceil/2 || d > ceil {
			t.Fatalf("sleep %d = %v outside [%v,%v]", i, d, ceil/2, ceil)
		}
		ceil *= 2
	}
}

func TestEventRetryKeepsSeq(t *testing.T) {
	h := newHarness(t, bootstrapFor(t, "exit:0"))
	h.cp.eventFail, h.cp.eventStatus = 2, http.StatusBadGateway
	h.agent.Clock = clock.NewFake(time.Now())
	if _, err := h.agent.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	evs, _, _ := h.cp.snapshot()
	if len(evs) != 2 || evs[0].Seq != 1 || evs[1].Seq != 2 {
		t.Fatalf("events = %+v", evs)
	}
}

func TestBootstrapUnauthorizedNotRetried(t *testing.T) {
	h := newHarness(t, bootstrapFor(t, "exit:0"))
	h.cp.bootFail, h.cp.bootStatus = 5, http.StatusUnauthorized
	h.agent.Clock = clock.NewFake(time.Now())
	_, err := h.agent.Run(context.Background())
	var he *HTTPError
	if !errors.As(err, &he) || he.Status != http.StatusUnauthorized || he.Code != "unavailable" {
		t.Fatalf("err = %v", err)
	}
	if h.cp.bootCalls != 1 {
		t.Fatalf("bootstrap calls = %d", h.cp.bootCalls)
	}
}

func TestInvalidBootstrapReportsFinished(t *testing.T) {
	boot := bootstrapFor(t, "exit:0")
	boot.Command = nil
	h := newHarness(t, boot)
	if _, err := h.agent.Run(context.Background()); err == nil {
		t.Fatal("expected error")
	}
	if fin := h.cp.last(); fin.Kind != agentapi.EventFinished || !strings.HasPrefix(fin.Reason, agentapi.ReasonBootstrap) {
		t.Fatalf("finished = %+v", fin)
	}
}

func TestTelemetryBatching(t *testing.T) {
	h := newHarness(t, bootstrapFor(t, "exit:0"))
	c := clock.NewFake(time.Unix(1700000000, 0))
	a := h.agent
	a.Clock = c
	a.FlushInterval = 60 * time.Second
	a.defaults()
	a.client = &Client{BaseURL: h.srv.URL, Token: "tok", HTTP: h.srv.Client()}
	sampler := a.Sampler.(*fakeSampler)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.telemetryLoop(ctx)
	}()
	waitFor(t, func() bool { return c.Tickers() == 2 })
	tick := func(n int) {
		for range n {
			want := sampler.n.Load() + 1
			c.Advance(5 * time.Second)
			waitFor(t, func() bool { return sampler.n.Load() >= want })
		}
	}
	tick(12)
	waitFor(t, func() bool { _, tm, _ := h.cp.snapshot(); return len(tm) == 1 })
	_, tm, _ := h.cp.snapshot()
	if n := len(tm[0].Samples); n < 11 || n > 12 {
		t.Fatalf("periodic flush carried %d samples", n)
	}

	cancel()
	<-done
	_, tm, _ = h.cp.snapshot()
	before := len(tm)

	buf := &telemetryBuffer{max: 10 * agentapi.MaxTelemetryBatch}
	for range agentapi.MaxTelemetryBatch + 10 {
		buf.add(agentapi.Sample{At: c.Now(), CPUPct: 1})
	}
	a.flushTelemetry(context.Background(), buf, 1)
	_, tm, _ = h.cp.snapshot()
	if len(tm) != before+2 || len(tm[before].Samples) != agentapi.MaxTelemetryBatch || len(tm[before+1].Samples) != 10 {
		t.Fatalf("batches = %d", len(tm))
	}
	if got := Batches(make([]agentapi.Sample, 2*agentapi.MaxTelemetryBatch+1), 0); len(got) != 3 || len(got[2]) != 1 {
		t.Fatalf("Batches = %d", len(got))
	}
}

func TestTelemetryBufferBounded(t *testing.T) {
	b := &telemetryBuffer{max: 3}
	for i := range 5 {
		b.add(agentapi.Sample{MemBytes: uint64(i)})
	}
	got := b.take()
	if len(got) != 3 || got[0].MemBytes != 2 {
		t.Fatalf("buffer = %+v", got)
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestBuildEnvHidesToken(t *testing.T) {
	env := buildEnv([]string{"PATH=/bin", "SPOTLANE_TOKEN=x", "SPOTLANE_TOKEN_FILE=/t", "JOB=old"}, map[string]string{"JOB": "new", "SPOTLANE_TOKEN": "y"})
	want := []string{"PATH=/bin", "JOB=new"}
	if strings.Join(env, ",") != strings.Join(want, ",") {
		t.Fatalf("env = %v", env)
	}
}

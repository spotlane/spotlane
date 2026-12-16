package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spotlane/spotlane/pkg/agent/clock"
	"github.com/spotlane/spotlane/pkg/agent/cloud"
	"github.com/spotlane/spotlane/pkg/agentapi"
)

type standbyCP struct {
	mu      sync.Mutex
	orders  []agentapi.StandbyOrder
	status  int
	reports []agentapi.StandbyReport
	auth    []string
	ids     int
	onPoll  func(n int)
	next    http.Handler
}

func (s *standbyCP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != agentapi.PathStandby {
		s.next.ServeHTTP(w, r)
		return
	}
	s.mu.Lock()
	var rep agentapi.StandbyReport
	_ = json.NewDecoder(r.Body).Decode(&rep)
	s.reports = append(s.reports, rep)
	s.auth = append(s.auth, r.Header.Get("Authorization"))
	if r.Header.Get(agentapi.HeaderIdentity) != "" {
		s.ids++
	}
	n := len(s.reports)
	status, cb := s.status, s.onPoll
	o := s.orders[min(n, len(s.orders))-1]
	s.mu.Unlock()
	if cb != nil {
		cb(n)
	}
	if status != 0 {
		w.WriteHeader(status)
		return
	}
	_ = json.NewEncoder(w).Encode(o)
}

type fakePersister struct {
	persisted, forgotten int
	err                  error
}

func (f *fakePersister) Persist(context.Context, Config) error { f.persisted++; return f.err }
func (f *fakePersister) Forget(context.Context) error          { f.forgotten++; return nil }

func standbyHarness(t *testing.T, mode string, orders ...agentapi.StandbyOrder) (*harness, *standbyCP, *fakePersister) {
	t.Helper()
	h := newHarness(t, bootstrapFor(t, mode))
	s := &standbyCP{orders: orders, next: h.cp}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	p := &fakePersister{}
	h.agent.Config.URL = srv.URL
	h.agent.Config.Token = agentapi.PoolTokenPrefix + "abc"
	h.agent.HTTP = srv.Client()
	h.agent.Persister = p
	return h, s, p
}

func TestStandbyWaitsThenRunsTheJobWithTheJobToken(t *testing.T) {
	h, s, p := standbyHarness(t, "env",
		agentapi.StandbyOrder{Action: agentapi.StandbyWait, PollSeconds: 1},
		agentapi.StandbyOrder{Action: agentapi.StandbyRun, Token: "tok"})
	h.agent.ImageInfoPath = filepath.Join(t.TempDir(), "image.json")
	if err := os.WriteFile(h.agent.ImageInfoPath, []byte(`{"version":"2026.12.1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	code, err := h.agent.Run(context.Background())
	if err != nil || code != 0 {
		t.Fatalf("code=%d err=%v out=%s", code, err, h.out.String())
	}
	if got := h.cp.kinds(); len(got) != 2 || got[1] != agentapi.EventFinished {
		t.Fatalf("events = %v", got)
	}
	if len(s.reports) != 2 || s.ids != 2 || s.auth[0] != "Bearer pool_abc" {
		t.Fatalf("polls %v, auth %v, identities %d", s.reports, s.auth, s.ids)
	}
	if r := s.reports[0]; r.Protocol != agentapi.StandbyProtocol || r.AgentVersion != "test" || r.ImageVersion != "2026.12.1" || r.Prepared {
		t.Fatalf("report = %+v", r)
	}
	if h.cp.badAuth != 0 || p.forgotten != 1 || p.persisted != 0 || h.shutdown.n.Load() != 0 {
		t.Fatalf("badAuth %d persister %+v shutdowns %d", h.cp.badAuth, p, h.shutdown.n.Load())
	}
}

func TestStandbyPreparesForStop(t *testing.T) {
	h, s, p := standbyHarness(t, "env",
		agentapi.StandbyOrder{Action: agentapi.StandbyPrepare},
		agentapi.StandbyOrder{Action: agentapi.StandbyPrepare, PollSeconds: 1},
		agentapi.StandbyOrder{Action: agentapi.StandbyRun, Token: "tok"})
	if _, err := h.agent.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if p.persisted != 1 || !s.reports[1].Prepared || s.reports[1].Error != "" {
		t.Fatalf("persisted %d, reports %+v", p.persisted, s.reports)
	}
}

func TestStandbyReportsPrepareFailure(t *testing.T) {
	h, s, p := standbyHarness(t, "env",
		agentapi.StandbyOrder{Action: agentapi.StandbyPrepare},
		agentapi.StandbyOrder{Action: agentapi.StandbyExit, Reason: "cannot stop"})
	p.err = errors.New(strings.Repeat("no systemd ", 100))
	code, err := h.agent.Run(context.Background())
	if !errors.Is(err, ErrStandbyReleased) || code != 1 {
		t.Fatalf("code=%d err=%v", code, err)
	}
	if r := s.reports[1]; r.Prepared || !strings.HasPrefix(r.Error, "no systemd") || len(r.Error) > 512 {
		t.Fatalf("report = %+v", r)
	}
	if h.shutdown.n.Load() != 1 || h.cp.bootCalls != 0 {
		t.Fatalf("shutdowns %d, bootstraps %d", h.shutdown.n.Load(), h.cp.bootCalls)
	}
}

func TestStandbyOnGCPNeedsNoUnit(t *testing.T) {
	h, s, p := standbyHarness(t, "env",
		agentapi.StandbyOrder{Action: agentapi.StandbyPrepare},
		agentapi.StandbyOrder{Action: agentapi.StandbyExit})
	h.agent.Config.Cloud = cloud.GCP
	_, _ = h.agent.Run(context.Background())
	if p.persisted != 0 || !s.reports[1].Prepared {
		t.Fatalf("persisted %d, reports %+v", p.persisted, s.reports)
	}
}

func TestStandbyShutsDownWhenRefused(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusGone, http.StatusNotFound} {
		h, s, _ := standbyHarness(t, "env", agentapi.StandbyOrder{})
		s.status = status
		if _, err := h.agent.Run(context.Background()); err == nil {
			t.Fatal("refused standby must fail")
		}
		if h.shutdown.n.Load() != 1 || len(s.reports) != 1 {
			t.Fatalf("status %d: shutdowns %d, polls %d", status, h.shutdown.n.Load(), len(s.reports))
		}
	}
}

func TestStandbyGivesUpAfterLongOutage(t *testing.T) {
	h, s, _ := standbyHarness(t, "env", agentapi.StandbyOrder{})
	s.status = http.StatusServiceUnavailable
	clk := clock.NewFake(time.Now())
	h.agent.Clock = clk
	start := clk.Now()
	if _, err := h.agent.Run(context.Background()); err == nil {
		t.Fatal("want error")
	}
	if el := clk.Now().Sub(start); el < 10*time.Minute || el > standbyOutage || h.shutdown.n.Load() != 1 {
		t.Fatalf("gave up after %s, shutdowns %d", el, h.shutdown.n.Load())
	}
}

func TestStandbySigtermDuringStopLeavesUnitInPlace(t *testing.T) {
	h, s, p := standbyHarness(t, "env",
		agentapi.StandbyOrder{Action: agentapi.StandbyPrepare},
		agentapi.StandbyOrder{Action: agentapi.StandbyWait, PollSeconds: 60})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.onPoll = func(n int) {
		if n == 2 {
			time.AfterFunc(50*time.Millisecond, cancel)
		}
	}
	_, err := h.agent.Run(ctx)
	if !errors.Is(err, ErrTerminated) || h.shutdown.n.Load() != 0 || p.forgotten != 0 {
		t.Fatalf("err=%v shutdowns=%d forgotten=%d", err, h.shutdown.n.Load(), p.forgotten)
	}
}

func TestStandbyRejectsRunOrderWithoutJobToken(t *testing.T) {
	for _, tok := range []string{"", agentapi.PoolTokenPrefix + "x"} {
		h, _, _ := standbyHarness(t, "env", agentapi.StandbyOrder{Action: agentapi.StandbyRun, Token: tok})
		if _, err := h.agent.Run(context.Background()); err == nil || h.cp.bootCalls != 0 {
			t.Fatalf("token %q: err=%v bootstraps=%d", tok, err, h.cp.bootCalls)
		}
	}
}

func TestSystemdPersister(t *testing.T) {
	dir := t.TempDir()
	var cmds []string
	s := SystemdPersister{
		StateDir: filepath.Join(dir, "state"), UnitDir: dir, Binary: "/usr/local/bin/spotlane",
		Run: func(_ context.Context, name string, args ...string) error {
			cmds = append(cmds, name+" "+strings.Join(args, " "))
			return nil
		},
	}
	ctx := context.Background()
	if err := s.Forget(ctx); err != nil || len(cmds) != 0 {
		t.Fatalf("forget without unit: %v %v", err, cmds)
	}
	c := Config{URL: "https://cp.example.com/a%20b", Token: "pool_secret", Cloud: "aws", WorkDir: `/work "x"`, Shutdown: true}
	if err := s.Persist(ctx, c); err != nil {
		t.Fatal(err)
	}
	tok := filepath.Join(dir, "state", "token")
	fi, err := os.Stat(tok)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("token file %v %v", fi, err)
	}
	f, err := os.Open(filepath.Join(dir, standbyUnit))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(f)
	_ = f.Close()
	unit := string(b)
	for _, want := range []string{`"SPOTLANE_URL=https://cp.example.com/a%%20b"`, `"SPOTLANE_WORK_DIR=/work \"x\""`, `"SPOTLANE_SHUTDOWN=true"`, `"SPOTLANE_TOKEN_FILE=` + tok + `"`, "ExecStart=\"/usr/local/bin/spotlane\" agent\n", "WantedBy=multi-user.target"} {
		if !strings.Contains(unit, want) {
			t.Errorf("unit misses %s:\n%s", want, unit)
		}
	}
	if strings.Contains(unit, "pool_secret") || strings.Contains(unit, "SPOTLANE_RUN_AS") {
		t.Errorf("unexpected content:\n%s", unit)
	}
	if err := s.Forget(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(tok); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("token left behind")
	}
	if got := strings.Join(cmds, ";"); got != "systemctl enable spotlane-standby.service;sync ;systemctl disable spotlane-standby.service" {
		t.Fatalf("commands = %s", got)
	}
	if err := s.Persist(ctx, Config{URL: "https://x\nExecStart=/bin/evil", Token: "t"}); err == nil {
		t.Fatal("line break accepted")
	}
}

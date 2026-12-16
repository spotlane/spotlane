package agent

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/spotlane/spotlane/pkg/agent/ghcache"
	"github.com/spotlane/spotlane/pkg/agent/nodeshim"
	"github.com/spotlane/spotlane/pkg/agent/retry"
	"github.com/spotlane/spotlane/pkg/agentapi"
	"github.com/spotlane/spotlane/pkg/ci"
)

func cacheAgent(t *testing.T) (*Agent, string, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "work")
	for _, f := range []string{"run.sh", "bin/Runner.Listener", "externals/node24/bin/node"} {
		p := filepath.Join(root, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("real"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	a := &Agent{
		Config: Config{URL: "https://cp.example.com", Token: "tok", WorkDir: root},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Cache: CacheOptions{
			Addr:  func() (netip.Addr, error) { return netip.MustParseAddr("127.0.0.1"), nil },
			Check: func(string, string) error { return nil },
		},
	}
	a.defaults()
	a.client = &Client{BaseURL: a.Config.URL, Token: "tok", HTTP: http.DefaultClient}
	return a, root, filepath.Join(root, "run.sh")
}

func TestCacheStartsAndStops(t *testing.T) {
	a, root, cmd := cacheAgent(t)
	b := &agentapi.Bootstrap{CI: ci.GitHub, Cache: &agentapi.Cache{}}
	a.startCache(t.Context(), b, cmd)
	if b.Info != nil || a.cacheServer == nil {
		t.Fatalf("cache not started: %+v", b.Info)
	}
	if _, err := os.Stat(filepath.Join(root, "externals", "node24", "bin", nodeshim.RealName)); err != nil {
		t.Fatal(err)
	}
	url := a.cacheServer.URL()
	a.stopCache(t.Context())
	if resp, err := http.Get(url); err == nil {
		_ = resp.Body.Close()
		t.Fatal("listener still open")
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(root), ".spotlane-cache-*")); len(left) != 0 {
		t.Fatalf("spool left: %v", left)
	}
}

func TestCacheProblemsBecomeWarnings(t *testing.T) {
	for name, mut := range map[string]func(*Agent, *agentapi.Bootstrap, *string){
		"not github": func(_ *Agent, b *agentapi.Bootstrap, _ *string) { b.CI = ci.GitLab },
		"no runner":  func(_ *Agent, _ *agentapi.Bootstrap, c *string) { *c = "/nowhere/run.sh" },
		"no address": func(a *Agent, _ *agentapi.Bootstrap, _ *string) {
			a.Cache.Addr = func() (netip.Addr, error) { return netip.Addr{}, errors.New("no address") }
		},
		"unsupported": func(a *Agent, _ *agentapi.Bootstrap, _ *string) {
			a.Cache.Check = func(string, string) error { return nodeshim.ErrUnsupported }
		},
	} {
		t.Run(name, func(t *testing.T) {
			a, root, cmd := cacheAgent(t)
			b := &agentapi.Bootstrap{CI: ci.GitHub, Cache: &agentapi.Cache{}}
			mut(a, b, &cmd)
			a.startCache(t.Context(), b, cmd)
			if a.cacheServer != nil || b.Info == nil || len(b.Info.Warnings) != 1 || !strings.Contains(b.Info.Warnings[0], "GitHub's cache service is used") {
				t.Fatalf("warnings %+v", b.Info)
			}
			got, _ := os.ReadFile(filepath.Join(root, "externals", "node24", "bin", "node"))
			if string(got) != "real" {
				t.Fatal("node must stay untouched")
			}
			groups := BuildSetupInfo(SetupInput{Job: *b.Info})
			if len(groups) != 1 || !strings.Contains(groups[0].Detail, "Warning: extras=s3-cache is off") {
				t.Fatalf("setup info %+v", groups)
			}
		})
	}
}

func TestCacheNotRequested(t *testing.T) {
	a, _, cmd := cacheAgent(t)
	b := &agentapi.Bootstrap{CI: ci.GitHub}
	a.startCache(t.Context(), b, cmd)
	if a.cacheServer != nil || b.Info != nil {
		t.Fatal("cache started without being requested")
	}
	a.stopCache(t.Context())
}

func TestRealStaticCheckOnThisHost(t *testing.T) {
	if runtime.GOOS == "linux" {
		t.Skip("covered by the Linux runner images")
	}
	a, _, cmd := cacheAgent(t)
	a.Cache.Check = nil
	b := &agentapi.Bootstrap{CI: ci.GitHub, Cache: &agentapi.Cache{}}
	a.startCache(t.Context(), b, cmd)
	if b.Info == nil || !strings.Contains(b.Info.Warnings[0], "Linux") {
		t.Fatalf("%+v", b.Info)
	}
}

func TestCacheClientErrors(t *testing.T) {
	status, code := 0, ""
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("Authorization") != "Bearer tok" {
			t.Error("missing token")
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, `{"code":"`+code+`","message":"m"}`)
	}))
	defer srv.Close()
	c := cacheClient{client: &Client{BaseURL: srv.URL, Token: "tok", HTTP: srv.Client()}, policy: retry.Policy{Initial: 1, Max: 1, MaxAttempts: 3}}
	for _, tc := range []struct {
		status int
		code   string
		want   error
		calls  int
	}{
		{409, agentapi.CodeCacheExists, ghcache.ErrExists, 1},
		{409, agentapi.CodeCacheStale, ghcache.ErrStale, 1},
		{403, agentapi.CodeCacheDenied, ghcache.ErrRefuse, 1},
		{413, agentapi.CodeCacheTooLarge, ghcache.ErrRefuse, 1},
		{404, "", ErrControlPlane, 1},
		{503, "service_unavailable", ErrControlPlane, 3},
	} {
		status, code, calls = tc.status, tc.code, 0
		_, err := c.CacheReserve(context.Background(), agentapi.CacheReserve{Key: "k", Version: "v"})
		if !errors.Is(err, tc.want) || calls != tc.calls {
			t.Errorf("%d %s: %v after %d calls", tc.status, tc.code, err, calls)
		}
	}
}

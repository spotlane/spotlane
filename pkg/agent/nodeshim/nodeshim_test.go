//go:build unix

package nodeshim

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spotlane/spotlane/pkg/agent/ghcache"
)

func TestMain(m *testing.M) {
	if next, ok := Invoked(os.Args[0]); ok {
		os.Exit(Main(next, os.Args, os.Environ()))
	}
	os.Exit(m.Run())
}

const upstream = "https://results-receiver.actions.githubusercontent.com"

func runnerDir(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, v := range []string{"node20", "node24", "node24_alpine"} {
		dir := filepath.Join(root, "externals", v, "bin")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		script := "#!/bin/sh\necho \"" + v + " $1|$2\"\nenv\nexit 3\n"
		if err := os.WriteFile(filepath.Join(dir, "node"), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func probeServer(t *testing.T, status int, seen *http.Header) string {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != ghcache.PathProbe {
			t.Errorf("path %s", r.URL.Path)
		}
		if seen != nil {
			*seen = r.Header
		}
		w.WriteHeader(status)
	}))
	t.Cleanup(s.Close)
	return s.URL + "/"
}

func installer(t *testing.T) Installer {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return Installer{Binary: self, Check: func(string, string) error { return nil }}
}

func TestShimRunsRealNodeWithRedirect(t *testing.T) {
	root := runnerDir(t)
	var seen http.Header
	local := probeServer(t, http.StatusNoContent, &seen)
	in := installer(t)
	for range 2 {
		if n, err := in.Install(root, Redirect{URL: local, Secret: "s3cret"}); err != nil || n != 3 {
			t.Fatalf("install: %d %v", n, err)
		}
	}
	for _, v := range []string{"node20", "node24", "node24_alpine"} {
		cmd := exec.Command(filepath.Join(root, "externals", v, "bin", "node"), "a b", "c")
		cmd.Env = []string{"INPUT_FETCH-DEPTH=0", "ACTIONS_RESULTS_URL=" + upstream + "/", "ACTIONS_RUNTIME_TOKEN=tok", "PATH=/usr/bin:/bin"}
		out, err := cmd.Output()
		var ee *exec.ExitError
		if !errors.As(err, &ee) || ee.ExitCode() != 3 {
			t.Fatalf("exit code must pass through: %v", err)
		}
		if !strings.HasPrefix(string(out), v+" a b|c\n") || !strings.Contains(string(out), "ACTIONS_RESULTS_URL="+local+"\n") {
			t.Fatalf("%s output:\n%s", v, out)
		}
	}
	if seen.Get(ghcache.HeaderSecret) != "s3cret" || seen.Get(ghcache.HeaderUpstream) != upstream || seen.Get(ghcache.HeaderToken) != ghcache.TokenHash("tok") {
		t.Fatalf("probe headers %v", seen)
	}
}

func TestRewriteKeepsGitHubWhenAnythingIsOff(t *testing.T) {
	dir := t.TempDir()
	write := func(name, url string) string {
		p := filepath.Join(dir, name)
		b, _ := json.Marshal(Redirect{URL: url, Secret: "s"})
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	good := write("good", probeServer(t, http.StatusNoContent, nil))
	refused := write("refused", probeServer(t, http.StatusConflict, nil))
	dead := write("dead", "http://127.0.0.1:1/")
	slow := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer slow.Close()
	stuck := write("stuck", slow.URL)
	garbage := filepath.Join(dir, "garbage")
	_ = os.WriteFile(garbage, []byte("{"), 0o600)

	base := []string{"A=1", "ACTIONS_RESULTS_URL=" + upstream + "/", "ACTIONS_RUNTIME_TOKEN=tok", "INPUT_X-Y=2"}
	if got := Rewrite(good, base); slices.Equal(got, base) || len(got) != len(base) || got[0] != "A=1" || got[3] != "INPUT_X-Y=2" {
		t.Fatalf("redirect %v", got)
	}
	for name, c := range map[string]struct {
		config string
		env    []string
	}{
		"no results url": {good, []string{"ACTIONS_RUNTIME_TOKEN=tok"}},
		"no token":       {good, []string{"ACTIONS_RESULTS_URL=" + upstream}},
		"http proxy":     {good, append([]string{"http_proxy=http://p:1"}, base...)},
		"bad url":        {good, []string{"ACTIONS_RESULTS_URL=:", "ACTIONS_RUNTIME_TOKEN=tok"}},
		"declined":       {refused, base},
		"dead server":    {dead, base},
		"stuck server":   {stuck, base},
		"no config":      {filepath.Join(dir, "missing"), base},
		"garbage config": {garbage, base},
	} {
		start := time.Now()
		if got := Rewrite(c.config, c.env); !slices.Equal(got, c.env) {
			t.Errorf("%s: %v", name, got)
		}
		if d := time.Since(start); d > 3*ProbeTimeout {
			t.Errorf("%s: took %s", name, d)
		}
	}
}

func TestInstallFailureLeavesNodeAlone(t *testing.T) {
	root := runnerDir(t)
	in := installer(t)
	in.Check = func(string, string) error { return ErrUnsupported }
	n, err := in.Install(root, Redirect{URL: "http://127.0.0.1:1/"})
	if n != 0 || !errors.Is(err, ErrUnsupported) {
		t.Fatalf("%d %v", n, err)
	}
	out, _ := exec.Command(filepath.Join(root, "externals", "node20", "bin", "node"), "x").Output()
	if !strings.HasPrefix(string(out), "node20 x|") {
		t.Fatalf("node changed: %s", out)
	}
	if _, err := os.Stat(filepath.Join(root, "externals", "node20", "bin", RealName)); !os.IsNotExist(err) {
		t.Fatal("leftover real node")
	}
	if n, err := in.Install(t.TempDir(), Redirect{}); n != 0 || !errors.Is(err, ErrUnsupported) {
		t.Fatalf("no runner: %d %v", n, err)
	}
}

func TestReinstallAfterRunnerExtraction(t *testing.T) {
	root := runnerDir(t)
	in := installer(t)
	if _, err := in.Install(root, Redirect{URL: "http://127.0.0.1:1/"}); err != nil {
		t.Fatal(err)
	}
	node := filepath.Join(root, "externals", "node20", "bin", "node")
	_ = os.Remove(node)
	if err := os.WriteFile(node, []byte("#!/bin/sh\necho fresh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := in.Install(root, Redirect{URL: "http://127.0.0.1:1/"}); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node).Output()
	if err != nil || string(out) != "fresh\n" {
		t.Fatalf("%v %s", err, out)
	}
}

func TestInvokedOnlyForInstalledShim(t *testing.T) {
	if _, ok := Invoked("/usr/local/bin/spotlane"); ok {
		t.Fatal("agent mistaken for the shim")
	}
	if _, ok := Invoked("/usr/bin/node"); ok {
		t.Fatal("no real node beside it")
	}
}

func TestCheckStaticRejectsNonELF(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x")
	_ = os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755)
	if err := CheckStatic(p, p); !errors.Is(err, ErrUnsupported) {
		t.Fatal(err)
	}
}

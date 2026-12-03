package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spotlane/spotlane/pkg/agent/retry"
)

func slowServer(t *testing.T, body []byte, chunks int, pause time.Duration) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.WriteHeader(http.StatusOK)
		step := (len(body) + chunks - 1) / chunks
		for off := 0; off < len(body); off += step {
			w.Write(body[off:min(off+step, len(body))])
			w.(http.Flusher).Flush()
			select {
			case <-time.After(pause):
			case <-r.Context().Done():
				return
			}
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestDownloadOutlivesControlPlaneTimeout(t *testing.T) {
	body := makeTarGz(t, map[string]string{"runner/marker.txt": "ok"})
	sum := sha256.Sum256(body)
	srv := slowServer(t, body, 4, 150*time.Millisecond)
	dir := t.TempDir()
	a := &Agent{HTTP: &http.Client{Timeout: 200 * time.Millisecond}, Config: Config{WorkDir: dir}}
	a.defaults()
	a.Downloader.Retry.MaxAttempts = 1
	if err := a.Downloader.Fetch(context.Background(), srv.URL+"/runner.tar.gz", hex.EncodeToString(sum[:]), dir); err != nil {
		t.Fatalf("slow download failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "runner", "marker.txt")); err != nil {
		t.Fatal(err)
	}
}

func TestDownloadPerPhaseAndOverallTimeouts(t *testing.T) {
	body := makeTarGz(t, map[string]string{"marker.txt": "ok"})
	sum := hex.EncodeToString(func() []byte { s := sha256.Sum256(body); return s[:] }())
	stalled := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(5 * time.Second):
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(stalled.Close)
	once := retry.Policy{Initial: time.Millisecond, MaxAttempts: 1}
	d := &Downloader{HeaderTimeout: 100 * time.Millisecond, Retry: once}
	start := time.Now()
	if err := d.Fetch(context.Background(), stalled.URL+"/r.tgz", sum, t.TempDir()); err == nil {
		t.Fatal("stalled response headers accepted")
	}
	if el := time.Since(start); el > 2*time.Second {
		t.Fatalf("header timeout not applied: %s", el)
	}
	slow := slowServer(t, body, 10, time.Second)
	d = &Downloader{Timeout: 200 * time.Millisecond, Retry: once}
	start = time.Now()
	if err := d.Fetch(context.Background(), slow.URL+"/r.tgz", sum, t.TempDir()); err == nil {
		t.Fatal("download past its overall deadline accepted")
	}
	if el := time.Since(start); el > 2*time.Second {
		t.Fatalf("overall timeout not applied: %s", el)
	}
}

func countingServer(t *testing.T, body []byte) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv, &n
}

func TestRunnerCache(t *testing.T) {
	served := makeTarGz(t, map[string]string{"marker.txt": "downloaded"})
	cachedBody := makeTarGz(t, map[string]string{"marker.txt": "cached"})
	once := retry.Policy{Initial: time.Millisecond, MaxAttempts: 1}
	cases := []struct {
		name      string
		body      []byte
		cache     []byte
		wantFrom  string
		wantCalls int32
	}{
		{"hit", cachedBody, cachedBody, "cached", 0},
		{"corrupted", served, []byte("not the archive"), "downloaded", 1},
		{"miss", served, nil, "downloaded", 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sum := sha256.Sum256(c.body)
			cacheDir := t.TempDir()
			if c.cache != nil {
				if err := os.WriteFile(filepath.Join(cacheDir, hex.EncodeToString(sum[:])), c.cache, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			srv, calls := countingServer(t, served)
			dest := t.TempDir()
			d := &Downloader{CacheDir: cacheDir, Retry: once}
			if err := d.Fetch(context.Background(), srv.URL+"/runner.tar.gz", strings.ToUpper(hex.EncodeToString(sum[:])), dest); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(filepath.Join(dest, "marker.txt"))
			if err != nil || string(got) != c.wantFrom {
				t.Fatalf("marker = %q err=%v", got, err)
			}
			if n := calls.Load(); n != c.wantCalls {
				t.Fatalf("http requests = %d want %d", n, c.wantCalls)
			}
		})
	}
}

package cloud

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spotlane/spotlane/pkg/agent/clock"
	"github.com/spotlane/spotlane/pkg/agentapi"
)

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

type fakeAWS struct {
	t              *testing.T
	mu             sync.Mutex
	tokenSeq       int
	valid          map[string]bool
	puts           atomic.Int32
	instanceAction bool
	rebalance      bool
}

func newFakeAWS(t *testing.T) *fakeAWS { return &fakeAWS{t: t, valid: map[string]bool{}} }

func (f *fakeAWS) revokeAll() {
	f.mu.Lock()
	f.valid = map[string]bool{}
	f.mu.Unlock()
}

func (f *fakeAWS) set(action, rebalance bool) {
	f.mu.Lock()
	f.instanceAction, f.rebalance = action, rebalance
	f.mu.Unlock()
}

func (f *fakeAWS) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Forwarded-For") != "" {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.URL.Path == "/latest/api/token" {
		if r.Method != http.MethodPut {
			http.Error(w, "method", http.StatusMethodNotAllowed)
			return
		}
		if r.Header.Get("X-aws-ec2-metadata-token-ttl-seconds") != "21600" {
			http.Error(w, "ttl", http.StatusBadRequest)
			return
		}
		f.puts.Add(1)
		f.tokenSeq++
		tok := "token-" + string(rune('a'+f.tokenSeq))
		f.valid[tok] = true
		w.Write([]byte(tok))
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	if !f.valid[r.Header.Get("X-aws-ec2-metadata-token")] {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	switch r.URL.Path {
	case "/latest/dynamic/instance-identity/document":
		w.Write([]byte(fixture(f.t, "aws_identity_document.json")))
	case "/latest/dynamic/instance-identity/signature":
		w.Write([]byte(fixture(f.t, "aws_signature.txt")))
	case "/latest/meta-data/instance-life-cycle":
		w.Write([]byte("spot"))
	case "/latest/meta-data/spot/instance-action":
		if !f.instanceAction {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(fixture(f.t, "aws_instance_action.json")))
	case "/latest/meta-data/events/recommendations/rebalance":
		if !f.rebalance {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(fixture(f.t, "aws_rebalance.json")))
	default:
		http.NotFound(w, r)
	}
}

type fakeGCP struct {
	t         *testing.T
	mu        sync.Mutex
	preempted bool
	etag      int
	changed   chan struct{}
	waits     atomic.Int32
	lastQuery atomic.Value
}

func newFakeGCP(t *testing.T) *fakeGCP { return &fakeGCP{t: t, etag: 1, changed: make(chan struct{})} }

func (f *fakeGCP) preempt() {
	f.mu.Lock()
	f.preempted = true
	f.etag++
	close(f.changed)
	f.changed = make(chan struct{})
	f.mu.Unlock()
}

func (f *fakeGCP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Metadata-Flavor") != "Google" {
		http.Error(w, "missing Metadata-Flavor", http.StatusForbidden)
		return
	}
	w.Header().Set("Metadata-Flavor", "Google")
	switch r.URL.Path {
	case "/computeMetadata/v1/instance/id":
		w.Write([]byte("4520031799277581759"))
	case "/computeMetadata/v1/instance/zone":
		w.Write([]byte("projects/123456/zones/us-central1-a"))
	case "/computeMetadata/v1/instance/machine-type":
		w.Write([]byte("projects/123456/machineTypes/t2a-standard-4"))
	case "/computeMetadata/v1/instance/scheduling/provisioning-model":
		w.Write([]byte("STANDARD"))
	case "/computeMetadata/v1/instance/service-accounts/default/identity":
		f.lastQuery.Store(r.URL.Query())
		if r.URL.Query().Get("audience") == "" {
			http.Error(w, "audience required", http.StatusBadRequest)
			return
		}
		w.Write([]byte(fixture(f.t, "gcp_identity_token.txt")))
	case "/computeMetadata/v1/instance/preempted":
		q := r.URL.Query()
		f.mu.Lock()
		cur, ch := f.etag, f.changed
		f.mu.Unlock()
		if q.Get("wait_for_change") == "true" && q.Get("last_etag") == etagString(cur) {
			f.waits.Add(1)
			select {
			case <-ch:
			case <-r.Context().Done():
				return
			}
		}
		f.mu.Lock()
		w.Header().Set("ETag", etagString(f.etag))
		v := "FALSE"
		if f.preempted {
			v = "TRUE"
		}
		f.mu.Unlock()
		w.Write([]byte(v))
	default:
		http.NotFound(w, r)
	}
}

func etagString(n int) string { return "etag" + strings.Repeat("0", n) }

type fakeAzure struct {
	t      *testing.T
	mu     sync.Mutex
	events string
	posts  atomic.Int32
}

func (f *fakeAzure) setEvents(name string) {
	f.mu.Lock()
	f.events = name
	f.mu.Unlock()
}

func (f *fakeAzure) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Metadata") != "true" {
		http.Error(w, `{"error":"Bad request. Required metadata header not specified"}`, http.StatusBadRequest)
		return
	}
	if r.URL.Query().Get("api-version") == "" {
		http.Error(w, `{"error":"Bad request. api-version is invalid or was not specified in the request."}`, http.StatusBadRequest)
		return
	}
	switch r.URL.Path {
	case "/metadata/instance/compute/name":
		if r.URL.Query().Get("format") != "text" {
			http.Error(w, "format", http.StatusBadRequest)
			return
		}
		w.Write([]byte("octocat-runner-1"))
	case "/metadata/instance/compute":
		w.Write([]byte(fixture(f.t, "azure_compute.json")))
	case "/metadata/attested/document":
		w.Write([]byte(fixture(f.t, "azure_attested.json")))
	case "/metadata/scheduledevents":
		if r.URL.Query().Get("api-version") != "2020-07-01" {
			http.Error(w, "api-version", http.StatusBadRequest)
			return
		}
		if r.Method == http.MethodPost {
			f.posts.Add(1)
		}
		f.mu.Lock()
		name := f.events
		f.mu.Unlock()
		if name == "" {
			name = "azure_scheduled_events_empty.json"
		}
		w.Write([]byte(fixture(f.t, name)))
	default:
		http.NotFound(w, r)
	}
}

func notFoundServer(t *testing.T) *httptest.Server {
	s := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(s.Close)
	return s
}

func serve(t *testing.T, h http.Handler) *httptest.Server {
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return s
}

func TestDetectOrder(t *testing.T) {
	aws := serve(t, newFakeAWS(t)).URL
	gcp := serve(t, newFakeGCP(t)).URL
	az := serve(t, &fakeAzure{t: t}).URL
	none := notFoundServer(t).URL
	cases := []struct {
		name string
		ep   Endpoints
		want string
	}{
		{"all respond, aws first", Endpoints{AWS: aws, GCP: gcp, Azure: az}, AWS},
		{"gcp before azure", Endpoints{AWS: none, GCP: gcp, Azure: az}, GCP},
		{"azure", Endpoints{AWS: none, GCP: none, Azure: az}, Azure},
		{"aws imds served on gcp host is ignored", Endpoints{AWS: gcp, GCP: gcp, Azure: none}, GCP},
		{"azure host rejects aws and gcp probes", Endpoints{AWS: az, GCP: az, Azure: az}, Azure},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, err := Detect(context.Background(), Options{Endpoints: tc.ep, DetectTimeout: time.Second})
			if err != nil {
				t.Fatal(err)
			}
			if p.Name() != tc.want {
				t.Fatalf("got %s want %s", p.Name(), tc.want)
			}
		})
	}
	_, err := Detect(context.Background(), Options{Endpoints: Endpoints{AWS: none, GCP: none, Azure: none}})
	if !errors.Is(err, ErrNotDetected) {
		t.Fatalf("got %v", err)
	}
}

func TestAWSIMDSv2TokenFlow(t *testing.T) {
	f := newFakeAWS(t)
	p := newAWS(Options{Endpoints: Endpoints{AWS: serve(t, f).URL}}.withDefaults())
	id, err := p.Identity(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if f.puts.Load() != 1 {
		t.Fatalf("token PUTs = %d, want 1 reused for both GETs", f.puts.Load())
	}
	if id.Cloud != AWS || !strings.Contains(id.Document, `"instanceId" : "i-1234567890abcdef0"`) || id.Signature != fixture(t, "aws_signature.txt") {
		t.Fatalf("identity = %+v", id)
	}
	f.revokeAll()
	if _, err := p.Identity(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	if f.puts.Load() != 2 {
		t.Fatalf("token PUTs = %d, want refresh after 401", f.puts.Load())
	}
	enc, err := agentapi.EncodeIdentity(id)
	if err != nil {
		t.Fatal(err)
	}
	back, err := agentapi.DecodeIdentity(enc)
	if err != nil || back != id {
		t.Fatalf("round trip %v %+v", err, back)
	}
}

func waitTickers(t *testing.T, c *clock.Fake, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for c.Tickers() < n {
		if time.Now().After(deadline) {
			t.Fatal("ticker never registered")
		}
		time.Sleep(time.Millisecond)
	}
}

func collect(t *testing.T, p Provider, c *clock.Fake, step time.Duration, trigger func()) []Notice {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var mu sync.Mutex
	var got []Notice
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.WatchInterruption(ctx, func(n Notice) {
			mu.Lock()
			got = append(got, n)
			mu.Unlock()
		})
	}()
	if step > 0 {
		waitTickers(t, c, 1)
	}
	trigger()
	for {
		select {
		case <-done:
			mu.Lock()
			defer mu.Unlock()
			return got
		case <-ctx.Done():
			t.Fatal("watcher did not return")
		default:
		}
		if step > 0 {
			c.Advance(step)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestAWSSpotInterruption(t *testing.T) {
	f := newFakeAWS(t)
	c := clock.NewFake(time.Unix(0, 0))
	p := newAWS(Options{Endpoints: Endpoints{AWS: serve(t, f).URL}, Clock: c}.withDefaults())
	got := collect(t, p, c, 5*time.Second, func() { f.set(true, true) })
	if len(got) != 1 || got[0].Kind != "spot-terminate" {
		t.Fatalf("notices = %+v", got)
	}
}

func TestAWSRebalanceIsNotInterruption(t *testing.T) {
	f := newFakeAWS(t)
	f.set(false, true)
	c := clock.NewFake(time.Unix(0, 0))
	p := newAWS(Options{Endpoints: Endpoints{AWS: serve(t, f).URL}, Clock: c}.withDefaults())
	ctx, cancel := context.WithCancel(context.Background())
	var n atomic.Int32
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.WatchInterruption(ctx, func(Notice) { n.Add(1) })
	}()
	waitTickers(t, c, 1)
	for range 3 {
		c.Advance(5 * time.Second)
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
	if n.Load() != 0 {
		t.Fatal("rebalance recommendation must not raise an interruption")
	}
}

func TestGCPIdentityAndPreemption(t *testing.T) {
	f := newFakeGCP(t)
	c := clock.NewFake(time.Unix(0, 0))
	p := newGCP(Options{Endpoints: Endpoints{GCP: serve(t, f).URL}, Clock: c}.withDefaults())
	id, err := p.Identity(context.Background(), "https://cp.example.com")
	if err != nil {
		t.Fatal(err)
	}
	q := f.lastQuery.Load().(interface{ Get(string) string })
	if q.Get("audience") != "https://cp.example.com" || q.Get("format") != "full" {
		t.Fatalf("identity query = %v", q)
	}
	if id.Token != fixture(t, "gcp_identity_token.txt") {
		t.Fatalf("token = %q", id.Token)
	}
	got := collect(t, p, c, 0, func() {
		deadline := time.Now().Add(5 * time.Second)
		for f.waits.Load() == 0 {
			if time.Now().After(deadline) {
				t.Error("watcher never used wait_for_change")
				return
			}
			time.Sleep(time.Millisecond)
		}
		f.preempt()
	})
	if len(got) != 1 || got[0].Kind != "preempted" {
		t.Fatalf("notices = %+v", got)
	}
}

func TestAzureIdentityAndPreempt(t *testing.T) {
	f := &fakeAzure{t: t}
	c := clock.NewFake(time.Unix(0, 0))
	p := newAzure(Options{Endpoints: Endpoints{Azure: serve(t, f).URL}, Clock: c}.withDefaults())
	id, err := p.Identity(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if id.Cloud != Azure || !strings.HasPrefix(id.Signature, "MIIEEgYJ") {
		t.Fatalf("identity = %+v", id)
	}
	f.setEvents("azure_scheduled_events_freeze.json")
	got := collect(t, p, c, time.Second, func() {
		time.Sleep(10 * time.Millisecond)
		f.setEvents("azure_scheduled_events_preempt.json")
	})
	if len(got) != 1 || got[0].Kind != "preempt" || !strings.Contains(got[0].Detail, "f020ba2e") {
		t.Fatalf("notices = %+v", got)
	}
	if f.posts.Load() != 0 {
		t.Fatal("preempt must not be acknowledged")
	}
}

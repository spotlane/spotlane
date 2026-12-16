package ghcache

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spotlane/spotlane/pkg/agentapi"
)

const runtimeToken = "runtime-token"

type bucket struct {
	t        *testing.T
	mu       sync.Mutex
	srv      *httptest.Server
	partSize int64
	entries  map[string][]byte
	pending  map[string][][]byte
	gen      int
	failPut  int
	failGet  int
	revoked  string
	reserve  error
	lookup   error
	commit   error
	aborted  int
	lookups  int
}

func newBucket(t *testing.T) *bucket {
	b := &bucket{t: t, partSize: 1 << 20, entries: map[string][]byte{}, pending: map[string][][]byte{}}
	b.srv = httptest.NewServer(b)
	t.Cleanup(b.srv.Close)
	return b
}

func (b *bucket) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "" {
		b.t.Error("credentials sent to the bucket")
	}
	q := r.URL.Query()
	b.mu.Lock()
	if b.revoked != "" && q.Get("sig") == b.revoked {
		b.mu.Unlock()
		w.WriteHeader(http.StatusForbidden)
		return
	}
	b.mu.Unlock()
	switch r.Method {
	case http.MethodPut:
		data, err := io.ReadAll(r.Body)
		if err != nil {
			return
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.failPut != 0 {
			b.failPut--
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		i, _ := strconv.Atoi(q.Get("part"))
		b.pending[q.Get("key")][i] = data
		w.Header().Set("ETag", strconv.Itoa(i))
	case http.MethodGet:
		b.mu.Lock()
		data, ok := b.entries[q.Get("key")]
		fail := b.failGet != 0
		if fail {
			b.failGet--
		}
		b.mu.Unlock()
		if fail {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("ETag", fmt.Sprintf(`"%d"`, len(data)))
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
	}
}

func (b *bucket) sig() string { return strconv.Itoa(b.gen) }

func (b *bucket) CacheReserve(_ context.Context, in agentapi.CacheReserve) (*agentapi.CacheReservation, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.reserve != nil {
		return nil, b.reserve
	}
	if _, ok := b.entries[in.Version+"/"+in.Key]; ok {
		return nil, ErrExists
	}
	return &agentapi.CacheReservation{ID: "r1", MaxBytes: 64 << 20}, nil
}

func (b *bucket) CacheUpload(_ context.Context, in agentapi.CacheUpload) (*agentapi.CacheUploadPlan, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.gen++
	key := in.Version + "/" + in.Key
	plan := &agentapi.CacheUploadPlan{}
	for off := int64(0); off < in.Size; off += b.partSize {
		plan.Parts = append(plan.Parts, agentapi.CachePart{
			Method: "PUT", Offset: off, Size: min(b.partSize, in.Size-off),
			URL: fmt.Sprintf("%s/?key=%s&part=%d&sig=%s", b.srv.URL, key, len(plan.Parts), b.sig()),
		})
	}
	if len(b.pending[key]) != len(plan.Parts) {
		b.pending[key] = make([][]byte, len(plan.Parts))
	}
	return plan, nil
}

func (b *bucket) CacheCommit(_ context.Context, in agentapi.CacheCommit) (*agentapi.CacheCommitted, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.commit != nil {
		return nil, b.commit
	}
	key := in.Version + "/" + in.Key
	if _, ok := b.entries[key]; ok {
		return nil, ErrExists
	}
	for i, e := range in.ETags {
		if e != strconv.Itoa(i) {
			b.t.Errorf("etag %d is %q", i, e)
		}
	}
	if len(in.ETags) != len(b.pending[key]) {
		b.t.Errorf("%d etags for %d parts", len(in.ETags), len(b.pending[key]))
	}
	b.entries[key] = bytes.Join(b.pending[key], nil)
	return &agentapi.CacheCommitted{EntryID: "77"}, nil
}

func (b *bucket) CacheAbort(context.Context, agentapi.CacheCommit) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.aborted++
	return nil
}

func (b *bucket) CacheLookup(_ context.Context, in agentapi.CacheLookup) (*agentapi.CacheEntry, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.lookups++
	if b.lookup != nil {
		return nil, b.lookup
	}
	b.gen++
	for _, k := range append([]string{in.Key}, in.RestoreKeys...) {
		for full, data := range b.entries {
			if strings.HasPrefix(full, in.Version+"/"+k) {
				_, key, _ := strings.Cut(full, "/")
				return &agentapi.CacheEntry{Found: true, Key: key, EntryID: "77", Size: int64(len(data)), URL: fmt.Sprintf("%s/?key=%s&sig=%s", b.srv.URL, full, b.sig())}, nil
			}
		}
	}
	return &agentapi.CacheEntry{}, nil
}

type github struct {
	t       *testing.T
	srv     *httptest.Server
	mu      sync.Mutex
	entries map[string][]byte
	blocks  map[string]map[string][]byte
	calls   []string
	down    bool
}

func newGitHub(t *testing.T) *github {
	g := &github{t: t, entries: map[string][]byte{}, blocks: map[string]map[string][]byte{}}
	g.srv = httptest.NewServer(g)
	t.Cleanup(g.srv.Close)
	return g
}

func (g *github) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	if g.down {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if id, ok := strings.CutPrefix(r.URL.Path, "/blob/"); ok {
		if r.URL.Query().Get("sas") != "x/+=" {
			g.t.Errorf("signature changed: %q", r.URL.RawQuery)
		}
		switch r.URL.Query().Get("comp") {
		case "block":
			if g.blocks[id] == nil {
				g.blocks[id] = map[string][]byte{}
			}
			g.blocks[id][r.URL.Query().Get("blockid")] = body
		case "blocklist":
			var l blockList
			if err := xml.Unmarshal(body, &l); err != nil {
				g.t.Error(err)
			}
			var all []byte
			for _, ref := range l.Refs {
				all = append(all, g.blocks[id][ref.ID]...)
			}
			g.entries[id] = all
		}
		w.WriteHeader(http.StatusCreated)
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+runtimeToken {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	method, isCache := strings.CutPrefix(r.URL.Path, servicePath)
	g.calls = append(g.calls, r.Method+" "+r.URL.Path)
	if !isCache {
		w.Header().Set("X-Echo-Type", r.Header.Get("Content-Type"))
		w.WriteHeader(http.StatusTeapot)
		_, _ = fmt.Fprintf(w, "%s?%s:%s", r.URL.Path, r.URL.RawQuery, body)
		return
	}
	var in struct {
		Key       string
		SizeBytes string `json:"size_bytes"`
	}
	_ = json.Unmarshal(body, &in)
	switch method {
	case "CreateCacheEntry":
		writeJSON(w, 200, createResponse{OK: true, UploadURL: g.srv.URL + "/blob/" + in.Key + "?sas=x%2F%2B%3D"})
	case "FinalizeCacheEntryUpload":
		writeJSON(w, 200, finalizeResponse{OK: strconv.Itoa(len(g.entries[in.Key])) == in.SizeBytes, EntryID: "900"})
	case "GetCacheEntryDownloadURL":
		_, ok := g.entries[in.Key]
		writeJSON(w, 200, lookupResponse{OK: ok, DownloadURL: g.srv.URL + "/get/" + in.Key, MatchedKey: in.Key})
	}
}

type env struct {
	t  *testing.T
	b  *bucket
	gh *github
	s  *Server
}

func newEnv(t *testing.T) *env {
	e := &env{t: t, b: newBucket(t), gh: newGitHub(t)}
	s, err := Start(t.Context(), Options{
		Backend: e.b, Addr: netip.MustParseAddr("127.0.0.1"), SpoolParent: t.TempDir(), RetryDelay: time.Microsecond,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), AllowUpstream: func(o string) bool { return o == e.gh.srv.URL },
	})
	if err != nil {
		t.Fatal(err)
	}
	e.s = s
	t.Cleanup(func() { s.Close(context.Background()) })
	if code := e.probe(s.Secret(), e.gh.srv.URL, runtimeToken); code != http.StatusNoContent {
		t.Fatalf("probe: %d", code)
	}
	return e
}

func (e *env) probe(secret, upstream, token string) int {
	req, _ := http.NewRequest(http.MethodPost, strings.TrimRight(e.s.URL(), "/")+PathProbe, nil)
	req.Header.Set(HeaderSecret, secret)
	req.Header.Set(HeaderUpstream, upstream)
	req.Header.Set(HeaderToken, TokenHash(token))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	drain(resp.Body)
	return resp.StatusCode
}

func (e *env) rpc(method string, in, out any) int {
	e.t.Helper()
	body, _ := json.Marshal(in)
	req, _ := http.NewRequest(http.MethodPost, strings.TrimRight(e.s.URL(), "/")+servicePath+method, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+runtimeToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer drain(resp.Body)
	raw, _ := io.ReadAll(resp.Body)
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			e.t.Fatalf("%s: %v %q", method, err, raw)
		}
	}
	return resp.StatusCode
}

func (e *env) put(url string, hdr map[string]string, body []byte) *http.Response {
	e.t.Helper()
	req, _ := http.NewRequest(http.MethodPut, url, bytes.NewReader(body))
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	drain(resp.Body)
	return resp
}

func (e *env) get(url string, hdr map[string]string) (*http.Response, []byte, error) {
	e.t.Helper()
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	return resp, data, err
}

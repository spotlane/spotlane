package ghcache

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func random(n int) []byte {
	r := rand.NewChaCha8([32]byte{1})
	b := make([]byte, n)
	_, _ = r.Read(b)
	return b
}

func (e *env) blocks(url string, data []byte, size int) int {
	e.t.Helper()
	var ids []string
	var wg sync.WaitGroup
	for i := 0; i*size < len(data); i++ {
		id := base64.StdEncoding.EncodeToString(fmt.Appendf(nil, "%048d", i))
		ids = append(ids, id)
		part := data[i*size : min(len(data), (i+1)*size)]
		wg.Go(func() {
			resp := e.put(url+"?comp=block&blockid="+strings.NewReplacer("+", "%2B", "/", "%2F", "=", "%3D").Replace(id), nil, part)
			if resp.StatusCode != http.StatusCreated || resp.Header.Get("x-ms-request-id") == "" {
				e.t.Errorf("block %s: %d", id, resp.StatusCode)
			}
		})
	}
	wg.Wait()
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="utf-8"?><BlockList>`)
	for _, id := range ids {
		b.WriteString("<Latest>" + id + "</Latest>")
	}
	b.WriteString("</BlockList>")
	return e.put(url+"?comp=blocklist", nil, []byte(b.String())).StatusCode
}

func (e *env) save(key string, data []byte, block int) (int, finalizeResponse) {
	e.t.Helper()
	var c createResponse
	if code := e.rpc("CreateCacheEntry", createRequest{Key: key, Version: "v1"}, &c); code != 200 || !c.OK {
		e.t.Fatalf("create: %d %+v", code, c)
	}
	if code := e.blocks(c.UploadURL, data, block); code != http.StatusCreated {
		return code, finalizeResponse{}
	}
	var f finalizeResponse
	return e.rpc("FinalizeCacheEntryUpload", map[string]any{"key": key, "size_bytes": fmt.Sprint(len(data)), "version": "v1"}, &f), f
}

func TestSaveAndRestore(t *testing.T) {
	e := newEnv(t)
	data := random(20<<20 + 17)
	code, f := e.save("linux-deps", data, 3<<20)
	if code != 200 || !f.OK || f.EntryID != "77" {
		t.Fatalf("finalize: %d %+v", code, f)
	}
	if !bytes.Equal(e.b.entries["v1/linux-deps"], data) {
		t.Fatal("bucket content differs")
	}
	if code, again := e.rpc("FinalizeCacheEntryUpload", map[string]any{"key": "linux-deps", "size_bytes": len(data), "version": "v1"}, &f), f; code != 200 || !again.OK {
		t.Fatalf("repeated finalize: %d %+v", code, again)
	}
	var l lookupResponse
	e.rpc("GetCacheEntryDownloadURL", lookupRequest{Key: "linux-other", RestoreKeys: []string{"linux-"}, Version: "v1"}, &l)
	if !l.OK || l.MatchedKey != "linux-deps" {
		t.Fatalf("lookup %+v", l)
	}
	resp, got, err := e.get(l.DownloadURL, nil)
	if err != nil || resp.StatusCode != 200 || resp.ContentLength != int64(len(data)) || !bytes.Equal(got, data) {
		t.Fatalf("download: %v %v", resp, err)
	}
	for _, c := range []struct {
		name, value string
		want        []byte
	}{
		{"x-ms-range", "bytes=0-99", data[:100]},
		{"Range", "bytes=9000000-", data[9000000:]},
		{"x-ms-range", fmt.Sprintf("bytes=%d-%d", len(data)-5, len(data)+50), data[len(data)-5:]},
		{"Range", "bytes=-7", data[len(data)-7:]},
	} {
		resp, got, err := e.get(l.DownloadURL, map[string]string{c.name: c.value})
		if err != nil || resp.StatusCode != http.StatusPartialContent || !bytes.Equal(got, c.want) {
			t.Fatalf("%s %s: %v %v, %d bytes", c.name, c.value, resp, err, len(got))
		}
	}
	if resp, _, _ := e.get(l.DownloadURL, map[string]string{"Range": "bytes=99999999-"}); resp.StatusCode != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("range past end: %d", resp.StatusCode)
	}
	if len(e.gh.calls) != 0 {
		t.Fatalf("GitHub called: %v", e.gh.calls)
	}
	var errBody map[string]string
	if code := e.rpc("CreateCacheEntry", createRequest{Key: "linux-deps", Version: "v1"}, &errBody); code != http.StatusConflict || errBody["code"] != "already_exists" {
		t.Fatalf("second create: %d %v", code, errBody)
	}
}

func TestSingleShotUpload(t *testing.T) {
	e := newEnv(t)
	var c createResponse
	e.rpc("CreateCacheEntry", createRequest{Key: "k", Version: "v1"}, &c)
	resp := e.put(c.UploadURL, map[string]string{"x-ms-blob-type": "BlockBlob"}, []byte("small"))
	if resp.StatusCode != http.StatusCreated || resp.Header.Get("ETag") == "" {
		t.Fatalf("put blob: %v", resp)
	}
	if code, f := e.rpc("FinalizeCacheEntryUpload", map[string]any{"key": "k", "size_bytes": "5", "version": "v1"}, nil), 0; code != 200 || f != 0 {
		t.Fatal(code)
	}
	if string(e.b.entries["v1/k"]) != "small" {
		t.Fatal("content")
	}
}

func TestUploadSurvivesTransientErrorsAndExpiredURLs(t *testing.T) {
	e := newEnv(t)
	e.b.failPut = 3
	e.b.revoked = "1"
	data := random(5 << 20)
	if code, f := e.save("k", data, 1<<20); code != 200 || !f.OK {
		t.Fatal(code)
	}
	if !bytes.Equal(e.b.entries["v1/k"], data) || e.s.Stats().Fallbacks.Load() != 0 {
		t.Fatal("content or fallback")
	}
	var l lookupResponse
	e.rpc("GetCacheEntryDownloadURL", lookupRequest{Key: "k", Version: "v1"}, &l)
	e.b.mu.Lock()
	e.b.revoked, e.b.failGet = e.b.sig(), 2
	e.b.mu.Unlock()
	_, got, err := e.get(l.DownloadURL, nil)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("download after expiry: %v", err)
	}
}

func TestDownloadRefusesReplacedEntry(t *testing.T) {
	e := newEnv(t)
	e.save("k", random(1<<20), 1<<20)
	var l lookupResponse
	e.rpc("GetCacheEntryDownloadURL", lookupRequest{Key: "k", Version: "v1"}, &l)
	if _, _, err := e.get(l.DownloadURL, nil); err != nil {
		t.Fatal(err)
	}
	e.b.mu.Lock()
	e.b.entries["v1/k"] = random(2 << 20)
	e.b.mu.Unlock()
	if resp, _, err := e.get(l.DownloadURL, nil); err != nil || resp.StatusCode != http.StatusNotFound {
		t.Fatalf("replaced entry: %v %v", resp, err)
	}
}

func TestBucketFailureUploadsToGitHub(t *testing.T) {
	e := newEnv(t)
	e.b.failPut = -1
	data := random(34 << 20)
	code, f := e.save("k", data, 8<<20)
	if code != 200 || !f.OK || f.EntryID != "900" {
		t.Fatalf("finalize: %d %+v", code, f)
	}
	if !bytes.Equal(e.gh.entries["k"], data) || e.b.aborted == 0 {
		t.Fatal("entry must be at GitHub and the reservation released")
	}
	var l lookupResponse
	e.rpc("GetCacheEntryDownloadURL", lookupRequest{Key: "k", Version: "v1"}, &l)
	if !l.OK || !strings.HasPrefix(l.DownloadURL, e.gh.srv.URL) {
		t.Fatalf("a bucket miss must use GitHub's entry: %+v", l)
	}
}

func TestCommitFailureUploadsToGitHub(t *testing.T) {
	e := newEnv(t)
	e.b.commit = errors.New("boom")
	data := random(1 << 20)
	if code, f := e.save("k", data, 1<<20); code != 200 || f.EntryID != "900" || !bytes.Equal(e.gh.entries["k"], data) {
		t.Fatalf("%d %+v", code, f)
	}
}

func TestEverythingDownIsAClientErrorNotAHang(t *testing.T) {
	e := newEnv(t)
	e.b.failPut, e.gh.down = -1, true
	code, _ := e.save("k", random(1<<20), 1<<20)
	if code != http.StatusForbidden {
		t.Fatalf("status %d: 5xx would make the storage SDK retry for minutes", code)
	}
}

func TestControlPlaneFailureUsesGitHub(t *testing.T) {
	for name, err := range map[string]error{"unavailable": errors.New("503"), "denied": ErrRefuse} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.b.reserve, e.b.lookup = err, err
			var c createResponse
			e.rpc("CreateCacheEntry", createRequest{Key: "k", Version: "v1"}, &c)
			if !strings.HasPrefix(c.UploadURL, e.gh.srv.URL) {
				t.Fatalf("upload URL %q", c.UploadURL)
			}
			e.gh.mu.Lock()
			e.gh.entries["k"] = []byte("abc")
			e.gh.mu.Unlock()
			var f finalizeResponse
			e.rpc("FinalizeCacheEntryUpload", map[string]any{"key": "k", "size_bytes": "3", "version": "v1"}, &f)
			if f.EntryID != "900" {
				t.Fatalf("finalize %+v", f)
			}
			var l lookupResponse
			e.rpc("GetCacheEntryDownloadURL", lookupRequest{Key: "k", Version: "v1"}, &l)
			if !l.OK {
				t.Fatal("lookup must reach GitHub")
			}
		})
	}
}

func TestBreakerStopsCallingABrokenControlPlane(t *testing.T) {
	e := newEnv(t)
	e.b.lookup = errors.New("503")
	for range 10 {
		e.rpc("GetCacheEntryDownloadURL", lookupRequest{Key: "k", Version: "v1"}, nil)
	}
	if e.b.lookups != breakerFailures {
		t.Fatalf("%d control plane calls", e.b.lookups)
	}
	if len(e.gh.calls) != 10 {
		t.Fatalf("%d GitHub calls", len(e.gh.calls))
	}
}

func TestOtherServicesPassThrough(t *testing.T) {
	e := newEnv(t)
	base := strings.TrimRight(e.s.URL(), "/")
	for _, c := range []struct{ path, ct string }{
		{"/twirp/github.actions.results.api.v1.ArtifactService/CreateArtifact?x=1%2F2", "application/json"},
		{"/twirp/github.actions.results.api.v1.Other/Do", "application/protobuf"},
	} {
		req, _ := http.NewRequest(http.MethodPost, base+c.path, strings.NewReader("payload"))
		req.Header.Set("Authorization", "Bearer "+runtimeToken)
		req.Header.Set("Content-Type", c.ct)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var b bytes.Buffer
		_, _ = b.ReadFrom(resp.Body)
		path, query, _ := strings.Cut(c.path, "?")
		if resp.StatusCode != http.StatusTeapot || b.String() != path+"?"+query+":payload" || resp.Header.Get("X-Echo-Type") != c.ct {
			t.Fatalf("%s: %d %q", c.path, resp.StatusCode, b.String())
		}
	}
	req, _ := http.NewRequest(http.MethodPost, base+servicePath+"GetCacheEntryDownloadURL", strings.NewReader("\x0a\x01k"))
	req.Header.Set("Authorization", "Bearer "+runtimeToken)
	req.Header.Set("Content-Type", "application/protobuf")
	if _, err := http.DefaultClient.Do(req); err != nil {
		t.Fatal(err)
	}
	if e.b.lookups != 0 || !slices.Contains(e.gh.calls, "POST "+servicePath+"GetCacheEntryDownloadURL") {
		t.Fatal("protobuf requests must go to GitHub untouched")
	}
}

func TestListenerProtection(t *testing.T) {
	e := newEnv(t)
	if code := e.probe("wrong", e.gh.srv.URL, "other"); code != http.StatusForbidden {
		t.Fatalf("wrong secret: %d", code)
	}
	if code := e.probe(e.s.Secret(), "https://evil.example.com", "other"); code != http.StatusConflict {
		t.Fatalf("changed upstream: %d", code)
	}
	send := func(mut func(*http.Request)) int {
		req, _ := http.NewRequest(http.MethodPost, strings.TrimRight(e.s.URL(), "/")+servicePath+"CreateCacheEntry", strings.NewReader(`{"key":"poison","version":"v1"}`))
		req.Header.Set("Content-Type", "application/json")
		mut(req)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		drain(resp.Body)
		return resp.StatusCode
	}
	if code := send(func(r *http.Request) { r.Header.Set("Authorization", "Bearer guess") }); code != http.StatusUnauthorized {
		t.Fatalf("unknown token is GitHub's to judge: %d", code)
	}
	if code := send(func(r *http.Request) { r.Host = "rebind.example.com" }); code != http.StatusForbidden {
		t.Fatalf("foreign host header: %d", code)
	}
	if len(e.s.uploads) != 0 {
		t.Fatal("no upload may start without the runtime token")
	}
	resp, _, _ := e.get(e.s.blobURL("guess"), nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("guessed blob: %d", resp.StatusCode)
	}
	e.s.opts.AllowPeer = func(netip.Addr) bool { return false }
	if resp, _, _ := e.get(e.s.URL(), nil); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("foreign peer: %d", resp.StatusCode)
	}
}

func TestUploadLimits(t *testing.T) {
	e := newEnv(t)
	var c createResponse
	e.rpc("CreateCacheEntry", createRequest{Key: "k", Version: "v1"}, &c)
	if r := e.put(c.UploadURL, map[string]string{"x-ms-blob-type": "BlockBlob"}, make([]byte, 65<<20)); r.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized: %d", r.StatusCode)
	}
	if r := e.put(c.UploadURL+"?comp=blocklist", nil, []byte("<BlockList><Latest>bm9wZQ==</Latest></BlockList>")); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("unknown block: %d", r.StatusCode)
	}
	if r := e.put(c.UploadURL+"?comp=block&blockid=!!", nil, []byte("x")); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad block id: %d", r.StatusCode)
	}
	if r := e.put(c.UploadURL, map[string]string{"x-ms-blob-type": "BlockBlob"}, []byte("four")); r.StatusCode != http.StatusCreated {
		t.Fatal(r.StatusCode)
	}
	if code := e.rpc("FinalizeCacheEntryUpload", map[string]any{"key": "k", "size_bytes": "5", "version": "v1"}, nil); code != http.StatusBadRequest {
		t.Fatalf("size mismatch: %d", code)
	}
	if len(e.b.entries) != 0 || e.b.aborted == 0 {
		t.Fatal("mismatched entry must not be committed")
	}
}

func TestCloseReleasesAndCleans(t *testing.T) {
	e := newEnv(t)
	e.rpc("CreateCacheEntry", createRequest{Key: "k", Version: "v1"}, nil)
	e.s.Close(t.Context())
	if e.b.aborted != 1 {
		t.Fatal("open reservation not released")
	}
	if _, err := os.Stat(e.s.spool); !os.IsNotExist(err) {
		t.Fatalf("spool left behind: %v", err)
	}
}

func TestGitHubUpstream(t *testing.T) {
	for origin, want := range map[string]bool{
		"https://results-receiver.actions.githubusercontent.com":               true,
		"http://results-receiver.actions.githubusercontent.com":                false,
		"https://results-receiver.actions.githubusercontent.com:444":           false,
		"https://results-receiver.actions.githubusercontent.com.evil.test":     false,
		"https://x@evil.test/.actions.githubusercontent.com":                   false,
		"https://ghes.example.com":                                             false,
		"https://a.b.actions.githubusercontent.com":                            false,
		"https://results-receiver.actions.githubusercontent.com\n.example.com": false,
	} {
		if GitHubUpstream(origin) != want {
			t.Errorf("%q: want %v", origin, want)
		}
	}
}

func TestPeerFilter(t *testing.T) {
	nets := []netip.Prefix{netip.MustParsePrefix("10.0.0.5/32")}
	loads := 0
	f := peerFilter(func() []netip.Prefix { loads++; return nets })
	for a, want := range map[string]bool{"127.0.0.1": true, "::1": true, "10.0.0.5": true, "10.0.0.6": false, "172.17.0.2": false} {
		if f(netip.MustParseAddr(a)) != want {
			t.Errorf("%s: want %v", a, want)
		}
	}
	if loads != 1 {
		t.Fatalf("interfaces read %d times", loads)
	}
	nets = append(nets, netip.MustParsePrefix("172.17.0.0/16"))
	time.Sleep(peerRefresh + 10*time.Millisecond)
	if !f(netip.MustParseAddr("172.17.0.2")) {
		t.Fatal("a docker bridge created later must be accepted")
	}
}

func TestStartNeedsSpecificAddress(t *testing.T) {
	if _, err := Start(t.Context(), Options{Backend: newBucket(t), Addr: netip.IPv4Unspecified()}); err == nil {
		t.Fatal("binding every interface must be refused")
	}
}

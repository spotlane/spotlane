package ghcache

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	PathProbe      = "/_spotlane/cache/probe"
	HeaderSecret   = "X-Spotlane-Cache-Secret"
	HeaderUpstream = "X-Spotlane-Cache-Upstream"
	HeaderToken    = "X-Spotlane-Cache-Token-Sha256"

	servicePath = "/twirp/github.actions.results.api.v1.CacheService/"
	blobAccount = "spotlane"
	blobBox     = "cache"
	maxRPCBody  = 1 << 20
)

var githubUpstream = regexp.MustCompile(`^https://[a-z0-9-]+\.actions\.githubusercontent\.com$`)

func GitHubUpstream(origin string) bool { return githubUpstream.MatchString(origin) }

type Options struct {
	Backend       Backend
	Addr          netip.Addr
	SpoolParent   string
	Log           *slog.Logger
	HTTP          *http.Client
	AllowUpstream func(origin string) bool
	AllowPeer     func(netip.Addr) bool
	RetryDelay    time.Duration
	Now           func() time.Time
}

type Stats struct {
	Hits, Misses, Saved, Fallbacks atomic.Int64
	BytesRead, BytesWritten        atomic.Int64
}

type Server struct {
	opts   Options
	log    *slog.Logger
	http   *http.Client
	brk    *breaker
	secret string
	host   string
	spool  string
	srv    *http.Server
	ahead  chan struct{}
	stats  Stats

	mu        sync.Mutex
	upstream  *url.URL
	proxy     *httputil.ReverseProxy
	tokens    map[string]bool
	uploads   map[string]*upload
	byEntry   map[entryRef]*upload
	downloads map[string]*download
	remote    map[entryRef]bool
}

type entryRef struct{ key, version string }

func Start(ctx context.Context, o Options) (*Server, error) {
	if o.Backend == nil || !o.Addr.IsValid() || o.Addr.IsUnspecified() {
		return nil, errors.New("ghcache: backend and a specific listen address are required")
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if o.HTTP == nil {
		t := http.DefaultTransport.(*http.Transport).Clone()
		t.MaxIdleConnsPerHost = 32
		t.ResponseHeaderTimeout = time.Minute
		o.HTTP = &http.Client{Transport: t}
	}
	if o.AllowUpstream == nil {
		o.AllowUpstream = GitHubUpstream
	}
	if o.AllowPeer == nil {
		o.AllowPeer = LocalPeers()
	}
	if o.RetryDelay <= 0 {
		o.RetryDelay = 500 * time.Millisecond
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	secret, err := randomID()
	if err != nil {
		return nil, err
	}
	spool, err := spoolDir(o.SpoolParent)
	if err != nil {
		return nil, err
	}
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", netip.AddrPortFrom(o.Addr, 0).String())
	if err != nil {
		_ = os.RemoveAll(spool)
		return nil, fmt.Errorf("ghcache: listen: %w", err)
	}
	s := &Server{
		opts: o, log: o.Log, http: o.HTTP, brk: &breaker{now: o.Now}, secret: secret, host: ln.Addr().String(), spool: spool,
		ahead:  make(chan struct{}, readAheadChunks),
		tokens: map[string]bool{}, uploads: map[string]*upload{}, byEntry: map[entryRef]*upload{},
		downloads: map[string]*download{}, remote: map[entryRef]bool{},
	}
	s.srv = &http.Server{
		Handler:           s,
		ReadHeaderTimeout: 30 * time.Second,
		ErrorLog:          slog.NewLogLogger(o.Log.Handler(), slog.LevelDebug),
		BaseContext:       func(net.Listener) context.Context { return context.WithoutCancel(ctx) },
	}
	go func() {
		if err := s.srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			o.Log.Warn("cache server stopped", "err", err)
		}
	}()
	return s, nil
}

func (s *Server) URL() string    { return "http://" + s.host + "/" }
func (s *Server) Secret() string { return s.secret }
func (s *Server) Stats() *Stats  { return &s.stats }

func (s *Server) Close(ctx context.Context) {
	if s.srv.Shutdown(ctx) != nil {
		_ = s.srv.Close()
	}
	s.mu.Lock()
	var pending []*upload
	for _, u := range s.uploads {
		pending = append(pending, u)
	}
	s.mu.Unlock()
	for _, u := range pending {
		if u.abandon() {
			s.abort(ctx, u)
		}
	}
	if err := os.RemoveAll(s.spool); err != nil {
		s.log.Warn("cache spool not removed", "err", err)
	}
	s.log.Info("cache summary", "hits", s.stats.Hits.Load(), "misses", s.stats.Misses.Load(), "saved", s.stats.Saved.Load(),
		"githubFallbacks", s.stats.Fallbacks.Load(), "bytesRead", s.stats.BytesRead.Load(), "bytesWritten", s.stats.BytesWritten.Load())
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil || r.Host != s.host || !s.opts.AllowPeer(peer.Addr().Unmap()) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch {
	case r.URL.Path == PathProbe:
		s.probe(w, r)
	case strings.HasPrefix(r.URL.Path, "/"+blobAccount+"/"+blobBox+"/"):
		s.blob(w, r, strings.TrimPrefix(r.URL.Path, "/"+blobAccount+"/"+blobBox+"/"))
	case strings.HasPrefix(r.URL.Path, servicePath) && s.ours(r):
		s.rpc(w, r, strings.TrimPrefix(r.URL.Path, servicePath))
	default:
		s.forward(w, r)
	}
}

func (s *Server) probe(w http.ResponseWriter, r *http.Request) {
	if subtle.ConstantTimeCompare([]byte(r.Header.Get(HeaderSecret)), []byte(s.secret)) != 1 {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	origin, token := r.Header.Get(HeaderUpstream), r.Header.Get(HeaderToken)
	if token == "" || !s.adopt(origin) {
		s.log.Warn("cache redirect declined; the step uses GitHub's cache service directly", "resultsURL", origin)
		http.Error(w, "unsupported upstream", http.StatusConflict)
		return
	}
	s.mu.Lock()
	s.tokens[token] = true
	s.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) adopt(origin string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.upstream != nil {
		return s.upstream.String() == origin
	}
	if !s.opts.AllowUpstream(origin) {
		return false
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	s.upstream = u
	s.proxy = &httputil.ReverseProxy{
		Rewrite: func(p *httputil.ProxyRequest) {
			p.SetURL(u)
			p.Out.Host = u.Host
		},
		Transport:     s.http.Transport,
		FlushInterval: -1,
		ErrorLog:      slog.NewLogLogger(s.log.Handler(), slog.LevelWarn),
	}
	return true
}

func (s *Server) ours(r *http.Request) bool {
	tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || r.Method != http.MethodPost {
		return false
	}
	ct, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";")
	if !strings.EqualFold(strings.TrimSpace(ct), "application/json") {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tokens[TokenHash(tok)]
}

func TokenHash(tok string) string {
	h := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(h[:])
}

func (s *Server) forward(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	p := s.proxy
	s.mu.Unlock()
	if p == nil {
		http.Error(w, "no upstream", http.StatusBadGateway)
		return
	}
	p.ServeHTTP(w, r)
}

func (s *Server) upstreamURL(path string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.upstream == nil {
		return "", errors.New("ghcache: no upstream")
	}
	return s.upstream.String() + path, nil
}

func randomID() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("ghcache: %w", err)
	}
	return hex.EncodeToString(b), nil
}

func spoolDir(parent string) (string, error) {
	if parent != "" {
		if d, err := os.MkdirTemp(parent, ".spotlane-cache-"); err == nil {
			return d, nil
		}
	}
	d, err := os.MkdirTemp("", "spotlane-cache-")
	if err != nil {
		return "", fmt.Errorf("ghcache: spool: %w", err)
	}
	return d, nil
}

func drain(r io.ReadCloser) {
	_, _ = io.Copy(io.Discard, io.LimitReader(r, 64<<10))
	_ = r.Close()
}

package cloud

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/spotlane/spotlane/pkg/agent/clock"
	"github.com/spotlane/spotlane/pkg/agentapi"
)

const (
	AWS   = agentapi.CloudAWS
	GCP   = agentapi.CloudGCP
	Azure = agentapi.CloudAzure
	None  = "none"
)

var (
	ErrNotDetected = errors.New("cloud: no supported cloud metadata service detected")
	ErrUnknown     = errors.New("cloud: unknown cloud")
	ErrNotFound    = errors.New("cloud: metadata item not found")
)

type Notice struct {
	Cloud  string
	Kind   string
	Detail string
}

type Provider interface {
	Name() string
	Identity(ctx context.Context, audience string) (agentapi.Identity, error)
	WatchInterruption(ctx context.Context, notify func(Notice))
}

type Endpoints struct {
	AWS   string
	GCP   string
	Azure string
}

func DefaultEndpoints() Endpoints {
	return Endpoints{
		AWS:   "http://169.254.169.254",
		GCP:   "http://metadata.google.internal",
		Azure: "http://169.254.169.254",
	}
}

type Options struct {
	HTTP          *http.Client
	Clock         clock.Clock
	Logger        *slog.Logger
	Endpoints     Endpoints
	DetectTimeout time.Duration
}

func (o Options) withDefaults() Options {
	if o.HTTP == nil {
		o.HTTP = NewHTTPClient()
	}
	if o.Clock == nil {
		o.Clock = clock.Real{}
	}
	if o.Logger == nil {
		o.Logger = slog.New(slog.DiscardHandler)
	}
	d := DefaultEndpoints()
	if o.Endpoints.AWS == "" {
		o.Endpoints.AWS = d.AWS
	}
	if o.Endpoints.GCP == "" {
		o.Endpoints.GCP = d.GCP
	}
	if o.Endpoints.Azure == "" {
		o.Endpoints.Azure = d.Azure
	}
	if o.DetectTimeout <= 0 {
		o.DetectTimeout = 2 * time.Second
	}
	return o
}

func NewHTTPClient() *http.Client {
	return &http.Client{Transport: &http.Transport{Proxy: nil, DisableKeepAlives: false, MaxIdleConns: 4}}
}

func New(name string, opts Options) (Provider, error) {
	opts = opts.withDefaults()
	switch name {
	case AWS:
		return newAWS(opts), nil
	case GCP:
		return newGCP(opts), nil
	case Azure:
		return newAzure(opts), nil
	case None:
		return noneProvider{}, nil
	}
	return nil, fmt.Errorf("%w: %q", ErrUnknown, name)
}

func Detect(ctx context.Context, opts Options) (Provider, error) {
	opts = opts.withDefaults()
	probes := []struct {
		name  string
		probe func(context.Context) bool
		make  func() Provider
	}{
		{AWS, func(c context.Context) bool { return newAWS(opts).probe(c) }, func() Provider { return newAWS(opts) }},
		{GCP, func(c context.Context) bool { return newGCP(opts).probe(c) }, func() Provider { return newGCP(opts) }},
		{Azure, func(c context.Context) bool { return newAzure(opts).probe(c) }, func() Provider { return newAzure(opts) }},
	}
	for _, p := range probes {
		pctx, cancel := context.WithTimeout(ctx, opts.DetectTimeout)
		ok := p.probe(pctx)
		cancel()
		if ok {
			opts.Logger.Info("cloud detected", "cloud", p.name)
			return p.make(), nil
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	return nil, ErrNotDetected
}

type noneProvider struct{}

func (noneProvider) Name() string { return None }
func (noneProvider) Identity(context.Context, string) (agentapi.Identity, error) {
	return agentapi.Identity{}, nil
}
func (noneProvider) WatchInterruption(ctx context.Context, _ func(Notice)) { <-ctx.Done() }

type statusError struct {
	url  string
	code int
}

func (e *statusError) Error() string { return fmt.Sprintf("cloud: GET %s: status %d", e.url, e.code) }

func do(c *http.Client, req *http.Request, limit int64) ([]byte, http.Header, error) {
	resp, err := c.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("cloud: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	if err != nil {
		return nil, nil, fmt.Errorf("cloud: %w", err)
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, resp.Header, fmt.Errorf("%w: %s", ErrNotFound, req.URL.Path)
	}
	if resp.StatusCode/100 != 2 {
		return nil, resp.Header, &statusError{url: req.URL.Path, code: resp.StatusCode}
	}
	return body, resp.Header, nil
}

func statusCode(err error) int {
	var se *statusError
	if errors.As(err, &se) {
		return se.code
	}
	return 0
}

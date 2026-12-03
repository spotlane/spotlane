package cloud

import (
	"context"
	"fmt"
	"github.com/spotlane/spotlane/pkg/agentapi"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	gcpFlavorHeader     = "Metadata-Flavor"
	gcpFlavor           = "Google"
	gcpPrefix           = "/computeMetadata/v1"
	gcpIDPath           = gcpPrefix + "/instance/id"
	gcpIdentityPath     = gcpPrefix + "/instance/service-accounts/default/identity"
	gcpPreemptedPath    = gcpPrefix + "/instance/preempted"
	gcpWaitTimeoutSec   = 60
	gcpMaxResponseBytes = 64 << 10
)

type gcpProvider struct{ opts Options }

func newGCP(opts Options) *gcpProvider { return &gcpProvider{opts: opts} }

func (g *gcpProvider) Name() string { return GCP }

func (g *gcpProvider) get(ctx context.Context, path string, q url.Values) ([]byte, http.Header, error) {
	u := g.opts.Endpoints.GCP + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("cloud: gcp: %w", err)
	}
	req.Header.Set(gcpFlavorHeader, gcpFlavor)
	return do(g.opts.HTTP, req, gcpMaxResponseBytes)
}

func (g *gcpProvider) probe(ctx context.Context) bool {
	body, _, err := g.get(ctx, gcpIDPath, nil)
	return err == nil && len(strings.TrimSpace(string(body))) > 0
}

func (g *gcpProvider) Identity(ctx context.Context, audience string) (agentapi.Identity, error) {
	q := url.Values{"audience": {audience}, "format": {"full"}}
	body, _, err := g.get(ctx, gcpIdentityPath, q)
	if err != nil {
		return agentapi.Identity{}, err
	}
	return agentapi.Identity{Cloud: GCP, Token: strings.TrimSpace(string(body))}, nil
}

func (g *gcpProvider) WatchInterruption(ctx context.Context, notify func(Notice)) {
	etag := ""
	failures := 0
	for ctx.Err() == nil {
		q := url.Values{}
		if etag != "" {
			q.Set("wait_for_change", "true")
			q.Set("last_etag", etag)
			q.Set("timeout_sec", fmt.Sprint(gcpWaitTimeoutSec))
		}
		body, hdr, err := g.get(ctx, gcpPreemptedPath, q)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			failures++
			g.opts.Logger.Warn("gcp preempted poll failed", "err", err)
			backoff := time.Duration(min(failures, 5)) * time.Second
			if g.opts.Clock.Sleep(ctx, backoff) != nil {
				return
			}
			continue
		}
		failures = 0
		if strings.EqualFold(strings.TrimSpace(string(body)), "TRUE") {
			notify(Notice{Cloud: GCP, Kind: "preempted", Detail: "gcp instance/preempted is TRUE"})
			return
		}
		etag = hdr.Get("ETag")
		if etag == "" {
			if g.opts.Clock.Sleep(ctx, time.Second) != nil {
				return
			}
		}
	}
}

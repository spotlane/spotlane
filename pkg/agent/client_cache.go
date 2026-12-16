package agent

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/spotlane/spotlane/pkg/agent/ghcache"
	"github.com/spotlane/spotlane/pkg/agent/retry"
	"github.com/spotlane/spotlane/pkg/agentapi"
)

const (
	cacheCallAttempts = 3
	cacheCallTimeout  = 20 * time.Second
	cacheBudget       = 60 * time.Second
)

type cacheClient struct {
	client *Client
	policy retry.Policy
}

func (c cacheClient) call(ctx context.Context, path string, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, cacheBudget)
	defer cancel()
	err := c.policy.Do(ctx, func(ctx context.Context) error {
		cctx, cancel := context.WithTimeout(ctx, cacheCallTimeout)
		defer cancel()
		return c.client.do(cctx, http.MethodPost, path, in, out)
	})
	var he *HTTPError
	if !errors.As(err, &he) {
		return err
	}
	switch he.Code {
	case agentapi.CodeCacheExists:
		return fmt.Errorf("%w: %w", ghcache.ErrExists, err)
	case agentapi.CodeCacheStale:
		return fmt.Errorf("%w: %w", ghcache.ErrStale, err)
	case agentapi.CodeCacheDenied, agentapi.CodeCacheTooLarge, agentapi.CodeCacheBadKey:
		return fmt.Errorf("%w: %w", ghcache.ErrRefuse, err)
	}
	return err
}

func (c cacheClient) CacheReserve(ctx context.Context, in agentapi.CacheReserve) (*agentapi.CacheReservation, error) {
	var out agentapi.CacheReservation
	return &out, c.call(ctx, agentapi.PathCacheReserve, in, &out)
}

func (c cacheClient) CacheUpload(ctx context.Context, in agentapi.CacheUpload) (*agentapi.CacheUploadPlan, error) {
	var out agentapi.CacheUploadPlan
	return &out, c.call(ctx, agentapi.PathCacheUpload, in, &out)
}

func (c cacheClient) CacheCommit(ctx context.Context, in agentapi.CacheCommit) (*agentapi.CacheCommitted, error) {
	var out agentapi.CacheCommitted
	return &out, c.call(ctx, agentapi.PathCacheCommit, in, &out)
}

func (c cacheClient) CacheAbort(ctx context.Context, in agentapi.CacheCommit) error {
	return c.call(ctx, agentapi.PathCacheAbort, in, nil)
}

func (c cacheClient) CacheLookup(ctx context.Context, in agentapi.CacheLookup) (*agentapi.CacheEntry, error) {
	var out agentapi.CacheEntry
	return &out, c.call(ctx, agentapi.PathCacheLookup, in, &out)
}

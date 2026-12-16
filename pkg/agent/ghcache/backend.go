package ghcache

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/spotlane/spotlane/pkg/agentapi"
)

var (
	ErrExists = errors.New("ghcache: entry already exists")
	ErrRefuse = errors.New("ghcache: request refused by the control plane")
	ErrStale  = errors.New("ghcache: reservation lost")

	errDisabled = errors.New("ghcache: control plane cache is paused after repeated failures")
)

type Backend interface {
	CacheReserve(ctx context.Context, in agentapi.CacheReserve) (*agentapi.CacheReservation, error)
	CacheUpload(ctx context.Context, in agentapi.CacheUpload) (*agentapi.CacheUploadPlan, error)
	CacheCommit(ctx context.Context, in agentapi.CacheCommit) (*agentapi.CacheCommitted, error)
	CacheAbort(ctx context.Context, in agentapi.CacheCommit) error
	CacheLookup(ctx context.Context, in agentapi.CacheLookup) (*agentapi.CacheEntry, error)
}

const (
	breakerFailures = 3
	breakerPause    = time.Minute
)

type breaker struct {
	now   func() time.Time
	mu    sync.Mutex
	fails int
	until time.Time
}

func (b *breaker) allow() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.now().Before(b.until) {
		return errDisabled
	}
	return nil
}

func (b *breaker) record(err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err == nil || errors.Is(err, ErrExists) || errors.Is(err, ErrRefuse) || errors.Is(err, ErrStale) || errors.Is(err, context.Canceled) {
		b.fails = 0
		return
	}
	b.fails++
	if b.fails >= breakerFailures {
		b.fails, b.until = 0, b.now().Add(breakerPause)
	}
}

func guarded[T any](b *breaker, call func() (*T, error)) (*T, error) {
	if err := b.allow(); err != nil {
		return nil, err
	}
	out, err := call()
	b.record(err)
	if err == nil && out == nil {
		return nil, fmt.Errorf("%w: empty response", ErrRefuse)
	}
	return out, err
}

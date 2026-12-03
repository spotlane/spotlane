package agent

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/spotlane/spotlane/pkg/agent/clock"
	"github.com/spotlane/spotlane/pkg/agent/cloud"
	"github.com/spotlane/spotlane/pkg/agentapi"
)

type countingProvider struct {
	name  string
	calls int
}

func (p *countingProvider) Name() string { return p.name }

func (p *countingProvider) Identity(context.Context, string) (agentapi.Identity, error) {
	p.calls++
	switch p.name {
	case cloud.Azure:
		return agentapi.Identity{Cloud: agentapi.CloudAzure, Signature: "c2ln"}, nil
	default:
		return agentapi.Identity{Cloud: agentapi.CloudGCP, Token: "a.b.c"}, nil
	}
}

func (p *countingProvider) WatchInterruption(context.Context, func(cloud.Notice)) {}

func TestIdentityCachePerCloud(t *testing.T) {
	for name, want := range map[string]int{cloud.Azure: 3, cloud.GCP: 1} {
		p := &countingProvider{name: name}
		clk := clock.NewFake(time.Unix(1_800_000_000, 0))
		s := &identitySource{provider: p, ttl: identityTTL(name, 5*time.Minute), clock: clk, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
		for range 3 {
			if s.get(context.Background()) == "" {
				t.Fatalf("%s: empty identity", name)
			}
			clk.Advance(time.Second)
		}
		if p.calls != want {
			t.Errorf("%s: %d identity fetches, want %d", name, p.calls, want)
		}
	}
}

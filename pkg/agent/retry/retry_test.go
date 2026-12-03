package retry

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/spotlane/spotlane/pkg/agent/clock"
)

func TestBackoffWithInjectedClock(t *testing.T) {
	c := clock.NewFake(time.Unix(0, 0))
	p := Policy{Initial: time.Second, Max: 8 * time.Second, Multiplier: 2, MaxAttempts: 6, Clock: c, Rand: func() float64 { return 1 }}
	calls := 0
	err := p.Do(context.Background(), func(context.Context) error {
		calls++
		if calls < 6 {
			return errors.New("boom")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 8 * time.Second}
	got := c.Sleeps()
	if len(got) != len(want) {
		t.Fatalf("sleeps = %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("sleeps = %v want %v", got, want)
		}
	}
	if c.Now() != time.Unix(0, 0).Add(23*time.Second) {
		t.Fatalf("clock advanced to %v", c.Now())
	}
}

func TestJitterBounds(t *testing.T) {
	p := Policy{Initial: time.Second, Max: 4 * time.Second, Multiplier: 2, Rand: func() float64 { return 0 }}
	if d := p.Delay(0); d != 500*time.Millisecond {
		t.Fatalf("min jitter = %v", d)
	}
	if d := p.Delay(10); d != 2*time.Second {
		t.Fatalf("min capped jitter = %v", d)
	}
	p.Rand = nil
	for i := range 50 {
		d := p.Delay(i % 4)
		if d <= 0 || d > 4*time.Second {
			t.Fatalf("delay %v out of bounds", d)
		}
	}
}

func TestPermanentStops(t *testing.T) {
	c := clock.NewFake(time.Unix(0, 0))
	sentinel := errors.New("bad request")
	calls := 0
	err := Policy{Initial: time.Second, Clock: c}.Do(context.Background(), func(context.Context) error {
		calls++
		return Permanent(sentinel)
	})
	if !errors.Is(err, sentinel) || IsPermanent(err) || calls != 1 || len(c.Sleeps()) != 0 {
		t.Fatalf("err=%v calls=%d", err, calls)
	}
}

func TestExhaustion(t *testing.T) {
	c := clock.NewFake(time.Unix(0, 0))
	err := Policy{Initial: time.Second, Max: time.Minute, MaxElapsed: 10 * time.Second, Clock: c, Rand: func() float64 { return 1 }}.Do(context.Background(), func(context.Context) error {
		return errors.New("down")
	})
	if !errors.Is(err, ErrExhausted) {
		t.Fatalf("err = %v", err)
	}
	if c.Now().Sub(time.Unix(0, 0)) > 10*time.Second {
		t.Fatalf("slept past MaxElapsed: %v", c.Sleeps())
	}
}

func TestContextCancelStops(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	err := Policy{Initial: time.Second, Clock: clock.NewFake(time.Unix(0, 0))}.Do(ctx, func(context.Context) error {
		calls++
		cancel()
		return errors.New("x")
	})
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("err=%v calls=%d", err, calls)
	}
}

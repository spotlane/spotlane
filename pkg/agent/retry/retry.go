package retry

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"time"

	"github.com/spotlane/spotlane/pkg/agent/clock"
)

var ErrExhausted = errors.New("retry: attempts exhausted")

type Policy struct {
	Initial     time.Duration
	Max         time.Duration
	Multiplier  float64
	MaxAttempts int
	MaxElapsed  time.Duration
	Clock       clock.Clock
	Rand        func() float64
}

func Default(c clock.Clock) Policy {
	return Policy{Initial: 500 * time.Millisecond, Max: 30 * time.Second, Multiplier: 2, MaxElapsed: 5 * time.Minute, Clock: c}
}

type permanent struct{ err error }

func (p permanent) Error() string { return p.err.Error() }
func (p permanent) Unwrap() error { return p.err }

func Permanent(err error) error {
	if err == nil {
		return nil
	}
	return permanent{err}
}

func IsPermanent(err error) bool {
	var p permanent
	return errors.As(err, &p)
}

func (p Policy) Delay(attempt int) time.Duration {
	mult := p.Multiplier
	if mult < 1 {
		mult = 2
	}
	ceil := float64(p.Initial)
	for i := 0; i < attempt && ceil < float64(p.Max); i++ {
		ceil *= mult
	}
	if p.Max > 0 && ceil > float64(p.Max) {
		ceil = float64(p.Max)
	}
	r := p.Rand
	if r == nil {
		r = rand.Float64
	}
	return time.Duration(ceil/2 + r()*ceil/2)
}

func (p Policy) Do(ctx context.Context, fn func(ctx context.Context) error) error {
	c := p.Clock
	if c == nil {
		c = clock.Real{}
	}
	start := c.Now()
	for attempt := 0; ; attempt++ {
		err := fn(ctx)
		if err == nil {
			return nil
		}
		if IsPermanent(err) {
			return errors.Unwrap(err)
		}
		if ctx.Err() != nil {
			return errors.Join(ctx.Err(), err)
		}
		if p.MaxAttempts > 0 && attempt+1 >= p.MaxAttempts {
			return fmt.Errorf("%w after %d attempts: %w", ErrExhausted, attempt+1, err)
		}
		d := p.Delay(attempt)
		if p.MaxElapsed > 0 && c.Now().Add(d).Sub(start) > p.MaxElapsed {
			return fmt.Errorf("%w after %s: %w", ErrExhausted, c.Now().Sub(start), err)
		}
		if serr := c.Sleep(ctx, d); serr != nil {
			return errors.Join(serr, err)
		}
	}
}

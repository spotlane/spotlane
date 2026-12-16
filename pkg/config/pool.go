package config

import (
	"errors"
	"fmt"
	"math/bits"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/spotlane/spotlane/pkg/labels"
)

const (
	MaxPoolSize         = 50
	MinScheduleWindow   = 15
	minutesPerHour      = 60
	maxPoolNameLen      = 63
	maxPoolScheduleSize = 50
)

type PoolTarget struct {
	Schedule string `json:"schedule,omitempty"`
	Hot      int    `json:"hot"`
	Stopped  int    `json:"stopped"`
}

func (p Pool) Location() (*time.Location, error) {
	switch p.Timezone {
	case "":
		return time.UTC, nil
	case "Local":
		return nil, errors.New(`timezone "Local" is not allowed; use an IANA name such as Europe/Madrid`)
	}
	loc, err := time.LoadLocation(p.Timezone)
	if err != nil {
		return nil, fmt.Errorf("timezone %q is not a known IANA time zone", p.Timezone)
	}
	return loc, nil
}

func (p Pool) Target(now time.Time) (PoolTarget, error) {
	loc, err := p.Location()
	if err != nil {
		return PoolTarget{}, fmt.Errorf("config: %w", err)
	}
	local := now.In(loc)
	for i, s := range p.Schedule {
		if s.Cron != "" {
			w, err := ParseWindow(s.Cron)
			if err != nil {
				return PoolTarget{}, fmt.Errorf("config: schedule %s: %w", s.label(i), err)
			}
			if !w.Contains(local) {
				continue
			}
		}
		return PoolTarget{Schedule: s.label(i), Hot: s.Hot, Stopped: s.Stopped}, nil
	}
	return PoolTarget{}, nil
}

func (p Pool) MaxStopped() int {
	n := 0
	for _, s := range p.Schedule {
		n = max(n, s.Stopped)
	}
	return n
}

func (s PoolSchedule) label(i int) string {
	if s.Name != "" {
		return s.Name
	}
	return "#" + strconv.Itoa(i+1)
}

func validPoolName(s string) bool {
	if s == "" || len(s) > maxPoolNameLen {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '-' && r != '_' && r != '.'
	})
}

func (c *Config) IsWindows(runner string) bool {
	t, err := c.imageTraits(c.Runners[runner].Image)
	return err == nil && t.os == labels.OSWindows
}

func (c *Config) validatePool(name string, p Pool) error {
	if !validPoolName(name) {
		return fmt.Errorf("has an invalid name: use 1 to %d letters, digits, '-', '_' or '.'", maxPoolNameLen)
	}
	r, ok := c.Runners[p.Runner]
	if !ok {
		return fmt.Errorf("references unknown runner %q", p.Runner)
	}
	if p.Predictive {
		return errors.New("sets predictive: true, which is not available; use schedule")
	}
	if r.Sticky != "" {
		return fmt.Errorf("uses runner %q with a sticky disk; a standby boots before its job is known, so the disk cannot be chosen", p.Runner)
	}
	if r.AutoSize {
		return fmt.Errorf("uses runner %q with autoSize; a standby boots before its job is known, so set cpu and ram", p.Runner)
	}
	if r.Spot == labels.SpotRequired && p.MaxStopped() > 0 {
		return fmt.Errorf("has stopped standbys on runner %q with spot: required; one-time spot VMs cannot be stopped", p.Runner)
	}
	if c.IsWindows(p.Runner) && p.MaxStopped() > 0 {
		return fmt.Errorf("has stopped standbys on Windows runner %q; only hot standbys work on Windows", p.Runner)
	}
	if _, err := p.Location(); err != nil {
		return fmt.Errorf("has an invalid %w", err)
	}
	if len(p.Schedule) > maxPoolScheduleSize {
		return fmt.Errorf("has %d schedule entries, the limit is %d", len(p.Schedule), maxPoolScheduleSize)
	}
	seen := map[string]bool{}
	for i, s := range p.Schedule {
		id := s.label(i)
		if seen[id] {
			return fmt.Errorf("has two schedule entries named %q", id)
		}
		seen[id] = true
		if s.Hot < 0 || s.Stopped < 0 {
			return fmt.Errorf("schedule %q has a negative count", id)
		}
		if s.Hot > MaxPoolSize || s.Stopped > MaxPoolSize || s.Hot+s.Stopped > MaxPoolSize {
			return fmt.Errorf("schedule %q keeps more than %d standbys", id, MaxPoolSize)
		}
		if s.Cron == "" {
			if i != len(p.Schedule)-1 {
				return fmt.Errorf("schedule %q has no cron, so it always applies and must be the last entry", id)
			}
			continue
		}
		w, err := ParseWindow(s.Cron)
		if err != nil {
			return fmt.Errorf("schedule %q: %w", id, err)
		}
		if n := w.shortest(); n < MinScheduleWindow {
			return fmt.Errorf("schedule %q: cron %q is active for only %d min at a time; cron selects the minutes an entry applies to, not a start time: use for example \"* 8-17 * * 1-5\" for 08:00 to 18:00 on weekdays (minimum window %d min)", id, s.Cron, n, MinScheduleWindow)
		}
	}
	return nil
}

func (c *Config) resolvePool(spec *labels.JobSpec) error {
	if spec.Pool == "" {
		return nil
	}
	p, ok := c.Pools[spec.Pool]
	if !ok {
		return fmt.Errorf("config: unknown pool %q", spec.Pool)
	}
	if spec.Runner != "" && spec.Runner != p.Runner {
		return fmt.Errorf("config: pool %q uses runner %q, not %q", spec.Pool, p.Runner, spec.Runner)
	}
	spec.Runner = p.Runner
	return nil
}

type Window struct {
	minute, hour, dom, month, dow uint64
	anyDom, anyDow                bool
}

type cronField struct {
	name     string
	min, max int
	names    []string
}

var cronFields = []cronField{
	{name: "minute", min: 0, max: 59},
	{name: "hour", min: 0, max: 23},
	{name: "day of month", min: 1, max: 31},
	{name: "month", min: 1, max: 12, names: []string{"jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"}},
	{name: "day of week", min: 0, max: 7, names: []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}},
}

func ParseWindow(expr string) (Window, error) {
	parts := strings.Fields(expr)
	if len(parts) != len(cronFields) {
		return Window{}, fmt.Errorf("cron %q must have 5 fields: minute hour day-of-month month day-of-week", expr)
	}
	var set [5]uint64
	for i, f := range cronFields {
		m, err := f.parse(parts[i])
		if err != nil {
			return Window{}, fmt.Errorf("cron %q: %w", expr, err)
		}
		set[i] = m
	}
	dow := set[4]
	if dow&(1<<7) != 0 {
		dow = dow&^(1<<7) | 1
	}
	return Window{
		minute: set[0], hour: set[1], dom: set[2], month: set[3], dow: dow,
		anyDom: strings.HasPrefix(parts[2], "*"), anyDow: strings.HasPrefix(parts[4], "*"),
	}, nil
}

func (f cronField) value(s string) (int, error) {
	for i, n := range f.names {
		if strings.EqualFold(s, n) {
			return i + f.min, nil
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < f.min || n > f.max || strings.HasPrefix(s, "+") {
		return 0, fmt.Errorf("%s %q is not in %d-%d", f.name, s, f.min, f.max)
	}
	return n, nil
}

func (f cronField) parse(s string) (uint64, error) {
	var out uint64
	for _, item := range strings.Split(s, ",") {
		rng, stepText, stepped := strings.Cut(item, "/")
		step := 1
		if stepped {
			n, err := strconv.Atoi(stepText)
			if err != nil || n < 1 || n > f.max {
				return 0, fmt.Errorf("%s step %q is not valid", f.name, stepText)
			}
			step = n
		}
		lo, hi := f.min, f.max
		if rng != "*" {
			a, b, isRange := strings.Cut(rng, "-")
			var err error
			if lo, err = f.value(a); err != nil {
				return 0, err
			}
			switch {
			case isRange:
				if hi, err = f.value(b); err != nil {
					return 0, err
				}
			case !stepped:
				hi = lo
			}
			if hi < lo {
				return 0, fmt.Errorf("%s range %q ends before it starts", f.name, rng)
			}
		}
		for v := lo; v <= hi; v += step {
			out |= 1 << v
		}
	}
	return out, nil
}

func (w Window) Contains(t time.Time) bool {
	has := func(set uint64, v int) bool { return set&(1<<v) != 0 }
	if !has(w.minute, t.Minute()) || !has(w.hour, t.Hour()) || !has(w.month, int(t.Month())) {
		return false
	}
	dom, dow := has(w.dom, t.Day()), has(w.dow, int(t.Weekday()))
	if w.anyDom || w.anyDow {
		return dom && dow
	}
	return dom || dow
}

func (w Window) shortest() int {
	best := minutesPerHour
	for m := w.minute; m != 0; {
		m >>= bits.TrailingZeros64(m)
		run := bits.TrailingZeros64(^m)
		best = min(best, run)
		m >>= run
	}
	return best
}

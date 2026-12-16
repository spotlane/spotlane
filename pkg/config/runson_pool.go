package config

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type runsOnPool struct {
	Runner   string               `yaml:"runner"`
	Env      string               `yaml:"env"`
	Timezone string               `yaml:"timezone"`
	Schedule []runsOnSchedule     `yaml:"schedule"`
	Extra    map[string]yaml.Node `yaml:",inline"`
}

type runsOnSchedule struct {
	Name    string               `yaml:"name"`
	Match   *runsOnMatch         `yaml:"match"`
	Hot     int                  `yaml:"hot"`
	Stopped int                  `yaml:"stopped"`
	Extra   map[string]yaml.Node `yaml:",inline"`
}

type runsOnMatch struct {
	Day   stringList           `yaml:"day"`
	Time  stringList           `yaml:"time"`
	Extra map[string]yaml.Node `yaml:",inline"`
}

func importPool(c *Config, name string, p runsOnPool, warnf func(string, ...any)) Pool {
	out := Pool{Runner: p.Runner, Timezone: p.Timezone}
	if _, err := out.Location(); err != nil {
		warnf("pool %q: %v; UTC used instead", name, err)
		out.Timezone = ""
	}
	if p.Env != "" {
		warnf("pool %q: env %q not translated; pools belong to the whole Spotlane installation", name, p.Env)
	}
	for _, k := range sortedKeys(p.Extra) {
		warnf("pool %q: key %q not translated", name, k)
	}
	windows := c.IsWindows(p.Runner)
	used := map[string]bool{}
	unique := func(n string) string {
		if n == "" {
			n = "schedule"
		}
		for id, i := n, 2; ; i++ {
			if !used[id] {
				used[id] = true
				return id
			}
			id = fmt.Sprintf("%s-%d", n, i)
		}
	}
	for i, s := range p.Schedule {
		for _, k := range sortedKeys(s.Extra) {
			warnf("pool %q schedule %q: key %q not translated", name, s.Name, k)
		}
		crons := []string{""}
		if s.Match != nil {
			var err error
			if crons, err = s.Match.crons(); err != nil {
				warnf("pool %q schedule %q skipped: %v; add it by hand with cron", name, s.Name, err)
				continue
			}
		}
		always := len(crons) == 1 && crons[0] == ""
		if always && i != len(p.Schedule)-1 {
			warnf("pool %q schedule %q always applies; the entries after it were dropped because they can never be used", name, s.Name)
		}
		if !always && i == len(p.Schedule)-1 {
			warnf("pool %q has no default schedule: outside %q it keeps no standbys", name, s.Name)
		}
		if s.Stopped > 0 && windows {
			warnf("pool %q schedule %q: stopped: %d dropped, stopped standbys do not work on Windows; use hot instead", name, s.Name, s.Stopped)
			s.Stopped = 0
		}
		for _, cron := range crons {
			out.Schedule = append(out.Schedule, PoolSchedule{Name: unique(s.Name), Cron: cron, Hot: s.Hot, Stopped: s.Stopped})
		}
		if always {
			break
		}
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func (m runsOnMatch) crons() ([]string, error) {
	if len(m.Extra) > 0 {
		return nil, fmt.Errorf("match %s is not supported", strings.Join(sortedKeys(m.Extra), ", "))
	}
	days, err := cronDays(m.Day)
	if err != nil {
		return nil, err
	}
	if len(m.Time) == 0 {
		if days == "*" {
			return []string{""}, nil
		}
		return []string{"* * * * " + days}, nil
	}
	if len(m.Time) != 2 {
		return nil, fmt.Errorf("match time must be [start, end], got %d values", len(m.Time))
	}
	from, err := time.Parse("15:04", m.Time[0])
	if err != nil {
		return nil, fmt.Errorf("match time %q is not HH:MM", m.Time[0])
	}
	to, err := time.Parse("15:04", m.Time[1])
	if err != nil {
		return nil, fmt.Errorf("match time %q is not HH:MM", m.Time[1])
	}
	if !from.Before(to) {
		return nil, fmt.Errorf("match time %s to %s crosses midnight", m.Time[0], m.Time[1])
	}
	var out []string
	add := func(minutes string, h1, h2 int) {
		hours := fmt.Sprintf("%d-%d", h1, h2)
		if h1 == h2 {
			hours = fmt.Sprint(h1)
		}
		out = append(out, fmt.Sprintf("%s %s * * %s", minutes, hours, days))
	}
	h1, m1, h2, m2 := from.Hour(), from.Minute(), to.Hour(), to.Minute()
	if h1 == h2 {
		add(fmt.Sprintf("%d-%d", m1, m2-1), h1, h1)
	} else {
		if m1 > 0 {
			add(fmt.Sprintf("%d-59", m1), h1, h1)
			h1++
		}
		if h1 < h2 {
			add("*", h1, h2-1)
		}
		if m2 > 0 {
			add(fmt.Sprintf("0-%d", m2-1), h2, h2)
		}
	}
	for _, c := range out {
		if w, err := ParseWindow(c); err != nil || w.shortest() < MinScheduleWindow {
			return nil, fmt.Errorf("match time %s to %s needs a window shorter than %d min", m.Time[0], m.Time[1], MinScheduleWindow)
		}
	}
	return out, nil
}

func cronDays(days []string) (string, error) {
	if len(days) == 0 {
		return "*", nil
	}
	var idx []int
	for _, d := range days {
		i := slices.IndexFunc([]time.Weekday{0, 1, 2, 3, 4, 5, 6}, func(w time.Weekday) bool { return strings.EqualFold(w.String(), strings.TrimSpace(d)) })
		if i < 0 {
			return "", fmt.Errorf("match day %q is not a weekday name", d)
		}
		if i == 0 {
			i = 7
		}
		idx = append(idx, i)
	}
	slices.Sort(idx)
	idx = slices.Compact(idx)
	if len(idx) == 7 {
		return "*", nil
	}
	var parts []string
	for i := 0; i < len(idx); {
		j := i
		for j+1 < len(idx) && idx[j+1] == idx[j]+1 {
			j++
		}
		if i == j {
			parts = append(parts, fmt.Sprint(idx[i]))
		} else {
			parts = append(parts, fmt.Sprintf("%d-%d", idx[i], idx[j]))
		}
		i = j + 1
	}
	return strings.Join(parts, ","), nil
}

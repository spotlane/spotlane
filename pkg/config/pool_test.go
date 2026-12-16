package config

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spotlane/spotlane/pkg/labels"
)

func loadPool(t *testing.T, pool string) (*Config, error) {
	t.Helper()
	return Load(strings.NewReader("version: 1\nrunners:\n  big: {cpu: 4, ram: 16}\n  sticky: {cpu: 4, sticky: deps:60gb}\n  auto: {autoSize: true}\n  spotty: {cpu: 4, spot: required}\n  win: {cpu: 4, image: windows25-full-x64}\npools:\n" + pool))
}

func at(t *testing.T, zone, v string) time.Time {
	t.Helper()
	loc, err := time.LoadLocation(zone)
	if err != nil {
		t.Fatal(err)
	}
	ts, err := time.ParseInLocation("2006-01-02 15:04", v, loc)
	if err != nil {
		t.Fatal(err)
	}
	return ts
}

func TestPoolScheduleFirstMatchWins(t *testing.T) {
	c, err := loadPool(t, `  fast:
    runner: big
    timezone: Europe/Madrid
    schedule:
      - {name: lunch, cron: "* 13 * * 1-5", hot: 1, stopped: 1}
      - {name: work, cron: "* 8-17 * * mon-fri", hot: 5, stopped: 2}
      - {name: default, hot: 0, stopped: 1}
`)
	if err != nil {
		t.Fatal(err)
	}
	for when, want := range map[string]PoolTarget{
		"2026-03-02 07:59": {Schedule: "default", Stopped: 1},
		"2026-03-02 08:00": {Schedule: "work", Hot: 5, Stopped: 2},
		"2026-03-02 13:30": {Schedule: "lunch", Hot: 1, Stopped: 1},
		"2026-03-02 17:59": {Schedule: "work", Hot: 5, Stopped: 2},
		"2026-03-02 18:00": {Schedule: "default", Stopped: 1},
		"2026-03-01 10:00": {Schedule: "default", Stopped: 1},
	} {
		got, err := c.Pools["fast"].Target(at(t, "Europe/Madrid", when).UTC())
		if err != nil || got != want {
			t.Errorf("%s: got %+v, %v; want %+v", when, got, err, want)
		}
	}
}

func TestPoolScheduleFollowsWallClockAcrossDST(t *testing.T) {
	p := Pool{Timezone: "America/New_York", Schedule: []PoolSchedule{{Name: "work", Cron: "* 8-17 * * *", Hot: 2}, {Name: "night", Cron: "* 2 * * *", Hot: 7}}}
	for utc, want := range map[string]string{
		"2026-03-07T12:59:00Z": "",
		"2026-03-07T13:00:00Z": "work",
		"2026-03-08T11:59:00Z": "",
		"2026-03-08T12:00:00Z": "work",
		"2026-03-08T21:59:00Z": "work",
		"2026-03-08T22:00:00Z": "",
		"2026-03-08T06:59:00Z": "",
		"2026-03-08T07:00:00Z": "",
		"2026-03-07T07:30:00Z": "night",
		"2026-11-01T06:30:00Z": "",
		"2026-11-01T07:30:00Z": "night",
		"2026-11-01T12:59:00Z": "",
		"2026-11-01T13:00:00Z": "work",
	} {
		now, err := time.Parse(time.RFC3339, utc)
		if err != nil {
			t.Fatal(err)
		}
		got, err := p.Target(now)
		if err != nil || got.Schedule != want {
			t.Errorf("%s: schedule %q, %v; want %q", utc, got.Schedule, err, want)
		}
	}
}

func TestPoolWithoutMatchKeepsNothing(t *testing.T) {
	got, err := Pool{Schedule: []PoolSchedule{{Name: "x", Cron: "* 8 * * *", Hot: 3}}}.Target(time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC))
	if err != nil || got != (PoolTarget{}) {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestWindowDayRules(t *testing.T) {
	for _, tc := range []struct {
		expr, when string
		want       bool
	}{
		{"* * 13 * 5", "2026-03-13 10:00", true},
		{"* * 13 * 5", "2026-03-20 10:00", true},
		{"* * 13 * 5", "2026-04-13 10:00", true},
		{"* * 13 * 5", "2026-03-18 10:00", false},
		{"* * * * 7", "2026-03-01 10:00", true},
		{"* * * * 5-7", "2026-03-01 10:00", true},
		{"* */6 * * *", "2026-03-01 12:10", true},
		{"* */6 * * *", "2026-03-01 13:10", false},
		{"0-29 9 * jan,mar *", "2026-03-01 09:29", true},
		{"0-29 9 * jan,mar *", "2026-03-01 09:30", false},
		{"0-29 9 * jan,mar *", "2026-02-01 09:29", false},
	} {
		w, err := ParseWindow(tc.expr)
		if err != nil {
			t.Fatal(err)
		}
		if got := w.Contains(at(t, "UTC", tc.when)); got != tc.want {
			t.Errorf("%q at %s = %v", tc.expr, tc.when, got)
		}
	}
	for _, bad := range []string{"", "* * * *", "* * * * * *", "60 * * * *", "* 24 * * *", "* * 0 * *", "* * * 13 *", "* * * * 8", "* 9-8 * * *", "*/0 * * * *", "x * * * *", "@daily", "* -1 * * *", "* +1 * * *", "*,, * * * *"} {
		if _, err := ParseWindow(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestPoolValidation(t *testing.T) {
	for pool, want := range map[string]string{
		`  p: {runner: ghost}`:                                                    "unknown runner",
		`  p: {runner: big, predictive: true}`:                                    "predictive",
		`  p: {runner: sticky}`:                                                   "sticky",
		`  p: {runner: auto}`:                                                     "autoSize",
		`  p: {runner: spotty, schedule: [{name: d, stopped: 1}]}`:                "spot: required",
		`  p: {runner: win, schedule: [{name: d, stopped: 1}]}`:                   "Windows",
		`  p: {runner: big, timezone: Mars/Base}`:                                 "IANA",
		`  p: {runner: big, timezone: Local}`:                                     "IANA",
		`  p: {runner: big, schedule: [{name: d, hot: -1}]}`:                      "negative",
		`  p: {runner: big, schedule: [{name: d, hot: 40, stopped: 11}]}`:         "more than 50",
		`  p: {runner: big, schedule: [{name: a}, {name: b}]}`:                    "must be the last",
		`  p: {runner: big, schedule: [{name: a, cron: "* 8 * * *"}, {name: a}]}`: "two schedule entries",
		`  p: {runner: big, schedule: [{name: a, cron: "0 8 * * 1-5"}]}`:          "only 1 min",
		`  p: {runner: big, schedule: [{name: a, cron: "*/5 * * * *"}]}`:          "only 1 min",
		`  p: {runner: big, schedule: [{name: a, cron: "nope"}]}`:                 "5 fields",
		`  a/b: {runner: big}`:                                                    "invalid name",
	} {
		_, err := loadPool(t, pool)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", pool, err, want)
		}
	}
	for _, ok := range []string{
		`  p: {runner: big}`,
		`  p: {runner: spotty, schedule: [{name: d, hot: 1}]}`,
		`  p: {runner: win, schedule: [{name: d, hot: 1}]}`,
		`  p: {runner: big, schedule: [{cron: "0-14 8 * * *", hot: 1}, {hot: 50}]}`,
	} {
		if _, err := loadPool(t, ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
}

func TestResolvePool(t *testing.T) {
	c, err := loadPool(t, `  fast: {runner: big}`)
	if err != nil {
		t.Fatal(err)
	}
	s := &labels.JobSpec{Pool: "fast", Spot: labels.SpotPreferred}
	if err := c.Resolve(s); err != nil {
		t.Fatal(err)
	}
	if s.Runner != "big" || s.CPU.Min != 4 || s.RAMGiB.Min != 16 || s.Pool != "fast" {
		t.Fatalf("spec = %+v", s)
	}
	if err := c.Resolve(&labels.JobSpec{Pool: "ghost"}); err == nil || !strings.Contains(err.Error(), `unknown pool "ghost"`) {
		t.Fatalf("err = %v", err)
	}
	if err := c.Resolve(&labels.JobSpec{Pool: "fast", Runner: "win"}); err == nil {
		t.Fatal("mismatched runner accepted")
	}
}

func TestImportRunsOnPoolSchedules(t *testing.T) {
	c, warns, err := ImportRunsOn(strings.NewReader(`
runners:
  big: {cpu: 4}
pools:
  fast:
    env: production
    runner: big
    timezone: Europe/Madrid
    schedule:
      - name: work
        match: {day: [monday, tuesday, wednesday, friday], time: ["08:30", "18:00"]}
        hot: 3
        stopped: 2
      - name: overnight
        match: {day: [saturday], time: ["22:00", "06:00"]}
        hot: 1
      - name: weekend
        match: {day: [saturday, sunday]}
        hot: 1
      - name: default
        hot: 0
        stopped: 1
  odd:
    runner: big
    timezone: Mars/Base
    schedule:
      - {name: only, match: {time: ["09:05", "10:10"]}, hot: 1}
      - {name: month, match: {month: [june]}, hot: 1}
      - {name: hours, match: {time: ["09:00", "10:30"]}, hot: 1}
`))
	if err != nil {
		t.Fatal(err)
	}
	want := []PoolSchedule{
		{Name: "work", Cron: "30-59 8 * * 1-3,5", Hot: 3, Stopped: 2},
		{Name: "work-2", Cron: "* 9-17 * * 1-3,5", Hot: 3, Stopped: 2},
		{Name: "weekend", Cron: "* * * * 6-7", Hot: 1},
		{Name: "default", Stopped: 1},
	}
	if got := c.Pools["fast"]; got.Timezone != "Europe/Madrid" || !slices.Equal(got.Schedule, want) {
		t.Fatalf("fast = %+v", got)
	}
	want = []PoolSchedule{{Name: "hours", Cron: "* 9 * * *", Hot: 1}, {Name: "hours-2", Cron: "0-29 10 * * *", Hot: 1}}
	if got := c.Pools["odd"]; got.Timezone != "" || !slices.Equal(got.Schedule, want) {
		t.Fatalf("odd = %+v", got)
	}
	all := strings.Join(warns, "\n")
	for _, w := range []string{`env "production"`, `"overnight" skipped`, "crosses midnight", `"only" skipped`, "match month", "Mars/Base", "no default schedule"} {
		if !strings.Contains(all, w) {
			t.Errorf("missing warning %q in:\n%s", w, all)
		}
	}
	got, err := c.Pools["fast"].Target(at(t, "Europe/Madrid", "2026-03-04 08:30"))
	if err != nil || got.Hot != 3 {
		t.Fatalf("target = %+v, %v", got, err)
	}
}

func TestImportRunsOnDropsStoppedWindowsStandbys(t *testing.T) {
	c, warns, err := ImportRunsOn(strings.NewReader("runners: {w: {cpu: 4, image: windows25-full-x64}}\npools: {w: {runner: w, schedule: [{name: default, hot: 1, stopped: 2}]}}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if s := c.Pools["w"].Schedule[0]; s.Hot != 1 || s.Stopped != 0 || !strings.Contains(strings.Join(warns, "\n"), "do not work on Windows") {
		t.Fatalf("schedule %+v, warnings %v", s, warns)
	}
}

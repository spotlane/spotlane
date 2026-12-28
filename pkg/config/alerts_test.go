package config

import (
	"slices"
	"strings"
	"testing"
)

func TestAlerts(t *testing.T) {
	c, err := Load(strings.NewReader("version: 1\nalerts:\n  mute: [pool_failing]\n  dailyBudgetUsd: 25.5\n  budgetThresholds: [100, 50, 100]\n  costReport: weekly\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !c.Alerts.Muted(AlertPoolFailing) || c.Alerts.Muted(AlertBudget) || c.Alerts.DailyBudgetUSD != 25.5 || c.Alerts.CostReport != ReportWeekly {
		t.Fatalf("%+v", c.Alerts)
	}
	if got := c.Alerts.Thresholds(); !slices.Equal(got, []int{50, 100}) {
		t.Fatalf("thresholds %v", got)
	}
	if got := (Alerts{}).Thresholds(); !slices.Equal(got, []int{80, 100}) {
		t.Fatalf("default thresholds %v", got)
	}
}

func TestAlertsRejected(t *testing.T) {
	for name, body := range map[string]string{
		"unknown kind":    "mute: [nope]",
		"negative budget": "dailyBudgetUsd: -1",
		"not a number":    "dailyBudgetUsd: .nan",
		"infinite":        "dailyBudgetUsd: .inf",
		"zero threshold":  "{dailyBudgetUsd: 5, budgetThresholds: [0]}",
		"unknown report":  "costReport: hourly",
		"unknown field":   "slack: x",
	} {
		t.Run(name, func(t *testing.T) {
			if !strings.HasPrefix(body, "{") {
				body = "{" + body + "}"
			}
			if _, err := Load(strings.NewReader("version: 1\nalerts: " + body + "\n")); err == nil {
				t.Fatal("accepted")
			}
		})
	}
}

func TestBudgetTurnedOffKeepsThresholds(t *testing.T) {
	for _, budget := range []string{"", "  dailyBudgetUsd: 0\n"} {
		if _, err := Load(strings.NewReader("version: 1\nalerts:\n" + budget + "  budgetThresholds: [80, 100]\n")); err != nil {
			t.Errorf("%q: %v", budget, err)
		}
	}
}

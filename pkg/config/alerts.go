package config

import (
	"fmt"
	"math"
	"slices"
)

const (
	AlertJobNotStarted  = "job_not_started"
	AlertJobInterrupted = "job_interrupted"
	AlertJobTimeout     = "job_timeout"
	AlertPoolFailing    = "pool_failing"
	AlertControlPlane   = "control_plane"
	AlertBudget         = "budget"

	ReportDaily   = "daily"
	ReportWeekly  = "weekly"
	ReportMonthly = "monthly"

	maxBudgetPercent = 1000
)

var (
	AlertKinds  = []string{AlertJobNotStarted, AlertJobInterrupted, AlertJobTimeout, AlertPoolFailing, AlertControlPlane, AlertBudget}
	CostReports = []string{ReportDaily, ReportWeekly, ReportMonthly}

	defaultBudgetThresholds = []int{80, 100}
)

type Alerts struct {
	Mute             []string `yaml:"mute,omitempty" json:"mute,omitempty"`
	DailyBudgetUSD   float64  `yaml:"dailyBudgetUsd,omitempty" json:"dailyBudgetUsd,omitempty"`
	BudgetThresholds []int    `yaml:"budgetThresholds,omitempty" json:"budgetThresholds,omitempty"`
	CostReport       string   `yaml:"costReport,omitempty" json:"costReport,omitempty"`
}

func (a Alerts) Muted(kind string) bool { return slices.Contains(a.Mute, kind) }

func (a Alerts) Thresholds() []int {
	if len(a.BudgetThresholds) == 0 {
		return slices.Clone(defaultBudgetThresholds)
	}
	out := slices.Clone(a.BudgetThresholds)
	slices.Sort(out)
	return slices.Compact(out)
}

func (a Alerts) validate() error {
	for _, k := range a.Mute {
		if !slices.Contains(AlertKinds, k) {
			return fmt.Errorf("mute: unknown alert %q (want one of %v)", k, AlertKinds)
		}
	}
	if a.DailyBudgetUSD < 0 || math.IsNaN(a.DailyBudgetUSD) || math.IsInf(a.DailyBudgetUSD, 0) {
		return fmt.Errorf("dailyBudgetUsd must be 0 or more")
	}
	if len(a.BudgetThresholds) > 0 && a.DailyBudgetUSD == 0 {
		return fmt.Errorf("budgetThresholds needs dailyBudgetUsd")
	}
	for _, t := range a.BudgetThresholds {
		if t < 1 || t > maxBudgetPercent {
			return fmt.Errorf("budgetThresholds: %d is not a percentage between 1 and %d", t, maxBudgetPercent)
		}
	}
	if a.CostReport != "" && !slices.Contains(CostReports, a.CostReport) {
		return fmt.Errorf("costReport must be one of %v", CostReports)
	}
	return nil
}

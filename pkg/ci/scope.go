package ci

import "context"

type Scope struct {
	Ref     string `json:"ref,omitempty"`
	Default string `json:"default,omitempty"`
	Trusted bool   `json:"trusted,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

type Scoper interface {
	Scope(ctx context.Context, ev *JobEvent) (*Scope, error)
}

type RunVerifier interface {
	RanInRun(ctx context.Context, ev *JobEvent, runner map[string]string) (bool, error)
}

func BranchRef(name string) string { return "branch/" + name }

func TagRef(name string) string { return "tag/" + name }

func ChangeRef(id string) string { return "change/" + id }

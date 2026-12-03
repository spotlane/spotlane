package ci

import (
	"context"
	"errors"
	"net/http"
	"time"
)

type Name string

const (
	GitHub    Name = "github"
	GitLab    Name = "gitlab"
	Buildkite Name = "buildkite"
)

type JobEvent struct {
	CI         Name      `json:"ci"`
	JobID      string    `json:"jobId"`
	RunID      string    `json:"runId"`
	JobName    string    `json:"jobName"`
	Repo       string    `json:"repo"`
	Org        string    `json:"org"`
	Labels     []string  `json:"labels"`
	ReceivedAt time.Time `json:"receivedAt"`

	InstallationID int64 `json:"installationId,omitempty"`
}

type AgentBootstrap struct {
	CI      Name              `json:"ci"`
	Command []string          `json:"command"`
	Env     map[string]string `json:"env"`
	Expires time.Time         `json:"expires"`
}

var (
	ErrIgnore         = errors.New("ci: event ignored")
	ErrBadSignature   = errors.New("ci: bad webhook signature")
	ErrNotImplemented = errors.New("ci: not implemented")
)

type Provider interface {
	Name() Name
	ParseWebhook(r *http.Request) (*JobEvent, error)
	Bootstrap(ctx context.Context, ev *JobEvent) (*AgentBootstrap, error)
}

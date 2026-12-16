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

type EventKind string

const (
	EventQueued    EventKind = "queued"
	EventWaiting   EventKind = "waiting"
	EventStarted   EventKind = "started"
	EventCompleted EventKind = "completed"
)

type JobEvent struct {
	CI         Name      `json:"ci"`
	Kind       EventKind `json:"kind,omitempty"`
	DeliveryID string    `json:"deliveryId,omitempty"`
	JobID      string    `json:"jobId"`
	RunID      string    `json:"runId"`
	JobName    string    `json:"jobName"`
	Repo       string    `json:"repo"`
	Org        string    `json:"org"`
	Labels     []string  `json:"labels"`
	ReceivedAt time.Time `json:"receivedAt"`

	InstallationID int64  `json:"installationId,omitempty"`
	ProjectID      string `json:"projectId,omitempty"`
	RunNumber      string `json:"runNumber,omitempty"`
	Conclusion     string `json:"conclusion,omitempty"`
	RunnerName     string `json:"runnerName,omitempty"`
	RunAttempt     int    `json:"runAttempt,omitempty"`

	OS   string `json:"os,omitempty"`
	Arch string `json:"arch,omitempty"`
}

func (e *JobEvent) IsQueued() bool { return e.Kind == "" || e.Kind == EventQueued }

type AgentBootstrap struct {
	CI           Name              `json:"ci"`
	Command      []string          `json:"command"`
	Env          map[string]string `json:"env"`
	RunnerURL    string            `json:"runnerUrl,omitempty"`
	RunnerSHA256 string            `json:"runnerSha256,omitempty"`
	Expires      time.Time         `json:"expires"`
	Cleanup      map[string]string `json:"cleanup,omitempty"`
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

type Cleaner interface {
	Cleanup(ctx context.Context, ev *JobEvent, ref map[string]string) error
}

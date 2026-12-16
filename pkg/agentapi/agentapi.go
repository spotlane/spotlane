package agentapi

import (
	"errors"
	"fmt"
	"time"

	"github.com/spotlane/spotlane/pkg/ci"
)

const (
	PathBootstrap = "/agent/v1/bootstrap"
	PathEvents    = "/agent/v1/events"
	PathTelemetry = "/agent/v1/telemetry"

	HeaderIdentity = "X-Spotlane-Instance-Identity"
	HeaderFeatures = "X-Spotlane-Agent-Features"

	FeatureCache  = "cache"
	FeatureSticky = "sticky"
	FeatureTmpfs  = "tmpfs"

	MaxTelemetryBatch = 120
)

type Bootstrap struct {
	CI             ci.Name           `json:"ci"`
	JobKey         string            `json:"jobKey"`
	Command        []string          `json:"command"`
	Env            map[string]string `json:"env"`
	RunnerURL      string            `json:"runnerUrl,omitempty"`
	RunnerSHA256   string            `json:"runnerSha256,omitempty"`
	TimeoutSeconds int64             `json:"timeoutSeconds"`
	Expires        time.Time         `json:"expires"`
	Info           *JobInfo          `json:"info,omitempty"`
	Tmpfs          bool              `json:"tmpfs,omitempty"`
	Sticky         *StickyDisk       `json:"sticky,omitempty"`
	Cache          *Cache            `json:"cache,omitempty"`
}

type StickyDisk struct {
	Name     string `json:"name"`
	SizeGiB  int    `json:"sizeGiB"`
	Device   string `json:"device"`
	Restored bool   `json:"restored,omitempty"`
	Save     bool   `json:"save,omitempty"`
}

type Cache struct {
	URL   string `json:"url"`
	Token string `json:"token,omitempty"`
}

type JobInfo struct {
	Spec         string    `json:"spec,omitempty"`
	AutoSize     bool      `json:"autoSize,omitempty"`
	Cloud        string    `json:"cloud,omitempty"`
	Region       string    `json:"region,omitempty"`
	Zone         string    `json:"zone,omitempty"`
	InstanceType string    `json:"instanceType,omitempty"`
	VCPU         int       `json:"vcpu,omitempty"`
	RAMGiB       float64   `json:"ramGiB,omitempty"`
	Arch         string    `json:"arch,omitempty"`
	Spot         *bool     `json:"spot,omitempty"`
	PricePerHour float64   `json:"pricePerHour,omitempty"`
	EstSeconds   int64     `json:"estSeconds,omitempty"`
	Image        string    `json:"image,omitempty"`
	DiskGiB      int       `json:"diskGiB,omitempty"`
	Reasons      []string  `json:"reasons,omitempty"`
	Warnings     []string  `json:"warnings,omitempty"`
	JobURL       string    `json:"jobUrl,omitempty"`
	Attempt      int       `json:"attempt,omitempty"`
	QueuedAt     time.Time `json:"queuedAt,omitzero"`
}

func (b *Bootstrap) Validate(now time.Time) error {
	switch {
	case b.CI == "":
		return errors.New("agentapi: bootstrap missing ci")
	case len(b.Command) == 0:
		return errors.New("agentapi: bootstrap missing command")
	case b.TimeoutSeconds <= 0:
		return errors.New("agentapi: bootstrap timeoutSeconds must be positive")
	case b.RunnerURL != "" && len(b.RunnerSHA256) != 64:
		return errors.New("agentapi: runner download requires a sha256 checksum")
	case !b.Expires.IsZero() && now.After(b.Expires):
		return fmt.Errorf("agentapi: bootstrap expired at %s", b.Expires)
	}
	return nil
}

func (b *Bootstrap) Timeout() time.Duration {
	return time.Duration(b.TimeoutSeconds) * time.Second
}

type EventKind string

const (
	EventStarted     EventKind = "started"
	EventHeartbeat   EventKind = "heartbeat"
	EventFinished    EventKind = "finished"
	EventInterrupted EventKind = "interrupted"
)

const (
	ReasonTimeout    = "timeout"
	ReasonTerminated = "terminated"
	ReasonSetup      = "setup"
	ReasonBootstrap  = "bootstrap"
	ReasonExec       = "exec"

	ExitNotStarted = -1
)

type Event struct {
	Kind     EventKind `json:"kind"`
	At       time.Time `json:"at"`
	ExitCode *int      `json:"exitCode,omitempty"`
	Reason   string    `json:"reason,omitempty"`

	StickyClean bool `json:"stickyClean,omitempty"`

	Seq int64 `json:"seq"`
}

func (e *Event) Validate() error {
	switch e.Kind {
	case EventStarted, EventHeartbeat, EventInterrupted:
	case EventFinished:
		if e.ExitCode == nil {
			return errors.New("agentapi: finished event requires exitCode")
		}
	default:
		return fmt.Errorf("agentapi: unknown event kind %q", e.Kind)
	}
	if e.At.IsZero() {
		return errors.New("agentapi: event time required")
	}
	return nil
}

type Sample struct {
	At         time.Time `json:"at"`
	CPUPct     float64   `json:"cpuPct"`
	MemBytes   uint64    `json:"memBytes"`
	MemTotal   uint64    `json:"memTotal"`
	DiskBytes  uint64    `json:"diskBytes"`
	NetRxBytes uint64    `json:"netRxBytes"`
	NetTxBytes uint64    `json:"netTxBytes"`
}

type Telemetry struct {
	Samples []Sample `json:"samples"`
}

func (t *Telemetry) Validate() error {
	if len(t.Samples) == 0 || len(t.Samples) > MaxTelemetryBatch {
		return fmt.Errorf("agentapi: telemetry batch must have 1..%d samples, got %d", MaxTelemetryBatch, len(t.Samples))
	}
	for _, s := range t.Samples {
		if s.CPUPct < 0 || s.CPUPct > 100 {
			return fmt.Errorf("agentapi: cpuPct out of range: %v", s.CPUPct)
		}
	}
	return nil
}

type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

package ci

import (
	"context"
	"time"
)

type LostJob struct {
	Event        *JobEvent
	At           time.Time
	StoppedJobID string
}

type RerunState string

const (
	RerunWaiting RerunState = "waiting"
	RerunStuck   RerunState = "stuck"
	RerunReady   RerunState = "ready"
	RerunDone    RerunState = "done"
	RerunSkipped RerunState = "skipped"
	RerunDenied  RerunState = "denied"
)

type RerunCheck struct {
	State      RerunState
	Reason     string
	JobID      string
	JobName    string
	RunAttempt int
	NewJobID   string
}

type Rerunner interface {
	CheckRerun(ctx context.Context, lost LostJob) (RerunCheck, error)
	Rerun(ctx context.Context, lost LostJob, ready RerunCheck) (RerunCheck, error)
}

type Stopper interface {
	StopJob(ctx context.Context, lost LostJob, stuck RerunCheck) error
}

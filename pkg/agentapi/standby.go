package agentapi

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	PathStandby = "/agent/v1/standby"

	PoolTokenPrefix = "pool_"

	StandbyProtocol = 1

	MinStandbyPoll     = time.Second
	DefaultStandbyPoll = 5 * time.Second
	MaxStandbyPoll     = time.Minute

	maxStandbyField = 512
)

type StandbyReport struct {
	Protocol     int    `json:"protocol"`
	AgentVersion string `json:"agentVersion,omitempty"`
	ImageVersion string `json:"imageVersion,omitempty"`
	Prepared     bool   `json:"prepared,omitempty"`
	Error        string `json:"error,omitempty"`
}

type StandbyAction string

const (
	StandbyWait    StandbyAction = "wait"
	StandbyPrepare StandbyAction = "prepare"
	StandbyRun     StandbyAction = "run"
	StandbyExit    StandbyAction = "exit"
)

type StandbyOrder struct {
	Action      StandbyAction `json:"action"`
	PollSeconds int           `json:"pollSeconds,omitempty"`
	Token       string        `json:"token,omitempty"`
	Reason      string        `json:"reason,omitempty"`
}

func IsPoolToken(token string) bool { return strings.HasPrefix(token, PoolTokenPrefix) }

func (r *StandbyReport) Validate() error {
	if r.Protocol < 1 {
		return errors.New("agentapi: standby report requires protocol")
	}
	for name, v := range map[string]string{"agentVersion": r.AgentVersion, "imageVersion": r.ImageVersion, "error": r.Error} {
		if len(v) > maxStandbyField {
			return fmt.Errorf("agentapi: standby %s longer than %d bytes", name, maxStandbyField)
		}
	}
	return nil
}

func (r *StandbyReport) SetError(err error) {
	r.Error = ""
	if err != nil {
		r.Error = strings.ToValidUTF8(err.Error()[:min(len(err.Error()), maxStandbyField)], "")
	}
}

func (o *StandbyOrder) Validate() error {
	if o.Action == StandbyRun && (o.Token == "" || IsPoolToken(o.Token)) {
		return errors.New("agentapi: standby run order requires a one-job token")
	}
	return nil
}

func (o *StandbyOrder) Poll() time.Duration {
	if o.PollSeconds <= 0 {
		return DefaultStandbyPoll
	}
	if o.PollSeconds >= int(MaxStandbyPoll/time.Second) {
		return MaxStandbyPoll
	}
	return max(time.Duration(o.PollSeconds)*time.Second, MinStandbyPoll)
}

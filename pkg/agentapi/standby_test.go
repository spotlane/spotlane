package agentapi

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestStandbyOrderPollIsClamped(t *testing.T) {
	for in, want := range map[int]time.Duration{-1: DefaultStandbyPoll, 0: DefaultStandbyPoll, 1: time.Second, 20: 20 * time.Second, 60: time.Minute, 1 << 40: time.Minute} {
		if got := (&StandbyOrder{PollSeconds: in}).Poll(); got != want {
			t.Errorf("%d: %s, want %s", in, got, want)
		}
	}
}

func TestStandbyReportValidate(t *testing.T) {
	r := StandbyReport{Protocol: 1}
	r.SetError(errors.New(strings.Repeat("é", 600)))
	if err := r.Validate(); err != nil || r.Error == "" {
		t.Fatalf("%v %q", err, r.Error)
	}
	if r.SetError(nil); r.Error != "" {
		t.Fatal("error not cleared")
	}
	if (&StandbyReport{}).Validate() == nil || (&StandbyReport{Protocol: 1, AgentVersion: strings.Repeat("x", 513)}).Validate() == nil {
		t.Fatal("invalid report accepted")
	}
}

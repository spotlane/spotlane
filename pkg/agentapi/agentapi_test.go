package agentapi

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestBootstrapValidate(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	ok := Bootstrap{CI: "github", Command: []string{"run.sh", "--jitconfig", "x"}, TimeoutSeconds: 3600, Expires: now.Add(time.Minute)}
	if err := ok.Validate(now); err != nil {
		t.Fatal(err)
	}
	if ok.Timeout() != time.Hour {
		t.Fatalf("Timeout() = %v", ok.Timeout())
	}
	for name, b := range map[string]Bootstrap{
		"no ci":       {Command: []string{"x"}, TimeoutSeconds: 1},
		"no command":  {CI: "github", TimeoutSeconds: 1},
		"no timeout":  {CI: "github", Command: []string{"x"}},
		"neg timeout": {CI: "github", Command: []string{"x"}, TimeoutSeconds: -5},
		"no checksum": {CI: "github", Command: []string{"x"}, RunnerURL: "https://x", TimeoutSeconds: 1},
		"expired":     {CI: "github", Command: []string{"x"}, TimeoutSeconds: 1, Expires: now.Add(-time.Second)},
	} {
		if err := b.Validate(now); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

func TestEventValidate(t *testing.T) {
	zero := 0
	at := time.Now()
	for _, e := range []Event{{Kind: EventStarted, At: at}, {Kind: EventFinished, At: at, ExitCode: &zero}, {Kind: EventInterrupted, At: at, Reason: "spot"}} {
		if err := e.Validate(); err != nil {
			t.Errorf("%s: %v", e.Kind, err)
		}
	}
	for _, e := range []Event{{Kind: EventFinished, At: at}, {Kind: "bogus", At: at}, {Kind: EventStarted}} {
		if err := e.Validate(); err == nil {
			t.Errorf("%+v: expected error", e)
		}
	}
}

func TestTelemetryValidate(t *testing.T) {
	if err := (&Telemetry{}).Validate(); err == nil {
		t.Error("empty batch must fail")
	}
	big := Telemetry{Samples: make([]Sample, MaxTelemetryBatch+1)}
	if err := big.Validate(); err == nil {
		t.Error("oversized batch must fail")
	}
	if err := (&Telemetry{Samples: []Sample{{CPUPct: -1}}}).Validate(); err == nil {
		t.Error("negative cpu must fail")
	}
	if err := (&Telemetry{Samples: []Sample{{CPUPct: 100.5}}}).Validate(); err == nil {
		t.Error("cpu above 100 must fail")
	}
	if err := (&Telemetry{Samples: []Sample{{CPUPct: 100}}}).Validate(); err != nil {
		t.Error(err)
	}
}

func TestWireFormatIsStable(t *testing.T) {
	code := 1
	b, _ := json.Marshal(Event{Kind: EventFinished, At: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), ExitCode: &code, Seq: 3})
	want := `{"kind":"finished","at":"2026-01-01T00:00:00Z","exitCode":1,"seq":3}`
	if string(b) != want {
		t.Fatalf("wire format changed:\n got  %s\n want %s", b, want)
	}
	bb, _ := json.Marshal(Bootstrap{CI: "github", JobKey: "k", Command: []string{"run.sh"}, TimeoutSeconds: 3600})
	wantB := `{"ci":"github","jobKey":"k","command":["run.sh"],"env":null,"timeoutSeconds":3600,"expires":"0001-01-01T00:00:00Z"}`
	if string(bb) != wantB {
		t.Fatalf("bootstrap wire format changed:\n got  %s\n want %s", bb, wantB)
	}
	if !strings.HasPrefix(PathBootstrap, "/agent/v1/") {
		t.Fatal("agent API must stay versioned")
	}
}

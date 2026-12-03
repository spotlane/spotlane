package cloud

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/spotlane/spotlane/pkg/agentapi"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	azureMetadataHeader       = "Metadata"
	azureIMDSAPIVersion       = "2025-04-07"
	azureEventsAPIVersion     = "2020-07-01"
	azureNamePath             = "/metadata/instance/compute/name"
	azureAttestedPath         = "/metadata/attested/document"
	azureScheduledEventsPath  = "/metadata/scheduledevents"
	azurePollInterval         = time.Second
	azureMaxResponseBytes     = 256 << 10
	azureEventPreempt         = "Preempt"
	azureAttestationEncodingP = "pkcs7"
)

type azureProvider struct {
	opts Options

	mu   sync.Mutex
	name string
}

func newAzure(opts Options) *azureProvider { return &azureProvider{opts: opts} }

func (a *azureProvider) Name() string { return Azure }

func (a *azureProvider) get(ctx context.Context, path string, q url.Values) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.opts.Endpoints.Azure+path+"?"+q.Encode(), nil)
	if err != nil {
		return nil, fmt.Errorf("cloud: azure: %w", err)
	}
	req.Header.Set(azureMetadataHeader, "true")
	body, _, err := do(a.opts.HTTP, req, azureMaxResponseBytes)
	return body, err
}

func (a *azureProvider) vmName(ctx context.Context) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.name != "" {
		return a.name
	}
	body, err := a.get(ctx, azureNamePath, url.Values{"api-version": {azureIMDSAPIVersion}, "format": {"text"}})
	if err == nil {
		a.name = strings.TrimSpace(string(body))
	}
	return a.name
}

func (a *azureProvider) probe(ctx context.Context) bool {
	return a.vmName(ctx) != ""
}

type azureAttested struct {
	Encoding  string `json:"encoding"`
	Signature string `json:"signature"`
}

func (a *azureProvider) Identity(ctx context.Context, _ string) (agentapi.Identity, error) {
	body, err := a.get(ctx, azureAttestedPath, url.Values{"api-version": {azureIMDSAPIVersion}})
	if err != nil {
		return agentapi.Identity{}, err
	}
	var d azureAttested
	if err := json.Unmarshal(body, &d); err != nil {
		return agentapi.Identity{}, fmt.Errorf("cloud: azure: attested document: %w", err)
	}
	if d.Signature == "" || (d.Encoding != "" && d.Encoding != azureAttestationEncodingP) {
		return agentapi.Identity{}, fmt.Errorf("cloud: azure: unexpected attested document encoding %q", d.Encoding)
	}
	return agentapi.Identity{Cloud: Azure, Signature: d.Signature}, nil
}

type azureScheduledEvents struct {
	DocumentIncarnation int          `json:"DocumentIncarnation"`
	Events              []azureEvent `json:"Events"`
}

type azureEvent struct {
	EventID     string   `json:"EventId"`
	EventType   string   `json:"EventType"`
	EventStatus string   `json:"EventStatus"`
	Resources   []string `json:"Resources"`
	NotBefore   string   `json:"NotBefore"`
	Description string   `json:"Description"`
}

func (a *azureProvider) WatchInterruption(ctx context.Context, notify func(Notice)) {
	t := a.opts.Clock.NewTicker(azurePollInterval)
	defer t.Stop()
	seen := map[string]bool{}
	q := url.Values{"api-version": {azureEventsAPIVersion}}
	for {
		body, err := a.get(ctx, azureScheduledEventsPath, q)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			a.opts.Logger.Warn("azure scheduled events poll failed", "err", err)
		} else {
			var doc azureScheduledEvents
			if err := json.Unmarshal(body, &doc); err != nil {
				a.opts.Logger.Warn("azure scheduled events decode failed", "err", err)
			}
			name := a.vmName(ctx)
			for _, ev := range doc.Events {
				if name != "" && len(ev.Resources) > 0 && !slices.Contains(ev.Resources, name) {
					continue
				}
				switch ev.EventType {
				case azureEventPreempt:
					notify(Notice{Cloud: Azure, Kind: "preempt", Detail: "azure scheduled event Preempt " + ev.EventID + " not before " + ev.NotBefore})
					return
				default:
					if !seen[ev.EventID] {
						seen[ev.EventID] = true
						a.opts.Logger.Warn("azure scheduled event", "type", ev.EventType, "status", ev.EventStatus, "id", ev.EventID, "notBefore", ev.NotBefore)
					}
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C():
		}
	}
}

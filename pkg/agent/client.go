package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/spotlane/spotlane/pkg/agent/retry"
	"github.com/spotlane/spotlane/pkg/agentapi"
)

const maxControlPlaneResponse = 1 << 20

var ErrControlPlane = errors.New("agent: control plane error")

type HTTPError struct {
	Status  int
	Code    string
	Message string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("agent: control plane status %d: %s %s", e.Status, e.Code, e.Message)
}

func (e *HTTPError) Unwrap() error { return ErrControlPlane }

func (e *HTTPError) Retryable() bool {
	return e.Status >= 500 || e.Status == http.StatusTooManyRequests || e.Status == http.StatusRequestTimeout
}

type Client struct {
	BaseURL   string
	Token     string
	HTTP      *http.Client
	Identity  func(ctx context.Context) string
	UserAgent string
}

func (c *Client) newRequest(ctx context.Context, method, path string, body any) (*http.Request, error) {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("agent: %w", err)
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, r)
	if err != nil {
		return nil, fmt.Errorf("agent: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set(agentapi.HeaderFeatures, strings.Join([]string{agentapi.FeatureCache, agentapi.FeatureSticky, agentapi.FeatureTmpfs}, ","))
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	if c.Identity != nil {
		if id := c.Identity(ctx); id != "" {
			req.Header.Set(agentapi.HeaderIdentity, id)
		}
	}
	return req, nil
}

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	req, err := c.newRequest(ctx, method, path, in)
	if err != nil {
		return retry.Permanent(err)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("agent: %s %s: %w", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxControlPlaneResponse))
	if err != nil {
		return fmt.Errorf("agent: %s %s: %w", method, path, err)
	}
	if resp.StatusCode/100 != 2 {
		he := &HTTPError{Status: resp.StatusCode}
		var ae agentapi.Error
		if json.Unmarshal(body, &ae) == nil {
			he.Code, he.Message = ae.Code, ae.Message
		}
		if he.Retryable() {
			return he
		}
		return retry.Permanent(he)
	}
	if out != nil {
		if err := json.Unmarshal(body, out); err != nil {
			return retry.Permanent(fmt.Errorf("agent: decode %s: %w", path, err))
		}
	}
	return nil
}

func (c *Client) Bootstrap(ctx context.Context, p retry.Policy) (*agentapi.Bootstrap, error) {
	var b agentapi.Bootstrap
	err := p.Do(ctx, func(ctx context.Context) error {
		b = agentapi.Bootstrap{}
		return c.do(ctx, http.MethodGet, agentapi.PathBootstrap, nil, &b)
	})
	if err != nil {
		return nil, err
	}
	return &b, nil
}

func (c *Client) PostEvent(ctx context.Context, p retry.Policy, ev agentapi.Event) error {
	if err := ev.Validate(); err != nil {
		return err
	}
	return p.Do(ctx, func(ctx context.Context) error {
		return c.do(ctx, http.MethodPost, agentapi.PathEvents, ev, nil)
	})
}

func (c *Client) PostTelemetry(ctx context.Context, p retry.Policy, t agentapi.Telemetry) error {
	if err := t.Validate(); err != nil {
		return err
	}
	return p.Do(ctx, func(ctx context.Context) error {
		return c.do(ctx, http.MethodPost, agentapi.PathTelemetry, t, nil)
	})
}

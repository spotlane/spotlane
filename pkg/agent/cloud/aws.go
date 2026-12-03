package cloud

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/spotlane/spotlane/pkg/agentapi"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	awsTokenPath        = "/latest/api/token"
	awsTokenTTLHeader   = "X-aws-ec2-metadata-token-ttl-seconds"
	awsTokenHeader      = "X-aws-ec2-metadata-token"
	awsTokenTTL         = 6 * time.Hour
	awsDocumentPath     = "/latest/dynamic/instance-identity/document"
	awsSignaturePath    = "/latest/dynamic/instance-identity/signature"
	awsInstanceAction   = "/latest/meta-data/spot/instance-action"
	awsRebalancePath    = "/latest/meta-data/events/recommendations/rebalance"
	awsPollInterval     = 5 * time.Second
	awsMaxResponseBytes = 64 << 10
)

type awsProvider struct {
	opts Options

	mu       sync.Mutex
	token    string
	tokenExp time.Time
}

func newAWS(opts Options) *awsProvider { return &awsProvider{opts: opts} }

func (a *awsProvider) Name() string { return AWS }

func (a *awsProvider) fetchToken(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, a.opts.Endpoints.AWS+awsTokenPath, nil)
	if err != nil {
		return "", fmt.Errorf("cloud: aws: %w", err)
	}
	req.Header.Set(awsTokenTTLHeader, strconv.Itoa(int(awsTokenTTL/time.Second)))
	body, _, err := do(a.opts.HTTP, req, awsMaxResponseBytes)
	if err != nil {
		return "", err
	}
	tok := strings.TrimSpace(string(body))
	if tok == "" {
		return "", errors.New("cloud: aws: empty IMDSv2 token")
	}
	return tok, nil
}

func (a *awsProvider) probe(ctx context.Context) bool {
	tok, err := a.fetchToken(ctx)
	if err != nil {
		return false
	}
	a.mu.Lock()
	a.token, a.tokenExp = tok, a.opts.Clock.Now().Add(awsTokenTTL)
	a.mu.Unlock()
	return true
}

func (a *awsProvider) currentToken(ctx context.Context, refresh bool) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !refresh && a.token != "" && a.opts.Clock.Now().Add(time.Minute).Before(a.tokenExp) {
		return a.token, nil
	}
	tok, err := a.fetchToken(ctx)
	if err != nil {
		return "", err
	}
	a.token, a.tokenExp = tok, a.opts.Clock.Now().Add(awsTokenTTL)
	return tok, nil
}

func (a *awsProvider) get(ctx context.Context, path string) ([]byte, error) {
	for attempt := 0; attempt < 2; attempt++ {
		tok, err := a.currentToken(ctx, attempt > 0)
		if err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.opts.Endpoints.AWS+path, nil)
		if err != nil {
			return nil, fmt.Errorf("cloud: aws: %w", err)
		}
		req.Header.Set(awsTokenHeader, tok)
		body, _, err := do(a.opts.HTTP, req, awsMaxResponseBytes)
		if statusCode(err) == http.StatusUnauthorized {
			continue
		}
		return body, err
	}
	return nil, errors.New("cloud: aws: IMDSv2 token rejected")
}

func (a *awsProvider) Identity(ctx context.Context, _ string) (agentapi.Identity, error) {
	doc, err := a.get(ctx, awsDocumentPath)
	if err != nil {
		return agentapi.Identity{}, err
	}
	sig, err := a.get(ctx, awsSignaturePath)
	if err != nil {
		return agentapi.Identity{}, err
	}
	return agentapi.Identity{Cloud: AWS, Document: string(doc), Signature: strings.TrimSpace(string(sig))}, nil
}

type awsInstanceActionDoc struct {
	Action string `json:"action"`
	Time   string `json:"time"`
}

type awsRebalanceDoc struct {
	NoticeTime string `json:"noticeTime"`
}

func (a *awsProvider) WatchInterruption(ctx context.Context, notify func(Notice)) {
	t := a.opts.Clock.NewTicker(awsPollInterval)
	defer t.Stop()
	rebalanceSeen := false
	for {
		if body, err := a.get(ctx, awsInstanceAction); err == nil {
			var d awsInstanceActionDoc
			if json.Unmarshal(body, &d) == nil && d.Action != "" {
				notify(Notice{Cloud: AWS, Kind: "spot-" + d.Action, Detail: "aws spot instance-action " + d.Action + " at " + d.Time})
				return
			}
		} else if !errors.Is(err, ErrNotFound) && ctx.Err() == nil {
			a.opts.Logger.Warn("aws instance-action poll failed", "err", err)
		}
		if !rebalanceSeen {
			if body, err := a.get(ctx, awsRebalancePath); err == nil {
				var d awsRebalanceDoc
				_ = json.Unmarshal(body, &d)
				rebalanceSeen = true
				a.opts.Logger.Warn("aws rebalance recommendation received", "noticeTime", d.NoticeTime)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C():
		}
	}
}

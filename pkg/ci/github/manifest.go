package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

type Manifest struct {
	Name               string            `json:"name"`
	URL                string            `json:"url"`
	Description        string            `json:"description,omitempty"`
	HookAttributes     HookAttributes    `json:"hook_attributes"`
	RedirectURL        string            `json:"redirect_url,omitempty"`
	SetupURL           string            `json:"setup_url,omitempty"`
	Public             bool              `json:"public"`
	DefaultPermissions map[string]string `json:"default_permissions"`
	DefaultEvents      []string          `json:"default_events"`
}

type HookAttributes struct {
	URL    string `json:"url"`
	Active bool   `json:"active"`
}

type ManifestOptions struct {
	Name string

	BaseURL string

	RedirectURL string

	RepoRunners bool
	Public      bool
}

func permissions(repoRunners bool) map[string]string {
	p := map[string]string{
		"organization_self_hosted_runners": "write",
		"actions":                          "write",
		"contents":                         "read",
		"metadata":                         "read",
	}
	if repoRunners {
		p["administration"] = "write"
	}
	return p
}

func BuildManifest(o ManifestOptions) (*Manifest, error) {
	base, err := url.Parse(o.BaseURL)
	if err != nil || base.Scheme != "https" || base.Host == "" {
		return nil, fmt.Errorf("github: base URL must be an absolute https URL reachable by GitHub, got %q", o.BaseURL)
	}
	name := strings.TrimSpace(o.Name)
	if name == "" {
		name = "Spotlane"
	}
	if len(name) > 34 {
		return nil, fmt.Errorf("github: app name %q exceeds GitHub's 34 character limit", name)
	}
	root := strings.TrimRight(base.String(), "/")
	return &Manifest{
		Name:               name,
		URL:                root,
		Description:        "Ephemeral CI runners on the cheapest, fastest capacity across AWS, GCP and Azure.",
		HookAttributes:     HookAttributes{URL: root + "/webhooks/github", Active: true},
		RedirectURL:        o.RedirectURL,
		SetupURL:           root + "/settings/github",
		Public:             o.Public,
		DefaultPermissions: permissions(o.RepoRunners),
		DefaultEvents:      []string{"workflow_job"},
	}, nil
}

func NewAppURL(org, state string) string {
	u := "https://github.com/settings/apps/new"
	if org != "" {
		u = "https://github.com/organizations/" + url.PathEscape(org) + "/settings/apps/new"
	}
	return u + "?state=" + url.QueryEscape(state)
}

type AppCredentials struct {
	ID            int64  `json:"id"`
	Slug          string `json:"slug"`
	Name          string `json:"name"`
	HTMLURL       string `json:"html_url"`
	ClientID      string `json:"client_id"`
	ClientSecret  string `json:"client_secret"`
	WebhookSecret string `json:"webhook_secret"`
	PEM           string `json:"pem"`
	Owner         struct {
		Login string `json:"login"`
	} `json:"owner"`
}

func ConvertManifest(ctx context.Context, hc *http.Client, apiBase, code string) (*AppCredentials, error) {
	if code == "" {
		return nil, errors.New("github: empty manifest code")
	}
	if apiBase == "" {
		apiBase = "https://api.github.com"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		strings.TrimRight(apiBase, "/")+"/app-manifests/"+url.PathEscape(code)+"/conversions", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	res, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode != http.StatusCreated {
		return nil, fmt.Errorf("github: manifest conversion failed: %s: %s", res.Status, strings.TrimSpace(string(body)))
	}
	var creds AppCredentials
	if err := json.Unmarshal(body, &creds); err != nil {
		return nil, fmt.Errorf("github: decode manifest conversion: %w", err)
	}
	return &creds, nil
}

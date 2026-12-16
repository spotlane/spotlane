package github

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBuildManifest(t *testing.T) {
	m, err := BuildManifest(ManifestOptions{Name: "Spotlane (acme)", BaseURL: "https://spotlane.acme.dev/", RedirectURL: "http://127.0.0.1:5555/callback"})
	if err != nil {
		t.Fatal(err)
	}
	if m.HookAttributes.URL != "https://spotlane.acme.dev/webhooks/github" || !m.HookAttributes.Active {
		t.Errorf("hook: %+v", m.HookAttributes)
	}
	if m.DefaultPermissions["actions"] != "write" {
		t.Errorf("reruns need actions: write, got %v", m.DefaultPermissions)
	}
	if m.DefaultPermissions["organization_self_hosted_runners"] != "write" || m.DefaultPermissions["metadata"] != "read" {
		t.Errorf("perms: %v", m.DefaultPermissions)
	}
	if _, ok := m.DefaultPermissions["administration"]; ok {
		t.Error("administration must only be requested for repo-level runners")
	}
	if len(m.DefaultEvents) != 1 || m.DefaultEvents[0] != "workflow_job" {
		t.Errorf("events: %v", m.DefaultEvents)
	}

	m, _ = BuildManifest(ManifestOptions{BaseURL: "https://x.dev", RepoRunners: true})
	if m.DefaultPermissions["administration"] != "write" || m.Name != "Spotlane" {
		t.Errorf("repo runners: %+v", m)
	}

	for _, bad := range []string{"", "http://insecure.dev", "spotlane.dev", "https://"} {
		if _, err := BuildManifest(ManifestOptions{BaseURL: bad}); err == nil {
			t.Errorf("%q: expected error", bad)
		}
	}
	if _, err := BuildManifest(ManifestOptions{BaseURL: "https://x.dev", Name: strings.Repeat("a", 35)}); err == nil {
		t.Error("expected name length error")
	}
}

func TestNewAppURL(t *testing.T) {
	if got := NewAppURL("acme", "s t"); got != "https://github.com/organizations/acme/settings/apps/new?state=s+t" {
		t.Error(got)
	}
	if got := NewAppURL("", "x"); got != "https://github.com/settings/apps/new?state=x" {
		t.Error(got)
	}
}

func TestConvertManifest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/app-manifests/abc/conversions" {
			http.Error(w, "nope", http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte(`{"id":1,"slug":"spotlane-acme","webhook_secret":"w","pem":"-----BEGIN","owner":{"login":"acme"}}`))
	}))
	defer srv.Close()

	c, err := ConvertManifest(context.Background(), srv.Client(), srv.URL, "abc")
	if err != nil {
		t.Fatal(err)
	}
	if c.ID != 1 || c.Slug != "spotlane-acme" || c.WebhookSecret != "w" || c.Owner.Login != "acme" {
		t.Errorf("%+v", c)
	}
	if _, err := ConvertManifest(context.Background(), srv.Client(), srv.URL, "expired"); err == nil {
		t.Error("expected error on non-201")
	}
}

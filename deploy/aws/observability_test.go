package aws

import (
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type telemetryConfig struct {
	OTLP *struct {
		Endpoint           string            `yaml:"endpoint"`
		Temporality        string            `yaml:"temporality"`
		HeadersSecret      string            `yaml:"headersSecret"`
		ResourceAttributes map[string]string `yaml:"resourceAttributes"`
	} `yaml:"otlp"`
}

type alertsConfig struct {
	Slack *struct {
		URLSecret string `yaml:"urlSecret"`
	} `yaml:"slack"`
	Webhook *struct {
		URL           string `yaml:"url"`
		SigningSecret string `yaml:"signingSecret"`
	} `yaml:"webhook"`
	Email *struct {
		Host           string   `yaml:"host"`
		Port           int      `yaml:"port"`
		From           string   `yaml:"from"`
		To             []string `yaml:"to"`
		Username       string   `yaml:"username"`
		PasswordSecret string   `yaml:"passwordSecret"`
	} `yaml:"email"`
}

var observabilitySecrets = []string{"OtlpHeadersSecret", "AlertsSlackWebhookUrlSecret", "AlertsWebhookSigningSecret", "AlertsSmtpPasswordSecret"}

var observabilityParams = map[string]any{
	"OtlpEndpoint": "https://otlp.example.com/otlp", "OtlpTemporality": "delta", "OtlpHeaders": "true",
	"OtlpResourceAttributes": "deployment.environment.name=prod,team=1",
	"AlertsSlack":            "true",
	"AlertsWebhookUrl":       "https://hooks.example.com/spotlane?source=ci",
	"AlertsEmailHost":        "smtp.example.com", "AlertsEmailPort": 2587, "AlertsEmailFrom": "spotlane@example.com",
	"AlertsEmailTo": "ops@example.com,ci@example.com", "AlertsEmailUsername": "apikey",
}

func withParams(sets ...map[string]any) map[string]any {
	out := map[string]any{}
	for _, m := range sets {
		maps.Copy(out, m)
	}
	return out
}

func TestTelemetryAndAlertsConfig(t *testing.T) {
	tpl := loadTemplate(t)
	cases := []struct {
		name    string
		params  map[string]any
		want    string
		secrets []string
	}{
		{name: "default", want: "{}"},
		{
			name:   "otlp without headers",
			params: map[string]any{"OtlpEndpoint": "https://otlp.example.com"},
			want:   `telemetry: {otlp: {endpoint: "https://otlp.example.com", temporality: cumulative}}`,
		},
		{
			name:    "slack only",
			params:  map[string]any{"AlertsSlack": "true"},
			want:    `alerts: {slack: {urlSecret: alerts/slack-webhook-url}}`,
			secrets: []string{"AlertsSlackWebhookUrlSecret"},
		},
		{
			name:    "webhook only",
			params:  map[string]any{"AlertsWebhookUrl": "https://hooks.example.com/spotlane"},
			want:    `alerts: {webhook: {url: "https://hooks.example.com/spotlane", signingSecret: alerts/webhook-signing-secret}}`,
			secrets: []string{"AlertsWebhookSigningSecret"},
		},
		{
			name:   "email without authentication",
			params: map[string]any{"AlertsEmailHost": "smtp.example.com", "AlertsEmailFrom": "spotlane@example.com", "AlertsEmailTo": "ops@example.com"},
			want:   `alerts: {email: {host: smtp.example.com, port: 587, from: spotlane@example.com, to: [ops@example.com]}}`,
		},
		{
			name:   "everything",
			params: observabilityParams,
			want: `
telemetry:
  otlp:
    endpoint: https://otlp.example.com/otlp
    temporality: delta
    headersSecret: telemetry/otlp-headers
    resourceAttributes: {deployment.environment.name: prod, team: "1"}
alerts:
  slack: {urlSecret: alerts/slack-webhook-url}
  webhook: {url: "https://hooks.example.com/spotlane?source=ci", signingSecret: alerts/webhook-signing-secret}
  email:
    host: smtp.example.com
    port: 2587
    from: spotlane@example.com
    to: [ops@example.com, ci@example.com]
    username: apikey
    passwordSecret: alerts/smtp-password
`,
			secrets: observabilitySecrets,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newStack(tpl, withParams(map[string]any{"GitHubAppId": 1}, tc.params))
			var got, want map[string]any
			if err := yaml.Unmarshal([]byte(renderConfig(t, s)), &got); err != nil {
				t.Fatal(err)
			}
			if err := yaml.Unmarshal([]byte(tc.want), &want); err != nil {
				t.Fatal(err)
			}
			maps.DeleteFunc(got, func(k string, _ any) bool { return k != "telemetry" && k != "alerts" })
			if !reflect.DeepEqual(got, want) {
				t.Errorf("config = %v, want %v", got, want)
			}
			for _, name := range observabilitySecrets {
				if created := s.condition(s.resources[name]["Condition"].(string)); created != slices.Contains(tc.secrets, name) {
					t.Errorf("%s created = %v", name, created)
				}
			}
		})
	}
}

func TestTelemetryAndAlertsRules(t *testing.T) {
	tpl := loadTemplate(t)
	email := map[string]any{"AlertsEmailHost": "smtp.example.com", "AlertsEmailFrom": "spotlane@example.com", "AlertsEmailTo": "ops@example.com"}
	for _, tc := range []struct {
		params map[string]any
		ok     bool
	}{
		{observabilityParams, true},
		{map[string]any{"OtlpHeaders": "true"}, false},
		{map[string]any{"OtlpResourceAttributes": "team=ci"}, false},
		{map[string]any{"OtlpEndpoint": "https://otlp.example.com", "OtlpHeaders": "true"}, true},
		{email, true},
		{withParams(email, map[string]any{"AlertsEmailFrom": ""}), false},
		{withParams(email, map[string]any{"AlertsEmailTo": ""}), false},
		{withParams(email, map[string]any{"AlertsEmailHost": ""}), false},
		{map[string]any{"AlertsEmailUsername": "apikey"}, false},
	} {
		s := newStack(tpl, withParams(map[string]any{"ServerSourceImage": releaseImage, "RunnerImageBuilderSourceImage": builderImage}, tc.params))
		if ok := rulesPass(tpl, s); ok != tc.ok {
			t.Errorf("rules with %v: ok = %v, want %v", tc.params, ok, tc.ok)
		}
	}
}

func TestTelemetryAndAlertsPatterns(t *testing.T) {
	tpl := loadTemplate(t)
	for param, values := range map[string]struct{ good, bad []string }{
		"OtlpEndpoint": {
			good: []string{"", "https://otlp.example.com", "https://otlp.example.com:4318/otlp", "https://otlp.example.com/a%20b"},
			bad:  []string{"http://otlp.example.com", "otlp.example.com", "https://", "https:///v1", "https://user:pass@otlp.example.com", "https://otlp.example.com?key=1", "https://otlp.example.com/#x", `https://otlp.example.com/"`, "https://c.example.com:port", "https://c.example.com:", "https://c.example.com/a%zz", "https://c.example.com/100%", "https://c%zz.example.com"},
		},
		"OtlpResourceAttributes": {
			good: []string{"", "team=ci", "deployment.environment.name=prod,team=ci"},
			bad:  []string{"team", "=ci", "team=", "team=ci,", "team=ci, env=prod", "a=b=c", `team="ci"`},
		},
		"AlertsWebhookUrl": {
			good: []string{"", "https://hooks.example.com", "https://hooks.example.com/a?b=c", "https://hooks.example.com?b=c", "https://hooks.example.com:8443/a%2Fb?c=%20d"},
			bad:  []string{"http://hooks.example.com", "https://user@hooks.example.com/a", "https://hooks.example.com/a#b", "https://", "https://c.example.com:port", "https://c.example.com/a%zz", "https://c.example.com/100%"},
		},
		"AlertsEmailHost": {
			good: []string{"", "smtp.example.com"},
			bad:  []string{"smtp.example.com:587", "smtp://smtp.example.com", "smtp.example.com/", "smtp example"},
		},
		"AlertsEmailFrom": {
			good: []string{"", "spotlane@example.com", "ci+alerts@mail.example.com"},
			bad:  []string{"spotlane", "@example.com", "a@b@example.com", ".a@example.com", "a@example.com,b@example.com"},
		},
		"AlertsEmailTo": {
			good: []string{"", "ops@example.com", "ops@example.com,ci@example.com"},
			bad:  []string{"ops", "ops@example.com, ci@example.com", "ops@example.com,", "ops@example.com;ci@example.com"},
		},
		"AlertsEmailUsername": {
			good: []string{"", "apikey", "ops@example.com"},
			bad:  []string{"a b", `a"b`},
		},
	} {
		re := regexp.MustCompile("^(?:" + tpl.Parameters[param]["AllowedPattern"].(string) + ")$")
		for _, v := range values.good {
			if !re.MatchString(v) {
				t.Errorf("%s rejects %q", param, v)
			}
		}
		for _, v := range values.bad {
			if re.MatchString(v) {
				t.Errorf("%s accepts %q", param, v)
			}
		}
	}
}

const (
	freeParameterBytes = 4096
	maxParameterBytes  = 8192
	maxFunctionEnv     = 4096
)

var realisticOIDC = map[string]any{
	"OidcIssuer":             "https://login.microsoftonline.com/11111111-2222-3333-4444-555555555555/v2.0",
	"OidcClientId":           "66666666-7777-8888-9999-000000000000",
	"OidcConfidentialClient": "true",
	"OidcAllowedEmails":      "first.person@example.com,second.person@example.com,third.person@example.com",
	"OidcAllowedDomains":     "example.com,ci.example.com",
	"OidcAllowedGroups":      "aaaaaaaa-1111-2222-3333-444444444444,bbbbbbbb-1111-2222-3333-444444444444",
}

func physicalNames(t *testing.T, text string) string {
	t.Helper()
	for _, r := range [][2]string{
		{fakeRegion, "ap-southeast-1"},
		{"spotlane-Table-ABC", "spotlane-Table-1A2B3C4D5E6F7"},
		{"spotlane-Queue-ABC", "spotlane-Queue-1A2B3C4D5E6F7"},
		{"spotlane-bucket-abc", "spotlane-bucket-1a2b3c4d5e6f7"},
		{"spotlane-cachebucket-abc", "spotlane-cachebucket-1a2b3c4d5e6f7"},
		{"spotlane-RunnerInstanceProfile-ABC", "spotlane-RunnerInstanceProfile-1A2B3C4D5E6F7"},
	} {
		if !strings.Contains(text, r[0]) {
			t.Fatalf("config has no %s", r[0])
		}
		text = strings.ReplaceAll(text, r[0], r[1])
	}
	return text
}

func TestConfigParameterTier(t *testing.T) {
	tpl := loadTemplate(t)
	s := newStack(tpl, withParams(observabilityParams, realisticOIDC, map[string]any{"GitHubAppId": 123456789}))
	if tier := s.resources["ServerConfig"]["Properties"].(map[string]any)["Tier"]; tier != "Intelligent-Tiering" {
		t.Errorf("tier = %v, want Intelligent-Tiering", tier)
	}
	if n := len(physicalNames(t, renderConfig(t, s))); n > freeParameterBytes {
		t.Errorf("an ordinary config with every feature on is %d bytes, over the free tier's %d", n, freeParameterBytes)
	}
}

func TestLongestTelemetryAndAlertsFitLimits(t *testing.T) {
	tpl := loadTemplate(t)
	limit := func(param string) int {
		n := toInt(tpl.Parameters[param]["MaxLength"])
		if n <= 0 {
			t.Fatalf("%s has no MaxLength", param)
		}
		return n
	}
	pad := func(param, prefix, suffix string) string {
		return prefix + strings.Repeat("x", limit(param)-len(prefix)-len(suffix)) + suffix
	}
	list := func(param, item string) string {
		return strings.TrimSuffix(strings.Repeat(item+",", (limit(param)+1)/(len(item)+1)), ",")
	}
	s := newStack(tpl, withParams(observabilityParams, realisticOIDC, map[string]any{
		"GitHubAppId":                   123456789,
		"CreatePrivateSubnets":          "true",
		"RunnerImageBuildGpu":           "true",
		"RunnerImageBuildWindows":       "true",
		"ServerSourceImage":             releaseImage,
		"RunnerImageBuilderSourceImage": builderImage,
		"OtlpEndpoint":                  pad("OtlpEndpoint", "https://", ".example.com"),
		"OtlpResourceAttributes":        list("OtlpResourceAttributes", "ab=cd"),
		"AlertsWebhookUrl":              pad("AlertsWebhookUrl", "https://example.com/", ""),
		"AlertsEmailHost":               pad("AlertsEmailHost", "", ".example.com"),
		"AlertsEmailFrom":               pad("AlertsEmailFrom", "", "@example.com"),
		"AlertsEmailTo":                 list("AlertsEmailTo", "ci@example.com"),
		"AlertsEmailUsername":           pad("AlertsEmailUsername", "", ""),
	}))
	n := len(physicalNames(t, renderConfig(t, s)))
	t.Logf("config is %d bytes", n)
	if n > maxParameterBytes {
		t.Errorf("config is %d bytes, over the %d of an advanced parameter", n, maxParameterBytes)
	}
	size := 0
	env := s.resources["ServerFunction"]["Properties"].(map[string]any)["Environment"].(map[string]any)["Variables"].(map[string]any)
	for k, v := range env {
		value := fmt.Sprint(s.eval(v))
		value = strings.ReplaceAll(value, fakeRegion, "ap-southeast-1")
		value = strings.ReplaceAll(value, "spotlane-Queue-ABC", "spotlane-Queue-1A2B3C4D5E6F7")
		size += len(k) + len(value)
	}
	t.Logf("function environment is %d bytes", size)
	if size > maxFunctionEnv {
		t.Errorf("function environment is %d bytes, over Lambda's %d", size, maxFunctionEnv)
	}
}

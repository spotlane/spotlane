package scripts

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

type armTemplate struct {
	Parameters map[string]struct {
		DefaultValue any      `json:"defaultValue"`
		Type         string   `json:"type"`
		Allowed      []any    `json:"allowedValues"`
		Min          *float64 `json:"minValue"`
		Max          *float64 `json:"maxValue"`
	} `json:"parameters"`
	Variables map[string]any `json:"variables"`
	Resources []armResource  `json:"resources"`
}

type armResource struct {
	Name       string         `json:"name"`
	Type       string         `json:"type"`
	Condition  any            `json:"condition"`
	Properties map[string]any `json:"properties"`
}

type armScope struct {
	params map[string]any
	vars   map[string]any
	lambda map[string]any
}

type armExpr func(s *armScope) (any, error)

type armParser struct {
	t   *testing.T
	src string
	pos int
}

func (p *armParser) skip() {
	for p.pos < len(p.src) && p.src[p.pos] == ' ' {
		p.pos++
	}
}

func (p *armParser) eat(c byte) bool {
	p.skip()
	if p.pos < len(p.src) && p.src[p.pos] == c {
		p.pos++
		return true
	}
	return false
}

func (p *armParser) word() string {
	p.skip()
	start := p.pos
	for p.pos < len(p.src) && (p.src[p.pos] == '-' || p.src[p.pos] == '_' || p.src[p.pos] >= '0' && p.src[p.pos] <= '9' || p.src[p.pos]|32 >= 'a' && p.src[p.pos]|32 <= 'z') {
		p.pos++
	}
	if start == p.pos {
		p.t.Fatalf("unexpected input at %d in %s", p.pos, p.src)
	}
	return p.src[start:p.pos]
}

func (p *armParser) expr() armExpr {
	p.skip()
	var e armExpr
	if p.eat('\'') {
		var b strings.Builder
		for {
			if p.pos >= len(p.src) {
				p.t.Fatalf("open string in %s", p.src)
			}
			c := p.src[p.pos]
			p.pos++
			if c != '\'' {
				b.WriteByte(c)
			} else if p.pos < len(p.src) && p.src[p.pos] == '\'' {
				b.WriteByte(c)
				p.pos++
			} else {
				break
			}
		}
		e = func(*armScope) (any, error) { return b.String(), nil }
	} else {
		w := p.word()
		if n, err := strconv.ParseFloat(w, 64); err == nil {
			e = func(*armScope) (any, error) { return n, nil }
		} else {
			if !p.eat('(') {
				p.t.Fatalf("%s is not a call in %s", w, p.src)
			}
			var args []armExpr
			for !p.eat(')') {
				args = append(args, p.expr())
				p.eat(',')
			}
			e = p.call(w, args)
		}
	}
	for {
		if p.eat('.') {
			key := p.word()
			e = index(e, func(*armScope) (any, error) { return key, nil })
		} else if p.eat('[') {
			k := p.expr()
			if !p.eat(']') {
				p.t.Fatalf("open index in %s", p.src)
			}
			e = index(e, k)
		} else {
			return e
		}
	}
}

func index(e, k armExpr) armExpr {
	return func(s *armScope) (any, error) {
		v, err := e(s)
		if err != nil {
			return nil, err
		}
		key, err := k(s)
		if err != nil {
			return nil, err
		}
		out, ok := armGet(v, key)
		if !ok {
			return nil, fmt.Errorf("no property %v", key)
		}
		return out, nil
	}
}

func armGet(v, key any) (any, bool) {
	switch v := v.(type) {
	case map[string]any:
		out, ok := v[key.(string)]
		return out, ok
	case []any:
		i := int(key.(float64))
		if i < len(v) {
			return v[i], true
		}
	}
	return nil, false
}

func armEmpty(v any) bool {
	switch v := v.(type) {
	case nil:
		return true
	case string:
		return v == ""
	case []any:
		return len(v) == 0
	case map[string]any:
		return len(v) == 0
	}
	return false
}

func armUnion(a, b map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		left, okLeft := out[k].(map[string]any)
		right, okRight := v.(map[string]any)
		if okLeft && okRight {
			v = armUnion(left, right)
		}
		out[k] = v
	}
	return out
}

func (p *armParser) call(name string, args []armExpr) armExpr {
	if name == "if" {
		return func(s *armScope) (any, error) {
			c, err := args[0](s)
			if err != nil {
				return nil, err
			}
			if c.(bool) {
				return args[1](s)
			}
			return args[2](s)
		}
	}
	if name == "lambda" {
		return func(outer *armScope) (any, error) {
			param, err := args[0](outer)
			if err != nil {
				return nil, err
			}
			return func(v any) (any, error) {
				inner := *outer
				inner.lambda = maps.Clone(outer.lambda)
				if inner.lambda == nil {
					inner.lambda = map[string]any{}
				}
				inner.lambda[param.(string)] = v
				return args[1](&inner)
			}, nil
		}
	}
	return func(s *armScope) (any, error) {
		a := make([]any, len(args))
		for i, e := range args {
			v, err := e(s)
			if err != nil {
				return nil, err
			}
			a[i] = v
		}
		switch name {
		case "parameters":
			v, ok := s.params[a[0].(string)]
			if !ok {
				return nil, fmt.Errorf("no parameter %v", a[0])
			}
			return v, nil
		case "variables":
			v, ok := s.vars[a[0].(string)]
			if !ok {
				return nil, fmt.Errorf("no variable %v", a[0])
			}
			return p.eval(s, v)
		case "lambdaVariables":
			return s.lambda[a[0].(string)], nil
		case "null":
			return nil, nil
		case "fail":
			return nil, errors.New(a[0].(string))
		case "not":
			return !a[0].(bool), nil
		case "and", "or":
			for _, v := range a {
				if v.(bool) == (name == "or") {
					return name == "or", nil
				}
			}
			return name == "and", nil
		case "equals":
			return reflect.DeepEqual(a[0], a[1]), nil
		case "empty":
			return armEmpty(a[0]), nil
		case "contains":
			switch v := a[0].(type) {
			case string:
				return strings.Contains(v, a[1].(string)), nil
			case map[string]any:
				_, ok := v[a[1].(string)]
				return ok, nil
			}
			return slices.Contains(a[0].([]any), a[1]), nil
		case "startsWith":
			return strings.HasPrefix(strings.ToLower(a[0].(string)), strings.ToLower(a[1].(string))), nil
		case "endsWith":
			return strings.HasSuffix(strings.ToLower(a[0].(string)), strings.ToLower(a[1].(string))), nil
		case "replace":
			return strings.ReplaceAll(a[0].(string), a[1].(string), a[2].(string)), nil
		case "string":
			raw, err := json.Marshal(a[0])
			return string(raw), err
		case "format":
			out := a[0].(string)
			for i, v := range a[1:] {
				out = strings.ReplaceAll(out, fmt.Sprintf("{%d}", i), fmt.Sprint(v))
			}
			return out, nil
		case "length":
			if v, ok := a[0].(string); ok {
				return float64(len(v)), nil
			}
			return float64(len(a[0].([]any))), nil
		case "sub":
			return a[0].(float64) - a[1].(float64), nil
		case "greater":
			return a[0].(float64) > a[1].(float64), nil
		case "range":
			out := []any{}
			for i := range int(a[1].(float64)) {
				out = append(out, a[0].(float64)+float64(i))
			}
			return out, nil
		case "substring":
			v, start, n := a[0].(string), int(a[1].(float64)), int(a[2].(float64))
			if start+n > len(v) {
				return nil, fmt.Errorf("substring(%q, %d, %d) is out of range", v, start, n)
			}
			return v[start : start+n], nil
		case "last":
			v := a[0].([]any)
			return v[len(v)-1], nil
		case "skip":
			v := a[0].([]any)
			return v[min(int(a[1].(float64)), len(v)):], nil
		case "join":
			parts := []string{}
			for _, v := range a[0].([]any) {
				parts = append(parts, v.(string))
			}
			return strings.Join(parts, a[1].(string)), nil
		case "map":
			out := []any{}
			for _, v := range a[0].([]any) {
				r, err := a[1].(func(any) (any, error))(v)
				if err != nil {
					return nil, err
				}
				out = append(out, r)
			}
			return out, nil
		case "trim":
			return strings.TrimSpace(a[0].(string)), nil
		case "split":
			var out []any
			for _, v := range strings.Split(a[0].(string), a[1].(string)) {
				out = append(out, v)
			}
			return out, nil
		case "createArray":
			return a, nil
		case "createObject":
			out := map[string]any{}
			for i := 0; i < len(a); i += 2 {
				out[a[i].(string)] = a[i+1]
			}
			return out, nil
		case "objectKeys":
			out := []any{}
			for k := range a[0].(map[string]any) {
				out = append(out, k)
			}
			return out, nil
		case "concat":
			out := []any{}
			for _, v := range a {
				out = append(out, v.([]any)...)
			}
			return out, nil
		case "union":
			out := map[string]any{}
			for _, v := range a {
				out = armUnion(out, v.(map[string]any))
			}
			return out, nil
		case "tryGet":
			v := a[0]
			for _, k := range a[1:] {
				v, _ = armGet(v, k)
			}
			return v, nil
		case "filter":
			out := []any{}
			for _, v := range a[0].([]any) {
				keep, err := a[1].(func(any) (any, error))(v)
				if err != nil {
					return nil, err
				}
				if keep.(bool) {
					out = append(out, v)
				}
			}
			return out, nil
		}
		return nil, fmt.Errorf("unsupported function %s", name)
	}
}

func (p *armParser) eval(s *armScope, v any) (any, error) {
	switch v := v.(type) {
	case string:
		if !strings.HasPrefix(v, "[") || strings.HasPrefix(v, "[[") {
			return v, nil
		}
		sub := &armParser{t: p.t, src: strings.TrimSuffix(v[1:], "]")}
		return sub.expr()(s)
	case map[string]any:
		out := map[string]any{}
		for k, e := range v {
			r, err := p.eval(s, e)
			if err != nil {
				return nil, err
			}
			out[k] = r
		}
		return out, nil
	case []any:
		out := []any{}
		for _, e := range v {
			r, err := p.eval(s, e)
			if err != nil {
				return nil, err
			}
			out = append(out, r)
		}
		return out, nil
	}
	return v, nil
}

func loadAzureTemplates(t *testing.T) (root, controlPlane armTemplate) {
	t.Helper()
	if err := json.Unmarshal([]byte(readFile(t, "..", "azure", "azuredeploy.json")), &root); err != nil {
		t.Fatal(err)
	}
	for _, r := range root.Resources {
		if r.Name == "spotlane-control-plane" {
			raw, err := json.Marshal(r.Properties["template"])
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(raw, &controlPlane); err != nil {
				t.Fatal(err)
			}
			return root, controlPlane
		}
	}
	t.Fatal("azuredeploy.json has no spotlane-control-plane module")
	return root, controlPlane
}

func azureMonitoring(t *testing.T, root armTemplate, params map[string]any) (map[string]any, error) {
	t.Helper()
	s := &armScope{params: map[string]any{}, vars: root.Variables}
	for k, p := range root.Parameters {
		if p.DefaultValue != nil {
			s.params[k] = p.DefaultValue
		}
	}
	for k, v := range params {
		if _, ok := root.Parameters[k]; !ok {
			t.Fatalf("no parameter %s", k)
		}
		s.params[k] = v
	}
	for _, r := range root.Resources {
		if r.Name != "spotlane-control-plane" {
			continue
		}
		expr := r.Properties["parameters"].(map[string]any)["monitoringConfig"].(map[string]any)["value"]
		v, err := (&armParser{t: t}).eval(s, expr)
		if err != nil {
			return nil, err
		}
		return v.(map[string]any), nil
	}
	t.Fatal("no control plane module")
	return nil, nil
}

var azureEverything = map[string]any{
	"otlpEndpoint": "https://otlp.example.com/otlp", "otlpTemporality": "delta", "otlpHeadersEnabled": true,
	"otlpResourceAttributes": map[string]any{"deployment.environment.name": "prod"},
	"alertsSlackEnabled":     true,
	"alertsWebhookUrl":       "https://hooks.example.com/spotlane?source=ci",
	"alertsEmailHost":        "smtp.example.com", "alertsEmailPort": 2587.0, "alertsEmailFrom": "Spotlane <ci@example.com>",
	"alertsEmailTo": []any{"ops@example.com", "oncall@example.com"}, "alertsEmailUsername": "apikey",
}

func TestAzureMonitoringConfig(t *testing.T) {
	root, module := loadAzureTemplates(t)
	const (
		otlp    = "telemetry-2fotlp-2dheaders"
		slack   = "alerts-2fslack-2dwebhook-2durl"
		webhook = "alerts-2fwebhook-2dsigning-2dsecret"
		smtp    = "alerts-2fsmtp-2dpassword"
	)
	for _, tc := range []struct {
		name    string
		params  map[string]any
		want    string
		secrets []any
	}{
		{"default", nil, `{}`, []any{}},
		{"otlp without headers", map[string]any{"otlpEndpoint": "http://collector.example.com:4318"},
			`{"telemetry":{"otlp":{"endpoint":"http://collector.example.com:4318","temporality":"cumulative"}}}`, []any{}},
		{"slack", map[string]any{"alertsSlackEnabled": true},
			`{"alerts":{"slack":{"urlSecret":"alerts/slack-webhook-url"}}}`, []any{slack}},
		{"webhook", map[string]any{"alertsWebhookUrl": "https://hooks.example.com"},
			`{"alerts":{"webhook":{"url":"https://hooks.example.com","signingSecret":"alerts/webhook-signing-secret"}}}`, []any{webhook}},
		{"email without authentication", map[string]any{"alertsEmailHost": "smtp.example.com", "alertsEmailFrom": "ci@example.com", "alertsEmailTo": []any{"ops@example.com"}},
			`{"alerts":{"email":{"host":"smtp.example.com","port":587,"from":"ci@example.com","to":["ops@example.com"]}}}`, []any{}},
		{"everything", azureEverything, `{
			"telemetry":{"otlp":{"endpoint":"https://otlp.example.com/otlp","temporality":"delta","headersSecret":"telemetry/otlp-headers","resourceAttributes":{"deployment.environment.name":"prod"}}},
			"alerts":{
				"slack":{"urlSecret":"alerts/slack-webhook-url"},
				"webhook":{"url":"https://hooks.example.com/spotlane?source=ci","signingSecret":"alerts/webhook-signing-secret"},
				"email":{"host":"smtp.example.com","port":2587,"from":"Spotlane <ci@example.com>","to":["ops@example.com","oncall@example.com"],"username":"apikey","passwordSecret":"alerts/smtp-password"}}}`,
			[]any{otlp, slack, webhook, smtp}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := azureMonitoring(t, root, tc.params)
			if err != nil {
				t.Fatal(err)
			}
			var want map[string]any
			if err := json.Unmarshal([]byte(tc.want), &want); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("config = %v, want %v", got, want)
			}

			s := &armScope{vars: module.Variables, params: map[string]any{
				"monitoringConfig": got, "keyMode": "script", "sessionKey": "", "buildkiteEnabled": false, "githubAppId": 0.0,
				"otlpHeaders": "x", "alertsSlackWebhookUrl": "", "alertsWebhookSigningSecret": "x", "alertsSmtpPassword": "",
			}}
			s.vars["ciSecretNames"] = []any{"github-2fprivate-2dkey"}
			writable := func() any {
				v, err := (&armParser{t: t}).eval(s, "[variables('writableSecretNames')]")
				if err != nil {
					t.Fatal(err)
				}
				return v
			}
			if v, want := writable(), append([]any{"auth-2fsession-2dkeys", "github-2fprivate-2dkey"}, tc.secrets...); !reflect.DeepEqual(v, want) {
				t.Errorf("keyMode=script writable secrets = %v, want %v", v, want)
			}

			s.params["keyMode"] = "provided"
			provided := []any{}
			for _, n := range tc.secrets {
				if n == otlp || n == webhook {
					provided = append(provided, n)
				}
			}
			if v := writable(); !reflect.DeepEqual(v, provided) {
				t.Errorf("keyMode=provided writable secrets = %v, want %v", v, provided)
			}
			created := []any{}
			for _, n := range []string{otlp, slack, webhook, smtp} {
				for _, r := range module.Resources {
					if r.Type != "Microsoft.KeyVault/vaults/secrets" || !strings.Contains(r.Name, "'"+n+"'") {
						continue
					}
					ok, err := (&armParser{t: t}).eval(s, r.Condition)
					if err != nil {
						t.Fatal(err)
					}
					if ok.(bool) {
						created = append(created, n)
					}
				}
			}
			if !reflect.DeepEqual(created, provided) {
				t.Errorf("keyMode=provided creates %v, want %v", created, provided)
			}
		})
	}
}

func TestAzureMonitoringRejectsInvalidInput(t *testing.T) {
	root, _ := loadAzureTemplates(t)
	email := func(k string, v any) map[string]any {
		out := map[string]any{"alertsEmailHost": "smtp.example.com", "alertsEmailFrom": "ci@example.com", "alertsEmailTo": []any{"ops@example.com"}}
		out[k] = v
		return out
	}
	for _, tc := range []struct {
		params map[string]any
		want   string
	}{
		{map[string]any{"otlpHeadersEnabled": true}, "need otlpEndpoint"},
		{map[string]any{"otlpResourceAttributes": map[string]any{"team": "ci"}}, "need otlpEndpoint"},
		{map[string]any{"otlpEndpoint": "otlp.example.com"}, "otlpEndpoint must"},
		{map[string]any{"otlpEndpoint": "https://"}, "otlpEndpoint must"},
		{map[string]any{"otlpEndpoint": "https://user:pass@otlp.example.com"}, "otlpEndpoint must"},
		{map[string]any{"otlpEndpoint": "https://otlp.example.com?key=1"}, "otlpEndpoint must"},
		{map[string]any{"otlpEndpoint": "http://otlp.example.com", "otlpHeadersEnabled": true}, "https otlpEndpoint"},
		{map[string]any{"otlpEndpoint": "https://otlp.example.com", "otlpResourceAttributes": map[string]any{" ": "x"}}, "empty key"},
		{map[string]any{"otlpEndpoint": "https://otlp.example.com", "otlpResourceAttributes": map[string]any{"team": map[string]any{"name": "ci"}}}, "must be strings"},
		{map[string]any{"otlpEndpoint": "https://otlp.example.com", "otlpResourceAttributes": map[string]any{"env": "prod", "team": []any{"ci"}}}, "must be strings"},
		{map[string]any{"alertsWebhookUrl": "http://hooks.example.com"}, "alertsWebhookUrl must"},
		{map[string]any{"alertsWebhookUrl": "https://user@hooks.example.com/a"}, "alertsWebhookUrl must"},
		{map[string]any{"alertsWebhookUrl": "https://hooks.example.com/a#b"}, "alertsWebhookUrl must"},
		{map[string]any{"alertsEmailUsername": "apikey"}, "need alertsEmailHost"},
		{email("alertsEmailHost", "smtp.example.com:587"), "alertsEmailHost must"},
		{email("alertsEmailFrom", ""), "one address"},
		{email("alertsEmailTo", []any{}), "at least one"},
		{email("alertsEmailTo", []any{"ops@example.com", "ops"}), "one address"},
		{email("alertsEmailTo", []any{"a@example.com,b@example.com"}), "one address"},
	} {
		if _, err := azureMonitoring(t, root, tc.params); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: error = %v, want %q", tc.params, err, tc.want)
		}
	}
	for _, u := range []string{
		"https://c.example.com:port", "https://c.example.com:", "https://c.example.com:1:2", "https://:443",
		"https://c.example.com/a%zz", "https://c.example.com/100%", "https://c.example.com/%2", "https://c%zz.example.com",
		"https://c.example.com/a b", "https://c.example.com/a\n", "https://c.example.com#a", "https:///a",
	} {
		for _, param := range []string{"otlpEndpoint", "alertsWebhookUrl"} {
			if _, err := azureMonitoring(t, root, map[string]any{param: u}); err == nil || !strings.Contains(err.Error(), param+" must") {
				t.Errorf("%s %q: error = %v", param, u, err)
			}
		}
	}
	for _, a := range []string{
		"Acme, Inc. <ci@example.com>", "CI: Spotlane <ci@example.com>", " <ci@example.com>", "CI  Spotlane <ci@example.com>",
		"CI <ci@example.com", "ci@example.com>", "<ci@example.com>", "CI <>", "CI <ci@example.com> <b@example.com>", "CI ci@example.com",
		"ci@@example.com", "@example.com", "ci@", ".ci@example.com", "ci.@example.com", "ci@example..com", "ci@example.com.", "ci@example.com\n",
	} {
		for param, v := range map[string]any{"alertsEmailFrom": a, "alertsEmailTo": []any{"ops@example.com", a}} {
			if _, err := azureMonitoring(t, root, email(param, v)); err == nil || !strings.Contains(err.Error(), "one address") {
				t.Errorf("%s %q: error = %v", param, a, err)
			}
		}
	}
	for _, params := range []map[string]any{
		{"otlpEndpoint": "https://otlp.example.com:4318/a%20b", "otlpResourceAttributes": map[string]any{"team": "{ci}", "shard": 1.0}},
		{"alertsWebhookUrl": "https://hooks.example.com:8443/a%2Fb?c=%20d"},
		{"alertsWebhookUrl": "https://hooks.example.com?next=https://ci.example.com:x/"},
		email("alertsEmailFrom", "ci+alerts@mail.example.com"),
		email("alertsEmailTo", []any{"Build team_1 <o'ps.a%b@example.com>"}),
	} {
		if _, err := azureMonitoring(t, root, params); err != nil {
			t.Errorf("%v: %v", params, err)
		}
	}
	port, temporality := root.Parameters["alertsEmailPort"], root.Parameters["otlpTemporality"]
	if port.Min == nil || *port.Min != 1 || port.Max == nil || *port.Max != 65535 {
		t.Error("alertsEmailPort must be limited to 1-65535")
	}
	if !reflect.DeepEqual(temporality.Allowed, []any{"cumulative", "delta"}) {
		t.Errorf("otlpTemporality allows %v", temporality.Allowed)
	}
	for _, name := range []string{"otlpHeaders", "alertsSlackWebhookUrl", "alertsWebhookSigningSecret", "alertsSmtpPassword"} {
		if typ := root.Parameters[name].Type; !strings.EqualFold(typ, "secureString") {
			t.Errorf("%s has type %q, want secureString", name, typ)
		}
	}
}

func TestAzureBootstrapMonitoringSecrets(t *testing.T) {
	script, err := filepath.Abs(filepath.Join("..", "azure", "scripts", "bootstrap-secrets.sh"))
	if err != nil {
		t.Fatal(err)
	}
	run := func(t *testing.T, stored map[string]string, env ...string) map[string]string {
		t.Helper()
		dir := t.TempDir()
		vault := filepath.Join(dir, "vault")
		if err := os.Mkdir(vault, 0o755); err != nil {
			t.Fatal(err)
		}
		for k, v := range stored {
			if err := os.WriteFile(filepath.Join(vault, k), []byte(v), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		az := `#!/bin/bash
set -euo pipefail
op=$3
while [[ $# -gt 0 ]]; do
  case "$1" in
    --name) name=$2 ;;
    --file) file=$2 ;;
  esac
  shift
done
if [[ "$op" == set ]]; then
  cp "$file" "$FAKE_VAULT/$name"
elif [[ ! -f "$FAKE_VAULT/$name" ]]; then
  echo SecretNotFound >&2
  exit 1
fi
`
		if err := os.WriteFile(filepath.Join(dir, "az"), []byte(az), 0o755); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("bash", script)
		cmd.Env = append([]string{
			"PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH"), "TMPDIR=" + dir, "FAKE_VAULT=" + vault,
			"VAULT=example", "GENERATE_KEYS=false", "AZ_SCRIPTS_OUTPUT_PATH=" + filepath.Join(dir, "out.json"),
		}, env...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		got := map[string]string{}
		entries, err := os.ReadDir(vault)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			got[e.Name()] = readFile(t, vault, e.Name())
		}
		return got
	}
	if got := run(t, nil); len(got) != 0 {
		t.Errorf("secrets created with everything off: %v", got)
	}
	got := run(t, map[string]string{"alerts-2fslack-2dwebhook-2durl": "kept"},
		"OTLP_HEADERS_ENABLED=true", "OTLP_HEADERS=api-key=test", "ALERTS_SLACK_WEBHOOK_URL_ENABLED=true",
		"ALERTS_WEBHOOK_SIGNING_SECRET_ENABLED=true", "ALERTS_SMTP_PASSWORD_ENABLED=true")
	want := map[string]string{
		"telemetry-2fotlp-2dheaders":          "api-key=test",
		"alerts-2fslack-2dwebhook-2durl":      "kept",
		"alerts-2fwebhook-2dsigning-2dsecret": "REPLACE_ME",
		"alerts-2fsmtp-2dpassword":            "REPLACE_ME",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("secrets = %v, want %v", got, want)
	}
}

func TestAzureMonitoringChangeStartsNewRevision(t *testing.T) {
	_, module := loadAzureTemplates(t)
	for _, r := range module.Resources {
		if r.Type != "Microsoft.App/containerApps" {
			continue
		}
		raw, err := json.Marshal(r.Properties["template"])
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), "if(empty(parameters('monitoringConfig')), createArray(), createArray(createObject('name', 'SPOTLANE_CONFIG_REVISION'") {
			t.Error("the app needs an environment value that changes with the monitoring config and is absent when it is empty")
		}
		return
	}
	t.Fatal("no container app")
}

package aws

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type template struct {
	Parameters map[string]map[string]any
	Rules      map[string]map[string]any
	Conditions map[string]any
	Resources  map[string]map[string]any
}

func loadTemplate(t *testing.T) template {
	t.Helper()
	raw, err := os.ReadFile("template.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var root yaml.Node
	if err := yaml.Unmarshal(raw, &root); err != nil {
		t.Fatal(err)
	}
	doc, err := decodeNode(root.Content[0])
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	var tpl template
	if err := json.Unmarshal(b, &tpl); err != nil {
		t.Fatal(err)
	}
	return tpl
}

func decodeNode(n *yaml.Node) (any, error) {
	var v any
	switch n.Kind {
	case yaml.MappingNode:
		m := map[string]any{}
		for i := 0; i < len(n.Content); i += 2 {
			val, err := decodeNode(n.Content[i+1])
			if err != nil {
				return nil, err
			}
			m[n.Content[i].Value] = val
		}
		v = m
	case yaml.SequenceNode:
		s := []any{}
		for _, c := range n.Content {
			val, err := decodeNode(c)
			if err != nil {
				return nil, err
			}
			s = append(s, val)
		}
		v = s
	case yaml.ScalarNode:
		if strings.HasPrefix(n.Tag, "!") {
			v = n.Value
		} else if err := n.Decode(&v); err != nil {
			return nil, err
		}
	case yaml.AliasNode:
		return nil, fmt.Errorf("aliases are not supported")
	}
	if !strings.HasPrefix(n.Tag, "!") || strings.HasPrefix(n.Tag, "!!") {
		return v, nil
	}
	name := strings.TrimPrefix(n.Tag, "!")
	switch name {
	case "Ref", "Condition":
		return map[string]any{name: v}, nil
	case "GetAtt":
		if s, ok := v.(string); ok {
			res, attr, _ := strings.Cut(s, ".")
			v = []any{res, attr}
		}
	}
	return map[string]any{"Fn::" + name: v}, nil
}

type stack struct {
	params     map[string]any
	conditions map[string]any
	resources  map[string]map[string]any
	cache      map[string]bool
}

const (
	fakeRegion  = "eu-west-1"
	fakeAccount = "123456789012"
	fakeStack   = "spotlane"

	fakeRepository   = "spotlane-serverrepository-abc123"
	fakeCopiedDigest = "sha256:1111111111111111111111111111111111111111111111111111111111111111"
	releaseImage     = "ghcr.io/spotlane/spotlane-server@sha256:2222222222222222222222222222222222222222222222222222222222222222"

	fakeBuilderRepository = "spotlane-builderrepository-def456"
	fakeBuilderDigest     = "sha256:4444444444444444444444444444444444444444444444444444444444444444"
	builderImage          = "ghcr.io/spotlane/spotlane-image-builder@sha256:5555555555555555555555555555555555555555555555555555555555555555"
)

type noValue struct{}

func (s *stack) condition(name string) bool {
	if v, ok := s.cache[name]; ok {
		return v
	}
	v := s.truth(s.conditions[name])
	s.cache[name] = v
	return v
}

func (s *stack) truth(expr any) bool {
	m := expr.(map[string]any)
	for k, arg := range m {
		args, _ := arg.([]any)
		switch k {
		case "Fn::Equals":
			return fmt.Sprint(s.eval(args[0])) == fmt.Sprint(s.eval(args[1]))
		case "Fn::Not":
			return !s.truth(args[0])
		case "Fn::And":
			for _, a := range args {
				if !s.truth(a) {
					return false
				}
			}
			return true
		case "Fn::Or":
			for _, a := range args {
				if s.truth(a) {
					return true
				}
			}
			return false
		case "Condition":
			return s.condition(arg.(string))
		}
	}
	panic(fmt.Sprintf("unsupported condition %v", expr))
}

func (s *stack) ref(name string) any {
	switch name {
	case "AWS::Region":
		return fakeRegion
	case "AWS::AccountId":
		return fakeAccount
	case "AWS::StackName":
		return fakeStack
	case "AWS::Partition":
		return "aws"
	case "AWS::NoValue":
		return noValue{}
	}
	if v, ok := s.params[name]; ok {
		return v
	}
	if _, ok := s.resources[name]; ok {
		switch name {
		case "Queue":
			return "https://sqs." + fakeRegion + ".amazonaws.com/" + fakeAccount + "/spotlane-Queue-ABC"
		case "Table":
			return "spotlane-Table-ABC"
		case "Bucket":
			return "spotlane-bucket-abc"
		case "CacheBucket":
			return "spotlane-cachebucket-abc"
		case "RunnerInstanceProfile":
			return "spotlane-RunnerInstanceProfile-ABC"
		case "ServerRepository":
			return fakeRepository
		case "BuilderRepository":
			return fakeBuilderRepository
		case "RunnerImageProject":
			return fakeStack + "-runner-images"
		}
		if n, ok := strings.CutPrefix(name, "PrivateSubnet"); ok {
			return "subnet-1000000000000000" + n
		}
		if strings.HasPrefix(name, "Subnet") {
			return "subnet-0000000000000000" + strings.TrimPrefix(name, "Subnet")
		}
		if name == "RunnerSecurityGroup" {
			return "sg-00000000000000001"
		}
		return "physical-" + name
	}
	panic("unknown ref " + name)
}

func (s *stack) getAtt(res, attr string) any {
	if _, ok := s.resources[res]; !ok {
		panic("unknown resource " + res)
	}
	switch {
	case res == "FunctionUrl" && attr == "FunctionUrl":
		return "https://abcdefghijklmnopqrstuvwxyz012345.lambda-url." + fakeRegion + ".on.aws/"
	case (strings.HasPrefix(res, "Subnet") || strings.HasPrefix(res, "PrivateSubnet")) && attr == "AvailabilityZone":
		return fakeRegion + string(rune('a'+int(res[len(res)-1]-'0')))
	case res == "ServerRepository" && attr == "RepositoryUri":
		return fakeAccount + ".dkr.ecr." + fakeRegion + ".amazonaws.com/" + fakeRepository
	case res == "ServerRepository" && attr == "Arn":
		return "arn:aws:ecr:" + fakeRegion + ":" + fakeAccount + ":repository/" + fakeRepository
	case res == "ServerImageCopy" && attr == "ImageDigest":
		return fakeCopiedDigest
	case res == "BuilderRepository" && attr == "RepositoryUri":
		return fakeAccount + ".dkr.ecr." + fakeRegion + ".amazonaws.com/" + fakeBuilderRepository
	case res == "BuilderRepository" && attr == "Arn":
		return "arn:aws:ecr:" + fakeRegion + ":" + fakeAccount + ":repository/" + fakeBuilderRepository
	case res == "BuilderImageCopy" && attr == "ImageDigest":
		return fakeBuilderDigest
	case res == "RunnerImageProject" && attr == "Arn":
		return "arn:aws:codebuild:" + fakeRegion + ":" + fakeAccount + ":project/" + fakeStack + "-runner-images"
	}
	return "arn:aws:fake:" + res + ":" + attr
}

func (s *stack) eval(expr any) any {
	switch e := expr.(type) {
	case []any:
		out := make([]any, 0, len(e))
		for _, x := range e {
			if v := s.eval(x); v != (noValue{}) {
				out = append(out, v)
			}
		}
		return out
	case map[string]any:
		if len(e) != 1 {
			out := map[string]any{}
			for k, v := range e {
				out[k] = s.eval(v)
			}
			return out
		}
		for k, arg := range e {
			switch k {
			case "Ref":
				return s.ref(arg.(string))
			case "Fn::GetAtt":
				a := arg.([]any)
				return s.getAtt(a[0].(string), a[1].(string))
			case "Fn::If":
				a := arg.([]any)
				if s.condition(a[0].(string)) {
					return s.eval(a[1])
				}
				return s.eval(a[2])
			case "Fn::Join":
				a := arg.([]any)
				var parts []string
				for _, p := range s.eval(a[1]).([]any) {
					parts = append(parts, fmt.Sprint(p))
				}
				return strings.Join(parts, a[0].(string))
			case "Fn::Split":
				a := arg.([]any)
				var out []any
				for _, p := range strings.Split(fmt.Sprint(s.eval(a[1])), a[0].(string)) {
					out = append(out, p)
				}
				return out
			case "Fn::Select":
				a := arg.([]any)
				i, err := strconv.Atoi(fmt.Sprint(s.eval(a[0])))
				if err != nil {
					panic(err)
				}
				return s.eval(a[1]).([]any)[i]
			case "Fn::Sub":
				return s.sub(arg)
			}
			out := map[string]any{}
			out[k] = s.eval(arg)
			return out
		}
	}
	return expr
}

func (s *stack) sub(arg any) string {
	var text string
	vars := map[string]any{}
	switch a := arg.(type) {
	case string:
		text = a
	case []any:
		text = a[0].(string)
		for k, v := range a[1].(map[string]any) {
			vars[k] = s.eval(v)
		}
	}
	var b strings.Builder
	for {
		i := strings.Index(text, "${")
		if i < 0 {
			b.WriteString(text)
			return b.String()
		}
		b.WriteString(text[:i])
		j := strings.Index(text[i:], "}")
		name := text[i+2 : i+j]
		text = text[i+j+1:]
		if v, ok := vars[name]; ok {
			fmt.Fprint(&b, v)
		} else if res, attr, ok := strings.Cut(name, "."); ok && !strings.HasPrefix(name, "AWS::") {
			fmt.Fprint(&b, s.getAtt(res, attr))
		} else {
			fmt.Fprint(&b, s.ref(name))
		}
	}
}

func newStack(tpl template, overrides map[string]any) *stack {
	params := map[string]any{}
	for name, p := range tpl.Parameters {
		if d, ok := p["Default"]; ok {
			params[name] = d
		}
	}
	for k, v := range overrides {
		params[k] = v
	}
	if v, ok := params["ExistingSecurityGroupIds"].(string); ok {
		var list []any
		for _, p := range strings.Split(v, ",") {
			list = append(list, p)
		}
		params["ExistingSecurityGroupIds"] = list
	}
	return &stack{params: params, conditions: tpl.Conditions, resources: tpl.Resources, cache: map[string]bool{}}
}

func normalize(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, x := range t {
			out[k] = normalize(x)
		}
		return out
	case []any:
		out := make([]any, 0, len(t))
		for _, x := range t {
			out = append(out, normalize(x))
		}
		return out
	case bool:
		return strconv.FormatBool(t)
	}
	return v
}

func sortBy(list any, key string) []any {
	items := slices.Clone(list.([]any))
	sort.Slice(items, func(i, j int) bool {
		return fmt.Sprint(items[i].(map[string]any)[key]) < fmt.Sprint(items[j].(map[string]any)[key])
	})
	return items
}

func TestTableMatchesServerDefinition(t *testing.T) {
	tpl := loadTemplate(t)
	table := tpl.Resources["Table"]
	if table["Type"] != "AWS::DynamoDB::Table" {
		t.Fatalf("Table type = %v", table["Type"])
	}
	props := normalize(table["Properties"]).(map[string]any)
	raw, err := os.ReadFile(filepath.Join("testdata", "create-table-input.json"))
	if err != nil {
		t.Fatal(err)
	}
	var golden map[string]any
	if err := json.Unmarshal(raw, &golden); err != nil {
		t.Fatal(err)
	}
	want := normalize(golden).(map[string]any)
	allowedExtra := map[string]bool{"TableName": true, "Tags": true}
	for k := range props {
		if _, ok := want[k]; !ok && !allowedExtra[k] {
			t.Errorf("template sets %s, which the server's CreateTableInput does not", k)
		}
	}
	for k, w := range want {
		got, ok := props[k]
		if !ok {
			t.Errorf("template is missing %s", k)
			continue
		}
		switch k {
		case "AttributeDefinitions":
			got, w = sortBy(got, "AttributeName"), sortBy(w, "AttributeName")
		case "GlobalSecondaryIndexes":
			got, w = sortBy(got, "IndexName"), sortBy(w, "IndexName")
		}
		if !reflect.DeepEqual(got, w) {
			g, _ := json.Marshal(got)
			ww, _ := json.Marshal(w)
			t.Errorf("%s differs\n got: %s\nwant: %s", k, g, ww)
		}
	}
}

type serverConfig struct {
	ControlPlaneURL string `yaml:"controlPlaneURL"`
	Platform        struct {
		Kind string `yaml:"kind"`
		AWS  struct {
			Region       string `yaml:"region"`
			TableName    string `yaml:"tableName"`
			QueueURL     string `yaml:"queueURL"`
			Bucket       string `yaml:"bucket"`
			SecretPrefix string `yaml:"secretPrefix"`
		} `yaml:"aws"`
	} `yaml:"platform"`
	Clouds struct {
		AWS struct {
			Regions         []string `yaml:"regions"`
			PricingRegion   string   `yaml:"pricingRegion"`
			InstanceProfile string   `yaml:"instanceProfile"`
			Network         map[string]struct {
				Subnets          map[string]string `yaml:"subnets"`
				PrivateSubnets   map[string]string `yaml:"privateSubnets"`
				SecurityGroupIDs []string          `yaml:"securityGroupIds"`
			} `yaml:"network"`
		} `yaml:"aws"`
	} `yaml:"clouds"`
	CI struct {
		GitHub *struct {
			AppID int64 `yaml:"appID"`
		} `yaml:"github"`
		GitLab *struct {
			BaseURL string `yaml:"baseURL"`
		} `yaml:"gitlab"`
		Buildkite *struct{} `yaml:"buildkite"`
	} `yaml:"ci"`
	Identity struct {
		AWSAccountIDs []string `yaml:"awsAccountIDs"`
	} `yaml:"identity"`
	Auth   authConfig                   `yaml:"auth"`
	Images map[string]map[string]string `yaml:"images"`
	Cache  *struct {
		RetentionDays int `yaml:"retentionDays"`
		AWS           struct {
			Bucket string `yaml:"bucket"`
			Region string `yaml:"region"`
		} `yaml:"aws"`
	} `yaml:"cache"`
	Telemetry *telemetryConfig `yaml:"telemetry"`
	Alerts    *alertsConfig    `yaml:"alerts"`
}

type authConfig struct {
	Issuer               string   `yaml:"issuer"`
	ClientID             string   `yaml:"clientID"`
	ClientSecretName     string   `yaml:"clientSecretName"`
	AllowedEmails        []string `yaml:"allowedEmails"`
	AllowedDomains       []string `yaml:"allowedDomains"`
	AllowedGroups        []string `yaml:"allowedGroups"`
	SessionKeySecretName string   `yaml:"sessionKeySecretName"`
	AdminTokenSecretName string   `yaml:"adminTokenSecretName"`
}

var adminOnlyAuth = authConfig{AdminTokenSecretName: "auth/admin-token", SessionKeySecretName: "auth/session-keys"}

var configCases = []struct {
	name      string
	params    map[string]any
	subnets   map[string]string
	sgs       []string
	images    []string
	imageRefs map[string]string
	ci        string
	ciSecrets []string
	auth      authConfig
}{
	{
		name:      "github-created-vpc-3az",
		params:    map[string]any{"CIProvider": "github", "GitHubAppId": 4242, "RunnerImageArm64": "ami-0123456789abcdef0"},
		subnets:   map[string]string{"eu-west-1a": "subnet-00000000000000000", "eu-west-1b": "subnet-00000000000000001", "eu-west-1c": "subnet-00000000000000002"},
		sgs:       []string{"sg-00000000000000001"},
		images:    []string{"ubuntu24-full-arm64", "ubuntu24-full-x64"},
		imageRefs: map[string]string{"ubuntu24-full-arm64": "ami-0123456789abcdef0", "ubuntu24-full-x64": "/spotlane/images/ubuntu24-full-x64"},
		ci:        "github",
		ciSecrets: []string{"GitHubPrivateKeySecret", "GitHubWebhookSecret"},
		auth:      adminOnlyAuth,
	},
	{
		name: "gitlab-existing-network-x64",
		params: map[string]any{
			"CIProvider": "gitlab", "GitLabBaseUrl": "https://gitlab.example.com", "RunnerImageBuild": "false",
			"RunnerImageArm64": "/spotlane/images/arm64", "RunnerImageX64": "resolve:ssm:/spotlane/images/x64:3",
			"ExistingSubnetMap": "eu-west-1a=subnet-0aaa,eu-west-1b=subnet-0bbb", "ExistingSecurityGroupIds": "sg-0aaa,sg-0bbb",
		},
		subnets:   map[string]string{"eu-west-1a": "subnet-0aaa", "eu-west-1b": "subnet-0bbb"},
		sgs:       []string{"sg-0aaa", "sg-0bbb"},
		images:    []string{"ubuntu24-full-arm64", "ubuntu24-full-x64"},
		imageRefs: map[string]string{"ubuntu24-full-arm64": "/spotlane/images/arm64", "ubuntu24-full-x64": "resolve:ssm:/spotlane/images/x64:3"},
		ci:        "gitlab",
		ciSecrets: []string{"GitLabApiTokenSecret", "GitLabWebhookSecret"},
		auth:      adminOnlyAuth,
	},
	{
		name:      "buildkite-created-vpc-2az-default-sg",
		params:    map[string]any{"CIProvider": "buildkite", "RunnerImageArm64": "ami-0123456789abcdef0", "AvailabilityZoneCount": "2", "RunnerImageBuild": "false"},
		subnets:   map[string]string{"eu-west-1a": "subnet-00000000000000000", "eu-west-1b": "subnet-00000000000000001"},
		sgs:       []string{"sg-00000000000000001"},
		images:    []string{"ubuntu24-full-arm64"},
		ci:        "buildkite",
		ciSecrets: []string{"BuildkiteWebhookSecret", "BuildkiteAgentTokenSecret", "BuildkiteApiTokenSecret"},
		auth:      adminOnlyAuth,
	},
	{
		name: "github-oidc-confidential",
		params: map[string]any{
			"CIProvider": "github", "GitHubAppId": 7,
			"OidcIssuer": "https://login.example.com/tenant/v2.0", "OidcClientId": "spotlane", "OidcConfidentialClient": "true",
			"OidcAllowedEmails": "ops@example.com,dev@example.com", "OidcAllowedDomains": "example.com", "OidcAllowedGroups": "ci-admins,Platform Team",
		},
		subnets:   map[string]string{"eu-west-1a": "subnet-00000000000000000", "eu-west-1b": "subnet-00000000000000001", "eu-west-1c": "subnet-00000000000000002"},
		sgs:       []string{"sg-00000000000000001"},
		images:    []string{"ubuntu24-full-arm64", "ubuntu24-full-x64"},
		imageRefs: map[string]string{"ubuntu24-full-arm64": "/spotlane/images/ubuntu24-full-arm64", "ubuntu24-full-x64": "/spotlane/images/ubuntu24-full-x64"},
		ci:        "github",
		ciSecrets: []string{"GitHubPrivateKeySecret", "GitHubWebhookSecret"},
		auth: authConfig{
			Issuer: "https://login.example.com/tenant/v2.0", ClientID: "spotlane", ClientSecretName: "auth/oidc-client-secret",
			AllowedEmails: []string{"ops@example.com", "dev@example.com"}, AllowedDomains: []string{"example.com"}, AllowedGroups: []string{"ci-admins", "Platform Team"},
			AdminTokenSecretName: "auth/admin-token", SessionKeySecretName: "auth/session-keys",
		},
	},
	{
		name: "gitlab-oidc-public-groups-only",
		params: map[string]any{
			"CIProvider": "gitlab", "GitLabBaseUrl": "https://gitlab.com", "RunnerImageArm64": "ami-0123456789abcdef0", "RunnerImageBuild": "false",
			"OidcIssuer": "https://gitlab.example.com", "OidcClientId": "abc123", "OidcAllowedGroups": "infra",
		},
		subnets:   map[string]string{"eu-west-1a": "subnet-00000000000000000", "eu-west-1b": "subnet-00000000000000001", "eu-west-1c": "subnet-00000000000000002"},
		sgs:       []string{"sg-00000000000000001"},
		images:    []string{"ubuntu24-full-arm64"},
		ci:        "gitlab",
		ciSecrets: []string{"GitLabApiTokenSecret", "GitLabWebhookSecret"},
		auth: authConfig{
			Issuer: "https://gitlab.example.com", ClientID: "abc123", AllowedGroups: []string{"infra"},
			AdminTokenSecretName: "auth/admin-token", SessionKeySecretName: "auth/session-keys",
		},
	},
	{
		name:      "existing-network-no-sgs",
		params:    map[string]any{"CIProvider": "github", "GitHubAppId": 1, "RunnerImageArm64": "ami-0123456789abcdef0", "ExistingSubnetMap": "eu-west-1a=subnet-0aaa", "RunnerImageBuild": "false"},
		subnets:   map[string]string{"eu-west-1a": "subnet-0aaa"},
		images:    []string{"ubuntu24-full-arm64"},
		ci:        "github",
		ciSecrets: []string{"GitHubPrivateKeySecret", "GitHubWebhookSecret"},
		auth:      adminOnlyAuth,
	},
	{
		name: "built-images-custom-prefix-explicit-x64",
		params: map[string]any{
			"CIProvider": "github", "GitHubAppId": 3, "RunnerImageParameterPrefix": "/ci/runners/", "RunnerImageX64": "ami-0fedcba9876543210",
			"ExistingSubnetMap": "eu-west-1a=subnet-0aaa", "RunnerImageBuildSubnetId": "subnet-0ccc",
		},
		subnets:   map[string]string{"eu-west-1a": "subnet-0aaa"},
		images:    []string{"ubuntu24-full-arm64", "ubuntu24-full-x64"},
		imageRefs: map[string]string{"ubuntu24-full-arm64": "/ci/runners/images/ubuntu24-full-arm64", "ubuntu24-full-x64": "ami-0fedcba9876543210"},
		ci:        "github",
		ciSecrets: []string{"GitHubPrivateKeySecret", "GitHubWebhookSecret"},
		auth:      adminOnlyAuth,
	},
	{
		name:      "gitlab-telemetry-alerts",
		params:    withParams(observabilityParams, map[string]any{"CIProvider": "gitlab", "GitLabBaseUrl": "https://gitlab.example.com", "ExistingSubnetMap": "eu-west-1a=subnet-0aaa", "RunnerImageArm64": "ami-0123456789abcdef0", "RunnerImageBuild": "false"}),
		subnets:   map[string]string{"eu-west-1a": "subnet-0aaa"},
		images:    []string{"ubuntu24-full-arm64"},
		ci:        "gitlab",
		ciSecrets: append([]string{"GitLabApiTokenSecret", "GitLabWebhookSecret"}, observabilitySecrets...),
		auth:      adminOnlyAuth,
	},
}

func renderConfig(t *testing.T, s *stack) string {
	t.Helper()
	props := s.resources["ServerConfig"]["Properties"].(map[string]any)
	return s.eval(props["Value"]).(string)
}

func TestServerConfigRenders(t *testing.T) {
	tpl := loadTemplate(t)
	out := os.Getenv("SPOTLANE_RENDER_DIR")
	for _, tc := range configCases {
		t.Run(tc.name, func(t *testing.T) {
			s := newStack(tpl, tc.params)
			text := renderConfig(t, s)
			if out != "" {
				if err := os.WriteFile(filepath.Join(out, tc.name+".yaml"), []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			dec := yaml.NewDecoder(strings.NewReader(text))
			dec.KnownFields(true)
			var c serverConfig
			if err := dec.Decode(&c); err != nil {
				t.Fatalf("decode: %v\n%s", err, text)
			}
			if c.ControlPlaneURL != "https://abcdefghijklmnopqrstuvwxyz012345.lambda-url."+fakeRegion+".on.aws" {
				t.Errorf("controlPlaneURL = %q", c.ControlPlaneURL)
			}
			a := c.Platform.AWS
			if c.Platform.Kind != "aws" || a.Region != fakeRegion || a.TableName == "" || !strings.HasPrefix(a.QueueURL, "https://sqs.") || a.Bucket == "" || a.SecretPrefix != fakeStack+"/" {
				t.Errorf("platform = %+v", c.Platform)
			}
			cl := c.Clouds.AWS
			if !reflect.DeepEqual(cl.Regions, []string{fakeRegion}) || cl.PricingRegion != "us-east-1" || cl.InstanceProfile == "" {
				t.Errorf("clouds.aws = %+v", cl)
			}
			net := cl.Network[fakeRegion]
			if !reflect.DeepEqual(net.Subnets, tc.subnets) {
				t.Errorf("subnets = %v, want %v", net.Subnets, tc.subnets)
			}
			if len(net.SecurityGroupIDs) != len(tc.sgs) || (len(tc.sgs) > 0 && !reflect.DeepEqual(net.SecurityGroupIDs, tc.sgs)) {
				t.Errorf("securityGroupIds = %v, want %v", net.SecurityGroupIDs, tc.sgs)
			}
			got := map[string]bool{"github": c.CI.GitHub != nil, "gitlab": c.CI.GitLab != nil, "buildkite": c.CI.Buildkite != nil}
			for k, v := range got {
				if v != (k == tc.ci) {
					t.Errorf("ci.%s present = %v", k, v)
				}
			}
			if want := tc.ci == "github" && tc.params["ObjectStorageCache"] != "false"; want != (c.Cache != nil) {
				t.Errorf("cache = %+v, want present %v", c.Cache, want)
			} else if want && (c.Cache.RetentionDays != 10 || c.Cache.AWS.Region != fakeRegion || c.Cache.AWS.Bucket == "" || c.Cache.AWS.Bucket == a.Bucket) {
				t.Errorf("cache = %+v", c.Cache)
			}
			if c.CI.GitHub != nil && c.CI.GitHub.AppID != int64(toInt(tc.params["GitHubAppId"])) {
				t.Errorf("appID = %d", c.CI.GitHub.AppID)
			}
			if c.CI.GitLab != nil && c.CI.GitLab.BaseURL != tc.params["GitLabBaseUrl"] {
				t.Errorf("baseURL = %q", c.CI.GitLab.BaseURL)
			}
			if !reflect.DeepEqual(c.Identity.AWSAccountIDs, []string{fakeAccount}) {
				t.Errorf("awsAccountIDs = %v", c.Identity.AWSAccountIDs)
			}
			var names []string
			for n, refs := range c.Images {
				names = append(names, n)
				if refs["aws"] == "" {
					t.Errorf("image %s has no aws reference", n)
				}
			}
			sort.Strings(names)
			if !reflect.DeepEqual(names, tc.images) {
				t.Errorf("images = %v, want %v", names, tc.images)
			}
			for n, want := range tc.imageRefs {
				if got := c.Images[n]["aws"]; got != want {
					t.Errorf("image %s aws = %q, want %q", n, got, want)
				}
			}
			if !reflect.DeepEqual(c.Auth, tc.auth) {
				t.Errorf("auth = %+v, want %+v", c.Auth, tc.auth)
			}
			_, hasClientSecret := s.resources["OidcClientSecret"]
			if !hasClientSecret || s.condition(s.resources["OidcClientSecret"]["Condition"].(string)) != (tc.auth.ClientSecretName != "") {
				t.Errorf("OidcClientSecret created without clientSecretName in the config, or the reverse")
			}
			if len(text) > freeParameterBytes {
				t.Errorf("config is %d bytes, over the 4 KB of a free standard parameter", len(text))
			}
			for _, name := range tc.ciSecrets {
				if cond, _ := s.resources[name]["Condition"].(string); cond == "" || !s.condition(cond) {
					t.Errorf("secret %s not created for %s", name, tc.ci)
				}
			}
		})
	}
}

func toInt(v any) int {
	n, _ := strconv.Atoi(fmt.Sprint(v))
	return n
}

func TestSecretNamesMatchServer(t *testing.T) {
	tpl := loadTemplate(t)
	s := newStack(tpl, map[string]any{"RunnerImageArm64": "ami-0123456789abcdef0"})
	want := map[string]string{
		"TokenKeySecret":            "token-key",
		"InternalKeySecret":         "internal-key",
		"GitHubPrivateKeySecret":    "github/private-key",
		"GitHubWebhookSecret":       "github/webhook-secret",
		"GitLabApiTokenSecret":      "gitlab/api-token",
		"GitLabWebhookSecret":       "gitlab/webhook-secret",
		"BuildkiteWebhookSecret":    "buildkite/webhook-secret",
		"BuildkiteAgentTokenSecret": "buildkite/agent-token",
		"BuildkiteApiTokenSecret":   "buildkite/api-token",
		"AdminTokenSecret":          "auth/admin-token",
		"SessionKeysSecret":         "auth/session-keys",
		"OidcClientSecret":          "auth/oidc-client-secret",

		"OtlpHeadersSecret":           "telemetry/otlp-headers",
		"AlertsSlackWebhookUrlSecret": "alerts/slack-webhook-url",
		"AlertsWebhookSigningSecret":  "alerts/webhook-signing-secret",
		"AlertsSmtpPasswordSecret":    "alerts/smtp-password",
	}
	generatedSecrets := map[string]bool{"TokenKeySecret": true, "InternalKeySecret": true, "AdminTokenSecret": true, "SessionKeysSecret": true}
	for res, name := range want {
		props := tpl.Resources[res]["Properties"].(map[string]any)
		if got := s.eval(props["Name"]); got != fakeStack+"/"+name {
			t.Errorf("%s name = %v, want %s", res, got, fakeStack+"/"+name)
		}
		gen, hasGen := props["GenerateSecretString"].(map[string]any)
		generated := generatedSecrets[res]
		if generated != hasGen {
			t.Errorf("%s generated = %v", res, hasGen)
		}
		if hasGen && toInt(gen["PasswordLength"]) < 32 {
			t.Errorf("%s shorter than 32 bytes", res)
		}
		if _, ok := props["SecretString"]; ok {
			t.Errorf("%s must not embed a value in the template", res)
		}
	}
}

func TestSessionKeyIsBase64OfAtLeast32Bytes(t *testing.T) {
	tpl := loadTemplate(t)
	gen := tpl.Resources["SessionKeysSecret"]["Properties"].(map[string]any)["GenerateSecretString"].(map[string]any)
	n := toInt(gen["PasswordLength"])
	if n%4 != 0 || n/4*3 < 32 {
		t.Errorf("PasswordLength %d does not decode as unpadded std base64 to at least 32 bytes", n)
	}
	if fmt.Sprint(gen["ExcludePunctuation"]) != "true" || fmt.Sprint(gen["IncludeSpace"]) != "false" {
		t.Errorf("session key alphabet must be letters and digits only (a subset of base64): %v", gen)
	}
	for _, k := range []string{"ExcludeCharacters", "ExcludeLowercase", "ExcludeUppercase", "ExcludeNumbers", "GenerateStringKey", "SecretStringTemplate"} {
		if _, ok := gen[k]; ok {
			t.Errorf("session key generator sets %s", k)
		}
	}
	admin := tpl.Resources["AdminTokenSecret"]["Properties"].(map[string]any)["GenerateSecretString"].(map[string]any)
	if l := toInt(admin["PasswordLength"]); l < 32 || l > 512 {
		t.Errorf("admin token length %d outside the server's 32..512", l)
	}
}

func TestOidcRules(t *testing.T) {
	tpl := loadTemplate(t)
	cases := []struct {
		params map[string]any
		ok     bool
	}{
		{map[string]any{}, true},
		{map[string]any{"OidcIssuer": "https://login.example.com"}, false},
		{map[string]any{"OidcIssuer": "https://login.example.com", "OidcClientId": "x"}, false},
		{map[string]any{"OidcIssuer": "https://login.example.com", "OidcAllowedDomains": "example.com"}, false},
		{map[string]any{"OidcIssuer": "https://login.example.com", "OidcClientId": "x", "OidcAllowedDomains": "example.com"}, true},
		{map[string]any{"OidcIssuer": "https://login.example.com", "OidcClientId": "x", "OidcAllowedGroups": "g"}, true},
	}
	for _, tc := range cases {
		params := map[string]any{"ServerSourceImage": releaseImage, "RunnerImageBuilderSourceImage": builderImage}
		for k, v := range tc.params {
			params[k] = v
		}
		if ok := rulesPass(tpl, newStack(tpl, params)); ok != tc.ok {
			t.Errorf("rules with %v: ok = %v, want %v", tc.params, ok, tc.ok)
		}
	}
}

func rulesPass(tpl template, s *stack) bool {
	ok := true
	for _, r := range tpl.Rules {
		if c, has := r["RuleCondition"]; has && !s.truth(c) {
			continue
		}
		for _, a := range r["Assertions"].([]any) {
			if !s.truth(a.(map[string]any)["Assert"]) {
				ok = false
			}
		}
	}
	return ok
}

func TestCacheBucketIsOptional(t *testing.T) {
	tpl := loadTemplate(t)
	for name, c := range map[string]struct {
		params map[string]any
		want   bool
	}{
		"default": {params: map[string]any{"CIProvider": "github"}, want: true},
		"off":     {params: map[string]any{"CIProvider": "github", "ObjectStorageCache": "false"}},
		"gitlab":  {params: map[string]any{"CIProvider": "gitlab"}},
	} {
		s := newStack(tpl, c.params)
		for _, r := range []string{"CacheBucket", "CacheBucketPolicy"} {
			if cond, _ := s.resources[r]["Condition"].(string); cond == "" || s.condition(cond) != c.want {
				t.Errorf("%s: %s created = %v, want %v", name, r, !c.want, c.want)
			}
		}
		if got := strings.Contains(renderConfig(t, s), "cache: {retentionDays: 10"); got != c.want {
			t.Errorf("%s: cache configured = %v", name, got)
		}
	}
}

func policyActions(t *testing.T, tpl template) map[string][]string {
	t.Helper()
	return roleActions(t, tpl, "ServerRole")
}

func roleActions(t *testing.T, tpl template, role string) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	for _, p := range tpl.Resources[role]["Properties"].(map[string]any)["Policies"].([]any) {
		doc := p.(map[string]any)["PolicyDocument"].(map[string]any)
		for _, st := range doc["Statement"].([]any) {
			m := st.(map[string]any)
			if branches, ok := m["Fn::If"].([]any); ok {
				m = branches[1].(map[string]any)
			}
			var acts []string
			switch a := m["Action"].(type) {
			case string:
				acts = []string{a}
			case []any:
				for _, x := range a {
					acts = append(acts, x.(string))
				}
			}
			sort.Strings(acts)
			out[m["Sid"].(string)] = acts
		}
	}
	return out
}

func TestServerRoleIsLeastPrivilege(t *testing.T) {
	want := map[string][]string{
		"Logs":                         {"logs:CreateLogStream", "logs:PutLogEvents"},
		"PullServerImage":              {"ecr:BatchGetImage", "ecr:GetDownloadUrlForLayer"},
		"ReadConfig":                   {"ssm:GetParameter"},
		"Store":                        {"dynamodb:GetItem", "dynamodb:PutItem", "dynamodb:Query", "dynamodb:UpdateItem"},
		"Enqueue":                      {"sqs:SendMessage"},
		"ConsumeQueue":                 {"sqs:DeleteMessage", "sqs:GetQueueAttributes", "sqs:ReceiveMessage"},
		"Secrets":                      {"secretsmanager:GetSecretValue"},
		"WriteSecrets":                 {"secretsmanager:PutSecretValue"},
		"BlobObjects":                  {"s3:DeleteObject", "s3:GetObject", "s3:PutObject"},
		"BlobList":                     {"s3:ListBucket"},
		"CacheObjects":                 {"s3:AbortMultipartUpload", "s3:DeleteObject", "s3:GetObject", "s3:PutObject"},
		"CacheList":                    {"s3:ListBucket"},
		"Discover":                     {"ec2:DescribeImages", "ec2:DescribeInstanceTypes", "ec2:DescribeInstances", "ec2:DescribeSnapshots", "ec2:DescribeSpotPriceHistory", "pricing:GetProducts"},
		"LaunchTaggedOnly":             {"ec2:RunInstances"},
		"LaunchSupportingResources":    {"ec2:RunInstances"},
		"TagOnLaunch":                  {"ec2:CreateTags"},
		"TerminateManagedOnly":         {"ec2:TerminateInstances"},
		"RestoreManagedSnapshots":      {"ec2:RunInstances"},
		"SnapshotManagedVolumes":       {"ec2:CreateSnapshot"},
		"CreateTaggedSnapshots":        {"ec2:CreateSnapshot"},
		"TagOnSnapshot":                {"ec2:CreateTags"},
		"DeleteManagedSnapshots":       {"ec2:DeleteSnapshot"},
		"StopStartManagedOnly":         {"ec2:StartInstances", "ec2:StopInstances"},
		"PassRunnerRole":               {"iam:PassRole"},
		"ResolveRunnerImageParameters": {"ssm:GetParameter", "ssm:GetParameters"},
	}
	got := policyActions(t, loadTemplate(t))
	if !reflect.DeepEqual(got, want) {
		t.Errorf("server role actions changed\n got: %v\nwant: %v", got, want)
	}
	for sid, acts := range got {
		for _, a := range acts {
			if strings.Contains(a, "*") {
				t.Errorf("%s uses wildcard action %s", sid, a)
			}
		}
	}
}

func TestSnapshotStatementsRequireManagedTag(t *testing.T) {
	want := map[string][2]string{
		"RestoreManagedSnapshots": {"aws:ResourceTag/spotlane-managed", "true"},
		"SnapshotManagedVolumes":  {"aws:ResourceTag/spotlane-managed", "true"},
		"CreateTaggedSnapshots":   {"aws:RequestTag/spotlane-managed", "true"},
		"TagOnSnapshot":           {"ec2:CreateAction", "CreateSnapshot"},
		"DeleteManagedSnapshots":  {"aws:ResourceTag/spotlane-managed", "true"},
	}
	seen := 0
	for _, p := range loadTemplate(t).Resources["ServerRole"]["Properties"].(map[string]any)["Policies"].([]any) {
		for _, st := range p.(map[string]any)["PolicyDocument"].(map[string]any)["Statement"].([]any) {
			m := st.(map[string]any)
			sid, _ := m["Sid"].(string)
			w, ok := want[sid]
			if !ok {
				continue
			}
			seen++
			cond, _ := m["Condition"].(map[string]any)
			if !reflect.DeepEqual(cond, map[string]any{"StringEquals": map[string]any{w[0]: w[1]}}) {
				t.Errorf("%s condition = %v", m["Sid"], cond)
			}
		}
	}
	if seen != len(want) {
		t.Errorf("found %d snapshot statements, want %d", seen, len(want))
	}
}

func TestWriteSecretsIsSessionKeysAndEnabledCISecrets(t *testing.T) {
	tpl := loadTemplate(t)
	var stmt map[string]any
	for _, p := range tpl.Resources["ServerRole"]["Properties"].(map[string]any)["Policies"].([]any) {
		for _, st := range p.(map[string]any)["PolicyDocument"].(map[string]any)["Statement"].([]any) {
			if m := st.(map[string]any); m["Sid"] == "WriteSecrets" {
				stmt = m
			}
		}
	}
	if stmt == nil {
		t.Fatal("WriteSecrets statement missing")
	}
	for _, tc := range configCases {
		s := newStack(tpl, tc.params)
		want := []any{"physical-SessionKeysSecret"}
		for _, r := range tc.ciSecrets {
			want = append(want, "physical-"+r)
		}
		got := s.eval(stmt["Resource"])
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: WriteSecrets resources = %v, want %v", tc.name, got, want)
		}
		for _, r := range got.([]any) {
			name := strings.TrimPrefix(r.(string), "physical-")
			if cond, ok := s.resources[name]["Condition"].(string); ok && !s.condition(cond) {
				t.Errorf("%s: WriteSecrets references %s, which is not created", tc.name, name)
			}
		}
	}
}

func TestTickInputIsPassThroughEvent(t *testing.T) {
	tpl := loadTemplate(t)
	target := tpl.Resources["TickSchedule"]["Properties"].(map[string]any)["Target"].(map[string]any)
	var in map[string]any
	if err := json.Unmarshal([]byte(target["Input"].(string)), &in); err != nil {
		t.Fatalf("tick input is not JSON: %v", err)
	}
	if in["spotlane"] != "tick" {
		t.Errorf("tick input = %v", in)
	}
	for _, k := range []string{"requestContext", "httpMethod", "Records"} {
		if _, ok := in[k]; ok {
			t.Errorf("tick input must not contain %q", k)
		}
	}
	fn := tpl.Resources["ServerFunction"]["Properties"].(map[string]any)
	env := fn["Environment"].(map[string]any)["Variables"].(map[string]any)
	if env["AWS_LWA_PASS_THROUGH_PATH"] != "/internal/v1/aws/events" {
		t.Errorf("pass-through path = %v", env["AWS_LWA_PASS_THROUGH_PATH"])
	}
	s := newStack(tpl, map[string]any{"RunnerImageArm64": "ami-0123456789abcdef0"})
	name := s.eval(tpl.Resources["TickSchedule"]["Properties"].(map[string]any)["Name"])
	if arn := s.eval(env["SPOTLANE_AWS_TICK_SCHEDULE_ARN"]); arn != fmt.Sprintf("arn:aws:scheduler:%s:%s:schedule/default/%s", fakeRegion, fakeAccount, name) {
		t.Errorf("tick schedule ARN env = %v", arn)
	}
}

func TestQueueSettings(t *testing.T) {
	tpl := loadTemplate(t)
	q := tpl.Resources["Queue"]["Properties"].(map[string]any)
	if toInt(q["DelaySeconds"]) != 0 {
		t.Errorf("DelaySeconds = %v, server requires 0", q["DelaySeconds"])
	}
	if _, fifo := q["FifoQueue"]; fifo {
		t.Error("queue must be a standard queue")
	}
	fnTimeout := toInt(tpl.Resources["ServerFunction"]["Properties"].(map[string]any)["Timeout"])
	if vis := toInt(q["VisibilityTimeout"]); vis < 6*fnTimeout {
		t.Errorf("VisibilityTimeout %d < 6 x function timeout %d", vis, fnTimeout)
	}
	esm := tpl.Resources["QueueEventSource"]["Properties"].(map[string]any)
	if !reflect.DeepEqual(esm["FunctionResponseTypes"], []any{"ReportBatchItemFailures"}) {
		t.Errorf("FunctionResponseTypes = %v", esm["FunctionResponseTypes"])
	}
}

func TestQueuePoliciesHaveOneResourcePerStatement(t *testing.T) {
	tpl := loadTemplate(t)
	seen := 0
	for name, r := range tpl.Resources {
		if r["Type"] != "AWS::SQS::QueuePolicy" {
			continue
		}
		seen++
		props := r["Properties"].(map[string]any)
		if q := props["Queues"].([]any); len(q) != 1 {
			t.Errorf("%s: %d queues, want 1", name, len(q))
		}
		for _, st := range props["PolicyDocument"].(map[string]any)["Statement"].([]any) {
			if _, list := st.(map[string]any)["Resource"].([]any); list {
				t.Errorf("%s: statement lists several resources; SQS accepts exactly one", name)
			}
		}
	}
	if seen != 2 {
		t.Fatalf("queue policies: %d, want 2", seen)
	}
}

func TestConfigRevisionListsEveryServerConfigParameter(t *testing.T) {
	tpl := loadTemplate(t)
	raw, err := os.ReadFile("template.yaml")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, _ := strings.Cut(string(raw), "\n  ServerConfig:\n")
	block, _, ok := strings.Cut(rest, "\n  ServerRepository:\n")
	_, rest, _ = strings.Cut(string(raw), "SPOTLANE_CONFIG_REVISION:")
	revision, _, found := strings.Cut(rest, "\n  ServerAsyncConfig:")
	if !ok || !found {
		t.Fatal("server config or revision not found")
	}
	used := block
	for range 5 {
		for name, c := range tpl.Conditions {
			if strings.Contains(used, name) {
				b, _ := json.Marshal(c)
				used += string(b)
			}
		}
	}
	for name := range tpl.Parameters {
		re := regexp.MustCompile(`\b` + name + `\b`)
		if re.MatchString(used) && !re.MatchString(revision) {
			t.Errorf("%s changes server.yaml but not SPOTLANE_CONFIG_REVISION, so warm servers keep the old config", name)
		}
	}
}

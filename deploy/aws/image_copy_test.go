package aws

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var serverCopyResources = []string{"ServerRepository", "ServerImageCopy"}

var sharedCopyResources = []string{
	"ImageCopyBuildLogGroup",
	"ImageCopyBuildRole",
	"ImageCopyProject",
	"ImageCopyFunctionLogGroup",
	"ImageCopyFunctionRole",
	"ImageCopyFunction",
}

var imageCopyResources = append(slices.Clone(serverCopyResources), sharedCopyResources...)

const overrideImage = "123456789012.dkr.ecr.eu-west-1.amazonaws.com/spotlane/server@sha256:3333333333333333333333333333333333333333333333333333333333333333"

func props(tpl template, res string) map[string]any {
	return tpl.Resources[res]["Properties"].(map[string]any)
}

func TestServerImageSourceRule(t *testing.T) {
	tpl := loadTemplate(t)
	cases := []struct {
		params map[string]any
		ok     bool
	}{
		{map[string]any{}, false},
		{map[string]any{"ServerSourceImage": releaseImage}, true},
		{map[string]any{"ServerImageUri": overrideImage}, true},
		{map[string]any{"ServerSourceImage": releaseImage, "ServerImageUri": overrideImage}, true},
	}
	for _, tc := range cases {
		tc.params["RunnerImageBuilderSourceImage"] = builderImage
	}
	for _, tc := range cases {
		if ok := rulesPass(tpl, newStack(tpl, tc.params)); ok != tc.ok {
			t.Errorf("rules with %v: ok = %v, want %v", tc.params, ok, tc.ok)
		}
	}
}

func TestServerImageParameterPatterns(t *testing.T) {
	tpl := loadTemplate(t)
	src := tpl.Parameters["ServerSourceImage"]
	if d, ok := src["Default"].(string); !ok || (d != "" && !strings.HasPrefix(d, "ghcr.io/spotlane/spotlane-server@sha256:")) {
		t.Errorf("ServerSourceImage default = %v, want empty on main or the release's ghcr.io digest", src["Default"])
	}
	if tpl.Parameters["ServerImageUri"]["Default"] != "" {
		t.Errorf("ServerImageUri must default to empty (override only)")
	}
	cases := []struct {
		param, value string
		ok           bool
	}{
		{"ServerSourceImage", "", true},
		{"ServerSourceImage", releaseImage, true},
		{"ServerSourceImage", "registry.example.com:5000/team/spotlane-server@sha256:" + strings.Repeat("a", 64), true},
		{"ServerSourceImage", "ghcr.io/spotlane/spotlane-server:v0.1.0-aws", false},
		{"ServerSourceImage", "ghcr.io/spotlane/spotlane-server:v0.1.0-aws@sha256:" + strings.Repeat("a", 64), false},
		{"ServerImageUri", "", true},
		{"ServerImageUri", overrideImage, true},
		{"ServerImageUri", "123456789012.dkr.ecr.eu-west-1.amazonaws.com/spotlane/server:v0.1.0", true},
		{"ServerImageUri", releaseImage, false},
	}
	for _, tc := range cases {
		re := regexp.MustCompile(tpl.Parameters[tc.param]["AllowedPattern"].(string))
		if got := re.MatchString(tc.value); got != tc.ok {
			t.Errorf("%s %q accepted = %v, want %v", tc.param, tc.value, got, tc.ok)
		}
	}
}

func TestServerImageCopyOrOverride(t *testing.T) {
	tpl := loadTemplate(t)
	for _, res := range imageCopyResources {
		if _, ok := tpl.Resources[res]; !ok {
			t.Fatalf("resource %s missing", res)
		}
	}
	pullResource := func(s *stack) any {
		for _, p := range props(tpl, "ServerRole")["Policies"].([]any) {
			for _, st := range p.(map[string]any)["PolicyDocument"].(map[string]any)["Statement"].([]any) {
				if m := st.(map[string]any); m["Sid"] == "PullServerImage" {
					return s.eval(m["Resource"])
				}
			}
		}
		t.Fatal("PullServerImage statement missing")
		return nil
	}
	imageURI := func(s *stack) any {
		return s.eval(props(tpl, "ServerFunction")["Code"].(map[string]any)["ImageUri"])
	}

	s := newStack(tpl, map[string]any{"ServerSourceImage": releaseImage})
	for _, res := range imageCopyResources {
		if cond, _ := tpl.Resources[res]["Condition"].(string); cond == "" || !s.condition(cond) {
			t.Errorf("copy mode: %s not created", res)
		}
	}
	wantURI := fakeAccount + ".dkr.ecr." + fakeRegion + ".amazonaws.com/" + fakeRepository + "@" + fakeCopiedDigest
	if got := imageURI(s); got != wantURI {
		t.Errorf("copy mode ImageUri = %v, want %v", got, wantURI)
	}
	if got := pullResource(s); got != "arn:aws:ecr:"+fakeRegion+":"+fakeAccount+":repository/"+fakeRepository {
		t.Errorf("copy mode PullServerImage resource = %v", got)
	}
	cr := s.eval(props(tpl, "ServerImageCopy")).(map[string]any)
	if cr["SourceImage"] != releaseImage || cr["RepositoryName"] != fakeRepository || cr["Tag"] != "sha256-"+strings.Repeat("2", 64) ||
		cr["Platform"] != "linux/arm64" || cr["RepositoryUri"] != fakeAccount+".dkr.ecr."+fakeRegion+".amazonaws.com/"+fakeRepository {
		t.Errorf("custom resource properties = %v", cr)
	}

	s = newStack(tpl, map[string]any{"ServerSourceImage": releaseImage, "ServerImageUri": overrideImage, "RunnerImageBuild": "false"})
	for _, res := range imageCopyResources {
		if cond, _ := tpl.Resources[res]["Condition"].(string); cond != "" && s.condition(cond) {
			t.Errorf("override mode without runner image build: %s created", res)
		}
	}
	if got := s.eval(props(tpl, "ImageCopyBuildRole")["Policies"]); got == nil {
		t.Error("image copy build role policies do not evaluate")
	}
	sb := newStack(tpl, map[string]any{"ServerImageUri": overrideImage})
	for _, res := range serverCopyResources {
		if cond := tpl.Resources[res]["Condition"].(string); sb.condition(cond) {
			t.Errorf("override mode with runner image build: %s created", res)
		}
	}
	for _, res := range sharedCopyResources {
		if cond := tpl.Resources[res]["Condition"].(string); !sb.condition(cond) {
			t.Errorf("override mode with runner image build: shared %s not created", res)
		}
	}
	for _, role := range []string{"ImageCopyBuildRole", "ImageCopyFunctionRole"} {
		text := fmt.Sprint(sb.eval(props(tpl, role)["Policies"]))
		if strings.Contains(text, fakeRepository) || !strings.Contains(text, fakeBuilderRepository) {
			t.Errorf("override mode: %s policies = %s, want the builder repository only", role, text)
		}
	}
	if got := imageURI(s); got != overrideImage {
		t.Errorf("override ImageUri = %v", got)
	}
	if got := pullResource(s); got != "arn:aws:ecr:"+fakeRegion+":"+fakeAccount+":repository/spotlane/server" {
		t.Errorf("override PullServerImage resource = %v", got)
	}
}

func TestServerRepositorySettings(t *testing.T) {
	tpl := loadTemplate(t)
	repo := tpl.Resources["ServerRepository"]
	if repo["DeletionPolicy"] != "Delete" || repo["UpdateReplacePolicy"] != "Delete" {
		t.Errorf("repository deletion policies = %v / %v", repo["DeletionPolicy"], repo["UpdateReplacePolicy"])
	}
	p := normalize(repo["Properties"]).(map[string]any)
	if p["EmptyOnDelete"] != "true" || p["ImageTagMutability"] != "IMMUTABLE" {
		t.Errorf("repository = %v", p)
	}
	if !reflect.DeepEqual(p["ImageScanningConfiguration"], map[string]any{"ScanOnPush": "true"}) {
		t.Errorf("scanning = %v", p["ImageScanningConfiguration"])
	}
	if !reflect.DeepEqual(p["EncryptionConfiguration"], map[string]any{"EncryptionType": "AES256"}) {
		t.Errorf("encryption = %v", p["EncryptionConfiguration"])
	}
	if _, named := p["RepositoryName"]; named {
		t.Error("repository must not be named: stack names may contain upper case, ECR names may not")
	}
	var lc struct {
		Rules []struct {
			Selection struct {
				TagStatus   string `json:"tagStatus"`
				CountType   string `json:"countType"`
				CountNumber int    `json:"countNumber"`
			} `json:"selection"`
			Action struct {
				Type string `json:"type"`
			} `json:"action"`
		} `json:"rules"`
	}
	if err := json.Unmarshal([]byte(p["LifecyclePolicy"].(map[string]any)["LifecyclePolicyText"].(string)), &lc); err != nil {
		t.Fatalf("lifecycle policy: %v", err)
	}
	if len(lc.Rules) != 1 || lc.Rules[0].Selection.CountType != "imageCountMoreThan" || lc.Rules[0].Selection.CountNumber < 2 || lc.Rules[0].Action.Type != "expire" {
		t.Errorf("lifecycle policy = %+v, want one count rule keeping at least the current and previous image", lc)
	}
	s := newStack(tpl, map[string]any{"ServerSourceImage": releaseImage})
	fn := s.eval(props(tpl, "ServerFunction")["FunctionName"])
	stmt := s.eval(p["RepositoryPolicyText"]).(map[string]any)["Statement"].([]any)[0].(map[string]any)
	if got := stmt["Condition"].(map[string]any)["ArnLike"].(map[string]any)["aws:SourceArn"]; got != "arn:aws:lambda:"+fakeRegion+":"+fakeAccount+":function:"+fn.(string) {
		t.Errorf("repository policy source ARN = %v, function %v", got, fn)
	}
}

func TestImageCopyBuild(t *testing.T) {
	tpl := loadTemplate(t)
	p := props(tpl, "ImageCopyProject")
	env := p["Environment"].(map[string]any)
	if fmt.Sprint(env["PrivilegedMode"]) != "false" {
		t.Errorf("PrivilegedMode = %v", env["PrivilegedMode"])
	}
	if _, vpc := p["VpcConfig"]; vpc {
		t.Error("image copy build must not run in a VPC")
	}
	if env["Type"] != "LINUX_CONTAINER" || env["ComputeType"] != "BUILD_GENERAL1_SMALL" || !strings.HasPrefix(env["Image"].(string), "aws/codebuild/") {
		t.Errorf("environment = %v", env)
	}
	vars := map[string]string{}
	for _, v := range env["EnvironmentVariables"].([]any) {
		m := v.(map[string]any)
		if s, ok := m["Value"].(string); ok {
			vars[m["Name"].(string)] = s
		}
	}
	if !regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`).MatchString(vars["CRANE_VERSION"]) {
		t.Errorf("CRANE_VERSION = %q, want a pinned release", vars["CRANE_VERSION"])
	}
	if !regexp.MustCompile(`^[a-f0-9]{64}$`).MatchString(vars["CRANE_SHA256"]) {
		t.Errorf("CRANE_SHA256 = %q", vars["CRANE_SHA256"])
	}
	spec := p["Source"].(map[string]any)["BuildSpec"].(string)
	var bs struct {
		Version float64 `yaml:"version"`
		Phases  map[string]struct {
			Commands []string `yaml:"commands"`
		} `yaml:"phases"`
	}
	if err := yaml.Unmarshal([]byte(spec), &bs); err != nil {
		t.Fatalf("buildspec: %v", err)
	}
	var cmds []string
	for _, phase := range []string{"install", "build"} {
		cmds = append(cmds, bs.Phases[phase].Commands...)
	}
	all := strings.Join(cmds, "\n")
	verify, extract := strings.Index(all, "sha256sum -c"), strings.Index(all, "tar -xzf")
	if verify < 0 || extract < 0 || verify > extract {
		t.Error("crane must be checksum-verified before it is extracted")
	}
	for _, want := range []string{"${CRANE_VERSION}", `--platform "$PLATFORM" config`, `--platform "$PLATFORM" copy`, `test "$platform" = "$PLATFORM"`, "docker"} {
		if has := strings.Contains(all, want); has == (want == "docker") {
			t.Errorf("buildspec contains %q = %v", want, has)
		}
	}
	for _, line := range strings.Split(spec, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			t.Errorf("buildspec has a comment: %q", line)
		}
	}

	fn := props(tpl, "ImageCopyFunction")
	fnTimeout := toInt(fn["Timeout"])
	if fnTimeout > 900 {
		t.Errorf("function timeout %d over the Lambda maximum", fnTimeout)
	}
	if build := (toInt(p["TimeoutInMinutes"]) + toInt(p["QueuedTimeoutInMinutes"])) * 60; build+60 > fnTimeout {
		t.Errorf("build timeout plus queue timeout (%d s) leaves the function (%d s) no margin to report", build, fnTimeout)
	}
	if st := toInt(props(tpl, "ServerImageCopy")["ServiceTimeout"]); st <= fnTimeout || st > 3600 {
		t.Errorf("ServiceTimeout %d must exceed the function timeout %d and stay within 3600", st, fnTimeout)
	}
}

func TestImageCopyFunctionCode(t *testing.T) {
	tpl := loadTemplate(t)
	fn := props(tpl, "ImageCopyFunction")
	if fn["Runtime"] != "python3.13" || fn["Handler"] != "index.handler" {
		t.Errorf("runtime/handler = %v %v", fn["Runtime"], fn["Handler"])
	}
	code := fn["Code"].(map[string]any)["ZipFile"].(string)
	if strings.Contains(code, "#") {
		t.Error("inline code must not contain comments")
	}
	if strings.Contains(code, "cfnresponse") {
		t.Error("inline code sends its own response; do not depend on cfnresponse")
	}
	for _, want := range []string{`"SUCCESS"`, `"FAILED"`, `"ImageDigest"`, "get_remaining_time_in_millis", "stop_build", `"Delete"`} {
		if !strings.Contains(code, want) {
			t.Errorf("inline code lacks %s", want)
		}
	}
}

func TestImageCopyRolesAreLeastPrivilege(t *testing.T) {
	tpl := loadTemplate(t)
	want := map[string]map[string][]string{
		"ImageCopyBuildRole": {
			"Logs":          {"logs:CreateLogStream", "logs:PutLogEvents"},
			"RegistryLogin": {"ecr:GetAuthorizationToken"},
			"PushImages":    {"ecr:BatchCheckLayerAvailability", "ecr:BatchGetImage", "ecr:CompleteLayerUpload", "ecr:GetDownloadUrlForLayer", "ecr:InitiateLayerUpload", "ecr:PutImage", "ecr:UploadLayerPart"},
		},
		"ImageCopyFunctionRole": {
			"Logs":                  {"logs:CreateLogStream", "logs:PutLogEvents"},
			"RunBuild":              {"codebuild:BatchGetBuilds", "codebuild:StartBuild", "codebuild:StopBuild"},
			"ReadDigest":            {"ecr:DescribeImages"},
			"StartRunnerImageBuild": {"codebuild:StartBuild"},
		},
	}
	for role, w := range want {
		if got := roleActions(t, tpl, role); !reflect.DeepEqual(got, w) {
			t.Errorf("%s actions\n got: %v\nwant: %v", role, got, w)
		}
		for _, p := range props(tpl, role)["Policies"].([]any) {
			for _, st := range p.(map[string]any)["PolicyDocument"].(map[string]any)["Statement"].([]any) {
				m := st.(map[string]any)
				if branches, ok := m["Fn::If"].([]any); ok {
					m = branches[1].(map[string]any)
				}
				if m["Resource"] == "*" && m["Sid"] != "RegistryLogin" {
					t.Errorf("%s %s grants on every resource", role, m["Sid"])
				}
			}
		}
	}
}

package aws

import (
	"fmt"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var runnerImageBuildResources = []string{
	"BuilderRepository",
	"BuilderImageCopy",
	"RunnerImageBuildLogGroup",
	"RunnerImageBuildRole",
	"RunnerImageProject",
	"RunnerImageBuildTrigger",
}

var runnerImageScheduleResources = []string{"RunnerImageSchedulerRole", "RunnerImageRebuildSchedule"}

func created(s *stack, res string) bool {
	cond, _ := s.resources[res]["Condition"].(string)
	return cond == "" || s.condition(cond)
}

func statements(t *testing.T, tpl template, role string) map[string]map[string]any {
	t.Helper()
	out := map[string]map[string]any{}
	for _, p := range props(tpl, role)["Policies"].([]any) {
		for _, st := range p.(map[string]any)["PolicyDocument"].(map[string]any)["Statement"].([]any) {
			m := st.(map[string]any)
			if branches, ok := m["Fn::If"].([]any); ok {
				m = branches[1].(map[string]any)
			}
			out[m["Sid"].(string)] = m
		}
	}
	return out
}

func asStrings(v any) []string {
	switch x := v.(type) {
	case string:
		return []string{x}
	case []any:
		var out []string
		for _, e := range x {
			out = append(out, fmt.Sprint(e))
		}
		return out
	}
	return nil
}

func buildEnv(s *stack, tpl template) map[string]string {
	env := map[string]string{}
	for _, v := range props(tpl, "RunnerImageProject")["Environment"].(map[string]any)["EnvironmentVariables"].([]any) {
		m := v.(map[string]any)
		env[m["Name"].(string)] = fmt.Sprint(s.eval(m["Value"]))
	}
	return env
}

func TestRunnerImageRules(t *testing.T) {
	tpl := loadTemplate(t)
	cases := []struct {
		name   string
		params map[string]any
		ok     bool
	}{
		{"build with defaults", map[string]any{"RunnerImageBuilderSourceImage": builderImage}, true},
		{"build without builder image", map[string]any{"RunnerImageBuilderSourceImage": ""}, false},
		{"build with explicit images", map[string]any{"RunnerImageBuilderSourceImage": builderImage, "RunnerImageArm64": "ami-0123456789abcdef0"}, true},
		{"build with existing subnets and no build subnet", map[string]any{"RunnerImageBuilderSourceImage": builderImage, "ExistingSubnetMap": "eu-west-1a=subnet-0aaa"}, false},
		{"build with existing subnets and a build subnet", map[string]any{"RunnerImageBuilderSourceImage": builderImage, "ExistingSubnetMap": "eu-west-1a=subnet-0aaa", "RunnerImageBuildSubnetId": "subnet-0bbb"}, true},
		{"no build and no image", map[string]any{"RunnerImageBuild": "false", "RunnerImageBuilderSourceImage": ""}, false},
		{"no build with arm64 image", map[string]any{"RunnerImageBuild": "false", "RunnerImageBuilderSourceImage": "", "RunnerImageArm64": "ami-0123456789abcdef0"}, true},
		{"no build with existing subnets", map[string]any{"RunnerImageBuild": "false", "RunnerImageBuilderSourceImage": "", "RunnerImageArm64": "/spotlane/images/a", "ExistingSubnetMap": "eu-west-1a=subnet-0aaa"}, true},
	}
	for _, tc := range cases {
		params := map[string]any{"ServerSourceImage": releaseImage}
		for k, v := range tc.params {
			params[k] = v
		}
		if ok := rulesPass(tpl, newStack(tpl, params)); ok != tc.ok {
			t.Errorf("%s: rules ok = %v, want %v", tc.name, ok, tc.ok)
		}
	}
}

func TestRunnerImageParameters(t *testing.T) {
	tpl := loadTemplate(t)
	src := tpl.Parameters["RunnerImageBuilderSourceImage"]
	if d, ok := src["Default"]; ok && !strings.HasPrefix(fmt.Sprint(d), "ghcr.io/spotlane/spotlane-image-builder@sha256:") {
		t.Errorf("RunnerImageBuilderSourceImage default = %v, want none on main or the release's ghcr.io digest", d)
	}
	raw, err := os.ReadFile("template.yaml")
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if strings.Count(text, "\n  RunnerImageBuilderSourceImage:\n") != 1 {
		t.Error("RunnerImageBuilderSourceImage must be declared exactly once at parameter indentation")
	}
	if _, pinned := src["Default"]; !pinned && !strings.Contains(text, "\n  RunnerImageBuilderSourceImage:\n    Type: String\n    Description: ") {
		t.Error("RunnerImageBuilderSourceImage must start with Type then Description so the release pin can insert Default after Type")
	}
	re := regexp.MustCompile(src["AllowedPattern"].(string))
	for value, ok := range map[string]bool{
		"":           true,
		builderImage: true,
		"ghcr.io/spotlane/spotlane-image-builder:v0.1.0":                                            false,
		"registry.example.com:5000/mirror/spotlane-image-builder@sha256:" + strings.Repeat("a", 64): true,
	} {
		if re.MatchString(value) != ok {
			t.Errorf("RunnerImageBuilderSourceImage %q accepted = %v, want %v", value, !ok, ok)
		}
	}
	if d := tpl.Parameters["RunnerImageBuild"]["Default"]; d != "true" {
		t.Errorf("RunnerImageBuild default = %v, want true", d)
	}
	if d := tpl.Parameters["RunnerImageArm64"]["Default"]; d != "" {
		t.Errorf("RunnerImageArm64 default = %v, want empty (built image)", d)
	}
	for param, values := range map[string]map[string]bool{
		"RunnerImageArm64":         {"": true, "ami-0123456789abcdef0": true, "/spotlane/images/ubuntu24-full-arm64": true, "latest": false},
		"RunnerImageBuildSchedule": {"": true, "cron(0 3 ? * SUN *)": true, "rate(7 days)": true, "weekly": false, "cron(0 3 * * ? *); rm": false},
		"RunnerImageBuildSubnetId": {"": true, "subnet-0abc": true, "sg-0abc": false},
	} {
		re := regexp.MustCompile(tpl.Parameters[param]["AllowedPattern"].(string))
		for v, ok := range values {
			if re.MatchString(v) != ok {
				t.Errorf("%s %q accepted = %v, want %v", param, v, !ok, ok)
			}
		}
	}
	sched := fmt.Sprint(tpl.Parameters["RunnerImageBuildSchedule"]["Default"])
	if !regexp.MustCompile(`^cron\(\d+ \d+ \? \* (SUN|MON|TUE|WED|THU|FRI|SAT) \*\)$`).MatchString(sched) {
		t.Errorf("RunnerImageBuildSchedule default = %q, want a weekly cron", sched)
	}
	if k := toInt(tpl.Parameters["RunnerImageKeep"]["Default"]); k != 3 {
		t.Errorf("RunnerImageKeep default = %d", k)
	}
}

func TestRunnerImageBuildConditions(t *testing.T) {
	tpl := loadTemplate(t)
	all := append(append([]string{}, runnerImageBuildResources...), runnerImageScheduleResources...)
	for _, res := range all {
		if _, ok := tpl.Resources[res]; !ok {
			t.Fatalf("resource %s missing", res)
		}
	}
	on := newStack(tpl, map[string]any{"ServerSourceImage": releaseImage, "RunnerImageBuilderSourceImage": builderImage})
	for _, res := range all {
		if !created(on, res) {
			t.Errorf("build enabled: %s not created", res)
		}
	}
	for _, res := range sharedCopyResources {
		if !created(on, res) {
			t.Errorf("build enabled: shared copy resource %s not created", res)
		}
	}
	noSchedule := newStack(tpl, map[string]any{"RunnerImageBuilderSourceImage": builderImage, "RunnerImageBuildSchedule": ""})
	for _, res := range runnerImageBuildResources {
		if !created(noSchedule, res) {
			t.Errorf("empty schedule: %s not created", res)
		}
	}
	for _, res := range runnerImageScheduleResources {
		if created(noSchedule, res) {
			t.Errorf("empty schedule: %s created", res)
		}
	}
	off := newStack(tpl, map[string]any{"RunnerImageBuild": "false", "RunnerImageArm64": "ami-0123456789abcdef0"})
	for _, res := range all {
		if created(off, res) {
			t.Errorf("build disabled: %s created", res)
		}
	}
	raw, err := os.ReadFile("template.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Outputs map[string]map[string]any `yaml:"Outputs"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	for _, o := range []string{"RunnerImageBuildProject", "RunnerImageRebuildCommand", "RunnerImageParameterPath"} {
		if doc.Outputs[o]["Condition"] != "BuildRunnerImages" {
			t.Errorf("output %s condition = %v, want BuildRunnerImages", o, doc.Outputs[o]["Condition"])
		}
	}
}

func TestRunnerImageOutputs(t *testing.T) {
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
	outputs := doc.(map[string]any)["Outputs"].(map[string]any)
	tpl := loadTemplate(t)
	s := newStack(tpl, map[string]any{"RunnerImageBuilderSourceImage": builderImage})
	value := func(name string) any { return s.eval(outputs[name].(map[string]any)["Value"]) }
	if got, want := value("RunnerImageRebuildCommand"), "aws codebuild start-build --region "+fakeRegion+" --project-name "+fakeStack+"-runner-images"; got != want {
		t.Errorf("rebuild command = %v, want %v", got, want)
	}
	if got := value("RunnerImageBuildProject"); got != fakeStack+"-runner-images" {
		t.Errorf("project output = %v", got)
	}
	if got := value("RunnerImageParameterPath"); got != "/spotlane/images" {
		t.Errorf("parameter path output = %v", got)
	}
	if got := value("RunnerImages"); got != "/spotlane/images/ubuntu24-full-arm64, /spotlane/images/ubuntu24-full-x64" {
		t.Errorf("runner images output = %v", got)
	}
	s = newStack(tpl, map[string]any{"RunnerImageBuild": "false", "RunnerImageArm64": "ami-0123456789abcdef0"})
	if got := value("RunnerImages"); got != "ami-0123456789abcdef0, none" {
		t.Errorf("runner images output without build = %v", got)
	}
}

func TestRunnerImageProject(t *testing.T) {
	tpl := loadTemplate(t)
	p := props(tpl, "RunnerImageProject")
	env := p["Environment"].(map[string]any)
	if fmt.Sprint(env["PrivilegedMode"]) != "false" || env["Type"] != "LINUX_CONTAINER" || env["ImagePullCredentialsType"] != "SERVICE_ROLE" {
		t.Errorf("environment = %v", env)
	}
	if _, vpc := p["VpcConfig"]; vpc {
		t.Error("the build must not run in a VPC: Packer reaches the build VM over its public IP")
	}
	if m := toInt(p["TimeoutInMinutes"]); m < 120 || m > 480 {
		t.Errorf("TimeoutInMinutes = %d", m)
	}
	s := newStack(tpl, map[string]any{"RunnerImageBuilderSourceImage": builderImage})
	if got, want := s.eval(env["Image"]), fakeAccount+".dkr.ecr."+fakeRegion+".amazonaws.com/"+fakeBuilderRepository+"@"+fakeBuilderDigest; got != want {
		t.Errorf("build image = %v, want %v", got, want)
	}
	if got := s.eval(p["Name"]); got != fakeStack+"-runner-images" {
		t.Errorf("project name = %v", got)
	}
	logs := p["LogsConfig"].(map[string]any)["CloudWatchLogs"].(map[string]any)
	if logs["Status"] != "ENABLED" || !reflect.DeepEqual(logs["GroupName"], map[string]any{"Ref": "RunnerImageBuildLogGroup"}) {
		t.Errorf("logs = %v", logs)
	}
	if !reflect.DeepEqual(props(tpl, "RunnerImageBuildLogGroup")["RetentionInDays"], map[string]any{"Ref": "LogRetentionDays"}) {
		t.Error("build log group must use LogRetentionDays")
	}

	want := map[string]string{
		"SPOTLANE_CLOUD":                "aws",
		"SPOTLANE_IMAGES":               "ubuntu24-full-x64 ubuntu24-full-arm64",
		"SPOTLANE_KEEP":                 "3",
		"SPOTLANE_AWS_PARAMETER_PREFIX": "/spotlane/images",
		"PKR_VAR_aws_region":            fakeRegion,
		"PKR_VAR_aws_subnet_id":         "subnet-00000000000000000",
	}
	if got := buildEnv(s, tpl); !reflect.DeepEqual(got, want) {
		t.Errorf("build env\n got: %v\nwant: %v", got, want)
	}
	s = newStack(tpl, map[string]any{"RunnerImageBuilderSourceImage": builderImage, "RunnerImageBuildSubnetId": "subnet-0ccc", "RunnerImageKeep": 5, "RunnerImageParameterPrefix": "/"})
	got := buildEnv(s, tpl)
	if got["PKR_VAR_aws_subnet_id"] != "subnet-0ccc" || got["SPOTLANE_KEEP"] != "5" || got["SPOTLANE_AWS_PARAMETER_PREFIX"] != "/images" {
		t.Errorf("override env = %v", got)
	}
	s = newStack(tpl, map[string]any{"RunnerImageBuilderSourceImage": builderImage, "ExistingSubnetMap": "eu-west-1a=subnet-0aaa", "RunnerImageBuildSubnetId": "subnet-0ddd"})
	if got := buildEnv(s, tpl)["PKR_VAR_aws_subnet_id"]; got != "subnet-0ddd" {
		t.Errorf("existing network build subnet = %v", got)
	}

	spec := p["Source"].(map[string]any)["BuildSpec"].(string)
	var bs struct {
		Phases map[string]struct {
			Commands []string `yaml:"commands"`
		} `yaml:"phases"`
	}
	if err := yaml.Unmarshal([]byte(spec), &bs); err != nil {
		t.Fatalf("buildspec: %v", err)
	}
	if !reflect.DeepEqual(bs.Phases["build"].Commands, []string{"/opt/spotlane/run.sh"}) || len(bs.Phases) != 1 {
		t.Errorf("buildspec phases = %v, want only /opt/spotlane/run.sh", bs.Phases)
	}
	if strings.Contains(spec, "#") {
		t.Error("buildspec has a comment")
	}
}

func TestOptInRunnerImages(t *testing.T) {
	tpl := loadTemplate(t)
	base := "ubuntu24-full-x64 ubuntu24-full-arm64"
	for _, tc := range []struct {
		name         string
		params       map[string]any
		images       string
		gpu, windows bool
	}{
		{"default", nil, base, false, false},
		{"gpu", map[string]any{"RunnerImageBuildGpu": "true"}, base + " ubuntu24-gpu-x64", true, false},
		{"windows", map[string]any{"RunnerImageBuildWindows": "true"}, base + " windows25-full-x64", false, true},
		{"both", map[string]any{"RunnerImageBuildGpu": "true", "RunnerImageBuildWindows": "true"}, base + " ubuntu24-gpu-x64 windows25-full-x64", true, true},
		{"builds off", map[string]any{"RunnerImageBuildGpu": "true", "RunnerImageBuildWindows": "true", "RunnerImageBuild": "false", "RunnerImageArm64": "ami-0123456789abcdef0"}, base, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			params := map[string]any{"CIProvider": "github", "GitHubAppId": 1, "RunnerImageBuilderSourceImage": builderImage}
			for k, v := range tc.params {
				params[k] = v
			}
			s := newStack(tpl, params)
			if got := buildEnv(s, tpl)["SPOTLANE_IMAGES"]; got != tc.images {
				t.Errorf("SPOTLANE_IMAGES = %q, want %q", got, tc.images)
			}
			var c struct {
				Images map[string]map[string]string `yaml:"images"`
			}
			text := renderConfig(t, s)
			if err := yaml.Unmarshal([]byte(text), &c); err != nil {
				t.Fatalf("config: %v\n%s", err, text)
			}
			for img, want := range map[string]bool{"ubuntu24-gpu-x64": tc.gpu, "windows25-full-x64": tc.windows} {
				ref := c.Images[img]["aws"]
				if (ref == "/spotlane/images/"+img) != want || (ref != "") != want {
					t.Errorf("config image %s = %q, want configured %v", img, ref, want)
				}
			}
			var conditional any
			for _, p := range props(tpl, "RunnerImageBuildRole")["Policies"].([]any) {
				for _, st := range p.(map[string]any)["PolicyDocument"].(map[string]any)["Statement"].([]any) {
					if _, ok := st.(map[string]any)["Fn::If"]; ok {
						conditional = s.eval(st)
					}
				}
			}
			if m, _ := conditional.(map[string]any); (m["Sid"] == "ReadWindowsBuildPassword") != tc.windows {
				t.Errorf("password statement = %v, want granted %v", conditional, tc.windows)
			}
		})
	}
	before := newStack(tpl, map[string]any{"RunnerImageBuilderSourceImage": builderImage})
	after := newStack(tpl, map[string]any{"RunnerImageBuilderSourceImage": builderImage, "RunnerImageBuildGpu": "true"})
	trigger := props(tpl, "RunnerImageBuildTrigger")
	if reflect.DeepEqual(before.eval(trigger), after.eval(trigger)) {
		t.Error("turning on the GPU image must change the trigger so that a build starts")
	}
}

func TestRunnerImageParameterPrefixMatchesServer(t *testing.T) {
	tpl := loadTemplate(t)
	for _, prefix := range []string{"/spotlane/", "/", "/ci/runners/"} {
		s := newStack(tpl, map[string]any{"RunnerImageBuilderSourceImage": builderImage, "RunnerImageParameterPrefix": prefix})
		path := buildEnv(s, tpl)["SPOTLANE_AWS_PARAMETER_PREFIX"]
		if !regexp.MustCompile(`^(/[A-Za-z0-9_.-]+)+$`).MatchString(path) {
			t.Errorf("prefix %q: build path %q fails run.sh validation", prefix, path)
		}
		var serverGrant string
		for _, r := range asStrings(s.eval(statements(t, tpl, "ServerRole")["ResolveRunnerImageParameters"]["Resource"])) {
			if strings.Contains(r, ":"+fakeAccount+":") {
				serverGrant = r
			}
		}
		paramARN := func(name string) string {
			return "arn:aws:ssm:" + fakeRegion + ":" + fakeAccount + ":parameter" + name
		}
		for _, img := range []string{"ubuntu24-full-arm64", "ubuntu24-full-x64"} {
			if !strings.HasPrefix(paramARN(path+"/"+img), strings.TrimSuffix(serverGrant, "*")) {
				t.Errorf("prefix %q: server grant %s does not cover %s", prefix, serverGrant, path+"/"+img)
			}
		}
		buildGrant := s.eval(statements(t, tpl, "RunnerImageBuildRole")["PublishImageParameters"]["Resource"])
		if buildGrant != paramARN(path+"/*") {
			t.Errorf("prefix %q: build role parameter grant = %v, want %s", prefix, buildGrant, paramARN(path+"/*"))
		}
		text := renderConfig(t, s)
		if !strings.Contains(text, `aws: "`+path+`/ubuntu24-full-arm64"`) || !strings.Contains(text, `aws: "`+path+`/ubuntu24-full-x64"`) {
			t.Errorf("prefix %q: config does not default to the built parameters:\n%s", prefix, text)
		}
	}
}

func TestRunnerImageBuildRoleIsLeastPrivilege(t *testing.T) {
	tpl := loadTemplate(t)
	want := map[string][]string{
		"Logs":                      {"logs:CreateLogStream", "logs:PutLogEvents"},
		"RegistryLogin":             {"ecr:GetAuthorizationToken"},
		"PullBuilderImage":          {"ecr:BatchCheckLayerAvailability", "ecr:BatchGetImage", "ecr:GetDownloadUrlForLayer"},
		"Discover":                  {"ec2:DescribeImageAttribute", "ec2:DescribeImages", "ec2:DescribeInstanceStatus", "ec2:DescribeInstanceTypeOfferings", "ec2:DescribeInstanceTypes", "ec2:DescribeInstances", "ec2:DescribeKeyPairs", "ec2:DescribeRegions", "ec2:DescribeSecurityGroups", "ec2:DescribeSnapshots", "ec2:DescribeSubnets", "ec2:DescribeTags", "ec2:DescribeVolumes", "ec2:DescribeVpcs"},
		"LaunchTaggedBuildInstance": {"ec2:RunInstances"},
		"LaunchSupportingResources": {"ec2:RunInstances"},
		"CreateTemporaryAccess":     {"ec2:CreateKeyPair", "ec2:CreateSecurityGroup"},
		"CreateSecurityGroupInVpc":  {"ec2:CreateSecurityGroup"},
		"TagOnCreate":               {"ec2:CreateTags"},
		"TagBuiltImages":            {"ec2:CreateTags"},
		"ManageTemporaryAccess":     {"ec2:AuthorizeSecurityGroupIngress", "ec2:DeleteKeyPair", "ec2:DeleteSecurityGroup"},
		"ManageBuildInstance":       {"ec2:CreateImage", "ec2:ModifyInstanceAttribute", "ec2:StopInstances", "ec2:TerminateInstances"},
		"ReadWindowsBuildPassword":  {"ec2:GetPasswordData"},
		"CleanupBuildVolumes":       {"ec2:DeleteVolume"},
		"CreateTaggedImage":         {"ec2:CreateImage"},
		"ManageBuiltImages":         {"ec2:DeleteSnapshot", "ec2:DeregisterImage", "ec2:ModifyImageAttribute"},
		"PublishImageParameters":    {"ssm:GetParameter", "ssm:PutParameter"},
	}
	if got := roleActions(t, tpl, "RunnerImageBuildRole"); !reflect.DeepEqual(got, want) {
		t.Errorf("runner image build role actions\n got: %v\nwant: %v", got, want)
	}
	untagged := map[string]bool{"Logs": true, "RegistryLogin": true, "PullBuilderImage": true, "Discover": true, "LaunchSupportingResources": true, "CreateSecurityGroupInVpc": true, "PublishImageParameters": true}
	for sid, st := range statements(t, tpl, "RunnerImageBuildRole") {
		if st["Resource"] == "*" && sid != "Discover" && sid != "RegistryLogin" {
			t.Errorf("%s grants on every resource", sid)
		}
		for _, a := range asStrings(st["Action"]) {
			if strings.Contains(a, "*") {
				t.Errorf("%s uses wildcard action %s", sid, a)
			}
			if sid == "Discover" && !strings.HasPrefix(a, "ec2:Describe") {
				t.Errorf("Discover grants %s", a)
			}
		}
		if untagged[sid] {
			continue
		}
		cond, _ := st["Condition"].(map[string]any)
		eq, _ := cond["StringEquals"].(map[string]any)
		var tag any
		for _, k := range []string{"aws:RequestTag/spotlane-builder", "aws:ResourceTag/spotlane-builder"} {
			if v, ok := eq[k]; ok {
				tag = v
			}
		}
		if tag != "installer" {
			t.Errorf("%s is not limited to resources tagged spotlane-builder=installer: %v", sid, cond)
		}
	}
	st := statements(t, tpl, "RunnerImageBuildRole")
	for _, sid := range []string{"ManageTemporaryAccess", "ManageBuildInstance", "ReadWindowsBuildPassword", "ManageBuiltImages", "TagBuiltImages", "CleanupBuildVolumes"} {
		if _, ok := st[sid]["Condition"].(map[string]any)["StringEquals"].(map[string]any)["aws:ResourceTag/spotlane-builder"]; !ok {
			t.Errorf("%s must require the existing resource tag", sid)
		}
	}
	actions := asStrings(st["TagOnCreate"]["Condition"].(map[string]any)["StringEquals"].(map[string]any)["ec2:CreateAction"])
	if !reflect.DeepEqual(actions, []string{"RunInstances", "CreateKeyPair", "CreateSecurityGroup", "CreateImage"}) {
		t.Errorf("TagOnCreate create actions = %v", actions)
	}

	s := newStack(tpl, map[string]any{"RunnerImageBuilderSourceImage": builderImage})
	if got := s.eval(st["PullBuilderImage"]["Resource"]); got != "arn:aws:ecr:"+fakeRegion+":"+fakeAccount+":repository/"+fakeBuilderRepository {
		t.Errorf("PullBuilderImage resource = %v", got)
	}
	if got := s.eval(st["CreateSecurityGroupInVpc"]["Resource"]); got != "arn:aws:ec2:"+fakeRegion+":"+fakeAccount+":vpc/physical-Vpc" {
		t.Errorf("created network: CreateSecurityGroupInVpc resource = %v, want the stack VPC", got)
	}
	s = newStack(tpl, map[string]any{"RunnerImageBuilderSourceImage": builderImage, "RunnerImageBuildSubnetId": "subnet-0ccc"})
	if got := s.eval(st["CreateSecurityGroupInVpc"]["Resource"]); got != "arn:aws:ec2:"+fakeRegion+":"+fakeAccount+":vpc/*" {
		t.Errorf("build subnet override: CreateSecurityGroupInVpc resource = %v", got)
	}
	trust := props(tpl, "RunnerImageBuildRole")["AssumeRolePolicyDocument"].(map[string]any)["Statement"].([]any)[0].(map[string]any)
	if !reflect.DeepEqual(trust["Principal"], map[string]any{"Service": "codebuild.amazonaws.com"}) || trust["Condition"] == nil {
		t.Errorf("trust policy = %v", trust)
	}
}

func TestRunnerImageSchedule(t *testing.T) {
	tpl := loadTemplate(t)
	p := props(tpl, "RunnerImageRebuildSchedule")
	if !reflect.DeepEqual(p["ScheduleExpression"], map[string]any{"Ref": "RunnerImageBuildSchedule"}) {
		t.Errorf("ScheduleExpression = %v", p["ScheduleExpression"])
	}
	if p["State"] != "ENABLED" || p["ScheduleExpressionTimezone"] != "UTC" {
		t.Errorf("schedule = %v", p)
	}
	target := p["Target"].(map[string]any)
	if !reflect.DeepEqual(target["Arn"], map[string]any{"Fn::GetAtt": []any{"RunnerImageProject", "Arn"}}) {
		t.Errorf("schedule target = %v, want the runner image project ARN (templated CodeBuild target)", target["Arn"])
	}
	if !reflect.DeepEqual(target["RoleArn"], map[string]any{"Fn::GetAtt": []any{"RunnerImageSchedulerRole", "Arn"}}) {
		t.Errorf("schedule role = %v", target["RoleArn"])
	}
	want := map[string][]string{"StartRunnerImageBuild": {"codebuild:StartBuild"}}
	if got := roleActions(t, tpl, "RunnerImageSchedulerRole"); !reflect.DeepEqual(got, want) {
		t.Errorf("scheduler role actions = %v", got)
	}
	st := statements(t, tpl, "RunnerImageSchedulerRole")["StartRunnerImageBuild"]
	if !reflect.DeepEqual(st["Resource"], map[string]any{"Fn::GetAtt": []any{"RunnerImageProject", "Arn"}}) {
		t.Errorf("scheduler role resource = %v", st["Resource"])
	}
	trust := props(tpl, "RunnerImageSchedulerRole")["AssumeRolePolicyDocument"].(map[string]any)["Statement"].([]any)[0].(map[string]any)
	if !reflect.DeepEqual(trust["Principal"], map[string]any{"Service": "scheduler.amazonaws.com"}) {
		t.Errorf("scheduler trust = %v", trust)
	}
}

func TestRunnerImageBuildTrigger(t *testing.T) {
	tpl := loadTemplate(t)
	trigger := tpl.Resources["RunnerImageBuildTrigger"]
	if trigger["Type"] != "Custom::RunnerImageBuild" {
		t.Errorf("trigger type = %v", trigger["Type"])
	}
	p := props(tpl, "RunnerImageBuildTrigger")
	if !reflect.DeepEqual(p["ServiceToken"], map[string]any{"Fn::GetAtt": []any{"ImageCopyFunction", "Arn"}}) {
		t.Errorf("ServiceToken = %v", p["ServiceToken"])
	}
	if st := toInt(p["ServiceTimeout"]); st < 60 || st > 900 {
		t.Errorf("ServiceTimeout = %d", st)
	}
	s := newStack(tpl, map[string]any{"RunnerImageBuilderSourceImage": builderImage})
	cr := s.eval(p).(map[string]any)
	if cr["ProjectName"] != fakeStack+"-runner-images" {
		t.Errorf("ProjectName = %v", cr["ProjectName"])
	}
	if cr["BuilderImage"] != s.eval(props(tpl, "RunnerImageProject")["Environment"].(map[string]any)["Image"]) {
		t.Errorf("BuilderImage %v differs from the project image: a new builder image must re-run the trigger", cr["BuilderImage"])
	}
	if cr["ParameterPath"] != "/spotlane/images" {
		t.Errorf("ParameterPath = %v", cr["ParameterPath"])
	}

	fnStmt := statements(t, tpl, "ImageCopyFunctionRole")["StartRunnerImageBuild"]
	projectARN := s.getAtt("RunnerImageProject", "Arn")
	if got := s.eval(fnStmt["Resource"]); got != projectARN {
		t.Errorf("function role StartRunnerImageBuild resource = %v, want %v", got, projectARN)
	}
	if got := s.eval(props(tpl, "RunnerImageProject")["Name"]); "arn:aws:codebuild:"+fakeRegion+":"+fakeAccount+":project/"+fmt.Sprint(got) != projectARN {
		t.Errorf("project name %v does not match the ARN the function role grants", got)
	}

	code := props(tpl, "ImageCopyFunction")["Code"].(map[string]any)["ZipFile"].(string)
	del, kind, start := strings.Index(code, `if event["RequestType"] == "Delete":`), strings.Index(code, `"Custom::RunnerImageBuild"`), strings.Index(code, "codebuild.start_build(projectName=props[\"ProjectName\"])[")
	if del < 0 || kind < 0 || start < 0 || del >= kind || kind >= start {
		t.Error("the function must answer Delete with SUCCESS before it handles Custom::RunnerImageBuild by starting the build")
	}
	if seg := code[kind:]; strings.Contains(seg[:strings.Index(seg, "return")], "batch_get_builds") {
		t.Error("the runner image trigger must not wait for the build")
	}
	if !strings.Contains(code[del:kind], `send(event, "SUCCESS"`) {
		t.Error("Delete must report SUCCESS")
	}
}

func TestBuilderImageCopy(t *testing.T) {
	tpl := loadTemplate(t)
	s := newStack(tpl, map[string]any{"RunnerImageBuilderSourceImage": builderImage})
	cr := s.eval(props(tpl, "BuilderImageCopy")).(map[string]any)
	want := map[string]any{
		"ServiceToken":   "arn:aws:fake:ImageCopyFunction:Arn",
		"ServiceTimeout": "960",
		"SourceImage":    builderImage,
		"RepositoryName": fakeBuilderRepository,
		"RepositoryUri":  fakeAccount + ".dkr.ecr." + fakeRegion + ".amazonaws.com/" + fakeBuilderRepository,
		"Platform":       "linux/amd64",
		"ProjectName":    "physical-ImageCopyProject",
		"Tag":            "sha256-" + strings.Repeat("5", 64),
	}
	if !reflect.DeepEqual(cr, want) {
		t.Errorf("builder copy\n got: %v\nwant: %v", cr, want)
	}
	if tpl.Resources["BuilderImageCopy"]["Type"] != tpl.Resources["ServerImageCopy"]["Type"] {
		t.Error("the builder copy must use the same custom resource handler as the server copy")
	}
	repo := normalize(tpl.Resources["BuilderRepository"]).(map[string]any)
	p := repo["Properties"].(map[string]any)
	if repo["DeletionPolicy"] != "Delete" || p["EmptyOnDelete"] != "true" || p["ImageTagMutability"] != "IMMUTABLE" {
		t.Errorf("builder repository = %v", repo)
	}
	if _, named := p["RepositoryName"]; named {
		t.Error("builder repository must not be named")
	}
	if _, policy := p["RepositoryPolicyText"]; policy {
		t.Error("builder repository needs no policy: CodeBuild pulls with its service role")
	}
}

package scripts

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const (
	awsFile   = "deploy/aws/template.yaml"
	gcpFile   = "deploy/gcp/variables.tf"
	bicepFile = "deploy/azure/main.bicep"
	armFile   = "deploy/azure/azuredeploy.json"
	version   = "v0.1.0"
	epoch     = "1700000000"
)

var pinFiles = []string{awsFile, gcpFile, bicepFile, armFile}

func ref(c string) string {
	return "ghcr.io/spotlane/spotlane-server@sha256:" + strings.Repeat(c, 64)
}

var (
	serverRef  = ref("a")
	awsRef     = ref("b")
	builderRef = "ghcr.io/spotlane/spotlane-image-builder@sha256:" + strings.Repeat("e", 64)
)

func requireTools(t *testing.T, tools ...string) {
	t.Helper()
	for _, tool := range tools {
		if _, err := exec.LookPath(tool); err != nil {
			if os.Getenv("CI") != "" {
				t.Fatalf("%s is required in CI: %v", tool, err)
			}
			t.Skipf("%s not found: %v", tool, err)
		}
	}
}

func copyTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == ".terraform" {
			return filepath.SkipDir
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, info.Mode().Perm())
	})
	if err != nil {
		t.Fatal(err)
	}
}

func newRoot(t *testing.T, awsTemplate string) string {
	t.Helper()
	root := t.TempDir()
	copyTree(t, filepath.Join("..", "gcp"), filepath.Join(root, "deploy", "gcp"))
	copyTree(t, filepath.Join("..", "azure"), filepath.Join(root, "deploy", "azure"))
	writeFile(t, root, awsFile, awsTemplate)
	return root
}

func fixtureAWS(t *testing.T) string {
	t.Helper()
	return readFile(t, "testdata", "aws-template.yaml")
}

func readFile(t *testing.T, parts ...string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(parts...))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func writeFile(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	m := map[string]string{}
	for _, f := range pinFiles {
		m[f] = readFile(t, root, f)
	}
	return m
}

func run(t *testing.T, root, script string, args ...string) (string, error) {
	t.Helper()
	abs, err := filepath.Abs(script)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", append([]string{abs}, args...)...)
	cmd.Env = append(os.Environ(), "SPOTLANE_ROOT="+root, "SOURCE_DATE_EPOCH="+epoch, "TMPDIR="+t.TempDir())
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func pin(t *testing.T, root string, args ...string) (string, error) {
	t.Helper()
	return run(t, root, "pin-release.sh", args...)
}

func mustReplaceOnce(t *testing.T, s, old, new string) string {
	t.Helper()
	if n := strings.Count(s, old); n != 1 {
		t.Fatalf("expected exactly one %q, found %d", old, n)
	}
	return strings.Replace(s, old, new, 1)
}

var hclType = regexp.MustCompile(`(?m)^  type( *)= string$`)

func expectedGCP(t *testing.T, orig, name, image string) string {
	t.Helper()
	start := strings.Index(orig, "variable \""+name+"\" {\n")
	if start < 0 {
		t.Fatalf("variable %q not found", name)
	}
	end := start + strings.Index(orig[start:], "\n}\n")
	block := orig[start:end]
	loc := hclType.FindStringSubmatchIndex(block)
	if loc == nil {
		t.Fatalf("variable %q has no type = string line", name)
	}
	pad := block[loc[2]:loc[3]]
	line := block[loc[0]:loc[1]]
	def := "\n  default" + strings.Repeat(" ", len("type")+len(pad)-len("default")) + "= \""
	if strings.Contains(block, def+"\"") {
		block = mustReplaceOnce(t, block, def+"\"", def+image+"\"")
	} else {
		block = mustReplaceOnce(t, block, line, line+def+image+"\"")
	}
	return orig[:start] + block + orig[end:]
}

func decodeJSON(t *testing.T, s string) map[string]any {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func checkPinned(t *testing.T, root string, before map[string]string, wantAWS string) {
	t.Helper()
	if got := readFile(t, root, awsFile); got != wantAWS {
		t.Errorf("aws template mismatch:\n got:\n%s\nwant:\n%s", got, wantAWS)
	}
	var tmpl struct {
		Parameters map[string]map[string]any `yaml:"Parameters"`
	}
	if err := yaml.Unmarshal([]byte(readFile(t, root, awsFile)), &tmpl); err != nil {
		t.Fatal(err)
	}
	if got := tmpl.Parameters["ServerSourceImage"]["Default"]; got != awsRef {
		t.Errorf("ServerSourceImage Default = %v, want %s", got, awsRef)
	}
	if got := tmpl.Parameters["RunnerImageBuilderSourceImage"]["Default"]; got != builderRef {
		t.Errorf("RunnerImageBuilderSourceImage Default = %v, want %s", got, builderRef)
	}

	if got, want := readFile(t, root, gcpFile), expectedGCP(t, expectedGCP(t, before[gcpFile], "image", serverRef), "runner_image_builder", builderRef); got != want {
		t.Errorf("gcp variables mismatch:\n got:\n%s\nwant:\n%s", got, want)
	}

	wantBicep := mustReplaceOnce(t, before[bicepFile], "\nparam serverImage string\n", "\nparam serverImage string = '"+serverRef+"'\n")
	wantBicep = mustReplaceOnce(t, wantBicep, "\nparam runnerImageBuilder string\n", "\nparam runnerImageBuilder string = '"+builderRef+"'\n")
	if got := readFile(t, root, bicepFile); got != wantBicep {
		t.Errorf("bicep mismatch")
	}

	gotARM := readFile(t, root, armFile)
	want := decodeJSON(t, before[armFile])
	want["parameters"].(map[string]any)["serverImage"].(map[string]any)["defaultValue"] = serverRef
	want["parameters"].(map[string]any)["runnerImageBuilder"].(map[string]any)["defaultValue"] = builderRef
	if got := decodeJSON(t, gotARM); !reflect.DeepEqual(got, want) {
		t.Errorf("arm template changed beyond the pinned defaultValues")
	}
	if strings.HasSuffix(before[armFile], "\n") != strings.HasSuffix(gotARM, "\n") {
		t.Errorf("arm template trailing newline changed")
	}
	if got, want := len(strings.Split(gotARM, "\n")), len(strings.Split(before[armFile], "\n"))+2; got != want {
		t.Errorf("arm template has %d lines, want %d", got, want)
	}
}

func withBuilder(t *testing.T, aws string) string {
	t.Helper()
	return mustReplaceOnce(t, aws, "  RunnerImageBuilderSourceImage:\n    Type: String\n", "  RunnerImageBuilderSourceImage:\n    Type: String\n    Default: "+builderRef+"\n")
}

func TestPinReleaseReplacesEmptyDefault(t *testing.T) {
	requireTools(t, "bash", "jq", "awk")
	aws := fixtureAWS(t)
	root := newRoot(t, aws)
	before := snapshot(t, root)
	if out, err := pin(t, root, version, serverRef, awsRef, builderRef); err != nil {
		t.Fatalf("pin-release failed: %v\n%s", err, out)
	}
	checkPinned(t, root, before, withBuilder(t, mustReplaceOnce(t, aws, "    Default: \"\"\n", "    Default: "+awsRef+"\n")))

	after := snapshot(t, root)
	out, err := pin(t, root, version, serverRef, awsRef, builderRef)
	if err == nil || !strings.Contains(out, "already pinned") {
		t.Fatalf("second pin-release: err=%v out=%s", err, out)
	}
	if !reflect.DeepEqual(snapshot(t, root), after) {
		t.Error("failed pin-release modified files")
	}
}

func TestPinReleaseInsertsMissingDefault(t *testing.T) {
	requireTools(t, "bash", "jq", "awk")
	aws := mustReplaceOnce(t, fixtureAWS(t), "    Default: \"\"\n", "")
	root := newRoot(t, aws)
	before := snapshot(t, root)
	if out, err := pin(t, root, version, serverRef, awsRef, builderRef); err != nil {
		t.Fatalf("pin-release failed: %v\n%s", err, out)
	}
	checkPinned(t, root, before, withBuilder(t, mustReplaceOnce(t, aws, "    Type: String\n    Description: Public spotlane-server", "    Type: String\n    Default: "+awsRef+"\n    Description: Public spotlane-server")))
}

func TestPinReleaseRealAWSTemplate(t *testing.T) {
	requireTools(t, "bash", "jq", "awk")
	aws := readFile(t, "..", "aws", "template.yaml")
	if !strings.Contains(aws, "\n  ServerSourceImage:\n") {
		t.Skip("deploy/aws/template.yaml has no ServerSourceImage parameter yet")
	}
	root := newRoot(t, aws)
	if out, err := pin(t, root, version, serverRef, awsRef, builderRef); err != nil {
		t.Fatalf("pin-release failed: %v\n%s", err, out)
	}
	var tmpl struct {
		Parameters map[string]map[string]any `yaml:"Parameters"`
	}
	if err := yaml.Unmarshal([]byte(readFile(t, root, awsFile)), &tmpl); err != nil {
		t.Fatal(err)
	}
	if got := tmpl.Parameters["ServerSourceImage"]["Default"]; got != awsRef {
		t.Errorf("ServerSourceImage Default = %v, want %s", got, awsRef)
	}
}

func TestPinReleaseRejects(t *testing.T) {
	requireTools(t, "bash", "jq", "awk")
	fixture := fixtureAWS(t)
	pinnedAWS := strings.Replace(fixture, "    Default: \"\"\n", "    Default: "+ref("c")+"\n", 1)
	outputsOnly := strings.Replace(fixture, "  ServerSourceImage:\n    Type: String\n", "  SourceImage:\n    Type: String\n", 1)

	edit := func(rel, old, new string) func(*testing.T, string) {
		return func(t *testing.T, root string) {
			writeFile(t, root, rel, mustReplaceOnce(t, readFile(t, root, rel), old, new))
		}
	}
	setAWS := func(content string) func(*testing.T, string) {
		return func(t *testing.T, root string) { writeFile(t, root, awsFile, content) }
	}

	cases := []struct {
		name   string
		args   []string
		mutate func(*testing.T, string)
		want   string
	}{
		{name: "no args", args: []string{}, want: "usage"},
		{name: "two args", args: []string{version, serverRef}, want: "usage"},
		{name: "version without v", args: []string{"0.1.0", serverRef, awsRef, builderRef}, want: "invalid version"},
		{name: "short version", args: []string{"v0.1", serverRef, awsRef, builderRef}, want: "invalid version"},
		{name: "build metadata", args: []string{"v0.1.0+meta", serverRef, awsRef, builderRef}, want: "invalid version"},
		{name: "empty prerelease", args: []string{"v0.1.0-", serverRef, awsRef, builderRef}, want: "invalid version"},
		{name: "server tag", args: []string{version, "ghcr.io/spotlane/spotlane-server:v0.1.0", awsRef, builderRef}, want: "SERVER_IMAGE"},
		{name: "server wrong repo", args: []string{version, strings.Replace(serverRef, "spotlane/", "other/", 1), awsRef, builderRef}, want: "SERVER_IMAGE"},
		{name: "server uppercase digest", args: []string{version, ref("A"), awsRef, builderRef}, want: "SERVER_IMAGE"},
		{name: "server short digest", args: []string{version, serverRef[:len(serverRef)-1], awsRef, builderRef}, want: "SERVER_IMAGE"},
		{name: "server tag and digest", args: []string{version, strings.Replace(serverRef, "@", ":v0.1.0@", 1), awsRef, builderRef}, want: "SERVER_IMAGE"},
		{name: "aws tag", args: []string{version, serverRef, "ghcr.io/spotlane/spotlane-server:v0.1.0-aws", builderRef}, want: "AWS_IMAGE"},
		{name: "three args", args: []string{version, serverRef, awsRef}, want: "usage"},
		{name: "builder tag", args: []string{version, serverRef, awsRef, "ghcr.io/spotlane/spotlane-image-builder:v0.1.0"}, want: "BUILDER_IMAGE"},
		{name: "builder is server image", args: []string{version, serverRef, awsRef, ref("e")}, want: "BUILDER_IMAGE"},
		{name: "same digest", args: []string{version, serverRef, serverRef, builderRef}, want: "different digests"},
		{name: "aws parameter missing", mutate: setAWS(strings.Replace(outputsOnly, "Outputs:\n  ServerSourceImage:\n    Value: !Ref ServerSourceImage\n", "", 1)), want: "ServerSourceImage must appear exactly once"},
		{name: "aws parameter only in outputs", mutate: setAWS(outputsOnly), want: "ServerSourceImage must appear exactly once"},
		{name: "aws already pinned", mutate: setAWS(pinnedAWS), want: "ServerSourceImage is already pinned"},
		{name: "aws template missing", mutate: func(t *testing.T, root string) {
			if err := os.Remove(filepath.Join(root, awsFile)); err != nil {
				t.Fatal(err)
			}
		}, want: "not found"},
		{name: "gcp variable missing", mutate: edit(gcpFile, "variable \"image\" {", "variable \"server_image\" {"), want: "variable \"image\" must appear exactly once"},
		{name: "gcp already pinned", mutate: edit(gcpFile, "released image.\"\n  type        = string\n", "released image.\"\n  type        = string\n  default     = \""+ref("c")+"\"\n"), want: "variable \"image\" is already pinned"},
		{name: "bicep param missing", mutate: edit(bicepFile, "param serverImage string\n", "param image string\n"), want: "param serverImage must appear exactly once"},
		{name: "bicep already pinned", mutate: edit(bicepFile, "param serverImage string\n", "param serverImage string = '"+ref("c")+"'\n"), want: "param serverImage is already pinned"},
		{name: "arm param missing", mutate: edit(armFile, "    \"serverImage\": {\n      \"type\": \"string\",", "    \"image\": {\n      \"type\": \"string\","), want: "parameters.serverImage is missing"},
		{name: "arm already pinned", mutate: edit(armFile, "    \"serverImage\": {\n      \"type\": \"string\",", "    \"serverImage\": {\n      \"type\": \"string\",\n      \"defaultValue\": \""+ref("c")+"\","), want: "parameters.serverImage is already pinned"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := newRoot(t, fixture)
			if tc.mutate != nil {
				tc.mutate(t, root)
			}
			before := map[string]string{}
			for _, f := range pinFiles {
				if b, err := os.ReadFile(filepath.Join(root, f)); err == nil {
					before[f] = string(b)
				}
			}
			args := tc.args
			if args == nil {
				args = []string{version, serverRef, awsRef, builderRef}
			}
			out, err := pin(t, root, args...)
			if err == nil {
				t.Fatalf("pin-release succeeded, want error containing %q\n%s", tc.want, out)
			}
			if !strings.Contains(out, tc.want) {
				t.Errorf("output %q does not contain %q", out, tc.want)
			}
			for f, content := range before {
				if got := readFile(t, root, f); got != content {
					t.Errorf("%s was modified by a failed run", f)
				}
			}
		})
	}
}

func readTarGz(t *testing.T, path string) map[string]string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	files := map[string]string{}
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Uid != 0 || h.Gid != 0 {
			t.Errorf("%s: owner %d:%d, want 0:0", h.Name, h.Uid, h.Gid)
		}
		if h.ModTime.Unix() != 1700000000 {
			t.Errorf("%s: mtime %v", h.Name, h.ModTime)
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		files[h.Name] = string(b)
	}
	return files
}

func bundle(t *testing.T, root, out string) {
	t.Helper()
	if o, err := run(t, root, "bundle-installers.sh", version, out); err != nil {
		t.Fatalf("bundle-installers failed: %v\n%s", err, o)
	}
}

func TestBundleInstallers(t *testing.T) {
	requireTools(t, "bash", "jq", "awk", "tar", "gzip")
	root := newRoot(t, fixtureAWS(t))
	writeFile(t, root, "deploy/gcp/.terraform/providers/x", "x")
	writeFile(t, root, "deploy/gcp/terraform.tfvars", "image = \"x\"\n")
	writeFile(t, root, "deploy/gcp/terraform.tfstate", "{}")
	writeFile(t, root, "deploy/azure/.DS_Store", "x")
	if out, err := pin(t, root, version, serverRef, awsRef, builderRef); err != nil {
		t.Fatalf("pin-release failed: %v\n%s", err, out)
	}

	out1 := filepath.Join(t.TempDir(), "dist")
	out2 := filepath.Join(t.TempDir(), "dist")
	bundle(t, root, out1)
	bundle(t, root, out2)

	names := []string{
		"installers-checksums.txt",
		"spotlane-aws-v0.1.0.yaml",
		"spotlane-azure-v0.1.0.json",
		"spotlane-azure-v0.1.0.tar.gz",
		"spotlane-gcp-v0.1.0.tar.gz",
	}
	entries, err := os.ReadDir(out1)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	sort.Strings(got)
	if !reflect.DeepEqual(got, names) {
		t.Fatalf("outputs = %v, want %v", got, names)
	}
	for _, n := range names {
		if a, b := readFile(t, out1, n), readFile(t, out2, n); a != b {
			t.Errorf("%s is not reproducible", n)
		}
	}

	sums := strings.Split(strings.TrimSpace(readFile(t, out1, "installers-checksums.txt")), "\n")
	if len(sums) != 4 {
		t.Fatalf("checksums has %d lines, want 4", len(sums))
	}
	for i, line := range sums {
		hash, name, ok := strings.Cut(line, "  ")
		if !ok || name != names[i+1] {
			t.Fatalf("checksum line %q", line)
		}
		sum := sha256.Sum256([]byte(readFile(t, out1, name)))
		if hex.EncodeToString(sum[:]) != hash {
			t.Errorf("checksum mismatch for %s", name)
		}
	}

	if readFile(t, out1, "spotlane-aws-v0.1.0.yaml") != readFile(t, root, awsFile) {
		t.Error("aws installer differs from pinned template")
	}
	if readFile(t, out1, "spotlane-azure-v0.1.0.json") != readFile(t, root, armFile) {
		t.Error("azure installer differs from pinned template")
	}

	gcp := readTarGz(t, filepath.Join(out1, "spotlane-gcp-v0.1.0.tar.gz"))
	for _, want := range []string{"variables.tf", "main.tf", ".terraform.lock.hcl", "terraform.tfvars.example", "terraform.tfvars.locked-down.example", "tests/pinned/release.tftest.hcl", "tests/mocks/google/google.tfmock.hcl"} {
		if _, ok := gcp["spotlane-gcp-v0.1.0/"+want]; !ok {
			t.Errorf("gcp bundle lacks %s", want)
		}
	}
	for name := range gcp {
		if strings.Contains(name, "/.terraform/") || strings.HasSuffix(name, "/terraform.tfvars") || strings.Contains(name, ".tfstate") || strings.HasSuffix(name, "/.gitignore") || strings.HasSuffix(name, "/.tflint.hcl") || strings.Contains(name, "/.claude/") {
			t.Errorf("gcp bundle contains %s", name)
		}
	}
	if gcp["spotlane-gcp-v0.1.0/variables.tf"] != readFile(t, root, gcpFile) {
		t.Error("gcp bundle variables.tf is not the pinned file")
	}

	azure := readTarGz(t, filepath.Join(out1, "spotlane-azure-v0.1.0.tar.gz"))
	for _, want := range []string{"main.bicep", "azuredeploy.json", "modules/controlplane.bicep", "scripts/bootstrap-secrets.sh"} {
		if _, ok := azure["spotlane-azure-v0.1.0/"+want]; !ok {
			t.Errorf("azure bundle lacks %s", want)
		}
	}
	if _, ok := azure["spotlane-azure-v0.1.0/.DS_Store"]; ok {
		t.Error("azure bundle contains .DS_Store")
	}
	if azure["spotlane-azure-v0.1.0/main.bicep"] != readFile(t, root, bicepFile) {
		t.Error("azure bundle main.bicep is not the pinned file")
	}

	if o, err := run(t, root, "bundle-installers.sh", version, out1); err == nil || !strings.Contains(o, "already exists") {
		t.Errorf("bundling into a used directory: err=%v out=%s", err, o)
	}
}

func TestBundleInstallersRequiresPins(t *testing.T) {
	requireTools(t, "bash", "jq", "awk", "tar", "gzip")
	root := newRoot(t, fixtureAWS(t))
	out, err := run(t, root, "bundle-installers.sh", version, filepath.Join(t.TempDir(), "dist"))
	if err == nil || !strings.Contains(out, "not pinned") {
		t.Fatalf("err=%v out=%s", err, out)
	}

	if out, err := pin(t, root, version, serverRef, awsRef, builderRef); err != nil {
		t.Fatalf("pin-release failed: %v\n%s", err, out)
	}
	pinned := readFile(t, root, bicepFile)
	writeFile(t, root, bicepFile, strings.Replace(pinned, serverRef, ref("d"), 1))
	out, err = run(t, root, "bundle-installers.sh", version, filepath.Join(t.TempDir(), "dist"))
	if err == nil || !strings.Contains(out, "different images") {
		t.Fatalf("err=%v out=%s", err, out)
	}
	writeFile(t, root, bicepFile, strings.Replace(pinned, builderRef, strings.Replace(builderRef, "eeee", "dddd", 1), 1))
	out, err = run(t, root, "bundle-installers.sh", version, filepath.Join(t.TempDir(), "dist"))
	if err == nil || !strings.Contains(out, "different image builders") {
		t.Fatalf("err=%v out=%s", err, out)
	}

	out, err = run(t, root, "bundle-installers.sh", "0.1.0", filepath.Join(t.TempDir(), "dist"))
	if err == nil || !strings.Contains(out, "invalid version") {
		t.Fatalf("err=%v out=%s", err, out)
	}
}

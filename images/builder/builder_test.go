package builder

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

const stubPacker = `#!/usr/bin/env bash
set -euo pipefail
printf 'packer %s client=[%s]\n' "$*" "${PKR_VAR_azure_client_id-unset}" >> "$STUB_LOG"
manifest="" img="" only=""
for a in "$@"; do
  case "$a" in
    manifest_path=*) manifest="${a#manifest_path=}" ;;
    -var-file=*) img="$(basename "${a#-var-file=}" .pkrvars.hcl)" ;;
    -only=*) only="${a#-only=}" ;;
  esac
done
[[ "$img" != "${STUB_FAIL_IMAGE:-}" ]] || exit 1
case "$only" in
  *amazon-ebs*) art="us-east-1:ami-0${img//[^0-9]/}aa,eu-west-1:ami-0${img//[^0-9]/}bb" ;;
  *googlecompute*) art="spotlane-$img-20261210" ;;
  *) art="/subscriptions/s/resourceGroups/rg/providers/Microsoft.Compute/galleries/g/images/$img/versions/2026.1210.1" ;;
esac
printf '{"builds":[{"build_time":1,"artifact_id":"%s"}]}' "$art" > "$manifest"
`

const stubAWS = `#!/usr/bin/env bash
printf 'aws %s\n' "$*" >> "$STUB_LOG"
case "$*" in
  *"ssm get-parameter"*) echo ami-0current ;;
  *"describe-images"*"--owners self"*) printf 'ami-0old1\tami-0current\tami-0old2\tami-0new1\tami-0new2\tami-0new3\n' ;;
  *"describe-images"*"--image-ids"*) printf 'snap-1\tsnap-2\n' ;;
esac
`

const stubAz = `#!/usr/bin/env bash
printf 'az %s\n' "$*" >> "$STUB_LOG"
`

const stubCurl = `#!/usr/bin/env bash
printf 'curl %s\n' "$*" >> "$STUB_LOG"
case "$*" in
  *"-X DELETE"*) echo '{}' ;;
  *metadata*|*IDENTITY*|*identity*) echo '{"access_token":"tok"}' ;;
  *compute.googleapis.com*) echo '{"items":[{"name":"i3","creationTimestamp":"2026-03"},{"name":"i1","creationTimestamp":"2026-01"},{"name":"i4","creationTimestamp":"2026-04"},{"name":"i2","creationTimestamp":"2026-02"}]}' ;;
  *management.azure.com*) echo '{"value":[{"id":"/v/b","properties":{"publishingProfile":{"publishedDate":"2026-02"}}},{"id":"/v/a","properties":{"publishingProfile":{"publishedDate":"2026-01"}}},{"id":"/v/c","properties":{"publishingProfile":{"publishedDate":"2026-03"}}}]}' ;;
esac
`

type run struct {
	out    string
	log    string
	failed bool
}

func setup(t *testing.T) (string, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("bash script")
	}
	for _, tool := range []string{"bash", "jq", "awk"} {
		if _, err := exec.LookPath(tool); err != nil {
			if os.Getenv("CI") != "" {
				t.Fatalf("%s is required in CI: %v", tool, err)
			}
			t.Skipf("%s not found", tool)
		}
	}
	dir := t.TempDir()
	stubs := filepath.Join(dir, "stubs")
	bins := filepath.Join(dir, "bin")
	for _, d := range []string{stubs, bins} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range map[string]string{"packer": stubPacker, "aws": stubAWS, "curl": stubCurl, "az": stubAz} {
		if err := os.WriteFile(filepath.Join(stubs, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, arch := range []string{"amd64", "arm64"} {
		if err := os.WriteFile(filepath.Join(bins, "spotlane-linux-"+arch), []byte("bin-"+arch), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(bins, "spotlane-windows-amd64.exe"), []byte("bin-windows"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir, stubs
}

func execRun(t *testing.T, dir, stubs string, env map[string]string) run {
	t.Helper()
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(dir, "calls.log")
	cmd := exec.Command("bash", "run.sh")
	cmd.Env = append(os.Environ(),
		"PATH="+stubs+string(os.PathListSeparator)+os.Getenv("PATH"),
		"STUB_LOG="+log,
		"SPOTLANE_IMAGES_ROOT="+root,
		"SPOTLANE_BIN_DIR="+filepath.Join(dir, "bin"),
		"SPOTLANE_WORK_DIR="+filepath.Join(dir, "work"),
		"SPOTLANE_VERSION=v1.2.3",
	)
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	out, err := cmd.CombinedOutput()
	calls, _ := os.ReadFile(log)
	return run{out: string(out), log: string(calls), failed: err != nil}
}

func lines(log, prefix string) []string {
	var out []string
	for _, l := range strings.Split(log, "\n") {
		if strings.HasPrefix(l, prefix) {
			out = append(out, l)
		}
	}
	return out
}

func TestValidation(t *testing.T) {
	dir, stubs := setup(t)
	cases := map[string]map[string]string{
		"cloud":  {"SPOTLANE_CLOUD": "oci"},
		"image":  {"SPOTLANE_CLOUD": "gcp", "SPOTLANE_IMAGES": "windows25-full-arm64"},
		"empty":  {"SPOTLANE_CLOUD": "gcp", "SPOTLANE_IMAGES": " "},
		"keep":   {"SPOTLANE_CLOUD": "gcp", "SPOTLANE_KEEP": "0"},
		"prefix": {"SPOTLANE_CLOUD": "aws", "SPOTLANE_AWS_PARAMETER_PREFIX": "spotlane"},
		"vars":   {"SPOTLANE_CLOUD": "gcp", "SPOTLANE_IMAGES": "ubuntu20-full-x64"},
	}
	for name, env := range cases {
		t.Run(name, func(t *testing.T) {
			r := execRun(t, dir, stubs, env)
			if !r.failed || !strings.Contains(r.out, "error:") {
				t.Fatalf("expected validation error, got:\n%s", r.out)
			}
			if strings.Contains(r.log, "packer ") {
				t.Fatalf("packer ran despite invalid input:\n%s", r.log)
			}
		})
	}
}

func TestPackerInvocation(t *testing.T) {
	dir, stubs := setup(t)
	r := execRun(t, dir, stubs, map[string]string{
		"SPOTLANE_CLOUD":         "gcp",
		"PKR_VAR_gcp_project_id": "p",
	})
	if r.failed {
		t.Fatalf("run failed:\n%s", r.out)
	}
	calls := lines(r.log, "packer ")
	if len(calls) != 2 {
		t.Fatalf("want 2 packer builds, got %d:\n%s", len(calls), r.log)
	}
	for _, c := range calls {
		for _, want := range []string{"build", "-only=spotlane.googlecompute.ubuntu", "spotlane_sha256=", `"spotlane-builder":"installer"`, `"spotlane-release":"v1-2-3"`} {
			if !strings.Contains(c, want) {
				t.Errorf("packer call missing %q: %s", want, c)
			}
		}
		if !regexp.MustCompile(`spotlane_sha256=[0-9a-f]{64}`).MatchString(c) {
			t.Errorf("no sha256 in %s", c)
		}
		if strings.Contains(c, "ubuntu24-full-arm64.pkrvars.hcl") != strings.Contains(c, "spotlane-linux-arm64") {
			t.Errorf("arch/binary mismatch: %s", c)
		}
	}
}

func TestGPUAndWindowsInvocation(t *testing.T) {
	dir, stubs := setup(t)
	r := execRun(t, dir, stubs, map[string]string{
		"SPOTLANE_CLOUD":  "aws",
		"SPOTLANE_IMAGES": "ubuntu24-gpu-x64 windows25-full-x64",
	})
	if r.failed {
		t.Fatalf("run failed:\n%s", r.out)
	}
	want := map[string][]string{
		"ubuntu24-gpu-x64.pkrvars.hcl":   {"-only=spotlane.amazon-ebs.ubuntu", "spotlane-linux-amd64"},
		"windows25-full-x64.pkrvars.hcl": {"-only=spotlane.amazon-ebs.windows", "spotlane-windows-amd64.exe"},
	}
	calls := lines(r.log, "packer ")
	if len(calls) != len(want) {
		t.Fatalf("packer calls:\n%s", strings.Join(calls, "\n"))
	}
	for vars, parts := range want {
		for _, c := range calls {
			if !strings.Contains(c, vars) {
				continue
			}
			for _, p := range parts {
				if !strings.Contains(c, p) {
					t.Errorf("%s: missing %q in %s", vars, p, c)
				}
			}
		}
	}
	for _, img := range []string{"ubuntu24-gpu-x64", "windows25-full-x64"} {
		if !strings.Contains(r.log, "--name /spotlane/images/"+img+" ") {
			t.Errorf("no parameter published for %s:\n%s", img, r.log)
		}
	}
}

func TestAWSPublishAndPrune(t *testing.T) {
	dir, stubs := setup(t)
	r := execRun(t, dir, stubs, map[string]string{
		"SPOTLANE_CLOUD":                "aws",
		"SPOTLANE_IMAGES":               "ubuntu24-full-x64",
		"SPOTLANE_AWS_PARAMETER_PREFIX": "/stack/images",
	})
	if r.failed {
		t.Fatalf("run failed:\n%s\n%s", r.out, r.log)
	}
	puts := lines(r.log, "aws ssm put-parameter")
	if len(puts) != 2 {
		t.Fatalf("want a parameter per AMI region, got:\n%s", r.log)
	}
	for _, region := range []string{"us-east-1", "eu-west-1"} {
		found := false
		for _, p := range puts {
			if strings.Contains(p, "--region "+region) && strings.Contains(p, "--name /stack/images/ubuntu24-full-x64") && strings.Contains(p, "--data-type aws:ec2:image") {
				found = true
			}
		}
		if !found {
			t.Errorf("no parameter written in %s:\n%s", region, strings.Join(puts, "\n"))
		}
	}
	dereg := lines(r.log, "aws ec2 deregister-image")
	if len(dereg) != 4 {
		t.Fatalf("want old1 and old2 deregistered in both regions, got:\n%s", strings.Join(dereg, "\n"))
	}
	for _, d := range dereg {
		if strings.Contains(d, "ami-0current") || strings.Contains(d, "ami-0new") {
			t.Errorf("pruned an image that must stay: %s", d)
		}
	}
	if n := len(lines(r.log, "aws ec2 delete-snapshot")); n != 8 {
		t.Errorf("want 8 snapshot deletions, got %d", n)
	}
}

func TestGCPPrune(t *testing.T) {
	dir, stubs := setup(t)
	r := execRun(t, dir, stubs, map[string]string{
		"SPOTLANE_CLOUD":         "gcp",
		"SPOTLANE_IMAGES":        "ubuntu24-full-x64",
		"SPOTLANE_KEEP":          "2",
		"PKR_VAR_gcp_project_id": "proj",
	})
	if r.failed {
		t.Fatalf("run failed:\n%s\n%s", r.out, r.log)
	}
	dels := lines(r.log, "curl -fsS -X DELETE")
	if len(dels) != 2 || !strings.HasSuffix(dels[0], "/projects/proj/global/images/i1") || !strings.HasSuffix(dels[1], "/projects/proj/global/images/i2") {
		t.Fatalf("want i1 and i2 deleted, got:\n%s", strings.Join(dels, "\n"))
	}
	if !strings.Contains(r.log, `labels.spotlane-builder = \"installer\"`) && !strings.Contains(r.log, `labels.spotlane-builder = "installer"`) {
		t.Errorf("list is not limited to installer-built images:\n%s", r.log)
	}
}

func TestAzurePruneWithContainerAppsIdentity(t *testing.T) {
	dir, stubs := setup(t)
	r := execRun(t, dir, stubs, map[string]string{
		"SPOTLANE_CLOUD":                       "azure",
		"SPOTLANE_IMAGES":                      "ubuntu24-full-arm64",
		"SPOTLANE_KEEP":                        "2",
		"PKR_VAR_azure_subscription_id":        "sub",
		"PKR_VAR_azure_gallery_resource_group": "rg",
		"PKR_VAR_azure_gallery_name":           "gal",
		"IDENTITY_ENDPOINT":                    "http://localhost:42356/msi/token",
		"IDENTITY_HEADER":                      "h",
		"AZURE_CLIENT_ID":                      "cid",
		"PKR_VAR_azure_client_id":              "should-be-cleared",
	})
	if r.failed {
		t.Fatalf("run failed:\n%s\n%s", r.out, r.log)
	}
	if !strings.Contains(r.log, "az login --identity --allow-no-subscriptions --output none --client-id cid") {
		t.Errorf("Azure CLI not signed in with the managed identity:\n%s", r.log)
	}
	for _, c := range lines(r.log, "packer ") {
		if !strings.HasSuffix(c, "client=[]") {
			t.Errorf("packer must use CLI auth (empty azure_client_id): %s", c)
		}
	}
	if !strings.Contains(r.log, "X-IDENTITY-HEADER: h http://localhost:42356/msi/token") {
		t.Errorf("token not requested from the Container Apps identity endpoint:\n%s", r.log)
	}
	dels := lines(r.log, "curl -fsS -X DELETE")
	if len(dels) != 1 || !strings.Contains(dels[0], "https://management.azure.com/v/a?api-version=") {
		t.Fatalf("want only the oldest version deleted, got:\n%s", strings.Join(dels, "\n"))
	}
	if !strings.Contains(r.log, "/subscriptions/sub/resourceGroups/rg/providers/Microsoft.Compute/galleries/gal/images/ubuntu24-full-arm64/versions") {
		t.Errorf("wrong gallery path:\n%s", r.log)
	}
}

func TestOneFailedBuildStillPublishesTheOthers(t *testing.T) {
	dir, stubs := setup(t)
	r := execRun(t, dir, stubs, map[string]string{
		"SPOTLANE_CLOUD":  "aws",
		"STUB_FAIL_IMAGE": "ubuntu24-full-arm64",
	})
	if !r.failed {
		t.Fatalf("run must fail when one build fails:\n%s", r.out)
	}
	puts := lines(r.log, "aws ssm put-parameter")
	for _, p := range puts {
		if strings.Contains(p, "ubuntu24-full-arm64") {
			t.Errorf("published a failed image: %s", p)
		}
	}
	if len(puts) != 2 {
		t.Errorf("x64 should still be published in both regions:\n%s", r.log)
	}
}

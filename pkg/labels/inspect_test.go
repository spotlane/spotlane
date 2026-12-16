package labels

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func inspected(t *testing.T, jobLabels ...string) *Inspection {
	t.Helper()
	in, err := Inspect(jobLabels)
	if err != nil {
		t.Fatal(err)
	}
	in.Check()
	return in
}

func TestInspectAccepts(t *testing.T) {
	for _, l := range []string{
		"spotlane=1",
		"spotlane=1/",
		"spotlane=1/cpu=2-8/ram=16+/arch=arm64/os=linux/family=m7g,c7g/cloud=aws+gcp/region=us-east-1/spot=required/private=false",
		"spotlane=1/disk=80:gp3:500mbps:4000iops/sticky=docker:60/extras=s3-cache/retry=false",
		"spotlane=1/pool=fast/extras=s3-cache/retry=false",
		"spotlane=1/volume=80:io2:9000iops/cloud=aws",
		"spotlane=1/disk=128:premium_lrs:100mbps:500iops",
		"spotlane=1/gpu=1/gpu-model=T4",
		"spotlane=1/extras=tmpfs",
	} {
		if in := inspected(t, l, "self-hosted"); len(in.Problems)+len(in.Warnings) > 0 {
			t.Errorf("%s: problems %v, warnings %v", l, in.Problems, in.Warnings)
		}
	}
}

func TestInspectRejects(t *testing.T) {
	for l, want := range map[string]string{
		"spotlane=":                              "no run id",
		"spotlane=1/cpus=4":                      `unknown key "cpus"; did you mean "cpu"?`,
		"spotlane=1/memory=4":                    `unknown key "memory"; did you mean "ram"?`,
		"spotlane=1/telemetry=on":                `unknown key "telemetry"; valid: runner`,
		"spotlane=1/privat=true":                 `did you mean "private"?`,
		"spotlane=1/private":                     `"private" is not key=value`,
		"spotlane=1/private=yes":                 "private=yes is not valid",
		"spotlane=1/cpu=":                        "cpu= has no value",
		"spotlane=1/cpu=0":                       "the minimum is 1",
		"spotlane=1/ram=lots":                    "ram=lots is not valid: want GiB",
		"spotlane=1/cpu=2/cpu=4":                 "cpu is set more than once",
		"spotlane=1/disk=50/volume=60":           "disk is set more than once",
		"spotlane=1/size=large":                  "size=large is not valid",
		"spotlane=1/spot=sometimes":              "spot=sometimes is not valid",
		"spotlane=1/extras=tmpfs,s3cache":        `unknown extra "s3cache"; did you mean "s3-cache"?`,
		"spotlane=1/cloud=amazon":                `unknown cloud "amazon"`,
		"spotlane=1/os=macos":                    "os=macos is not supported",
		"spotlane=1/os=windows/sticky=50":        "sticky is available on Linux only",
		"spotlane=1/pool=fast/cpu=4":             "remove cpu or drop pool",
		"spotlane=1/os=windows/extras=tmpfs":     "Linux only",
		"spotlane=1/sticky=50/extras=tmpfs":      "cannot be combined",
		"spotlane=1/sticky=50:st1":               "sticky disk type st1 cannot be used",
		"spotlane=1/sticky=50:gp3/cloud=gcp":     "exists only on aws",
		"spotlane=1/gpu-model=T4":                "needs gpu=",
		"spotlane=1/gpu=-1":                      "gpu=-1 is not valid",
		"spotlane=1/disk=80:gp4":                 `unknown disk type "gp4"`,
		"spotlane=1/disk=80:sc1":                 "cannot be used",
		"spotlane=1/disk=80:gp3/cloud=gcp":       "exists only on aws",
		"spotlane=1/disk=80:io2":                 "needs IOPS",
		"spotlane=1/disk=80:pd-ssd:4000iops":     "no configurable IOPS",
		"spotlane=1/disk=80:io1:400mbps:500iops": "no configurable throughput",
		"spotlane=1/disk=5000:premium_lrs":       "size of 1 to 4095 GiB",
	} {
		in := inspected(t, l)
		if err := in.Err(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", l, err, want)
		}
	}
}

func TestInspectReportsEveryProblem(t *testing.T) {
	in := inspected(t, "spotlane=1/cpus=4/private=1/extras=ramdisk/os=beos", "spotlane=2")
	if len(in.Problems) != 5 {
		t.Fatalf("problems: %q", in.Problems)
	}
}

func TestInspectWarns(t *testing.T) {
	in := inspected(t, "spotlane=1/cpu=4/size=auto", "ram=16")
	if len(in.Problems) != 0 || len(in.Warnings) != 2 || !slices.ContainsFunc(in.Warnings, func(w string) bool { return strings.Contains(w, "size=auto has no effect") }) {
		t.Fatalf("problems %v, warnings %v", in.Problems, in.Warnings)
	}
	if _, err := Inspect([]string{"self-hosted", "cpu=4"}); !errors.Is(err, ErrNotSpotlane) {
		t.Fatalf("no spotlane label: %v", err)
	}
}

func TestPlusRange(t *testing.T) {
	in := inspected(t, "spotlane=1/cpu=2+8/ram=16+")
	if len(in.Problems) != 0 || in.Spec.CPU != (Range{Min: 2, Max: 8}) || in.Spec.RAMGiB != (Range{Min: 16}) {
		t.Fatalf("%+v %v", in.Spec, in.Problems)
	}
}

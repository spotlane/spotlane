package labels

import (
	"reflect"
	"testing"
)

func TestParse(t *testing.T) {
	tests := []struct {
		label string
		want  JobSpec
	}{
		{
			label: "spotlane=123/cpu=4/ram=16/arch=arm64/cloud=gcp,aws",
			want: JobSpec{RunID: "123", Spot: SpotPreferred, CPU: Range{4, 4}, RAMGiB: Range{16, 16},
				Arch: ArchARM64, Clouds: []string{"gcp", "aws"}},
		},
		{
			label: "spotlane=1/cpu=2-8/size=auto/spot=false",
			want:  JobSpec{RunID: "1", Spot: SpotDisabled, CPU: Range{2, 8}, AutoSize: true},
		},
		{
			label: "spotlane=1/cpu=16+",
			want:  JobSpec{RunID: "1", Spot: SpotPreferred, CPU: Range{Min: 16}},
		},
		{
			label: "runs-on=999/runner=1cpu-linux-arm64/private=true/extras=s3-cache+tmpfs",
			want: JobSpec{RunID: "999", Compat: true, Spot: SpotPreferred, Runner: "1cpu-linux-arm64",
				CPU: Range{1, 1}, OS: "linux", Arch: ArchARM64, Private: true, Extras: []string{"s3-cache", "tmpfs"}},
		},
		{
			label: "runs-on=7/runner=8cpu-linux-x64/volume=200gb:gp3:500mbs:4000iops/spot=false",
			want: JobSpec{RunID: "7", Compat: true, Spot: SpotDisabled, Runner: "8cpu-linux-x64",
				CPU: Range{8, 8}, OS: "linux", Arch: ArchX64, DiskGiB: 200},
		},
		{
			label: "runs-on=7/runner=memory-optimized-arm64",
			want:  JobSpec{RunID: "7", Compat: true, Spot: SpotPreferred, Runner: "memory-optimized-arm64"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.label, func(t *testing.T) {
			got, err := Parse(tt.label)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(*got, tt.want) {
				t.Errorf("got  %+v\nwant %+v", *got, tt.want)
			}
		})
	}
}

func TestParseErrors(t *testing.T) {
	for _, l := range []string{"ubuntu-latest", "spotlane=", "spotlane=1/cpu", "spotlane=1/cpu=8-2", "spotlane=1/arch=sparc"} {
		if _, err := Parse(l); err == nil {
			t.Errorf("%q: expected error", l)
		}
	}
}

func TestFind(t *testing.T) {
	spec, err := Find([]string{"self-hosted", "spotlane=5/cpu=2"})
	if err != nil || spec.RunID != "5" {
		t.Fatalf("got %+v, %v", spec, err)
	}
	if _, err := Find([]string{"ubuntu-latest"}); err != ErrNotSpotlane {
		t.Fatalf("want ErrNotSpotlane, got %v", err)
	}
}

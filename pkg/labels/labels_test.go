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
			label: "spotlane=7/runner=big/volume=200gb:gp3:500mbs:4000iops/private=true/extras=s3-cache+tmpfs",
			want: JobSpec{RunID: "7", Spot: SpotPreferred, Runner: "big", DiskGiB: 200, DiskType: "gp3", DiskThroughputMBs: 500, DiskIOPS: 4000, Private: true,
				Extras: []string{"s3-cache", "tmpfs"}},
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
	for _, l := range []string{"ubuntu-latest", "spotlane=", "spotlane=1/cpu", "spotlane=1/cpu=8-2", "spotlane=1/arch=sparc", "runs-on=1/runner=2cpu-linux-x64", "runs-on=1/cpu=2"} {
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
	for _, ls := range [][]string{{"ubuntu-latest"}, {"self-hosted", "runs-on=5/runner=2cpu-linux-x64"}} {
		if _, err := Find(ls); err != ErrNotSpotlane {
			t.Fatalf("%v: want ErrNotSpotlane, got %v", ls, err)
		}
	}
}

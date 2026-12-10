package labels

import (
	"reflect"
	"testing"
)

func TestLabelRoundTrip(t *testing.T) {
	spec := JobSpec{
		RunID: "42", AutoSize: true, CPU: Range{2, 8}, RAMGiB: Range{Min: 16}, Arch: ArchARM64, OS: "linux",
		GPU: 1, GPUModel: "l4", DiskGiB: 120, Families: []string{"m7g", "c7g"}, Image: "ubuntu24-full-arm64",
		Clouds: []string{"aws", "gcp"}, Regions: []string{"us-east-1"}, Spot: SpotRequired, Private: true,
		Extras: []string{"s3-cache"}, Unknown: map[string]string{"zz": "1", "aa": "2"},
	}
	got := spec.Label()
	want := "spotlane=42/size=auto/cpu=2-8/ram=16+/arch=arm64/os=linux/gpu=1/gpu-model=l4/disk=120/family=m7g,c7g" +
		"/image=ubuntu24-full-arm64/cloud=aws,gcp/region=us-east-1/spot=required/private=true/extras=s3-cache/aa=2/zz=1"
	if got != want {
		t.Fatalf("Label() =\n%s\nwant\n%s", got, want)
	}
	back, err := Parse(got)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(*back, spec) {
		t.Fatalf("round trip = %+v, want %+v", *back, spec)
	}
}

func TestLabelMinimal(t *testing.T) {
	s := JobSpec{RunID: "1", Compat: true}
	if got := s.Label(); got != "spotlane=1" {
		t.Fatalf("Label() = %q", got)
	}
}

func TestRangeString(t *testing.T) {
	for r, want := range map[Range]string{{}: "", {4, 4}: "4", {Min: 4}: "4+", {2, 8}: "2-8", {Max: 8}: "0-8"} {
		if got := r.String(); got != want {
			t.Errorf("%+v.String() = %q, want %q", r, got, want)
		}
	}
}

package labels

import (
	"reflect"
	"testing"
)

func TestParseDisk(t *testing.T) {
	for in, want := range map[string]Disk{
		"200":                       {SizeGiB: 200},
		"80GB":                      {SizeGiB: 80},
		"80gb:gp3:500mbps:4000iops": {SizeGiB: 80, Type: "gp3", ThroughputMBs: 500, IOPS: 4000},
		"100:hyperdisk-balanced":    {SizeGiB: 100, Type: "hyperdisk-balanced"},
		"100:6000iops":              {SizeGiB: 100, IOPS: 6000},
	} {
		got, err := ParseDisk(in)
		if err != nil || got != want {
			t.Errorf("ParseDisk(%q) = %+v, %v; want %+v", in, got, err, want)
		}
		if back, err := ParseDisk(got.String()); err != nil || back != want {
			t.Errorf("round trip %q = %+v, %v", got.String(), back, err)
		}
	}
	for _, in := range []string{"", "0", "-5", "gp3", "80:", "80:gp3:io2", "80:500", "80:0iops", "80:1iops:2iops"} {
		if d, err := ParseDisk(in); err == nil {
			t.Errorf("ParseDisk(%q) = %+v, want error", in, d)
		}
	}
}

func TestParseSticky(t *testing.T) {
	for in, want := range map[string]Sticky{
		"40gb":          {Name: "default", Disk: Disk{SizeGiB: 40}},
		"docker:60:gp3": {Name: "docker", Disk: Disk{SizeGiB: 60, Type: "gp3"}},
	} {
		got, err := ParseSticky(in)
		if err != nil || !reflect.DeepEqual(*got, want) {
			t.Errorf("ParseSticky(%q) = %+v, %v; want %+v", in, got, err, want)
		}
	}
	for _, in := range []string{"", "docker", "docker:", "Bad_Name:40"} {
		if s, err := ParseSticky(in); err == nil {
			t.Errorf("ParseSticky(%q) = %+v, want error", in, s)
		}
	}
}

func TestLabelRoundTripNewKeys(t *testing.T) {
	in := "spotlane=1/cpu=4/disk=80:gp3:500mbps:4000iops/sticky=docker:60/spot=preferred/extras=s3-cache,tmpfs/pool=fast/retry=false"
	a, err := Parse(in)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Parse(a.Label())
	if err != nil || !reflect.DeepEqual(a, b) {
		t.Fatalf("round trip\n%+v\n%+v\n%v", a, b, err)
	}
	if !a.NoRetry || a.Pool != "fast" || a.Sticky.SizeGiB != 60 || a.DiskIOPS != 4000 || len(a.Unknown) != 0 {
		t.Fatalf("parsed %+v", a)
	}
}

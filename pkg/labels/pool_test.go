package labels

import (
	"errors"
	"strings"
	"testing"
)

func TestFindRejectsPlacementLabelsWithPool(t *testing.T) {
	for _, k := range []string{
		"runner=big", "size=auto", "cpu=4", "ram=8", "arch=arm64", "os=linux", "gpu=1", "gpu-model=t4", "disk=80gb", "volume=80gb",
		"sticky=deps", "family=m7i", "image=custom", "cloud=aws", "region=us-east-1", "spot=false", "private=true",
	} {
		name, _, _ := strings.Cut(k, "=")
		for _, l := range []string{"spotlane=1/pool=fast/" + k, "spotlane=1/" + k + "/pool=fast"} {
			_, err := Find([]string{"self-hosted", l})
			if !errors.Is(err, ErrPoolConflict) || !strings.Contains(err.Error(), name) {
				t.Errorf("%s: err = %v", l, err)
			}
		}
	}
}

func TestFindAcceptsPoolWithJobLevelLabels(t *testing.T) {
	s, err := Find([]string{"spotlane=1/pool=fast/retry=false/extras=s3-cache+tmpfs/team=core"})
	if err != nil {
		t.Fatal(err)
	}
	if s.Pool != "fast" || !s.NoRetry || len(s.Extras) != 2 || s.Unknown["team"] != "core" {
		t.Fatalf("spec = %+v", s)
	}
	if _, err := Find([]string{"spotlane=1/pool="}); err == nil {
		t.Fatal("empty pool name accepted")
	}
	if _, err := Find([]string{"spotlane=1/runner=big/cpu=4"}); err != nil {
		t.Fatal(err)
	}
}

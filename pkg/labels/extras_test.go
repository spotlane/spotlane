package labels

import "testing"

func TestWantsCache(t *testing.T) {
	for label, want := range map[string]bool{
		"spotlane=1/cpu=2":                        false,
		"spotlane=1/cpu=2/extras=tmpfs":           false,
		"spotlane=1/cpu=2/extras=s3-cache":        true,
		"spotlane=1/cpu=2/extras=cache":           true,
		"spotlane=1/cpu=2/extras=tmpfs+s3-cache":  true,
		"spotlane=1/cpu=2/extras=s3-cache-legacy": false,
	} {
		s, err := Find([]string{label})
		if err != nil {
			t.Fatal(err)
		}
		if s.WantsCache() != want {
			t.Errorf("%s: WantsCache = %v, extras %v", label, !want, s.Extras)
		}
	}
}

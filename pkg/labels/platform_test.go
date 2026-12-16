package labels

import "testing"

func TestParseOS(t *testing.T) {
	for in, want := range map[string]string{
		"": "", "linux": OSLinux, "Linux": OSLinux, "ubuntu24": OSLinux,
		"windows": OSWindows, "Windows": OSWindows, "win": OSWindows, "windows25": OSWindows,
	} {
		if got, err := ParseOS(in); err != nil || got != want {
			t.Errorf("ParseOS(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"macos", "darwin", "winter", "freebsd"} {
		if got, err := ParseOS(in); err == nil {
			t.Errorf("ParseOS(%q) = %q, want an error", in, got)
		}
	}
}

func TestNormalizeGPUModel(t *testing.T) {
	for in, want := range map[string]string{
		"":                      "",
		"t4":                    "t4",
		"T4":                    "t4",
		"NVIDIA T4":             "t4",
		"nvidia-tesla-t4":       "t4",
		"nvidia-tesla-t4-vws":   "t4",
		"Tesla T4":              "t4",
		"A10G":                  "a10g",
		"nvidia-a100-80gb":      "a100-80gb",
		"NVIDIA  RTX_PRO 6000 ": "rtx-pro-6000",
	} {
		if got := NormalizeGPUModel(in); got != want {
			t.Errorf("NormalizeGPUModel(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestGPUModelMatches(t *testing.T) {
	for _, c := range []struct {
		want, have string
		ok         bool
	}{
		{"", "T4", true},
		{"t4", "T4", true},
		{"NVIDIA T4", "nvidia-tesla-t4", true},
		{"a100", "nvidia-tesla-a100", true},
		{"a100", "nvidia-a100-80gb", true},
		{"a100-80gb", "nvidia-tesla-a100", false},
		{"a100-80gb", "A100-80GB", true},
		{"a10", "A10G", false},
		{"t4", "", false},
		{"l4", "L40S", false},
	} {
		if got := GPUModelMatches(c.want, c.have); got != c.ok {
			t.Errorf("GPUModelMatches(%q, %q) = %v, want %v", c.want, c.have, got, c.ok)
		}
	}
}

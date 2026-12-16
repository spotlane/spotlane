package labels

import (
	"fmt"
	"regexp"
	"strings"
)

const (
	OSLinux   = "linux"
	OSWindows = "windows"
)

var gpuMemorySuffix = regexp.MustCompile(`-[0-9]+gb$`)

func ParseOS(v string) (string, error) {
	switch o := strings.ToLower(strings.TrimSpace(v)); {
	case o == "":
		return "", nil
	case o == OSLinux, strings.HasPrefix(o, "ubuntu"):
		return OSLinux, nil
	case o == "win", o == "win25", strings.HasPrefix(o, OSWindows):
		return OSWindows, nil
	}
	return "", fmt.Errorf("unknown os %q, use %s or %s", v, OSLinux, OSWindows)
}

func NormalizeGPUModel(v string) string {
	fields := strings.FieldsFunc(strings.ToLower(v), func(r rune) bool {
		return r == ' ' || r == '\t' || r == '_' || r == '-'
	})
	s := strings.Join(fields, "-")
	for _, p := range []string{"nvidia-", "tesla-"} {
		s = strings.TrimPrefix(s, p)
	}
	return strings.TrimSuffix(s, "-vws")
}

func GPUModelMatches(want, have string) bool {
	w, h := NormalizeGPUModel(want), NormalizeGPUModel(have)
	if w == "" || w == h {
		return true
	}
	return !gpuMemorySuffix.MatchString(w) && gpuMemorySuffix.ReplaceAllString(h, "") == w
}

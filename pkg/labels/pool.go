package labels

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

var ErrPoolConflict = errors.New("labels: pool cannot be combined with other placement labels")

var poolCompatible = []string{"pool", "retry", "extras"}

var placementKeys = []string{
	"runner", "size", "cpu", "ram", "arch", "os", "gpu", "gpu-model", "disk", "volume",
	"sticky", "family", "image", "cloud", "region", "spot", "private",
}

func CheckPool(label string) error {
	var pool bool
	var clash []string
	for _, seg := range strings.Split(strings.TrimSpace(label), "/")[1:] {
		k, v, _ := strings.Cut(seg, "=")
		switch {
		case k == "pool":
			if v == "" {
				return errors.New("labels: pool: empty name")
			}
			pool = true
		case slices.Contains(poolCompatible, k):
		case slices.Contains(placementKeys, k):
			clash = append(clash, k)
		}
	}
	if pool && len(clash) > 0 {
		return fmt.Errorf("%w: remove %s or drop pool", ErrPoolConflict, strings.Join(clash, ", "))
	}
	return nil
}

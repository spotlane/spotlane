package labels

import "slices"

func (s *JobSpec) WantsCache() bool {
	return slices.Contains(s.Extras, ExtraCache) || slices.Contains(s.Extras, ExtraCacheAlias)
}

package labels

import (
	"fmt"
	"slices"
	"strings"
)

type DiskType struct {
	Name          string
	Cloud         string
	MinGiB        int
	MaxGiB        int
	ProvisionIOPS bool
	ProvisionMBs  bool
	NeedsIOPS     bool
}

var BootDiskTypes = []DiskType{
	{Name: "gp3", Cloud: "aws", MinGiB: 1, MaxGiB: 65536, ProvisionIOPS: true, ProvisionMBs: true},
	{Name: "gp3a", Cloud: "aws", MinGiB: 1, MaxGiB: 65536, ProvisionIOPS: true, ProvisionMBs: true},
	{Name: "gp2", Cloud: "aws", MinGiB: 1, MaxGiB: 16384},
	{Name: "io1", Cloud: "aws", MinGiB: 4, MaxGiB: 16384, ProvisionIOPS: true, NeedsIOPS: true},
	{Name: "io2", Cloud: "aws", MinGiB: 4, MaxGiB: 65536, ProvisionIOPS: true, NeedsIOPS: true},
	{Name: "io2a", Cloud: "aws", MinGiB: 4, MaxGiB: 65536, ProvisionIOPS: true, NeedsIOPS: true},
	{Name: "standard", Cloud: "aws", MinGiB: 1, MaxGiB: 1024},
	{Name: "pd-standard", Cloud: "gcp", MinGiB: 10, MaxGiB: 65536},
	{Name: "pd-balanced", Cloud: "gcp", MinGiB: 10, MaxGiB: 65536},
	{Name: "pd-ssd", Cloud: "gcp", MinGiB: 10, MaxGiB: 65536},
	{Name: "hyperdisk-balanced", Cloud: "gcp", MinGiB: 4, MaxGiB: 65536, ProvisionIOPS: true, ProvisionMBs: true},
	{Name: "premium_lrs", Cloud: "azure", MinGiB: 1, MaxGiB: 4095},
	{Name: "standardssd_lrs", Cloud: "azure", MinGiB: 1, MaxGiB: 4095},
	{Name: "standard_lrs", Cloud: "azure", MinGiB: 1, MaxGiB: 4095},
}

var unusableBootDisks = map[string]string{
	"st1":                  "AWS does not boot from it",
	"sc1":                  "AWS does not boot from it",
	"hyperdisk-extreme":    "Google Cloud does not boot from it",
	"hyperdisk-ml":         "Google Cloud does not boot from it",
	"hyperdisk-throughput": "Google Cloud does not boot from it",
	"pd-extreme":           "Spotlane does not support it as a boot disk",
	"ultrassd_lrs":         "Azure does not support it as an OS disk",
	"premiumv2_lrs":        "Azure does not support it as an OS disk",
}

func FindBootDiskType(name string) (DiskType, bool) {
	name = strings.ToLower(name)
	i := slices.IndexFunc(BootDiskTypes, func(t DiskType) bool { return t.Name == name })
	if i < 0 {
		return DiskType{}, false
	}
	return BootDiskTypes[i], true
}

func bootDiskNames() []string {
	out := make([]string, 0, len(BootDiskTypes))
	for _, t := range BootDiskTypes {
		out = append(out, t.Name)
	}
	return out
}

func (d Disk) problems(clouds []string) []string {
	if d.Type == "" {
		return nil
	}
	if why, ok := unusableBootDisks[d.Type]; ok {
		return []string{fmt.Sprintf("disk type %s cannot be used: %s", d.Type, why)}
	}
	t, ok := FindBootDiskType(d.Type)
	if !ok {
		return []string{fmt.Sprintf("unknown disk type %q%s", d.Type, suggest(d.Type, bootDiskNames()))}
	}
	var out []string
	if len(clouds) > 0 && !slices.Contains(clouds, t.Cloud) {
		out = append(out, fmt.Sprintf("disk type %s exists only on %s, but the job is limited to %s", t.Name, t.Cloud, strings.Join(clouds, ", ")))
	}
	if d.SizeGiB < t.MinGiB || d.SizeGiB > t.MaxGiB {
		out = append(out, fmt.Sprintf("disk type %s needs a size of %d to %d GiB, not %d", t.Name, t.MinGiB, t.MaxGiB, d.SizeGiB))
	}
	if t.NeedsIOPS && d.IOPS == 0 {
		out = append(out, fmt.Sprintf("disk type %s needs IOPS, such as %d:%s:3000iops", t.Name, d.SizeGiB, t.Name))
	}
	if t.Cloud != "azure" {
		if d.IOPS > 0 && !t.ProvisionIOPS {
			out = append(out, fmt.Sprintf("disk type %s has no configurable IOPS", t.Name))
		}
		if d.ThroughputMBs > 0 && !t.ProvisionMBs {
			out = append(out, fmt.Sprintf("disk type %s has no configurable throughput", t.Name))
		}
	}
	return out
}

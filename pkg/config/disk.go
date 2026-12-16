package config

import (
	"encoding/json"
	"fmt"

	"gopkg.in/yaml.v3"

	"github.com/spotlane/spotlane/pkg/labels"
)

type DiskSpec labels.Disk

func (d DiskSpec) IsZero() bool { return d == DiskSpec{} }

func (d *DiskSpec) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode {
		return fmt.Errorf("line %d: disk must be a size or size:type:throughput:iops", n.Line)
	}
	if n.Value == "0" {
		*d = DiskSpec{}
		return nil
	}
	v, err := labels.ParseDisk(n.Value)
	if err != nil {
		return fmt.Errorf("line %d: %w", n.Line, err)
	}
	*d = DiskSpec(v)
	return nil
}

func (d DiskSpec) value() any {
	if d == (DiskSpec{SizeGiB: d.SizeGiB}) {
		return d.SizeGiB
	}
	return labels.Disk(d).String()
}

func (d DiskSpec) MarshalYAML() (any, error) { return d.value(), nil }

func (d DiskSpec) MarshalJSON() ([]byte, error) { return json.Marshal(d.value()) }

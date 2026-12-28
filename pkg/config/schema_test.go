package config

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/spotlane/spotlane/pkg/labels"
)

type schemaNode struct {
	Properties           map[string]schemaNode `json:"properties"`
	AdditionalProperties any                   `json:"additionalProperties"`
	Items                *schemaNode           `json:"items"`
	Enum                 []any                 `json:"enum"`
	Pattern              string                `json:"pattern"`
	OneOf                []schemaNode          `json:"oneOf"`
	Defs                 map[string]schemaNode `json:"$defs"`
}

func yamlKeys(v any) []string {
	var out []string
	t := reflect.TypeOf(v)
	for i := range t.NumField() {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("yaml"), ",")
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

func TestSchemaMatchesConfig(t *testing.T) {
	b, err := os.ReadFile("../../schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var s schemaNode
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	for name, tt := range map[string]struct {
		node schemaNode
		typ  any
	}{
		"config":        {s, Config{}},
		"defaults":      {s.Properties["defaults"], Defaults{}},
		"alerts":        {s.Properties["alerts"], Alerts{}},
		"image":         {s.Defs["image"], Image{}},
		"runner":        {s.Defs["runner"], Runner{}},
		"pool":          {s.Defs["pool"], Pool{}},
		"pool schedule": {*s.Defs["pool"].Properties["schedule"].Items, PoolSchedule{}},
	} {
		var got []string
		for k := range tt.node.Properties {
			got = append(got, k)
		}
		slices.Sort(got)
		if want := yamlKeys(tt.typ); !slices.Equal(got, want) {
			t.Errorf("%s: schema has %v, config has %v", name, got, want)
		}
		if tt.node.AdditionalProperties != false {
			t.Errorf("%s accepts unknown keys", name)
		}
	}
	for _, e := range labels.Extras {
		if !slices.Contains(s.Defs["runner"].Properties["extras"].Items.Enum, any(e)) {
			t.Errorf("extra %s missing", e)
		}
	}
	for _, d := range labels.BootDiskTypes {
		if !strings.Contains(strings.NewReplacer("gp3a?", "gp3|gp3a", "io2a?", "io2|io2a").Replace(s.Defs["disk"].OneOf[1].Pattern), d.Name) {
			t.Errorf("disk type %s missing", d.Name)
		}
	}
}

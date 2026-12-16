package aws

import (
	"maps"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestPrivateSubnets(t *testing.T) {
	tpl := loadTemplate(t)
	for name, tc := range map[string]struct {
		params map[string]any
		want   map[string]string
	}{
		"off": {params: map[string]any{}},
		"three zones": {
			params: map[string]any{"CreatePrivateSubnets": "true"},
			want:   map[string]string{"eu-west-1a": "subnet-10000000000000000", "eu-west-1b": "subnet-10000000000000001", "eu-west-1c": "subnet-10000000000000002"},
		},
		"two zones": {
			params: map[string]any{"CreatePrivateSubnets": "true", "AvailabilityZoneCount": "2"},
			want:   map[string]string{"eu-west-1a": "subnet-10000000000000000", "eu-west-1b": "subnet-10000000000000001"},
		},
		"existing": {
			params: map[string]any{"ExistingSubnetMap": "eu-west-1a=subnet-0aaa", "ExistingPrivateSubnetMap": "eu-west-1a=subnet-0bbb,eu-west-1b=subnet-0ccc"},
			want:   map[string]string{"eu-west-1a": "subnet-0bbb", "eu-west-1b": "subnet-0ccc"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := newStack(tpl, tc.params)
			text := renderConfig(t, s)
			var c serverConfig
			if err := yaml.Unmarshal([]byte(text), &c); err != nil {
				t.Fatalf("%v\n%s", err, text)
			}
			net := c.Clouds.AWS.Network[fakeRegion]
			if !maps.Equal(net.PrivateSubnets, tc.want) || len(net.Subnets) == 0 {
				t.Errorf("network = %+v, want private %v", net, tc.want)
			}
			if strings.Contains(text, "privateSubnets") != (len(tc.want) > 0) {
				t.Errorf("the key must be absent without private subnets:\n%s", text)
			}
			nat := tc.params["CreatePrivateSubnets"] == "true"
			for _, r := range []string{"NatAddress", "NatGateway", "PrivateRouteTable", "PrivateDefaultRoute", "PrivateSubnet0", "PrivateSubnet1", "PrivateSubnet0Routes"} {
				if created(s, r) != nat {
					t.Errorf("%s created = %v, want %v", r, created(s, r), nat)
				}
			}
			if created(s, "PrivateSubnet2") != (len(tc.want) == 3) {
				t.Error("third private subnet does not follow the zone count")
			}
		})
	}
	for _, r := range []string{"PrivateSubnet0", "PrivateSubnet1", "PrivateSubnet2"} {
		if props(tpl, r)["MapPublicIpOnLaunch"] != "false" {
			t.Errorf("%s assigns public IPs", r)
		}
	}
}

func TestPrivateSubnetRules(t *testing.T) {
	tpl := loadTemplate(t)
	for name, tc := range map[string]struct {
		params map[string]any
		ok     bool
	}{
		"created":                          {map[string]any{"CreatePrivateSubnets": "true"}, true},
		"existing":                         {map[string]any{"ExistingSubnetMap": "eu-west-1a=subnet-0aaa", "ExistingPrivateSubnetMap": "eu-west-1a=subnet-0bbb"}, true},
		"existing private without subnets": {map[string]any{"ExistingPrivateSubnetMap": "eu-west-1a=subnet-0bbb"}, false},
		"created in an existing network":   {map[string]any{"ExistingSubnetMap": "eu-west-1a=subnet-0aaa", "CreatePrivateSubnets": "true"}, false},
	} {
		params := map[string]any{"ServerSourceImage": releaseImage, "RunnerImageBuild": "false", "RunnerImageArm64": "ami-0123456789abcdef0"}
		maps.Copy(params, tc.params)
		if got := rulesPass(tpl, newStack(tpl, params)); got != tc.ok {
			t.Errorf("%s: rules pass = %v, want %v", name, got, tc.ok)
		}
	}
}

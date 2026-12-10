package cloud

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"strings"
)

type Instance struct {
	Cloud        string
	Region       string
	Zone         string
	InstanceType string
	InstanceID   string
	Spot         *bool
}

type Describer interface {
	Describe(ctx context.Context) (Instance, error)
}

const (
	awsLifecyclePath   = "/latest/meta-data/instance-life-cycle"
	gcpZonePath        = gcpPrefix + "/instance/zone"
	gcpMachineTypePath = gcpPrefix + "/instance/machine-type"
	gcpProvModelPath   = gcpPrefix + "/instance/scheduling/provisioning-model"
	gcpPreemptiblePath = gcpPrefix + "/instance/scheduling/preemptible"
	azureComputePath   = "/metadata/instance/compute"
)

type awsDocument struct {
	Region           string `json:"region"`
	AvailabilityZone string `json:"availabilityZone"`
	InstanceType     string `json:"instanceType"`
	InstanceID       string `json:"instanceId"`
}

func (a *awsProvider) Describe(ctx context.Context) (Instance, error) {
	body, err := a.get(ctx, awsDocumentPath)
	if err != nil {
		return Instance{}, err
	}
	var d awsDocument
	if err := json.Unmarshal(body, &d); err != nil {
		return Instance{}, fmt.Errorf("cloud: aws: identity document: %w", err)
	}
	in := Instance{Cloud: AWS, Region: d.Region, Zone: d.AvailabilityZone, InstanceType: d.InstanceType, InstanceID: d.InstanceID}
	if lc, err := a.get(ctx, awsLifecyclePath); err == nil {
		spot := strings.TrimSpace(string(lc)) == "spot"
		in.Spot = &spot
	}
	return in, nil
}

func (g *gcpProvider) text(ctx context.Context, p string) (string, error) {
	body, _, err := g.get(ctx, p, nil)
	return strings.TrimSpace(string(body)), err
}

func (g *gcpProvider) Describe(ctx context.Context) (Instance, error) {
	zone, err := g.text(ctx, gcpZonePath)
	if err != nil {
		return Instance{}, err
	}
	in := Instance{Cloud: GCP, Zone: path.Base(zone)}
	if i := strings.LastIndexByte(in.Zone, '-'); i > 0 {
		in.Region = in.Zone[:i]
	}
	if mt, err := g.text(ctx, gcpMachineTypePath); err == nil {
		in.InstanceType = path.Base(mt)
	}
	if id, err := g.text(ctx, gcpIDPath); err == nil {
		in.InstanceID = id
	}
	if pm, err := g.text(ctx, gcpProvModelPath); err == nil && pm != "" {
		spot := pm == "SPOT"
		in.Spot = &spot
	} else if pe, err := g.text(ctx, gcpPreemptiblePath); err == nil && pe != "" {
		spot := strings.EqualFold(pe, "TRUE")
		in.Spot = &spot
	}
	return in, nil
}

type azureCompute struct {
	Location string `json:"location"`
	Zone     string `json:"zone"`
	VMSize   string `json:"vmSize"`
	VMID     string `json:"vmId"`
	Priority string `json:"priority"`
}

func (a *azureProvider) Describe(ctx context.Context) (Instance, error) {
	body, err := a.get(ctx, azureComputePath, url.Values{"api-version": {azureIMDSAPIVersion}})
	if err != nil {
		return Instance{}, err
	}
	var c azureCompute
	if err := json.Unmarshal(body, &c); err != nil {
		return Instance{}, fmt.Errorf("cloud: azure: compute metadata: %w", err)
	}
	in := Instance{Cloud: Azure, Region: c.Location, InstanceType: c.VMSize, InstanceID: c.VMID}
	if c.Zone != "" {
		in.Zone = c.Location + "-" + c.Zone
	}
	if c.Priority != "" {
		spot := strings.EqualFold(c.Priority, "Spot") || strings.EqualFold(c.Priority, "Low")
		in.Spot = &spot
	}
	return in, nil
}

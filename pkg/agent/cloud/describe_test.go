package cloud

import (
	"context"
	"net/http"
	"testing"
)

func describe(t *testing.T, p Provider) Instance {
	t.Helper()
	d, ok := p.(Describer)
	if !ok {
		t.Fatalf("%s provider does not implement Describer", p.Name())
	}
	in, err := d.Describe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return in
}

func TestDescribe(t *testing.T) {
	yes, no := true, false
	tests := []struct {
		name string
		p    func(t *testing.T) Provider
		want Instance
	}{
		{"aws", func(t *testing.T) Provider {
			return newAWS(Options{Endpoints: Endpoints{AWS: serve(t, newFakeAWS(t)).URL}}.withDefaults())
		}, Instance{Cloud: AWS, Region: "us-west-2", Zone: "us-west-2b", InstanceType: "t2.micro", InstanceID: "i-1234567890abcdef0", Spot: &yes}},
		{"gcp", func(t *testing.T) Provider {
			return newGCP(Options{Endpoints: Endpoints{GCP: serve(t, newFakeGCP(t)).URL}}.withDefaults())
		}, Instance{Cloud: GCP, Region: "us-central1", Zone: "us-central1-a", InstanceType: "t2a-standard-4", InstanceID: "4520031799277581759", Spot: &no}},
		{"azure", func(t *testing.T) Provider {
			return newAzure(Options{Endpoints: Endpoints{Azure: serve(t, &fakeAzure{t: t}).URL}}.withDefaults())
		}, Instance{Cloud: Azure, Region: "westeurope", Zone: "westeurope-2", InstanceType: "Standard_D4ps_v5", InstanceID: "02aab8a4-74ef-476e-8182-f6d2ba4166a6", Spot: &yes}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := describe(t, tt.p(t))
			if got.Spot == nil || *got.Spot != *tt.want.Spot {
				t.Fatalf("spot = %v, want %v", got.Spot, *tt.want.Spot)
			}
			got.Spot, tt.want.Spot = nil, nil
			if got != tt.want {
				t.Fatalf("Describe() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestDescribeWithoutLifecycle(t *testing.T) {
	g := newGCP(Options{Endpoints: Endpoints{GCP: serve(t, notFoundZoneOnly{}).URL}}.withDefaults())
	in := describe(t, g)
	if in.Spot != nil || in.InstanceType != "" || in.Zone != "europe-west4-b" || in.Region != "europe-west4" {
		t.Fatalf("Describe() = %+v", in)
	}
}

type notFoundZoneOnly struct{}

func (notFoundZoneOnly) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/computeMetadata/v1/instance/zone" {
		w.Write([]byte("projects/1/zones/europe-west4-b"))
		return
	}
	http.NotFound(w, r)
}

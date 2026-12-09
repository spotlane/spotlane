package scripts

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestGCPServicesDependOnFirestoreSchema(t *testing.T) {
	data := readFile(t, "..", "gcp", "data.tf")
	run := readFile(t, "..", "gcp", "run.tf")

	start := strings.Index(run, "  depends_on = [\n")
	if start < 0 {
		t.Fatal("run.tf has no depends_on")
	}
	end := strings.Index(run[start:], "\n  ]\n")
	if end < 0 {
		t.Fatal("run.tf depends_on is not closed")
	}
	deps := map[string]bool{}
	for _, line := range strings.Split(run[start:start+end], "\n") {
		deps[strings.TrimSuffix(strings.TrimSpace(line), ",")] = true
	}

	schema := regexp.MustCompile(`(?m)^resource "(google_firestore_(?:index|field))" "([a-z0-9_]+)"`).FindAllStringSubmatch(data, -1)
	if len(schema) < 17 {
		t.Fatalf("found %d Firestore indexes and fields in data.tf, want at least 17", len(schema))
	}
	for _, m := range schema {
		if ref := m[1] + "." + m[2]; !deps[ref] {
			t.Errorf("Cloud Run services do not depend on %s, so a new server could start before it exists", ref)
		}
	}
}

func gcpModuleFiles(t *testing.T) map[string]string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("..", "gcp", "*.tf"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no .tf files: %v", err)
	}
	files := map[string]string{}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		files[filepath.Base(p)] = string(b)
	}
	return files
}

func TestGCPLocationsAreRegional(t *testing.T) {
	allowed := map[string]bool{
		"var.region":               true,
		"local.firestore_loc":      true,
		"each.key":                 true,
		"replicas.value":           true,
		"each.value.runner_region": true,
	}
	attr := regexp.MustCompile(`^\s*(location|location_id|region|storage_location|storage_locations)\s*=\s*(.+?)\s*$`)
	derived := regexp.MustCompile(`^google_[a-z0-9_]+\.[a-z0-9_]+(\[[^\]]+\])?\.location$`)
	for name, src := range gcpModuleFiles(t) {
		for i, line := range strings.Split(src, "\n") {
			m := attr.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			if !allowed[m[2]] && !derived.MatchString(m[2]) {
				t.Errorf("%s:%d: %s = %s is not var.region or derived from a regional resource", name, i+1, m[1], m[2])
			}
		}
	}
}

func TestGCPNoAutomaticReplicationByDefault(t *testing.T) {
	gate := regexp.MustCompile(`for_each = var\.secret_automatic_replication \? \[1\] : \[\]\n\s*content \{\n\s*auto \{\}`)
	for name, src := range gcpModuleFiles(t) {
		autos := strings.Count(src, "auto {}")
		gated := len(gate.FindAllString(src, -1))
		if autos != gated {
			t.Errorf("%s: %d automatic replication blocks, only %d gated by secret_automatic_replication", name, autos, gated)
		}
	}
}

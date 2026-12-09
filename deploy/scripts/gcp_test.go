package scripts

import (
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

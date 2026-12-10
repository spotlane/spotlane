//go:build live

package live

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

type gcpEnv struct {
	project       string
	region        string
	credentials   string
	release       string
	image         string
	runnerImage   string
	appID         int64
	appKey        []byte
	webhookSecret string
	ghToken       string
	repo          string
	workflow      string
	ref           string
	extraVars     map[string]any
	keep          bool
}

func required(t *testing.T, missing *[]string, name string) string {
	t.Helper()
	v := os.Getenv(name)
	if v == "" {
		*missing = append(*missing, name)
	}
	return v
}

func optional(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

func loadGCPEnv(t *testing.T) gcpEnv {
	t.Helper()
	var missing []string
	e := gcpEnv{
		project:       required(t, &missing, "SPOTLANE_LIVE_GCP_PROJECT"),
		credentials:   required(t, &missing, "SPOTLANE_LIVE_GCP_CREDENTIALS"),
		runnerImage:   required(t, &missing, "SPOTLANE_LIVE_GCP_RUNNER_IMAGE"),
		webhookSecret: required(t, &missing, "SPOTLANE_LIVE_GITHUB_WEBHOOK_SECRET"),
		ghToken:       required(t, &missing, "SPOTLANE_LIVE_GITHUB_TOKEN"),
		repo:          required(t, &missing, "SPOTLANE_LIVE_GITHUB_REPO"),
		region:        optional("SPOTLANE_LIVE_GCP_REGION", "us-central1"),
		release:       os.Getenv("SPOTLANE_LIVE_RELEASE"),
		image:         os.Getenv("SPOTLANE_LIVE_IMAGE"),
		workflow:      optional("SPOTLANE_LIVE_GITHUB_WORKFLOW", "spotlane-live.yml"),
		ref:           optional("SPOTLANE_LIVE_GITHUB_REF", "main"),
		keep:          os.Getenv("SPOTLANE_LIVE_KEEP") == "1",
	}
	if raw := os.Getenv("SPOTLANE_LIVE_GCP_TFVARS_JSON"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &e.extraVars); err != nil {
			t.Fatalf("SPOTLANE_LIVE_GCP_TFVARS_JSON: %v", err)
		}
	}
	appID := required(t, &missing, "SPOTLANE_LIVE_GITHUB_APP_ID")
	keyFile := required(t, &missing, "SPOTLANE_LIVE_GITHUB_PRIVATE_KEY_FILE")
	if len(missing) > 0 {
		t.Fatalf("live GCP test needs %s; see deploy/live/README.md", strings.Join(missing, ", "))
	}
	if (e.release == "") == (e.image == "") {
		t.Fatal("set exactly one of SPOTLANE_LIVE_RELEASE (installs the published bundle) or SPOTLANE_LIVE_IMAGE (installs deploy/gcp from this checkout)")
	}
	var err error
	if e.appID, err = strconv.ParseInt(appID, 10, 64); err != nil {
		t.Fatalf("SPOTLANE_LIVE_GITHUB_APP_ID: %v", err)
	}
	if e.appKey, err = os.ReadFile(keyFile); err != nil {
		t.Fatal(err)
	}
	if e.credentials, err = filepath.Abs(e.credentials); err != nil {
		t.Fatal(err)
	}
	return e
}

type runner struct {
	t   *testing.T
	env []string
	dir string
}

func (r runner) run(ctx context.Context, name string, args ...string) (string, error) {
	r.t.Helper()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = r.dir
	cmd.Env = r.env
	var out, stderr bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = io.MultiWriter(&stderr, testWriter{r.t})
	err := cmd.Run()
	if err != nil {
		return out.String(), fmt.Errorf("%s %s: %w\n%s", name, strings.Join(args, " "), err, stderr.String())
	}
	return out.String(), nil
}

func (r runner) must(ctx context.Context, name string, args ...string) string {
	r.t.Helper()
	out, err := r.run(ctx, name, args...)
	if err != nil {
		r.t.Fatal(err)
	}
	return out
}

type testWriter struct{ t *testing.T }

func (w testWriter) Write(p []byte) (int, error) {
	w.t.Log(strings.TrimRight(string(p), "\n"))
	return len(p), nil
}

func isolatedEnv(t *testing.T, e gcpEnv) []string {
	t.Helper()
	drop := []string{"GOOGLE_", "CLOUDSDK_", "GH_", "GITHUB_", "TF_VAR_", "AWS_", "AZURE_", "ARM_"}
	var env []string
	for _, kv := range os.Environ() {
		if !slices.ContainsFunc(drop, func(p string) bool { return strings.HasPrefix(kv, p) }) {
			env = append(env, kv)
		}
	}
	return append(env,
		"CLOUDSDK_CONFIG="+t.TempDir(),
		"CLOUDSDK_CORE_PROJECT="+e.project,
		"CLOUDSDK_CORE_DISABLE_PROMPTS=1",
		"GOOGLE_APPLICATION_CREDENTIALS="+e.credentials,
		"CHECKPOINT_DISABLE=1",
		"TF_IN_AUTOMATION=1",
		"TF_INPUT=0",
	)
}

func randomSuffix(t *testing.T) string {
	t.Helper()
	b := make([]byte, 3)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

func TestGCPEndToEnd(t *testing.T) {
	e := loadGCPEnv(t)
	for _, tool := range []string{"terraform", "gcloud", "tar"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Fatalf("%s not found", tool)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Minute)
	defer cancel()

	name := "spl-" + randomSuffix(t)
	work := t.TempDir()
	r := runner{t: t, env: isolatedEnv(t, e), dir: work}
	r.must(ctx, "gcloud", "auth", "login", "--cred-file="+e.credentials, "--quiet")

	module := prepareModule(ctx, t, r, e, work)
	tf := runner{t: t, env: append(slices.Clone(r.env),
		"TF_VAR_github_private_key="+string(e.appKey),
		"TF_VAR_github_webhook_secret="+e.webhookSecret,
	), dir: module}

	writeTFVars(t, module, e, name)
	r.must(ctx, "gcloud", "services", "enable", "cloudresourcemanager.googleapis.com", "--project="+e.project)
	checkShieldedImage(ctx, t, r, e.runnerImage)
	tf.must(ctx, "terraform", "init", "-input=false", "-lockfile=readonly")

	runnerSA := name + "-runner@" + e.project + ".iam.gserviceaccount.com"
	t.Cleanup(func() {
		if e.keep {
			t.Logf("SPOTLANE_LIVE_KEEP=1: leaving %s installed in %s (module %s)", name, e.project, module)
			return
		}
		teardown(t, r, tf, e, name, runnerSA)
	})
	tf.must(ctx, "terraform", "apply", "-input=false", "-auto-approve")

	var outputs map[string]struct {
		Value json.RawMessage `json:"value"`
	}
	if err := json.Unmarshal([]byte(tf.must(ctx, "terraform", "output", "-json")), &outputs); err != nil {
		t.Fatal(err)
	}
	str := func(k string) string {
		var s string
		if err := json.Unmarshal(outputs[k].Value, &s); err != nil {
			t.Fatalf("output %s: %v", k, err)
		}
		return s
	}
	base := str("control_plane_url")
	if e.release != "" && !strings.HasPrefix(str("image"), "ghcr.io/spotlane/spotlane-server@sha256:") {
		t.Fatalf("release bundle runs %s, want the pinned GHCR digest", str("image"))
	}

	checkFirestore(ctx, t, r, e, name)

	token := strings.TrimSpace(r.must(ctx, "gcloud", "secrets", "versions", "access", "latest", "--secret="+str("admin_token_secret_id"), "--project="+e.project))
	api := apiClient{base: base, token: token}
	waitFor(ctx, t, "control plane ready", 10*time.Minute, func() (bool, error) {
		var st struct {
			Ready bool `json:"ready"`
		}
		if err := api.get(ctx, "/api/v1/setup/status", &st); err != nil {
			return false, err
		}
		return st.Ready, nil
	})

	gh := githubClient{token: e.ghToken, appID: e.appID, appKey: e.appKey}
	if err := gh.setAppWebhook(ctx, str("github_webhook_url"), e.webhookSecret); err != nil {
		t.Fatal(err)
	}

	start := time.Now().UTC().Add(-time.Minute)
	if err := gh.dispatch(ctx, e.repo, e.workflow, e.ref); err != nil {
		t.Fatal(err)
	}
	var runID int64
	waitFor(ctx, t, "workflow run created", 3*time.Minute, func() (bool, error) {
		id, err := gh.latestRun(ctx, e.repo, e.workflow, start)
		runID = id
		return id != 0, err
	})
	t.Logf("workflow run https://github.com/%s/actions/runs/%d", e.repo, runID)

	var job jobView
	waitFor(ctx, t, "job finished on Spotlane", 30*time.Minute, func() (bool, error) {
		j, err := api.findJob(ctx, strconv.FormatInt(runID, 10))
		if err != nil || j == nil {
			return false, err
		}
		job = *j
		t.Logf("job %s state %s", job.Key.String(), job.State)
		return slices.Contains([]string{"succeeded", "failed", "cancelled"}, job.State), nil
	})
	if job.State != "succeeded" {
		t.Fatalf("job %s ended %s: %s", job.Key.String(), job.State, job.Error)
	}
	if job.Instance == nil {
		t.Fatalf("job %s has no instance", job.Key.String())
	}
	if job.Repo != e.repo {
		t.Errorf("job repo = %q, want %q", job.Repo, e.repo)
	}

	waitFor(ctx, t, "workflow run concluded", 10*time.Minute, func() (bool, error) {
		concl, runnerName, err := gh.runResult(ctx, e.repo, runID)
		if err != nil || concl == "" {
			return false, err
		}
		if concl != "success" {
			return false, fmt.Errorf("workflow run concluded %s", concl)
		}
		if runnerName == "" {
			return false, errors.New("workflow job has no runner name")
		}
		t.Logf("GitHub ran the job on runner %s", runnerName)
		return true, nil
	})

	var hist historyView
	if err := api.get(ctx, "/api/v1/jobs/"+job.Key.String()+"/history", &hist); err != nil {
		t.Fatal(err)
	}
	if !hist.Available || !slices.ContainsFunc(hist.Runs, func(h historyRun) bool {
		return h.RunID == job.RunID && h.State == "succeeded"
	}) {
		t.Fatalf("job history does not show run %s as succeeded: %+v", job.RunID, hist)
	}

	waitFor(ctx, t, "spend recorded", 10*time.Minute, func() (bool, error) {
		var s struct {
			Windows []struct {
				Window   string             `json:"window"`
				TotalUSD float64            `json:"totalUsd"`
				ByCloud  map[string]float64 `json:"byCloud"`
				ByRepo   map[string]float64 `json:"byRepo"`
			} `json:"windows"`
		}
		if err := api.get(ctx, "/api/v1/orgs/"+job.Key.OrgID+"/spend", &s); err != nil {
			return false, err
		}
		for _, w := range s.Windows {
			if w.Window == "24h" && w.TotalUSD > 0 && w.ByCloud["gcp"] > 0 && w.ByRepo[e.repo] > 0 {
				t.Logf("24h spend %.6f USD", w.TotalUSD)
				return true, nil
			}
		}
		return false, nil
	})
}

func prepareModule(ctx context.Context, t *testing.T, r runner, e gcpEnv, work string) string {
	t.Helper()
	if e.release == "" {
		dst := filepath.Join(work, "gcp")
		src, err := filepath.Abs(filepath.Join("..", "gcp"))
		if err != nil {
			t.Fatal(err)
		}
		r.must(ctx, "bash", "-c", `mkdir -p "$2" && (cd "$1" && tar --exclude .terraform --exclude '*.tfstate*' --exclude terraform.tfvars -cf - .) | (cd "$2" && tar -xf -)`, "copy", src, dst)
		return dst
	}
	tarball := fmt.Sprintf("spotlane-gcp-%s.tar.gz", e.release)
	gh := githubClient{token: e.ghToken}
	sums, err := gh.releaseAsset(ctx, "spotlane/spotlane", e.release, "installers-checksums.txt")
	if err != nil {
		t.Fatal(err)
	}
	data, err := gh.releaseAsset(ctx, "spotlane/spotlane", e.release, tarball)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	if !strings.Contains(string(sums), hex.EncodeToString(sum[:])+"  "+tarball) {
		t.Fatalf("%s does not match installers-checksums.txt", tarball)
	}
	if err := os.WriteFile(filepath.Join(work, tarball), data, 0o600); err != nil {
		t.Fatal(err)
	}
	r.must(ctx, "tar", "-xzf", tarball)
	return filepath.Join(work, "spotlane-gcp-"+e.release)
}

func writeTFVars(t *testing.T, module string, e gcpEnv, name string) {
	t.Helper()
	vars := map[string]any{
		"project_id":                e.project,
		"region":                    e.region,
		"name":                      name,
		"firestore_database":        name,
		"firestore_deletion_policy": "DELETE",
		"deletion_protection":       false,
		"runner_regions":            map[string]string{e.region: "10.80.0.0/20"},
		"runner_images":             map[string]string{"ubuntu24-full-x64": e.runnerImage},
		"runner_image_build":        false,
		"github":                    map[string]any{"app_id": e.appID},
		"ci_secrets_version":        1,
	}
	if e.image != "" {
		vars["image"] = e.image
	}
	for k, v := range e.extraVars {
		vars[k] = v
	}
	b, err := json.MarshalIndent(vars, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(module, "terraform.tfvars.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func checkFirestore(ctx context.Context, t *testing.T, r runner, e gcpEnv, db string) {
	t.Helper()
	waitFor(ctx, t, "Firestore composite indexes READY", 20*time.Minute, func() (bool, error) {
		out, err := r.run(ctx, "gcloud", "firestore", "indexes", "composite", "list", "--database="+db, "--project="+e.project, "--format=json")
		if err != nil {
			return false, err
		}
		var idx []struct {
			State  string `json:"state"`
			Fields []struct {
				FieldPath string `json:"fieldPath"`
				Order     string `json:"order"`
			} `json:"fields"`
		}
		if err := json.Unmarshal([]byte(out), &idx); err != nil {
			return false, err
		}
		history := false
		for _, i := range idx {
			if i.State != "READY" {
				return false, nil
			}
			if len(i.Fields) >= 2 && i.Fields[0].FieldPath == "historyKey" && i.Fields[1].FieldPath == "queuedAt" && i.Fields[1].Order == "DESCENDING" {
				history = true
			}
		}
		if len(idx) < 13 || !history {
			return false, fmt.Errorf("want 13 composite indexes including historyKey/queuedAt desc, got %d (history %v)", len(idx), history)
		}
		return true, nil
	})

	out := r.must(ctx, "gcloud", "firestore", "fields", "ttls", "list", "--database="+db, "--project="+e.project, "--format=json")
	var ttls []ttlField
	if err := json.Unmarshal([]byte(out), &ttls); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"/collectionGroups/spend/fields/expireAt", "/collectionGroups/ephemeral/fields/expireAt"} {
		if !slices.ContainsFunc(ttls, func(f ttlField) bool {
			return strings.HasSuffix(f.Name, want) && (f.TTLConfig.State == "ACTIVE" || f.TTLConfig.State == "CREATING")
		}) {
			t.Errorf("no TTL policy on %s: %s", want, out)
		}
	}

	out = r.must(ctx, "gcloud", "firestore", "indexes", "fields", "describe", "repo", "--collection-group=spend", "--database="+db, "--project="+e.project, "--format=json")
	var field struct {
		IndexConfig struct {
			UsesAncestorConfig bool              `json:"usesAncestorConfig"`
			Indexes            []json.RawMessage `json:"indexes"`
		} `json:"indexConfig"`
	}
	if err := json.Unmarshal([]byte(out), &field); err != nil {
		t.Fatal(err)
	}
	if field.IndexConfig.UsesAncestorConfig || len(field.IndexConfig.Indexes) != 0 {
		t.Errorf("spend.repo is not exempt from single-field indexing: %s", out)
	}
}

type guestOSFeature struct {
	Type string `json:"type"`
}

var imageRef = regexp.MustCompile(`^(?:https://www\.googleapis\.com/compute/v1/)?projects/([^/]+)/global/images/(family/)?([^/]+)$`)

func checkShieldedImage(ctx context.Context, t *testing.T, r runner, ref string) {
	t.Helper()
	m := imageRef.FindStringSubmatch(ref)
	if m == nil {
		t.Fatalf("SPOTLANE_LIVE_GCP_RUNNER_IMAGE %q is not projects/P/global/images/[family/]NAME", ref)
	}
	args := []string{"compute", "images", "describe", m[3], "--project=" + m[1], "--format=json"}
	if m[2] != "" {
		args = []string{"compute", "images", "describe-from-family", m[3], "--project=" + m[1], "--format=json"}
	}
	var img struct {
		GuestOSFeatures []guestOSFeature `json:"guestOsFeatures"`
	}
	if err := json.Unmarshal([]byte(r.must(ctx, "gcloud", args...)), &img); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(img.GuestOSFeatures, func(f guestOSFeature) bool { return f.Type == "UEFI_COMPATIBLE" }) {
		t.Errorf("runner image %s lacks UEFI_COMPATIBLE: it cannot boot as a Shielded VM with Secure Boot", ref)
	}
}

func teardown(t *testing.T, r runner, tf runner, e gcpEnv, name, runnerSA string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	out, err := r.run(ctx, "gcloud", "compute", "instances", "list", "--project="+e.project,
		"--filter=labels.spotlane-managed=true AND serviceAccounts.email="+runnerSA, "--format=value(name,zone.basename())")
	if err != nil {
		t.Errorf("list runner VMs: %v", err)
	}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Fields(line)
		if len(f) != 2 {
			continue
		}
		if _, err := r.run(ctx, "gcloud", "compute", "instances", "delete", f[0], "--zone="+f[1], "--project="+e.project, "--quiet"); err != nil {
			t.Errorf("delete VM %s: %v", f[0], err)
		}
	}
	if _, err := tf.run(ctx, "terraform", "destroy", "-input=false", "-auto-approve"); err != nil {
		t.Errorf("terraform destroy failed, clean up %s in %s by hand: %v", name, e.project, err)
	}
}

func waitFor(ctx context.Context, t *testing.T, what string, timeout time.Duration, f func() (bool, error)) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last error
	for {
		ok, err := f()
		if ok {
			return
		}
		if err != nil {
			last = err
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			t.Fatalf("timed out after %s waiting for %s (last error: %v)", timeout, what, last)
		}
		time.Sleep(15 * time.Second)
	}
}

type historyRun struct {
	RunID   string `json:"runId"`
	State   string `json:"state"`
	Current bool   `json:"current"`
}

type historyView struct {
	Available bool         `json:"available"`
	Runs      []historyRun `json:"runs"`
}

type ttlField struct {
	Name      string `json:"name"`
	TTLConfig struct {
		State string `json:"state"`
	} `json:"ttlConfig"`
}

type jobKey struct {
	OrgID   string `json:"orgId"`
	CI      string `json:"ci"`
	CIJobID string `json:"ciJobId"`
}

func (k jobKey) String() string { return k.OrgID + "/" + k.CI + "/" + k.CIJobID }

type jobView struct {
	Key      jobKey          `json:"key"`
	Repo     string          `json:"repo"`
	RunID    string          `json:"runId"`
	State    string          `json:"state"`
	Error    string          `json:"error"`
	Instance json.RawMessage `json:"instance"`
}

type apiClient struct {
	base  string
	token string
}

func (a apiClient) get(ctx context.Context, path string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.base+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+a.token)
	return doJSON(req, v)
}

func (a apiClient) findJob(ctx context.Context, runID string) (*jobView, error) {
	var page struct {
		Items []jobView `json:"items"`
	}
	if err := a.get(ctx, "/api/v1/jobs?order=desc&limit=50", &page); err != nil {
		return nil, err
	}
	for i := range page.Items {
		if page.Items[i].RunID == runID {
			return &page.Items[i], nil
		}
	}
	return nil, nil
}

func doJSON(req *http.Request, v any) error {
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("%s %s: %s: %s", req.Method, req.URL.Path, resp.Status, bytes.TrimSpace(body))
	}
	if v == nil || len(body) == 0 {
		return nil
	}
	return json.Unmarshal(body, v)
}

type githubClient struct {
	token  string
	appID  int64
	appKey []byte
}

func (g githubClient) request(ctx context.Context, method, path, auth string, body any) (*http.Request, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "https://api.github.com"+path, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("Authorization", "Bearer "+auth)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req, nil
}

func (g githubClient) appJWT() (string, error) {
	block, _ := pem.Decode(g.appKey)
	if block == nil {
		return "", errors.New("GitHub App private key is not PEM")
	}
	var key *rsa.PrivateKey
	if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		key = k
	} else {
		pk, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return "", err
		}
		rk, ok := pk.(*rsa.PrivateKey)
		if !ok {
			return "", errors.New("GitHub App private key is not RSA")
		}
		key = rk
	}
	now := time.Now().Unix()
	enc := base64.RawURLEncoding
	header := enc.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	claims, err := json.Marshal(map[string]any{"iat": now - 60, "exp": now + 540, "iss": strconv.FormatInt(g.appID, 10)})
	if err != nil {
		return "", err
	}
	signing := header + "." + enc.EncodeToString(claims)
	digest := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		return "", err
	}
	return signing + "." + enc.EncodeToString(sig), nil
}

func (g githubClient) setAppWebhook(ctx context.Context, url, secret string) error {
	jwt, err := g.appJWT()
	if err != nil {
		return err
	}
	req, err := g.request(ctx, http.MethodPatch, "/app/hook/config", jwt, map[string]string{"url": url, "secret": secret, "content_type": "json"})
	if err != nil {
		return err
	}
	return doJSON(req, nil)
}

func (g githubClient) dispatch(ctx context.Context, repo, workflow, ref string) error {
	req, err := g.request(ctx, http.MethodPost, "/repos/"+repo+"/actions/workflows/"+workflow+"/dispatches", g.token, map[string]string{"ref": ref})
	if err != nil {
		return err
	}
	return doJSON(req, nil)
}

func (g githubClient) latestRun(ctx context.Context, repo, workflow string, since time.Time) (int64, error) {
	req, err := g.request(ctx, http.MethodGet, "/repos/"+repo+"/actions/workflows/"+workflow+"/runs?event=workflow_dispatch&per_page=10&created=%3E%3D"+since.Format(time.RFC3339), g.token, nil)
	if err != nil {
		return 0, err
	}
	var runs struct {
		WorkflowRuns []struct {
			ID int64 `json:"id"`
		} `json:"workflow_runs"`
	}
	if err := doJSON(req, &runs); err != nil {
		return 0, err
	}
	if len(runs.WorkflowRuns) == 0 {
		return 0, nil
	}
	return runs.WorkflowRuns[0].ID, nil
}

func (g githubClient) runResult(ctx context.Context, repo string, runID int64) (string, string, error) {
	req, err := g.request(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/actions/runs/%d/jobs", repo, runID), g.token, nil)
	if err != nil {
		return "", "", err
	}
	var jobs struct {
		Jobs []struct {
			Status     string `json:"status"`
			Conclusion string `json:"conclusion"`
			RunnerName string `json:"runner_name"`
		} `json:"jobs"`
	}
	if err := doJSON(req, &jobs); err != nil {
		return "", "", err
	}
	if len(jobs.Jobs) != 1 {
		return "", "", fmt.Errorf("workflow run %d has %d jobs, want 1", runID, len(jobs.Jobs))
	}
	j := jobs.Jobs[0]
	if j.Status != "completed" {
		return "", "", nil
	}
	return j.Conclusion, j.RunnerName, nil
}

func (g githubClient) releaseAsset(ctx context.Context, repo, tag, name string) ([]byte, error) {
	req, err := g.request(ctx, http.MethodGet, "/repos/"+repo+"/releases/tags/"+tag, g.token, nil)
	if err != nil {
		return nil, err
	}
	var rel struct {
		Draft  bool `json:"draft"`
		Assets []struct {
			Name string `json:"name"`
			URL  string `json:"url"`
		} `json:"assets"`
	}
	if err := doJSON(req, &rel); err != nil {
		return nil, err
	}
	for _, a := range rel.Assets {
		if a.Name != name {
			continue
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.URL, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/octet-stream")
		req.Header.Set("Authorization", "Bearer "+g.token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("download %s: %s", name, resp.Status)
		}
		return io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	}
	return nil, fmt.Errorf("release %s of %s has no asset %s", tag, repo, name)
}

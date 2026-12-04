package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/spotlane/spotlane/pkg/ci/github"
)

func runGitHubApp(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: spotlane github-app <manifest|create> [flags]")
	}
	fs := flag.NewFlagSet("github-app "+args[0], flag.ExitOnError)
	org := fs.String("org", "", "GitHub organization that will own the app (empty = personal account)")
	baseURL := fs.String("url", "", "public https URL of the Spotlane control plane (required)")
	name := fs.String("name", "", `app name, unique on GitHub (default "Spotlane (<org>)")`)
	repoRunners := fs.Bool("repo-runners", false, "also request administration:write for repo-level runners (personal accounts)")
	public := fs.Bool("public", false, "allow installation by other accounts (Spotlane Cloud only)")
	out := fs.String("out", "spotlane-github-app.json", "where `create` writes the app credentials (mode 0600)")
	_ = fs.Parse(args[1:])

	if *name == "" && *org != "" {
		*name = "Spotlane (" + *org + ")"
	}
	opts := github.ManifestOptions{Name: *name, BaseURL: *baseURL, RepoRunners: *repoRunners, Public: *public}

	switch args[0] {
	case "manifest":
		m, err := github.BuildManifest(opts)
		if err != nil {
			return err
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(m)
	case "create":
		return createGitHubApp(*org, opts, *out)
	}
	return fmt.Errorf("unknown github-app command %q", args[0])
}

var createPage = template.Must(template.New("create").Parse(`<!doctype html>
<html><head><meta charset="utf-8"><title>Create Spotlane GitHub App</title></head>
<body style="font-family: system-ui; max-width: 560px; margin: 60px auto">
<h2>Create the Spotlane GitHub App</h2>
<p>You'll be sent to GitHub to review the app name, permissions and webhook, then come back here.</p>
<form id="f" action="{{.Action}}" method="post">
<input type="hidden" name="manifest" value="{{.Manifest}}">
<button type="submit">Continue to GitHub</button>
</form>
</body></html>`))

var donePage = template.Must(template.New("done").Parse(`<!doctype html>
<html><head><meta charset="utf-8"><title>Spotlane GitHub App created</title></head>
<body style="font-family: system-ui; max-width: 560px; margin: 60px auto">
<h2>{{.Name}} created</h2>
<p>Credentials saved by the CLI. Next, install the app on the repositories Spotlane should serve:</p>
<p><a href="https://github.com/apps/{{.Slug}}/installations/new">Install {{.Name}}</a></p>
<p>You can close this tab.</p>
</body></html>`))

func createGitHubApp(org string, opts github.ManifestOptions, out string) (err error) {
	f, err := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("credentials file: %w (refusing to overwrite)", err)
	}
	written := false
	defer func() {
		if cerr := f.Close(); cerr != nil && err == nil {
			err = cerr
		}
		if !written {
			_ = os.Remove(out)
		}
	}()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	local := "http://" + ln.Addr().String()
	opts.RedirectURL = local + "/callback"
	m, err := github.BuildManifest(opts)
	if err != nil {
		_ = ln.Close()
		return err
	}
	manifestJSON, _ := json.Marshal(m)
	state := randomHex(16)

	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(sigCtx, 15*time.Minute)
	defer cancel()
	result := make(chan error, 1)
	finish := func(err error) {
		select {
		case result <- err:
		default:
		}
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		_ = createPage.Execute(w, map[string]string{"Action": github.NewAppURL(org, state), "Manifest": string(manifestJSON)})
	})
	var mu sync.Mutex
	mux.HandleFunc("GET /callback", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if written {
			http.Error(w, "app already created", http.StatusConflict)
			return
		}
		if r.URL.Query().Get("state") != state {
			http.Error(w, "state mismatch", http.StatusBadRequest)
			return
		}
		creds, err := github.ConvertManifest(r.Context(), http.DefaultClient, "", r.URL.Query().Get("code"))
		if err == nil {
			err = json.NewEncoder(f).Encode(creds)
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			finish(err)
			return
		}
		written = true
		_ = donePage.Execute(w, creds)
		fmt.Fprintf(os.Stderr, "\nCreated GitHub App %q (id %d, owner %s).\nCredentials written to %s — store them in your secret manager and delete the file.\nInstall it: https://github.com/apps/%s/installations/new\n",
			creds.Name, creds.ID, creds.Owner.Login, out, creds.Slug)
		finish(nil)
	})

	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			finish(err)
		}
	}()
	defer func() { _ = srv.Shutdown(context.Background()) }()

	fmt.Fprintf(os.Stderr, "Open %s in your browser to create the GitHub App (link valid 15 minutes).\n", local)
	select {
	case err := <-result:

		time.Sleep(500 * time.Millisecond)
		return err
	case <-ctx.Done():
		if sigCtx.Err() != nil {
			return errors.New("cancelled")
		}
		return errors.New("timed out waiting for GitHub")
	}
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

package nodeshim

import (
	"bytes"
	"context"
	"debug/elf"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/spotlane/spotlane/pkg/agent/ghcache"
)

const (
	RealName     = "node-real"
	RedirectFile = "spotlane-redirect.json"
	ProbeTimeout = 750 * time.Millisecond

	envResultsURL = "ACTIONS_RESULTS_URL"
	envToken      = "ACTIONS_RUNTIME_TOKEN"
)

var ErrUnsupported = errors.New("nodeshim: unsupported")

type Redirect struct {
	URL    string `json:"url"`
	Secret string `json:"secret"`
}

type Installer struct {
	Binary string
	Check  func(binary, node string) error
}

func (in Installer) Install(root string, r Redirect) (int, error) {
	if in.Check == nil {
		in.Check = CheckStatic
	}
	nodes, err := filepath.Glob(filepath.Join(root, "externals", "node*", "bin", "node"))
	if err != nil || len(nodes) == 0 {
		return 0, fmt.Errorf("%w: no bundled node found under %s", ErrUnsupported, root)
	}
	cfg, err := json.Marshal(r)
	if err != nil {
		return 0, err
	}
	if err := os.WriteFile(filepath.Join(root, "externals", RedirectFile), cfg, 0o644); err != nil {
		return 0, fmt.Errorf("nodeshim: %w", err)
	}
	var (
		done   int
		errs   []error
		source string
	)
	for _, node := range nodes {
		if err := in.replace(node, source); err != nil {
			errs = append(errs, err)
			continue
		}
		if source == "" {
			source = node
		}
		done++
	}
	return done, errors.Join(errs...)
}

func (in Installer) replace(node, source string) error {
	fi, err := os.Lstat(node)
	if err != nil || !fi.Mode().IsRegular() {
		return fmt.Errorf("%w: %s is not a regular file", ErrUnsupported, node)
	}
	resolved := filepath.Join(filepath.Dir(node), RealName)
	if _, err := os.Lstat(resolved); err == nil {
		same, err := sameContent(node, in.Binary)
		if err != nil {
			return fmt.Errorf("nodeshim: %w", err)
		}
		if same {
			return nil
		}
		if err := os.Remove(resolved); err != nil {
			return fmt.Errorf("nodeshim: %w", err)
		}
	}
	if err := in.Check(in.Binary, node); err != nil {
		return err
	}
	tmp := filepath.Join(filepath.Dir(node), ".node-spotlane")
	_ = os.Remove(tmp)
	defer func() { _ = os.Remove(tmp) }()
	if source == "" || os.Link(source, tmp) != nil {
		if err := copyFile(in.Binary, tmp); err != nil {
			return fmt.Errorf("nodeshim: %w", err)
		}
	}
	if err := os.Rename(node, resolved); err != nil {
		return fmt.Errorf("nodeshim: %w", err)
	}
	if err := os.Rename(tmp, node); err != nil {
		return errors.Join(fmt.Errorf("nodeshim: %w", err), os.Rename(resolved, node))
	}
	return nil
}

func CheckStatic(binary, node string) error {
	if runtime.GOOS != "linux" {
		return fmt.Errorf("%w: the redirect needs a Linux runner", ErrUnsupported)
	}
	b, err := elf.Open(binary)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnsupported, err)
	}
	defer func() { _ = b.Close() }()
	for _, p := range b.Progs {
		if p.Type == elf.PT_INTERP {
			return fmt.Errorf("%w: the agent binary is not statically linked", ErrUnsupported)
		}
	}
	n, err := elf.Open(node)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnsupported, err)
	}
	defer func() { _ = n.Close() }()
	if n.Machine != b.Machine {
		return fmt.Errorf("%w: node is %s and the agent is %s", ErrUnsupported, n.Machine, b.Machine)
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close(), os.Chmod(dst, 0o755))
}

func sameContent(a, b string) (bool, error) {
	fa, err := os.Stat(a)
	if err != nil {
		return false, err
	}
	fb, err := os.Stat(b)
	if err != nil {
		return false, err
	}
	if fa.Size() != fb.Size() {
		return false, nil
	}
	x, err := os.Open(a)
	if err != nil {
		return false, err
	}
	defer func() { _ = x.Close() }()
	y, err := os.Open(b)
	if err != nil {
		return false, err
	}
	defer func() { _ = y.Close() }()
	p, q := make([]byte, 1<<20), make([]byte, 1<<20)
	for {
		n, err := io.ReadFull(x, p)
		m, _ := io.ReadFull(y, q)
		if n != m || !bytes.Equal(p[:n], q[:m]) {
			return false, nil
		}
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
	}
}

func Invoked(argv0 string) (string, bool) {
	if name := filepath.Base(argv0); name != "node" {
		return "", false
	}
	for _, self := range []func() (string, error){os.Executable, func() (string, error) { return argv0, nil }} {
		path, err := self()
		if err != nil || !filepath.IsAbs(path) {
			continue
		}
		next := filepath.Join(filepath.Dir(path), RealName)
		if fi, err := os.Stat(next); err == nil && fi.Mode().IsRegular() {
			return next, true
		}
	}
	return "", false
}

func Main(resolved string, args, env []string) int {
	env = Rewrite(filepath.Join(filepath.Dir(resolved), "..", "..", RedirectFile), env)
	err := execve(resolved, args, env)
	fmt.Fprintln(os.Stderr, "spotlane: cannot start node:", err)
	return 127
}

func Rewrite(config string, env []string) []string {
	vals := map[string]string{}
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		vals[k] = v
	}
	results, token := vals[envResultsURL], vals[envToken]
	if results == "" || token == "" || proxied(vals) {
		return env
	}
	u, err := url.Parse(results)
	if err != nil || u.Scheme == "" || u.Host == "" || u.User != nil {
		return env
	}
	raw, err := os.ReadFile(config)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			fmt.Fprintln(os.Stderr, "spotlane: cache redirect unavailable:", err)
		}
		return env
	}
	var r Redirect
	if json.Unmarshal(raw, &r) != nil || r.URL == "" {
		return env
	}
	if !probe(r, u.Scheme+"://"+u.Host, token) {
		return env
	}
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if strings.HasPrefix(kv, envResultsURL+"=") {
			kv = envResultsURL + "=" + r.URL
		}
		out = append(out, kv)
	}
	return out
}

func proxied(vals map[string]string) bool {
	for _, k := range []string{"http_proxy", "HTTP_PROXY", "all_proxy", "ALL_PROXY"} {
		if vals[k] != "" {
			return true
		}
	}
	return false
}

func probe(r Redirect, origin, token string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), ProbeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(r.URL, "/")+ghcache.PathProbe, nil)
	if err != nil {
		return false
	}
	req.Header.Set(ghcache.HeaderSecret, r.Secret)
	req.Header.Set(ghcache.HeaderUpstream, origin)
	req.Header.Set(ghcache.HeaderToken, ghcache.TokenHash(token))
	c := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := c.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusNoContent
}

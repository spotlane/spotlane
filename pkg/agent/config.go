package agent

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/spotlane/spotlane/pkg/agent/cloud"
)

const (
	EnvURL       = "SPOTLANE_URL"
	EnvToken     = "SPOTLANE_TOKEN"
	EnvTokenFile = "SPOTLANE_TOKEN_FILE"
	EnvCloud     = "SPOTLANE_CLOUD"
	EnvWorkDir   = "SPOTLANE_WORK_DIR"
	EnvShutdown  = "SPOTLANE_SHUTDOWN"
	EnvRunAs     = "SPOTLANE_RUN_AS"
	EnvCacheDir  = "SPOTLANE_RUNNER_CACHE"
)

var ErrConfig = errors.New("agent: invalid config")

type Config struct {
	URL      string
	Token    string
	Cloud    string
	WorkDir  string
	Shutdown bool
	RunAs    string
	CacheDir string
}

func DefaultWorkDir() string {
	if runtime.GOOS == "windows" {
		return `C:\spotlane\work`
	}
	return "/var/lib/spotlane/work"
}

func DefaultCacheDir() string {
	if runtime.GOOS == "windows" {
		return `C:\spotlane\cache\runner`
	}
	return "/var/cache/spotlane/runner"
}

func ParseConfig(args []string, getenv func(string) string, readFile func(string) ([]byte, error)) (Config, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	if readFile == nil {
		readFile = os.ReadFile
	}
	envOr := func(k, def string) string {
		if v := strings.TrimSpace(getenv(k)); v != "" {
			return v
		}
		return def
	}
	shutdownDefault := true
	if v := getenv(EnvShutdown); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return Config{}, fmt.Errorf("%w: %s: %v", ErrConfig, EnvShutdown, err)
		}
		shutdownDefault = b
	}

	fs := flag.NewFlagSet("agent", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var c Config
	var tokenFile string
	fs.StringVar(&c.URL, "url", envOr(EnvURL, ""), "control plane base URL ($"+EnvURL+")")
	fs.StringVar(&c.Token, "token", getenv(EnvToken), "one-job bearer token ($"+EnvToken+")")
	fs.StringVar(&tokenFile, "token-file", envOr(EnvTokenFile, ""), "file holding the one-job token ($"+EnvTokenFile+")")
	fs.StringVar(&c.Cloud, "cloud", envOr(EnvCloud, "auto"), "auto|aws|gcp|azure|none ($"+EnvCloud+")")
	fs.StringVar(&c.WorkDir, "work-dir", envOr(EnvWorkDir, DefaultWorkDir()), "runner work directory ($"+EnvWorkDir+")")
	fs.StringVar(&c.RunAs, "run-as", envOr(EnvRunAs, ""), "user that runs the CI command; default "+DefaultRunAs+" when the agent is root ($"+EnvRunAs+")")
	fs.StringVar(&c.CacheDir, "runner-cache", envOr(EnvCacheDir, DefaultCacheDir()), "directory of prefetched runner archives named by sha256 ($"+EnvCacheDir+")")
	fs.BoolVar(&c.Shutdown, "shutdown", shutdownDefault, "power off the machine after a hard timeout ($"+EnvShutdown+")")
	if err := fs.Parse(args); err != nil {
		return Config{}, fmt.Errorf("%w: %v", ErrConfig, err)
	}
	if fs.NArg() > 0 {
		return Config{}, fmt.Errorf("%w: unexpected arguments %v", ErrConfig, fs.Args())
	}
	if c.Token == "" && tokenFile != "" {
		b, err := readFile(tokenFile)
		if err != nil {
			return Config{}, fmt.Errorf("%w: token file: %v", ErrConfig, err)
		}
		c.Token = string(b)
	}
	c.Token = strings.TrimSpace(c.Token)
	c.URL = strings.TrimRight(strings.TrimSpace(c.URL), "/")
	c.Cloud = strings.ToLower(c.Cloud)
	c.RunAs = strings.TrimSpace(c.RunAs)
	return c, c.Validate()
}

func (c Config) Validate() error {
	if c.URL == "" {
		return fmt.Errorf("%w: %s is required", ErrConfig, EnvURL)
	}
	u, err := url.Parse(c.URL)
	if err != nil || u.Host == "" {
		return fmt.Errorf("%w: %s %q is not an absolute URL", ErrConfig, EnvURL, c.URL)
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !isLoopback(u.Hostname()) {
			return fmt.Errorf("%w: %s must use https", ErrConfig, EnvURL)
		}
	default:
		return fmt.Errorf("%w: %s scheme %q not supported", ErrConfig, EnvURL, u.Scheme)
	}
	if c.Token == "" {
		return fmt.Errorf("%w: %s or %s is required", ErrConfig, EnvToken, EnvTokenFile)
	}
	switch c.Cloud {
	case "", "auto", cloud.AWS, cloud.GCP, cloud.Azure, cloud.None:
	default:
		return fmt.Errorf("%w: %s %q", ErrConfig, EnvCloud, c.Cloud)
	}
	if c.WorkDir == "" || !filepath.IsAbs(c.WorkDir) {
		return fmt.Errorf("%w: %s must be an absolute path", ErrConfig, EnvWorkDir)
	}
	if c.CacheDir != "" && !filepath.IsAbs(c.CacheDir) {
		return fmt.Errorf("%w: %s must be an absolute path", ErrConfig, EnvCacheDir)
	}
	if strings.ContainsAny(c.RunAs, " \t\n:/") {
		return fmt.Errorf("%w: %s %q is not a user name", ErrConfig, EnvRunAs, c.RunAs)
	}
	return nil
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

package agent

import (
	"errors"
	"testing"
)

func envMap(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestParseConfigFromEnv(t *testing.T) {
	c, err := ParseConfig(nil, envMap(map[string]string{
		EnvURL: "https://cp.example.com/", EnvToken: " tok\n", EnvCloud: "GCP", EnvWorkDir: "/work", EnvShutdown: "false",
	}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.URL != "https://cp.example.com" || c.Token != "tok" || c.Cloud != "gcp" || c.WorkDir != "/work" || c.Shutdown {
		t.Fatalf("config = %+v", c)
	}
}

func TestParseConfigFlagsOverrideEnv(t *testing.T) {
	c, err := ParseConfig([]string{"-url", "https://other.example.com", "-cloud", "none", "-work-dir", "/w2"},
		envMap(map[string]string{EnvURL: "https://cp.example.com", EnvToken: "tok"}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.URL != "https://other.example.com" || c.Cloud != "none" || c.WorkDir != "/w2" || !c.Shutdown {
		t.Fatalf("config = %+v", c)
	}
}

func TestParseConfigTokenFile(t *testing.T) {
	read := func(p string) ([]byte, error) {
		if p != "/run/token" {
			return nil, errors.New("nope")
		}
		return []byte("filetok\n"), nil
	}
	c, err := ParseConfig([]string{"-work-dir", "/w"}, envMap(map[string]string{EnvURL: "https://cp.example.com", EnvTokenFile: "/run/token"}), read)
	if err != nil || c.Token != "filetok" {
		t.Fatalf("c=%+v err=%v", c, err)
	}
}

func TestParseConfigRejects(t *testing.T) {
	cases := map[string]map[string]string{
		"missing url":      {EnvToken: "t"},
		"missing token":    {EnvURL: "https://cp.example.com"},
		"plain http":       {EnvURL: "http://cp.example.com", EnvToken: "t"},
		"bad cloud":        {EnvURL: "https://cp.example.com", EnvToken: "t", EnvCloud: "oracle"},
		"relative workdir": {EnvURL: "https://cp.example.com", EnvToken: "t", EnvWorkDir: "work"},
		"bad shutdown":     {EnvURL: "https://cp.example.com", EnvToken: "t", EnvShutdown: "maybe"},
	}
	for name, env := range cases {
		t.Run(name, func(t *testing.T) {
			if env[EnvWorkDir] == "" {
				env[EnvWorkDir] = "/w"
			}
			if _, err := ParseConfig(nil, envMap(env), nil); !errors.Is(err, ErrConfig) {
				t.Fatalf("err = %v", err)
			}
		})
	}
	if _, err := ParseConfig(nil, envMap(map[string]string{EnvURL: "http://127.0.0.1:8080", EnvToken: "t", EnvWorkDir: "/w"}), nil); err != nil {
		t.Fatalf("loopback http rejected: %v", err)
	}
}

func TestParseConfigRunAsAndCache(t *testing.T) {
	base := map[string]string{EnvURL: "https://cp.test", EnvToken: "t", EnvWorkDir: "/w"}
	c, err := ParseConfig(nil, envMap(base), nil)
	if err != nil || c.RunAs != "" || c.CacheDir != DefaultCacheDir() {
		t.Fatalf("defaults: c=%+v err=%v", c, err)
	}
	c, err = ParseConfig([]string{"-run-as", "ci", "-runner-cache", "/cache"}, envMap(base), nil)
	if err != nil || c.RunAs != "ci" || c.CacheDir != "/cache" {
		t.Fatalf("flags: c=%+v err=%v", c, err)
	}
	base[EnvRunAs] = " root "
	base[EnvCacheDir] = "/c2"
	c, err = ParseConfig(nil, envMap(base), nil)
	if err != nil || c.RunAs != "root" || c.CacheDir != "/c2" {
		t.Fatalf("env: c=%+v err=%v", c, err)
	}
	for _, args := range [][]string{{"-runner-cache", "cache"}, {"-run-as", "a b"}, {"-run-as", "../x"}} {
		if _, err := ParseConfig(args, envMap(base), nil); !errors.Is(err, ErrConfig) {
			t.Fatalf("%v: err = %v", args, err)
		}
	}
}

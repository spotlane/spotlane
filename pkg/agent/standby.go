package agent

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/spotlane/spotlane/pkg/agent/cloud"
	"github.com/spotlane/spotlane/pkg/agent/retry"
	"github.com/spotlane/spotlane/pkg/agentapi"
)

const standbyOutage = 15 * time.Minute

var ErrStandbyReleased = errors.New("agent: standby released")

type Persister interface {
	Persist(ctx context.Context, c Config) error
	Forget(ctx context.Context) error
}

func (c *Client) Standby(ctx context.Context, p retry.Policy, r agentapi.StandbyReport) (agentapi.StandbyOrder, error) {
	var o agentapi.StandbyOrder
	if err := r.Validate(); err != nil {
		return o, err
	}
	err := p.Do(ctx, func(ctx context.Context) error {
		o = agentapi.StandbyOrder{}
		return c.do(ctx, http.MethodPost, agentapi.PathStandby, r, &o)
	})
	if err != nil {
		return o, err
	}
	return o, o.Validate()
}

func (a *Agent) standby(ctx context.Context) error {
	err := a.awaitJob(ctx)
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return fmt.Errorf("%w while on standby", ErrTerminated)
	}
	if a.Config.Shutdown {
		a.Logger.Warn("standby ended without a job, shutting down", "err", err)
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		if serr := a.Shutdowner.Shutdown(sctx); serr != nil {
			a.Logger.Error("shutdown failed", "err", serr)
		}
	}
	return err
}

func (a *Agent) awaitJob(ctx context.Context) error {
	report := agentapi.StandbyReport{Protocol: agentapi.StandbyProtocol, AgentVersion: a.Version, ImageVersion: a.imageVersion()}
	a.Logger.Info("standby waiting for a job")
	for {
		o, err := a.client.Standby(ctx, a.policy(0, standbyOutage), report)
		if err != nil {
			return fmt.Errorf("agent: standby: %w", err)
		}
		switch o.Action {
		case agentapi.StandbyRun:
			if err := a.Persister.Forget(ctx); err != nil {
				a.Logger.Warn("standby start-up unit not removed", "err", err)
			}
			a.client.Token = o.Token
			a.Logger.Info("standby assigned a job")
			return nil
		case agentapi.StandbyExit:
			return fmt.Errorf("%w: %s", ErrStandbyReleased, o.Reason)
		case agentapi.StandbyPrepare:
			if report.Prepared {
				break
			}
			err := a.persist(ctx)
			report.Prepared = err == nil
			report.SetError(err)
			if err != nil {
				a.Logger.Warn("standby cannot be prepared for a stop", "err", err)
			}
			continue
		}
		if err := a.Clock.Sleep(ctx, o.Poll()); err != nil {
			return err
		}
	}
}

func (a *Agent) persist(ctx context.Context) error {
	if a.provider.Name() == cloud.GCP || a.Config.Cloud == cloud.GCP {
		return nil
	}
	return a.Persister.Persist(ctx, a.Config)
}

func (a *Agent) imageVersion() string {
	info, err := ReadImageInfo(a.ImageInfoPath)
	if err != nil {
		return ""
	}
	return info.Version
}

type SystemdPersister struct {
	StateDir string
	UnitDir  string
	Binary   string
	Run      func(ctx context.Context, name string, args ...string) error
}

const standbyUnit = "spotlane-standby.service"

func (s SystemdPersister) defaults() (SystemdPersister, error) {
	if s.StateDir == "" {
		s.StateDir = "/var/lib/spotlane/standby"
	}
	if s.UnitDir == "" {
		s.UnitDir = "/etc/systemd/system"
	}
	if s.Run == nil {
		s.Run = func(ctx context.Context, name string, args ...string) error {
			if out, err := exec.CommandContext(ctx, name, args...).CombinedOutput(); err != nil {
				return fmt.Errorf("agent: %s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
			}
			return nil
		}
	}
	if s.Binary == "" {
		p, err := os.Executable()
		if err != nil {
			return s, fmt.Errorf("agent: standby unit: %w", err)
		}
		s.Binary = p
	}
	return s, nil
}

func (s SystemdPersister) Persist(ctx context.Context, c Config) error {
	if runtime.GOOS != "linux" && s.Run == nil {
		return fmt.Errorf("agent: stopped standbys are not supported on %s", runtime.GOOS)
	}
	s, err := s.defaults()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.StateDir, 0o700); err != nil {
		return fmt.Errorf("agent: standby state: %w", err)
	}
	tokenFile := filepath.Join(s.StateDir, "token")
	if err := writeAtomic(tokenFile, []byte(c.Token), 0o600); err != nil {
		return err
	}
	env := [][2]string{
		{EnvURL, c.URL}, {EnvTokenFile, tokenFile}, {EnvCloud, c.Cloud}, {EnvWorkDir, c.WorkDir},
		{EnvShutdown, strconv.FormatBool(c.Shutdown)}, {EnvRunAs, c.RunAs}, {EnvCacheDir, c.CacheDir},
	}
	var b strings.Builder
	b.WriteString("[Unit]\nDescription=Spotlane standby agent\nWants=network-online.target\nAfter=network-online.target\n\n[Service]\nType=exec\n")
	for _, kv := range env {
		if kv[1] == "" {
			continue
		}
		q, err := unitQuote(kv[0] + "=" + kv[1])
		if err != nil {
			return err
		}
		b.WriteString("Environment=" + q + "\n")
	}
	bin, err := unitQuote(s.Binary)
	if err != nil {
		return err
	}
	b.WriteString("ExecStart=" + strings.ReplaceAll(bin, "$", "$$") + " agent\nRestart=no\nKillMode=mixed\nTimeoutStopSec=120\nTasksMax=infinity\nStandardOutput=journal+console\nStandardError=journal+console\n\n[Install]\nWantedBy=multi-user.target\n")
	if err := writeAtomic(filepath.Join(s.UnitDir, standbyUnit), []byte(b.String()), 0o644); err != nil {
		return err
	}
	if err := s.Run(ctx, "systemctl", "enable", standbyUnit); err != nil {
		return err
	}
	return s.Run(ctx, "sync")
}

func (s SystemdPersister) Forget(ctx context.Context) error {
	s, err := s.defaults()
	if err != nil {
		return err
	}
	unit := filepath.Join(s.UnitDir, standbyUnit)
	if _, err := os.Stat(unit); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	derr := s.Run(ctx, "systemctl", "disable", standbyUnit)
	if err := os.Remove(unit); err != nil {
		derr = errors.Join(derr, fmt.Errorf("agent: standby unit: %w", err))
	}
	if err := os.RemoveAll(s.StateDir); err != nil {
		derr = errors.Join(derr, fmt.Errorf("agent: standby state: %w", err))
	}
	return derr
}

func unitQuote(v string) (string, error) {
	if strings.ContainsAny(v, "\r\n\x00") {
		return "", fmt.Errorf("agent: standby unit: %q has a line break", v)
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`).Replace(v) + `"`, nil
}

func writeAtomic(path string, b []byte, mode os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".spotlane-*")
	if err != nil {
		return fmt.Errorf("agent: write %s: %w", path, err)
	}
	tmp := f.Name()
	_, werr := f.Write(b)
	err = errors.Join(werr, f.Chmod(mode), f.Sync(), f.Close())
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("agent: write %s: %w", path, err)
	}
	return nil
}

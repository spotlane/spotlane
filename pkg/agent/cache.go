package agent

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spotlane/spotlane/pkg/agent/ghcache"
	"github.com/spotlane/spotlane/pkg/agent/nodeshim"
	"github.com/spotlane/spotlane/pkg/agentapi"
	"github.com/spotlane/spotlane/pkg/ci"
)

const cacheStopTimeout = 20 * time.Second

type CacheOptions struct {
	Addr          func() (netip.Addr, error)
	Binary        func() (string, error)
	Check         func(binary, node string) error
	AllowUpstream func(origin string) bool
}

func (a *Agent) startCache(ctx context.Context, b *agentapi.Bootstrap, command string) {
	if b.Cache == nil {
		return
	}
	if err := a.tryCache(ctx, b, command); err != nil {
		a.Logger.Warn("object storage cache disabled; GitHub's cache service is used", "err", err)
		if b.Info == nil {
			b.Info = &agentapi.JobInfo{}
		}
		b.Info.Warnings = append(b.Info.Warnings, "extras=s3-cache is off for this job, GitHub's cache service is used: "+err.Error())
	}
}

func (a *Agent) tryCache(ctx context.Context, b *agentapi.Bootstrap, command string) error {
	if b.CI != ci.GitHub {
		return fmt.Errorf("%s jobs do not use the GitHub cache protocol", b.CI)
	}
	root := githubRunnerRoot(command)
	if root == "" {
		return errors.New("the runner directory was not found")
	}
	opt := a.Cache
	if opt.Addr == nil {
		opt.Addr = ghcache.PrimaryAddr
	}
	if opt.Binary == nil {
		opt.Binary = os.Executable
	}
	binary, err := opt.Binary()
	if err != nil {
		return err
	}
	addr, err := opt.Addr()
	if err != nil {
		return err
	}
	client := *a.client
	if b.Cache.URL != "" {
		client.BaseURL = strings.TrimRight(b.Cache.URL, "/")
	}
	if b.Cache.Token != "" {
		client.Token = b.Cache.Token
	}
	policy := a.policy(cacheCallAttempts, cacheBudget)
	srv, err := ghcache.Start(ctx, ghcache.Options{
		Backend:       cacheClient{client: &client, policy: policy},
		Addr:          addr,
		SpoolParent:   filepath.Dir(filepath.Clean(a.Config.WorkDir)),
		Log:           a.Logger,
		AllowUpstream: opt.AllowUpstream,
	})
	if err != nil {
		return err
	}
	n, err := nodeshim.Installer{Binary: binary, Check: opt.Check}.Install(root, nodeshim.Redirect{URL: srv.URL(), Secret: srv.Secret()})
	if n == 0 {
		srv.Close(ctx)
		return err
	}
	if err != nil {
		a.Logger.Warn("cache redirect is missing for some node versions", "err", err)
	}
	a.cacheServer = srv
	a.Logger.Info("object storage cache ready", "listen", srv.URL(), "nodes", n)
	return nil
}

func (a *Agent) stopCache(ctx context.Context) {
	if a.cacheServer == nil {
		return
	}
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cacheStopTimeout)
	defer cancel()
	a.cacheServer.Close(sctx)
	a.cacheServer = nil
}

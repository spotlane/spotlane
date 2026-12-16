package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/spotlane/spotlane/pkg/agent/clock"
	"github.com/spotlane/spotlane/pkg/agent/cloud"
	"github.com/spotlane/spotlane/pkg/agent/ghcache"
	"github.com/spotlane/spotlane/pkg/agent/retry"
	"github.com/spotlane/spotlane/pkg/agentapi"
)

var (
	ErrTimeout    = errors.New("agent: job exceeded its timeout")
	ErrTerminated = errors.New("agent: terminated")
)

type Agent struct {
	Config     Config
	Version    string
	HTTP       *http.Client
	Clock      clock.Clock
	Logger     *slog.Logger
	Detect     func(ctx context.Context) (cloud.Provider, error)
	Executor   Executor
	Sampler    Sampler
	Shutdowner Shutdowner
	Persister  Persister
	Downloader *Downloader
	Stdout     io.Writer
	Stderr     io.Writer
	Environ    func() []string
	Users      UserDB
	Geteuid    func() int
	Host       func(ctx context.Context, diskPath string) HostFacts

	ImageInfoPath string
	Command       CommandRunner
	Tmpfs         Tmpfs

	HeartbeatInterval time.Duration
	SampleInterval    time.Duration
	FlushInterval     time.Duration
	IdentityTTL       time.Duration
	FinalTimeout      time.Duration
	Retry             retry.Policy

	client   *Client
	provider cloud.Provider
	seq      atomic.Int64
	intr     sync.Once

	wasInterrupted atomic.Bool
	sticky         *stickyDisk
	stickyRoot     string
	stickyGOOS     string

	Cache       CacheOptions
	cacheServer *ghcache.Server
}

func (a *Agent) defaults() {
	if a.HTTP == nil {
		a.HTTP = &http.Client{Timeout: 60 * time.Second}
	}
	if a.Clock == nil {
		a.Clock = clock.Real{}
	}
	if a.Logger == nil {
		a.Logger = slog.New(slog.NewTextHandler(os.Stderr, nil))
	}
	if a.Executor == nil {
		a.Executor = OSExecutor{}
	}
	if a.Sampler == nil {
		a.Sampler = HostSampler{DiskPath: a.Config.WorkDir}
	}
	if a.Shutdowner == nil {
		a.Shutdowner = NoopShutdowner{}
	}
	if a.Persister == nil {
		a.Persister = SystemdPersister{}
	}
	if a.Stdout == nil {
		a.Stdout = os.Stdout
	}
	if a.Stderr == nil {
		a.Stderr = os.Stderr
	}
	if a.Environ == nil {
		a.Environ = os.Environ
	}
	if a.Users == nil {
		a.Users = OSUsers{}
	}
	if a.Geteuid == nil {
		a.Geteuid = os.Geteuid
	}
	if a.Host == nil {
		a.Host = HostFactsFor
	}
	if a.ImageInfoPath == "" {
		a.ImageInfoPath = DefaultImageInfoPath()
	}
	if a.HeartbeatInterval <= 0 {
		a.HeartbeatInterval = 30 * time.Second
	}
	if a.SampleInterval <= 0 {
		a.SampleInterval = 5 * time.Second
	}
	if a.FlushInterval <= 0 {
		a.FlushInterval = 60 * time.Second
	}
	if a.IdentityTTL <= 0 {
		a.IdentityTTL = 5 * time.Minute
	}
	if a.FinalTimeout <= 0 {
		a.FinalTimeout = 90 * time.Second
	}
	if a.Retry.Initial <= 0 {
		a.Retry = retry.Default(a.Clock)
	}
	if a.Retry.Clock == nil {
		a.Retry.Clock = a.Clock
	}
	if a.Downloader == nil {
		a.Downloader = &Downloader{}
	}
	if a.Downloader.HTTP == nil {
		a.Downloader.HTTP = NewDownloadClient(a.Downloader.HeaderTimeout)
	}
	if a.Downloader.CacheDir == "" {
		a.Downloader.CacheDir = a.Config.CacheDir
	}
	if a.Downloader.Logger == nil {
		a.Downloader.Logger = a.Logger
	}
	if a.Downloader.Retry.Initial <= 0 {
		a.Downloader.Retry = a.Retry
	}
	if a.Detect == nil {
		a.Detect = a.detectCloud
	}
}

func (a *Agent) detectCloud(ctx context.Context) (cloud.Provider, error) {
	opts := cloud.Options{Clock: a.Clock, Logger: a.Logger}
	switch a.Config.Cloud {
	case "", "auto":
		return cloud.Detect(ctx, opts)
	default:
		return cloud.New(a.Config.Cloud, opts)
	}
}

func (a *Agent) policy(maxAttempts int, maxElapsed time.Duration) retry.Policy {
	p := a.Retry
	p.MaxAttempts = maxAttempts
	if maxElapsed > 0 {
		p.MaxElapsed = maxElapsed
	}
	return p
}

func (a *Agent) Run(ctx context.Context) (int, error) {
	a.defaults()
	log := a.Logger

	provider, err := a.Detect(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return 1, ctx.Err()
		}
		log.Warn("cloud detection failed, continuing without instance identity", "err", err)
		provider, _ = cloud.New(cloud.None, cloud.Options{})
	}
	a.provider = provider
	ids := &identitySource{provider: provider, audience: a.Config.URL, ttl: identityTTL(provider.Name(), a.IdentityTTL), clock: a.Clock, log: log}
	a.client = &Client{
		BaseURL:   a.Config.URL,
		Token:     a.Config.Token,
		HTTP:      a.HTTP,
		Identity:  ids.get,
		UserAgent: "spotlane-agent/" + a.Version,
	}

	if agentapi.IsPoolToken(a.Config.Token) {
		if err := a.standby(ctx); err != nil {
			return 1, err
		}
	}

	boot, err := a.client.Bootstrap(ctx, a.Retry)
	if err != nil {
		return 1, fmt.Errorf("agent: bootstrap: %w", err)
	}
	if err := boot.Validate(a.Clock.Now()); err != nil {
		a.finish(ctx, agentapi.ExitNotStarted, agentapi.ReasonBootstrap+": "+err.Error())
		return 1, err
	}
	log.Info("bootstrap received", "ci", boot.CI, "jobKey", boot.JobKey, "timeout", boot.Timeout())

	runCtx, cancelRun := context.WithCancelCause(ctx)
	defer cancelRun(nil)
	deadline := a.Clock.AfterFunc(boot.Timeout(), func() { cancelRun(ErrTimeout) })
	defer deadline.Stop()

	bgCtx, stopBG := context.WithCancel(context.WithoutCancel(ctx))
	var bg sync.WaitGroup
	bg.Go(func() {
		provider.WatchInterruption(bgCtx, func(n cloud.Notice) { a.interrupted(bgCtx, n) })
	})
	bg.Go(func() { a.heartbeatLoop(bgCtx) })
	telemetryDone := make(chan struct{})
	tctx, stopTelemetry := context.WithCancel(bgCtx)
	go func() {
		defer close(telemetryDone)
		a.telemetryLoop(tctx)
	}()
	stopAll := func() {
		stopTelemetry()
		<-telemetryDone
		stopBG()
		bg.Wait()
	}

	defer a.stopCache(ctx)
	spec, err := a.prepare(runCtx, boot)
	if err != nil {
		reason := agentapi.ReasonSetup + ": " + err.Error()
		if r := a.cancelReason(runCtx, ctx); r != "" {
			reason = r
		}
		stopAll()
		a.finish(ctx, agentapi.ExitNotStarted, reason)
		a.afterFinish(ctx, runCtx)
		return 1, err
	}

	_ = a.post(runCtx, agentapi.EventStarted, nil, "", a.policy(0, 2*time.Minute))
	log.Info("runner starting", "path", spec.Path, "args", spec.Args, "dir", spec.Dir)

	code, execErr := a.Executor.Run(runCtx, spec)
	reason := a.cancelReason(runCtx, ctx)
	if execErr != nil {
		code = agentapi.ExitNotStarted
		if reason == "" {
			reason = agentapi.ReasonExec + ": " + execErr.Error()
		}
	}
	log.Info("runner exited", "exitCode", code, "reason", reason)
	a.stopCache(ctx)
	clean := a.releaseSticky(ctx, reason)
	stopAll()
	a.finishJob(ctx, code, reason, clean)
	a.afterFinish(ctx, runCtx)
	switch {
	case execErr != nil:
		return 1, execErr
	case errors.Is(context.Cause(runCtx), ErrTimeout):
		return code, ErrTimeout
	case ctx.Err() != nil:
		return code, ErrTerminated
	}
	return code, nil
}

func (a *Agent) cancelReason(runCtx, parent context.Context) string {
	if errors.Is(context.Cause(runCtx), ErrTimeout) {
		return agentapi.ReasonTimeout
	}
	if parent.Err() != nil {
		return agentapi.ReasonTerminated
	}
	return ""
}

func (a *Agent) afterFinish(ctx, runCtx context.Context) {
	if !errors.Is(context.Cause(runCtx), ErrTimeout) || !a.Config.Shutdown {
		return
	}
	a.Logger.Warn("hard timeout reached, shutting down")
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if err := a.Shutdowner.Shutdown(sctx); err != nil {
		a.Logger.Error("shutdown failed", "err", err)
	}
}

func (a *Agent) prepare(ctx context.Context, b *agentapi.Bootstrap) (ExecSpec, error) {
	ru, err := ResolveRunAs(a.Config.RunAs, a.Geteuid(), a.Users)
	if err != nil {
		return ExecSpec{}, err
	}
	if ru != nil && !credentialsSupported {
		return ExecSpec{}, fmt.Errorf("%w: switching to %q is not supported on %s", ErrRunAs, ru.Name, runtime.GOOS)
	}
	a.mountTmpfs(ctx, b)
	if err := os.MkdirAll(a.Config.WorkDir, 0o755); err != nil {
		return ExecSpec{}, fmt.Errorf("agent: work dir: %w", err)
	}
	if b.RunnerURL != "" {
		if err := a.Downloader.Fetch(ctx, b.RunnerURL, b.RunnerSHA256, a.Config.WorkDir); err != nil {
			return ExecSpec{}, err
		}
	}
	stickyEnv := a.mountSticky(ctx, b, ru)
	path := b.Command[0]
	if !filepath.IsAbs(path) && strings.ContainsAny(path, `/\`) {
		path = filepath.Join(a.Config.WorkDir, filepath.FromSlash(path))
	}
	a.startCache(ctx, b, path)
	a.setupInfo(ctx, b, path)
	env := a.Environ()
	if ru != nil {
		if err := chownTree(a.Config.WorkDir, int(ru.UID), int(ru.GID)); err != nil {
			return ExecSpec{}, fmt.Errorf("agent: work dir owner: %w", err)
		}
		env = userEnv(env, ru)
		a.Logger.Info("runner user", "user", ru.Name, "uid", ru.UID, "gid", ru.GID, "groups", ru.Groups)
	}
	return ExecSpec{
		Path:   path,
		Args:   b.Command[1:],
		Dir:    a.Config.WorkDir,
		Env:    buildEnv(append(slices.Clip(env), stickyEnv...), b.Env),
		Stdout: a.Stdout,
		Stderr: a.Stderr,
		User:   ru,
	}, nil
}

func buildEnv(base []string, extra map[string]string) []string {
	hidden := []string{EnvToken, EnvTokenFile}
	out := make([]string, 0, len(base)+len(extra))
	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		if slices.Contains(hidden, k) {
			continue
		}
		if _, ok := extra[k]; ok {
			continue
		}
		out = append(out, kv)
	}
	keys := make([]string, 0, len(extra))
	for k := range extra {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		if slices.Contains(hidden, k) {
			continue
		}
		out = append(out, k+"="+extra[k])
	}
	return out
}

func (a *Agent) post(ctx context.Context, kind agentapi.EventKind, exitCode *int, reason string, p retry.Policy) error {
	return a.postEvent(ctx, agentapi.Event{Kind: kind, ExitCode: exitCode, Reason: reason}, p)
}

func (a *Agent) postEvent(ctx context.Context, ev agentapi.Event, p retry.Policy) error {
	ev.At, ev.Seq = a.Clock.Now().UTC(), a.seq.Add(1)
	err := a.client.PostEvent(ctx, p, ev)
	if err != nil {
		a.Logger.Warn("event post failed", "kind", ev.Kind, "seq", ev.Seq, "err", err)
	}
	return err
}

func (a *Agent) finish(ctx context.Context, code int, reason string) {
	a.finishJob(ctx, code, reason, false)
}

func (a *Agent) finishJob(ctx context.Context, code int, reason string, stickyClean bool) {
	fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), a.FinalTimeout)
	defer cancel()
	ev := agentapi.Event{Kind: agentapi.EventFinished, ExitCode: &code, Reason: reason, StickyClean: stickyClean && !a.wasInterrupted.Load()}
	_ = a.postEvent(fctx, ev, a.policy(0, a.FinalTimeout))
}

func (a *Agent) interrupted(ctx context.Context, n cloud.Notice) {
	a.wasInterrupted.Store(true)
	a.intr.Do(func() {
		a.Logger.Warn("interruption notice", "cloud", n.Cloud, "kind", n.Kind, "detail", n.Detail)
		ictx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 60*time.Second)
		defer cancel()
		_ = a.post(ictx, agentapi.EventInterrupted, nil, n.Kind+": "+n.Detail, a.policy(0, 60*time.Second))
	})
}

func (a *Agent) heartbeatLoop(ctx context.Context) {
	t := a.Clock.NewTicker(a.HeartbeatInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C():
			_ = a.post(ctx, agentapi.EventHeartbeat, nil, "", a.policy(3, a.HeartbeatInterval))
		}
	}
}

func (a *Agent) telemetryLoop(ctx context.Context) {
	buf := &telemetryBuffer{max: 10 * agentapi.MaxTelemetryBatch}
	sample := a.Clock.NewTicker(a.SampleInterval)
	defer sample.Stop()
	flush := a.Clock.NewTicker(a.FlushInterval)
	defer flush.Stop()
	take := func() {
		sctx, cancel := context.WithTimeout(ctx, a.SampleInterval)
		defer cancel()
		s, err := a.Sampler.Sample(sctx)
		if err != nil {
			a.Logger.Debug("telemetry sample failed", "err", err)
			return
		}
		s.At = a.Clock.Now().UTC()
		buf.add(s)
	}
	for {
		select {
		case <-ctx.Done():
			fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			a.flushTelemetry(fctx, buf, 2)
			cancel()
			return
		case <-sample.C():
			take()
		case <-flush.C():
			a.flushTelemetry(ctx, buf, 3)
		}
	}
}

func (a *Agent) flushTelemetry(ctx context.Context, buf *telemetryBuffer, attempts int) {
	pending := buf.take()
	batches := Batches(pending, agentapi.MaxTelemetryBatch)
	for i, batch := range batches {
		if err := a.client.PostTelemetry(ctx, a.policy(attempts, 0), agentapi.Telemetry{Samples: batch}); err != nil {
			a.Logger.Warn("telemetry post failed", "samples", len(batch), "err", err)
			if !errors.Is(err, retry.ErrExhausted) && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
				continue
			}
			var rest []agentapi.Sample
			for _, b := range batches[i:] {
				rest = append(rest, b...)
			}
			buf.putBack(rest)
			return
		}
	}
}

type identitySource struct {
	provider cloud.Provider
	audience string
	ttl      time.Duration
	clock    clock.Clock
	log      *slog.Logger

	mu  sync.Mutex
	val string
	at  time.Time
}

func (s *identitySource) get(ctx context.Context) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.val != "" && s.clock.Now().Sub(s.at) < s.ttl {
		return s.val
	}
	ictx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	id, err := s.provider.Identity(ictx, s.audience)
	if err != nil {
		s.log.Warn("instance identity unavailable", "cloud", s.provider.Name(), "err", err)
		return s.val
	}
	if id.Cloud == "" {
		return ""
	}
	enc, err := agentapi.EncodeIdentity(id)
	if err != nil {
		s.log.Warn("instance identity invalid", "cloud", s.provider.Name(), "err", err)
		return s.val
	}
	s.val, s.at = enc, s.clock.Now()
	return s.val
}

func identityTTL(cloudName string, ttl time.Duration) time.Duration {
	if cloudName == cloud.Azure {
		return 0
	}
	return ttl
}

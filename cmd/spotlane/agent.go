package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/spotlane/spotlane/pkg/agent"
)

func runAgent(args []string) int {
	cfg, err := agent.ParseConfig(args, os.Getenv, os.ReadFile)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	a := &agent.Agent{
		Config:  cfg,
		Version: version,
		Logger:  slog.New(slog.NewTextHandler(os.Stderr, nil)),
	}
	if cfg.Shutdown {
		a.Shutdowner = agent.OSShutdowner{}
	}
	code, err := a.Run(ctx)
	if err != nil && !errors.Is(err, agent.ErrTimeout) && !errors.Is(err, agent.ErrTerminated) {
		fmt.Fprintln(os.Stderr, "error:", err)
	}
	if code < 0 || code > 255 {
		return 1
	}
	if code == 0 && err != nil {
		return 1
	}
	return code
}

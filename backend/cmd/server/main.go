// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package main

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/app"
	"github.com/agentrq/agentrq/backend/internal/service/config"
	"github.com/agentrq/agentrq/backend/internal/service/egress"
	svclog "github.com/agentrq/agentrq/backend/internal/service/log"
)

// The web app and the config defaults are built into the binary, so the
// server runs from this one file. all: keeps Vite's _-prefixed chunks.
//
//go:embed all:public _config
var bundled embed.FS

// webApp is the built web app inside the binary.
func webApp() fs.FS {
	web, _ := fs.Sub(bundled, "public")
	return web
}

// load is app.Load, with the lines it logs, an audit line among them, carrying
// the server's fields. app.New sets the logger again, once the license is read.
func load(cfgSvc config.Service) (app.Config, error) {
	svclog.Setup(cfgSvc, false)
	return app.Load(cfgSvc)
}

// commands are what the server's program does in place of serving: see
// app.Rekey and app.Maintenance.
var commands = map[string]func(context.Context, config.Service, []string, io.Writer) error{
	"rekey":       app.Rekey,
	"maintenance": app.Maintenance,
}

// command runs "agentrq <name>" and answers the process's exit code.
func command(name string, args []string, stdout, stderr io.Writer) int {
	cfgSvc, err := config.NewFS(bundled)
	if err == nil {
		svclog.Setup(cfgSvc, false)
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
		defer stop()
		err = commands[name](ctx, cfgSvc, args, stdout)
	}
	if err != nil {
		fmt.Fprintln(stderr, name+":", err)
		return 1
	}
	return 0
}

func main() {
	// Any other argument is ignored, as it always was: the server starts.
	if len(os.Args) > 1 && commands[os.Args[1]] != nil {
		os.Exit(command(os.Args[1], os.Args[2:], os.Stdout, os.Stderr))
	}

	// Before anything reaches out: net/http reads the proxy settings once.
	proxies, err := egress.Start()
	if err != nil {
		zlog.Fatal().Err(err).Msg("proxy")
	}

	cfgSvc, err := config.NewFS(bundled)
	if err != nil {
		zlog.Fatal().Err(err).Msg("config")
	}

	// The database the yaml names holds the rest of the config.
	cfg, err := load(cfgSvc)
	if err != nil {
		zlog.Fatal().Err(err).Msg("config")
	}
	cfg.Web = webApp()

	a, err := app.New(cfg)
	if err != nil {
		zlog.Fatal().Err(err).Msg("init")
	}
	proxies.Log() // now that the logger carries the server's fields

	// Run the server in the background so we can react to termination signals and shut
	// down gracefully (drain in-flight requests, flush telemetry) instead of exiting hard.
	serverErr := make(chan error, 1)
	go func() { serverErr <- a.Run() }()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)

	select {
	case err := <-serverErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			zlog.Fatal().Err(err).Msg("run")
		}
	case sig := <-stop:
		zlog.Info().Str("signal", sig.String()).Msg("shutdown signal received; shutting down gracefully")
		ctx, cancel := context.WithTimeout(context.Background(), cfg.App.DrainDelay+15*time.Second)
		defer cancel()
		if err := a.Shutdown(ctx); err != nil && !errors.Is(err, http.ErrServerClosed) {
			zlog.Error().Err(err).Msg("graceful shutdown error")
		}
	}
}

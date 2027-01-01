// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"fmt"
	"net/http"
	"time"

	"github.com/getsentry/sentry-go"
	fibersentry "github.com/gofiber/contrib/v3/sentry"
	"github.com/gofiber/fiber/v3"
	fiberrecover "github.com/gofiber/fiber/v3/middleware/recover"

	handlerapi "github.com/agentrq/agentrq/backend/internal/handler/api"
	"github.com/agentrq/agentrq/backend/internal/service/config"
	svclog "github.com/agentrq/agentrq/backend/internal/service/log"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
)

// SentryConfig turns error reporting to Sentry on. Off by default.
type SentryConfig struct {
	Enabled bool   `yaml:"enabled"`
	DSN     string `yaml:"dsn"`
}

// sentryFlushTimeout bounds how long shutdown waits for queued events.
const sentryFlushTimeout = 2 * time.Second

// sentryFiltered is what Sentry puts for a value it hid.
const sentryFiltered = "[Filtered]"

// sentryTransport replaces the HTTP transport in tests; nil sends to the DSN.
var sentryTransport sentry.Transport

// errSentryDSNRequired refuses Sentry turned on with nowhere to send.
const errSentryDSNRequired err = "sentry.dsn: required when sentry is enabled"

// What checkSentry refuses, between the block's name and its detail.
const (
	errDSNRequiredWhen err = "dsn: required when"
	errDSNInvalid      err = "dsn"
)

// checkSentry refuses an enabled config, of the block named, without a DSN
// Sentry can parse.
func checkSentry(block string, c SentryConfig) error {
	if !c.Enabled {
		return nil
	}
	if c.DSN == "" {
		return fmt.Errorf("%s.%w %s is enabled", block, errDSNRequiredWhen, block)
	}
	if _, err := sentry.NewDsn(c.DSN); err != nil {
		return fmt.Errorf("%s.%w: %w", block, errDSNInvalid, err)
	}
	return nil
}

// frontendSentry is where the web app reports its errors; the zero value,
// nowhere.
func frontendSentry(c SentryConfig, cfgSvc config.Service) handlerapi.Sentry {
	if !c.Enabled {
		return handlerapi.Sentry{}
	}
	return handlerapi.Sentry{DSN: c.DSN, Environment: cfgSvc.Env()}
}

// startSentry starts the client, its release the app's version and its
// environment the config's. Panics and failed queries (dbconn.Logger) are
// reported; a log line, even at Error, is not, as most are an expected
// failure already answered.
func startSentry(c SentryConfig, cfgSvc config.Service) error {
	if !c.Enabled {
		return nil
	}
	if c.DSN == "" {
		return errSentryDSNRequired
	}
	if err := sentry.Init(sentry.ClientOptions{
		Dsn:              c.DSN,
		Release:          cfgSvc.Version(),
		Environment:      cfgSvc.Env(),
		AttachStacktrace: true,
		Transport:        sentryTransport,
		BeforeSend:       redactSentryRequest,
	}); err != nil {
		return fmt.Errorf("sentry.%w: %w", errDSNInvalid, err)
	}
	return nil
}

// redactSentryRequest leaves of a reported request only what a log may hold.
// Sentry's own filter hides the names it knows; this one shows the names a log
// lists.
func redactSentryRequest(e *sentry.Event, _ *sentry.EventHint) *sentry.Event {
	// A panic's value or an error's text may name an address.
	e.Message = svclog.Scrub(e.Message)
	for i := range e.Exception {
		e.Exception[i].Value = svclog.Scrub(e.Exception[i].Value)
	}
	r := e.Request
	if r == nil {
		return e
	}
	for name, value := range r.Headers {
		// What Sentry already hid stays hidden.
		if value != sentryFiltered {
			r.Headers[name] = svclog.Header(name, value)
		}
	}
	r.QueryString, r.Cookies, r.Data = "", "", ""
	r.URL = svclog.URL(r.URL)
	return e
}

// sentryFiber reports a Fiber handler's panic, then answers it 500 through
// Fiber's recover, so the panic never reaches the stdlib reporter as well.
func sentryFiber() []any {
	return []any{
		// Its own stack trace handler prints the panic's value as it is.
		fiberrecover.New(fiberrecover.Config{
			EnableStackTrace:  true,
			StackTraceHandler: func(_ fiber.Ctx, v any) { recovery.Write("a request", v) },
			// Its own answers the panic's value to whoever asked.
			PanicHandler: func(fiber.Ctx, any) error { return fiber.ErrInternalServerError },
		}),
		fibersentry.New(fibersentry.Config{Repanic: true}),
	}
}

// reportPanics reports a panic from the stdlib routes (event streams,
// WebSockets) and panics again, so net/http handles it as before. It leaves
// the ResponseWriter unwrapped: a hijack or flush must reach the real one.
func reportPanics(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if v != http.ErrAbortHandler {
					hub := sentry.CurrentHub().Clone()
					hub.Scope().SetRequest(r)
					hub.RecoverWithContext(r.Context(), v)
				}
				panic(v)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

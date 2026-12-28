// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package dbconn

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/getsentry/sentry-go"
	"github.com/glebarez/sqlite"
	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	old := zlog.Logger
	zlog.Logger = zerolog.New(&buf)
	t.Cleanup(func() { zlog.Logger = old })
	return &buf
}

func query() (string, int64) { return "SELECT 1", 3 }

func TestLoggerSkipsRecordNotFound(t *testing.T) {
	buf := captureLog(t)
	Logger.Trace(context.Background(), time.Now(), query, gorm.ErrRecordNotFound)
	if buf.Len() != 0 {
		t.Errorf("record not found was logged: %q", buf.String())
	}
}

func TestLoggerTraceLevels(t *testing.T) {
	ctx := context.Background()
	failed := errors.New("database unavailable")
	slow := time.Now().Add(-time.Second)
	cases := []struct {
		name  string
		level logger.LogLevel
		begin time.Time
		err   error
		want  string
	}{
		{"error", logger.Warn, time.Now(), failed, `"level":"error","error":"database unavailable"`},
		{"slow", logger.Warn, slow, nil, `"level":"warn"`},
		{"every query at info", logger.Info, time.Now(), nil, `"level":"info"`},
		{"fast query at warn", logger.Warn, time.Now(), nil, ""},
		{"silent", logger.Silent, slow, failed, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			buf := captureLog(t)
			Logger.LogMode(c.level).Trace(ctx, c.begin, query, c.err)
			got := buf.String()
			if c.want == "" {
				if got != "" {
					t.Errorf("logged %q, want nothing", got)
				}
				return
			}
			for _, part := range []string{c.want, `"sql":"SELECT 1"`, `"rows":3`, `"caller":`} {
				if !strings.Contains(got, part) {
					t.Errorf("log %q lacks %s", got, part)
				}
			}
		})
	}
}

func TestLoggerMessages(t *testing.T) {
	ctx := context.Background()
	for _, level := range []logger.LogLevel{logger.Silent, logger.Error, logger.Warn, logger.Info} {
		buf := captureLog(t)
		l := Logger.LogMode(level)
		l.Info(ctx, "info %d", 1)
		l.Warn(ctx, "warn %d", 2)
		l.Error(ctx, "error %d", 3)
		got := strings.Count(buf.String(), "\n")
		if want := int(level) - 1; got != want {
			t.Errorf("level %d logged %d lines, want %d: %q", level, got, want, buf.String())
		}
	}
	buf := captureLog(t)
	Logger.Warn(ctx, "migrating %s", "tasks")
	if !strings.Contains(buf.String(), `"message":"[gorm] migrating tasks"`) {
		t.Errorf("log %q", buf.String())
	}
}

func withSentry(t *testing.T) *sentry.MockTransport {
	t.Helper()
	transport := &sentry.MockTransport{}
	old := sentry.CurrentHub().Client()
	t.Cleanup(func() { sentry.CurrentHub().BindClient(old) })
	client, err := sentry.NewClient(sentry.ClientOptions{Dsn: "https://key@example.com/1", Transport: transport})
	if err != nil {
		t.Fatal(err)
	}
	sentry.CurrentHub().BindClient(client)
	return transport
}

// A failed query reaches Sentry with its caller and without its SQL; not
// found, a cancelled query (by its error or its context), a duplicate key
// and a slow one do not.
func TestLoggerReportsFailedQueries(t *testing.T) {
	captureLog(t)
	transport := withSentry(t)
	ctx := context.Background()
	slow := time.Now().Add(-time.Second)
	Logger.Trace(ctx, time.Now(), query, gorm.ErrRecordNotFound)
	Logger.Trace(ctx, time.Now(), query, fmt.Errorf("closed: %w", context.Canceled))
	Logger.Trace(ctx, time.Now(), query, fmt.Errorf("insert: %w", gorm.ErrDuplicatedKey))
	Logger.Trace(ctx, slow, query, nil)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	Logger.Trace(cancelled, time.Now(), query, errors.New("write failed: write tcp: i/o timeout"))
	Logger.Trace(ctx, time.Now(), query, errors.New("value too long for type character varying(128)"))

	events := transport.Events()
	if len(events) != 1 {
		t.Fatalf("%d events reported, want 1", len(events))
	}
	e := events[0]
	if len(e.Exception) == 0 || !strings.Contains(e.Exception[len(e.Exception)-1].Value, "value too long") {
		t.Errorf("exception = %+v", e.Exception)
	}
	if e.Tags["component"] != "gorm" || e.Tags["caller"] == "" {
		t.Errorf("tags = %v", e.Tags)
	}
	if strings.Contains(fmt.Sprintf("%+v", e), "SELECT 1") {
		t.Error("the SQL was sent")
	}
}

// Without a Sentry client a failed query is only logged.
func TestLoggerWithoutSentry(t *testing.T) {
	old := sentry.CurrentHub().Client()
	t.Cleanup(func() { sentry.CurrentHub().BindClient(old) })
	sentry.CurrentHub().BindClient(nil)
	buf := captureLog(t)
	Logger.Trace(context.Background(), time.Now(), query, errors.New("boom"))
	if !strings.Contains(buf.String(), "query failed") {
		t.Errorf("not logged: %q", buf.String())
	}
}

// A logged query keeps its placeholders: no value it carried is written out.
func TestLoggerLeavesValuesOut(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{Logger: Logger.LogMode(logger.Info)})
	if err != nil {
		t.Fatal(err)
	}
	buf := captureLog(t)
	var n int
	db.Raw("SELECT ? + 1", 987654320).Scan(&n)
	db.Exec("INSERT INTO missing (secret) VALUES (?)", "python3 - <<'PY'")
	got := buf.String()
	if n != 987654321 {
		t.Fatalf("the query answered %d, want 987654321: its values must still reach the database", n)
	}
	if strings.Contains(got, "987654320") || strings.Contains(got, "python3") {
		t.Errorf("a value was logged: %s", got)
	}
	if !strings.Contains(got, `"sql":"SELECT ? + 1"`) || !strings.Contains(got, "query failed") {
		t.Errorf("log lacks the statements: %s", got)
	}
}

// A query of an attempt that is repeated is no error when it fails so, and is
// one when it fails otherwise, or outside such an attempt.
func TestLoggerRetried(t *testing.T) {
	again := errors.New("again")
	ctx := Retried(context.Background(), func(err error) bool { return errors.Is(err, again) })
	buf := captureLog(t)
	for _, c := range []struct {
		name  string
		ctx   context.Context
		err   error
		level string
	}{
		{"repeated", ctx, again, "debug"},
		{"another failure", ctx, errors.New("broken"), "error"},
		{"not repeated", context.Background(), again, "error"},
	} {
		buf.Reset()
		Logger.Trace(c.ctx, time.Now(), query, c.err)
		if got := buf.String(); !strings.Contains(got, `"level":"`+c.level+`"`) {
			t.Errorf("%s: %s", c.name, got)
		}
	}
	buf.Reset()
	Logger.LogMode(logger.Silent).Trace(ctx, time.Now(), query, again)
	if buf.Len() != 0 {
		t.Errorf("silent, it logged %s", buf.String())
	}
}

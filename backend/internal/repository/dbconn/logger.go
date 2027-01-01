// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package dbconn

import (
	"context"
	"errors"
	"time"

	"github.com/getsentry/sentry-go"
	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"gorm.io/gorm/utils"

	"github.com/agentrq/agentrq/backend/internal/repository/budget"
)

const (
	_logPrefix = "[gorm] "

	slowQuery = 200 * time.Millisecond
)

// Logger writes GORM's log through zlog, at GORM's default level. A lookup
// that finds no row is not logged: it is an expected outcome, which the
// repository returns as ErrNotFound. A failed query is also reported to
// Sentry, when it is on, unless its caller cancelled it or planned its end
// (budget.With).
var Logger logger.Interface = gormLogger{level: logger.Warn}

type gormLogger struct {
	level logger.LogLevel
}

type retriedKey struct{}

// Retried is the context of an attempt that another one follows if it fails
// with an error of which again says so: a query that fails so is no fault, and
// is logged at debug level only.
func Retried(ctx context.Context, again func(error) bool) context.Context {
	return context.WithValue(ctx, retriedKey{}, again)
}

func retried(ctx context.Context, err error) bool {
	again, ok := ctx.Value(retriedKey{}).(func(error) bool)
	return ok && again(err)
}

func (l gormLogger) LogMode(level logger.LogLevel) logger.Interface {
	return gormLogger{level: level}
}

// Scan logs through GORM's recorder, which asks this package-wide filter, not
// the Logger's: without it a Raw(...).Scan query is logged with its values.
func init() {
	logger.RecorderParamsFilter = gormLogger{}.ParamsFilter
}

// ParamsFilter keeps a query's values out of what is logged: its SQL keeps
// the placeholders. The values are anybody's data, such as a tool call's
// input; the statement and its caller are enough to find a fault.
func (l gormLogger) ParamsFilter(_ context.Context, sql string, _ ...any) (string, []any) {
	return sql, nil
}

func (l gormLogger) Info(_ context.Context, msg string, args ...any) {
	if l.level >= logger.Info {
		zlog.Info().Msgf(_logPrefix+msg, args...)
	}
}

func (l gormLogger) Warn(_ context.Context, msg string, args ...any) {
	if l.level >= logger.Warn {
		zlog.Warn().Msgf(_logPrefix+msg, args...)
	}
}

func (l gormLogger) Error(_ context.Context, msg string, args ...any) {
	if l.level >= logger.Error {
		zlog.Error().Msgf(_logPrefix+msg, args...)
	}
}

func (l gormLogger) Trace(ctx context.Context, begin time.Time, fc func() (string, int64), err error) {
	elapsed := time.Since(begin)
	var ev *zerolog.Event
	var msg string
	failed := false
	switch {
	case err != nil && l.level >= logger.Error && retried(ctx, err):
		ev, msg = zlog.Debug().Err(err), "query failed, tried again"
	case err != nil && budget.Stopped(ctx, err):
		if l.level < logger.Warn {
			return
		}
		ev, msg = zlog.Warn().Err(err), "query stopped, its planned time was up"
	// A refused statement was never sent: the lapse is logged once, by the
	// node lease.
	case err != nil && l.level >= logger.Error && !errors.Is(err, gorm.ErrRecordNotFound) && !errors.Is(err, ErrRefused):
		ev, msg, failed = zlog.Error().Err(err), "query failed", true
	case elapsed > slowQuery && l.level >= logger.Warn:
		ev, msg = zlog.Warn(), "slow query"
	case l.level >= logger.Info:
		ev, msg = zlog.Info(), "query"
	default:
		return
	}
	sql, rows := fc()
	// FileWithLineNum must be called here: it skips a fixed number of frames
	// to reach the repository method that ran the query.
	caller := utils.FileWithLineNum()
	ev.Str("caller", caller).Str("sql", sql).Int64("rows", rows).Dur("elapsed", elapsed).Msg(_logPrefix + msg)
	if failed {
		reportQueryError(ctx, err, caller)
	}
}

// reportQueryError sends a failed query to Sentry, tagged with the repository
// line that ran it. The SQL stays out: its values may be anybody's data. Not
// a fault: a query its caller cancelled, such as a closed request's, and a
// duplicate key, which the repository answers as a conflict. A cancelled
// query is known by its context too: pgx interrupts one mid-write with a
// past socket deadline and returns that i/o timeout, not context.Canceled.
// A hub of its own, since the global one's scope stack is shared by every
// goroutine. Sentry off, the hub's client is a no-op one, which sends nothing.
func reportQueryError(ctx context.Context, err error, caller string) {
	if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, gorm.ErrDuplicatedKey) {
		return
	}
	hub := sentry.CurrentHub().Clone()
	hub.WithScope(func(scope *sentry.Scope) {
		scope.SetTag("component", "gorm")
		scope.SetTag("caller", caller)
		hub.CaptureException(err)
	})
}

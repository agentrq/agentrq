// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
	"github.com/agentrq/agentrq/backend/internal/service/config"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

type (
	Params struct {
		Config config.Service
	}

	repository struct {
		db *gorm.DB
	}

	postgresConfig struct {
		Enabled bool   `yaml:"enabled"`
		DSN     string `yaml:"dsn"`
		// The pool's two sizes are read as text, so that a value that is no
		// number is refused in words of our own: see poolSize.
		MaxIdleConns    string        `yaml:"maxIdleConns"`
		MaxOpenConns    string        `yaml:"maxOpenConns"`
		MaxConnLifetime time.Duration `yaml:"maxConnLifetime"`
	}
)

const (
	_cfgKey = "postgres"

	_logPrefix = "[postgres] "

	// Connecting is retried with exponential backoff, from connectRetryBase
	// to at most connectRetryMax between attempts, connectAttempts times in
	// all: about a minute and a half for a database that is still starting.
	connectAttempts  = 8
	connectRetryBase = time.Second
	connectRetryMax  = 30 * time.Second
)

// ErrDisabled is returned when postgres.enabled is false: the only case in
// which the app may run on SQLite instead.
const ErrDisabled err = "postgres repository is not enabled"

var (
	openDB = func(dsn string) (*gorm.DB, error) {
		return gorm.Open(postgres.New(postgres.Config{DSN: dsn, OptionOpenDB: []stdlib.OptionOpenDB{stdlib.OptionBeforeConnect(boundConnect)}}), dbconn.GormConfig())
	}
	sleep = time.Sleep

	// connectTimeout is how long one connection may take, unless the DSN sets
	// its own connect_timeout. A pool dials with no deadline and one at a
	// time, so one dial never answered would block every later one.
	connectTimeout = 10 * time.Second
)

// boundConnect limits how long a connection waits for a server that does not
// answer: while connecting, and for as long as it is in the pool.
func boundConnect(_ context.Context, c *pgx.ConnConfig) error {
	if c.ConnectTimeout == 0 {
		c.ConnectTimeout = connectTimeout
	}
	c.DialFunc = dialer(userTimeout(c.RuntimeParams["tcp_user_timeout"])).DialContext
	return nil
}

func New(p Params) (dbconn.DBConn, error) {
	var cfg postgresConfig

	err := p.Config.Populate(_cfgKey, &cfg)
	if err != nil {
		return nil, err
	}

	if !cfg.Enabled {
		zlog.Info().Msg(_logPrefix + "postgres repository is not enabled, skipping")
		return nil, ErrDisabled
	}

	open, idle, err := poolSize(cfg)
	if err != nil {
		return nil, err
	}

	// A DSN the driver cannot read, such as an unknown sslmode or a missing
	// sslrootcert file, never improves with retrying: stop at once.
	if _, err := pgconn.ParseConfig(cfg.DSN); err != nil {
		return nil, fmt.Errorf(_logPrefix+"postgres.dsn: %w", err)
	}

	db, err := connect(cfg.DSN)
	if err != nil {
		return nil, err
	}

	zlog.Info().Int("maxOpenConns", open).Int("maxIdleConns", idle).Msg(_logPrefix + "connected")

	dbi, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf(_logPrefix+"failed to get database connection: %w", err)
	}

	dbi.SetMaxOpenConns(open)
	dbi.SetMaxIdleConns(idle)
	if cfg.MaxConnLifetime > 0 {
		dbi.SetConnMaxLifetime(cfg.MaxConnLifetime)
	}

	if err := dbconn.Guard(db); err != nil {
		return nil, fmt.Errorf(_logPrefix+"failed to guard the database: %w", err)
	}

	return &repository{db: db}, nil
}

// connect opens the database, retrying with exponential backoff, and gives
// up with the last error once every attempt has failed.
func connect(dsn string) (*gorm.DB, error) {
	wait := connectRetryBase
	for attempt := 1; ; attempt++ {
		db, err := openDB(dsn)
		if err == nil {
			return db, nil
		}
		if attempt == connectAttempts {
			return nil, fmt.Errorf(_logPrefix+"failed to connect after %d attempts: %w", attempt, err)
		}
		zlog.Warn().Err(err).Int("attempt", attempt).Dur("retryIn", wait).Msg(_logPrefix + "failed to connect, retrying")
		sleep(wait)
		wait = min(2*wait, connectRetryMax)
	}
}

func (r *repository) Conn(ctx context.Context) *gorm.DB {
	return r.db
}

func (r *repository) Close(ctx context.Context) {
	dbi, err := r.db.DB()
	if err != nil {
		return
	}
	dbconn.CloseAndWait(ctx, dbi)
}

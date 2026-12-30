// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/maintenance"
	maintenancerepo "github.com/agentrq/agentrq/backend/internal/repository/maintenance"
	"github.com/agentrq/agentrq/backend/internal/service/config"
)

// Maintenance is the server's maintenance command, for when the admin's pages
// cannot be reached. It works with servers running and with none, reads the
// database the server does, and migrates nothing.
func Maintenance(ctx context.Context, cfgSvc config.Service, args []string, out io.Writer) error {
	if len(args) == 0 {
		return maintenance.ErrCommand
	}
	flags := flag.NewFlagSet("maintenance "+args[0], flag.ContinueOnError)
	flags.SetOutput(out)
	var message, until string
	if args[0] == "on" {
		flags.StringVar(&message, "message", "", "what the maintenance page says")
		flags.StringVar(&until, "until", "", "when it is expected to end, such as 2026-01-02T15:04:05Z")
	}
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() > 0 {
		return maintenance.ErrCommand
	}
	var endsAt *time.Time
	if until != "" {
		at, err := time.Parse(time.RFC3339, until)
		if err != nil {
			return fmt.Errorf("--until: %w", err)
		}
		endsAt = &at
	}

	db, err := openDatabase(cfgSvc)
	if err != nil {
		return err
	}
	if db == nil {
		return errNoDatabase
	}
	defer db.Close(context.Background())
	p := maintenanceTimes
	p.Repository, p.Release = maintenancerepo.New(db), schemaRelease(cfgSvc.Version())
	return maintenance.Command(ctx, p, args[0], message, endsAt, out)
}

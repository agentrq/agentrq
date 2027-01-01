// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package maintenance

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"strings"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/writepass"
)

// statusEvery is how often "on" looks whether it is quiet.
const statusEvery = 200 * time.Millisecond

// Command does what an admin says on the command line, "status", "on" or
// "off", and says on out how it goes: "on" returns once the database is quiet.
// It works with servers running and with none. p needs no hooks.
func Command(ctx context.Context, p Params, what, message string, endsAt *time.Time, out io.Writer) error {
	p.ID, p.Name = rand.Text(), "this command"
	p.Closing, p.Ended, p.Idle, p.Flush = func() {}, func() {}, func() bool { return true }, func() {}
	ctx = writepass.WithAdmin(ctx)
	ctl := New(p)
	switch what {
	case "status":
		s, err := ctl.Status(ctx)
		if err != nil {
			return err
		}
		describe(out, s)
		return nil
	case "off":
		if err := ctl.End(ctx); err != nil {
			return err
		}
		fmt.Fprintln(out, "Maintenance mode is off. Servers that run go on within a few seconds.")
		return nil
	case "on":
		if err := ctl.Start(ctx, entity.MaintenanceRequest{Message: message, EndsAt: endsAt}); err != nil {
			return err
		}
	default:
		return ErrCommand
	}

	fmt.Fprintln(out, "Maintenance mode is on. Waiting until every server has stopped writing.")
	following, stop := context.WithCancel(ctx)
	done := ctl.Follow(following)
	defer func() { ctl.Stop(); stop(); <-done }()
	told := ""
	for {
		s, err := ctl.Status(ctx)
		switch {
		case ctx.Err() != nil:
			return fmt.Errorf("stopped before it was quiet; maintenance mode stays on: %w", ctx.Err())
		case err != nil:
			return err
		case !s.Active():
			return errEndedMeanwhile
		case s.Quiet:
			describe(out, s)
			return nil
		}
		if s.WaitingFor != "" && s.WaitingFor != told {
			told = s.WaitingFor
			fmt.Fprintf(out, "Waiting for a write to the table %s that is still open.\n", told)
		}
		if s.Problem != "" && s.Problem != told {
			told = s.Problem
			fmt.Fprintf(out, "The database cannot be closed yet, it is tried again: %s\n", told)
		}
		select {
		case <-ctx.Done():
		case <-time.After(statusEvery):
		}
	}
}

func describe(out io.Writer, s entity.MaintenanceStatus) {
	switch {
	case !s.Active():
		fmt.Fprintln(out, "Maintenance mode is off.")
		return
	case s.Quiet:
		fmt.Fprintf(out, "Maintenance mode is on and the database is quiet: only an admin's changes are written, and these tables of a cluster's own: %s.\n", strings.Join(s.Open, ", "))
	case len(s.Unguarded) > 0:
		fmt.Fprintf(out, "Maintenance mode is on, but the database is not quiet. Tables with no guard: %s.\n", strings.Join(s.Unguarded, ", "))
	default:
		fmt.Fprintln(out, "Maintenance mode is on, but the database is not quiet yet: servers still finish what they were doing.")
	}
	if s.EndsAt != nil {
		fmt.Fprintf(out, "Expected to end: %s\n", s.EndsAt.UTC().Format(time.RFC3339))
	}
	if s.Message != "" {
		fmt.Fprintf(out, "Text: %s\n", s.Message)
	}
}

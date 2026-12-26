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
	"text/tabwriter"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/rekey"
	"github.com/agentrq/agentrq/backend/internal/repository/sealed"
	"github.com/agentrq/agentrq/backend/internal/service/config"
	"github.com/agentrq/agentrq/backend/internal/service/security"
)

const (
	errUndeclared err = "an add-on of this server does not say where it keeps what it encrypts, so the key cannot be changed: upgrade the server"
	errRekeyArgs  err = "rekey takes --check and --skip-unreadable alone"
	errLeft       err = "some values were written under the other key while this ran: run the command again, and if they come back, an instance still writes with the old key"
)

// Rekey is the server's rekey command: it encrypts what the database keeps
// sealed with the current key, or with --check only counts it, and says to
// out what it found. It reads the database and both keys from cfgSvc as the
// server does at a start, and migrates nothing.
func Rekey(ctx context.Context, cfgSvc config.Service, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("rekey", flag.ContinueOnError)
	flags.SetOutput(out)
	check := flags.Bool("check", false, "only count what each key opens, and write nothing")
	skip := flags.Bool("skip-unreadable", false, "leave the values neither key opens as they are, and change the rest")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("%w: not %q", errRekeyArgs, flags.Arg(0))
	}

	columns, addOns, err := sealedColumns()
	if err != nil {
		return err
	}
	cfg, err := LoadConfig(cfgSvc)
	if err != nil {
		return err
	}
	db, err := openDatabase(cfgSvc)
	if err != nil {
		return err
	}
	if db == nil {
		return errNoDatabase
	}
	defer db.Close(context.Background())

	ctl := rekey.New(rekey.Params{
		Repository: sealed.New(db), Columns: columns, AddOns: addOns,
		Keys: security.Keys{Current: cfg.Auth.SecretsEncryptionKey, Other: cfg.Auth.SecretsEncryptionOtherKey},
	})
	if *check {
		res, err := ctl.Check(ctx)
		if err != nil {
			return err
		}
		printRekey(out, res, "Current key", "Other key")
		var other, unreadable int
		for _, t := range res.Tables {
			other, unreadable = other+t.Other, unreadable+t.Unreadable
		}
		switch {
		case unreadable > 0:
			fmt.Fprintf(out, "Neither key opens %d values.\n", unreadable)
		case other > 0:
			fmt.Fprintf(out, "%d values are under the other key: run rekey to encrypt them with the current one.\n", other)
		default:
			fmt.Fprintln(out, "Nothing is left under the other key.")
		}
		return nil
	}

	res, err := ctl.Change(ctx, *skip)
	return reportChange(out, res, err)
}

// reportChange writes what a change did, and answers what it failed with.
func reportChange(out io.Writer, res rekey.Result, err error) error {
	if len(res.Tables) > 0 {
		printRekey(out, res, "Already current", "Under other key")
	}
	// An uncounted change was made all the same, and is reported.
	if err != nil && !errors.Is(err, rekey.ErrUncounted) {
		return err
	}
	var changed, unreadable int
	for _, t := range res.Tables {
		changed, unreadable = changed+t.Other, unreadable+t.Unreadable
	}
	fmt.Fprintf(out, "Encrypted %d values again with AGENTRQ_SECRETS_ENCRYPTION_KEY.\n", changed)
	if res.Cleared > 0 {
		fmt.Fprintf(out, "Emptied old values no release reads, in %d rows.\n", res.Cleared)
	}
	if unreadable > 0 {
		fmt.Fprintf(out, "Left %d values neither key opens as they were.\n", unreadable)
	}
	if err != nil {
		return err
	}
	if res.Left > 0 {
		return fmt.Errorf("%d left: %w", res.Left, errLeft)
	}
	if unreadable > 0 {
		fmt.Fprintln(out, "Keep every earlier key: one of them may open what was left.")
	}
	// Run again after a change, or with the keys the wrong way round: only the
	// operator knows which.
	if changed == 0 {
		fmt.Fprintln(out, "Nothing was under the other key. If you ran this before, remove AGENTRQ_SECRETS_ENCRYPTION_OTHER_KEY and restart the server. If not, the two keys are the wrong way round: put the new one in AGENTRQ_SECRETS_ENCRYPTION_KEY and the old one in AGENTRQ_SECRETS_ENCRYPTION_OTHER_KEY, restart the server and run this again.")
		return nil
	}
	fmt.Fprintln(out, "Nothing is left under the other key: remove AGENTRQ_SECRETS_ENCRYPTION_OTHER_KEY and restart the server.")
	return nil
}

// sealedColumns are the server's sealed columns and its add-ons', and the
// add-ons' names.
func sealedColumns() ([]sealed.Column, []string, error) {
	columns := rekey.CoreColumns()
	var names []string
	for _, a := range addon.Registered() {
		if a.Sealed == nil {
			return nil, nil, fmt.Errorf("%s: %w", a.Name, errUndeclared)
		}
		tables, err := addon.SealedTables(a)
		if err != nil {
			return nil, nil, err
		}
		for _, t := range tables {
			columns = append(columns, sealed.Column{Table: t.Table, Keys: t.Keys, Name: t.Column, Format: sealed.NonceInFront})
		}
		names = append(names, a.Name)
	}
	return columns, names, nil
}

// printRekey writes how many values each table has under each key.
func printRekey(out io.Writer, res rekey.Result, current, other string) {
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintf(w, "Table\t%s\t%s\tNeither key\n", current, other)
	for _, t := range res.Tables {
		fmt.Fprintf(w, "%s\t%d\t%d\t%d\n", t.Table, t.Current, t.Other, t.Unreadable)
	}
	_ = w.Flush()
}

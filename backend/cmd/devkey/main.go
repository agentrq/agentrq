// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Command devkey prints the encryption key a development server is to start
// with, on a line of its own, or nothing: see app.DevKey. `make dev` runs it
// in backend/cmd/server, whose _config it reads. It is no part of the server.
//
//	go run ../devkey <file the key is kept in>
package main

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/agentrq/agentrq/backend/internal/app"
	"github.com/agentrq/agentrq/backend/internal/service/config"
)

type err string

func (e err) Error() string { return string(e) }

const errUsage err = "usage: devkey <file>"

func run(args []string, out io.Writer) error {
	if len(args) != 1 {
		return errUsage
	}
	cfgSvc, err := config.New()
	if err != nil {
		return err
	}
	key, err := app.DevKey(context.Background(), cfgSvc, args[0])
	if err == nil && key != "" {
		fmt.Fprintln(out, key)
	}
	return err
}

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "devkey:", err)
		os.Exit(1)
	}
}

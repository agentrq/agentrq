// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRekeyCommand(t *testing.T) {
	t.Setenv("ENV", "development")
	t.Setenv("AGENTRQ_SQLITE_ENABLED", "true")
	t.Setenv("AGENTRQ_SQLITE_DSN", filepath.Join(t.TempDir(), "agentrq.db"))
	t.Setenv("AGENTRQ_SECRETS_ENCRYPTION_KEY", "a-key-of-this-test-servers-own-x")
	var out, errOut bytes.Buffer
	if code := command("rekey", []string{"-h"}, &out, &errOut); code != 0 || !strings.Contains(out.String(), "-check") || errOut.Len() != 0 {
		t.Errorf("-h = %d, %q, %q", code, out.String(), errOut.String())
	}
	if code := command("rekey", nil, &out, &errOut); code != 1 || !strings.HasPrefix(errOut.String(), "rekey: ") {
		t.Errorf("without another key = %d, %q", code, errOut.String())
	}
}

// The argument runs the command instead of the server, and exits with what it
// answered.
func TestMainRunsRekey(t *testing.T) {
	if args := os.Getenv("AGENTRQ_TEST_MAIN_ARGS"); args != "" {
		os.Args = append([]string{"agentrq"}, strings.Fields(args)...)
		main()
		return
	}
	for args, want := range map[string]int{"rekey -h": 0, "rekey nope": 1} {
		cmd := exec.Command(os.Args[0], "-test.run=^TestMainRunsRekey$")
		cmd.Env = append(os.Environ(), "AGENTRQ_TEST_MAIN_ARGS="+args, "ENV=development")
		_ = cmd.Run()
		if got := cmd.ProcessState.ExitCode(); got != want {
			t.Errorf("%s exited %d, want %d", args, got, want)
		}
	}
}

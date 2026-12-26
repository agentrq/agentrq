// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"testing"
)

func TestRun(t *testing.T) {
	dir := t.TempDir()
	t.Chdir("../server") // where `make dev` runs it
	t.Setenv("ENV", "development")
	t.Setenv("AGENTRQ_SQLITE_ENABLED", "true")
	t.Setenv("AGENTRQ_SQLITE_DSN", filepath.Join(dir, "agentrq.db"))
	for _, name := range []string{"AGENTRQ_SECRETS_ENCRYPTION_KEY", "AGENTRQ_AUTH_WORKSPACE_TOKEN_KEY"} {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
	var out bytes.Buffer
	if err := run([]string{filepath.Join(dir, "key")}, &out); err != nil || !regexp.MustCompile(`^[0-9a-f]{32}\n$`).MatchString(out.String()) {
		t.Errorf("a new database: %d characters, %v", out.Len(), err)
	}
	out.Reset()
	t.Setenv("AGENTRQ_SECRETS_ENCRYPTION_KEY", "a-key-the-developer-set-themselves")
	if err := run([]string{filepath.Join(dir, "key")}, &out); err != nil || out.Len() != 0 {
		t.Errorf("a key already set: %q, %v", out.String(), err)
	}
	if err := run(nil, &out); err == nil {
		t.Error("no file named")
	}
	t.Chdir(dir) // no _config here
	if err := run([]string{filepath.Join(dir, "key")}, &out); err == nil {
		t.Error("run where there is no config")
	}
}

func TestMainExits(t *testing.T) {
	if os.Getenv("AGENTRQ_TEST_DEVKEY") == "1" {
		os.Args = []string{"devkey"}
		main()
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestMainExits$")
	cmd.Env = append(os.Environ(), "AGENTRQ_TEST_DEVKEY=1")
	if _ = cmd.Run(); cmd.ProcessState.ExitCode() != 1 {
		t.Errorf("exit %d", cmd.ProcessState.ExitCode())
	}
}

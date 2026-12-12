// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package supervisor

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// gatewayNpx is how acp-gateway is started when no program is given.
var gatewayNpx = []string{"npx", "-y", "@agentrq/acp-gateway@latest"}

// gatewayProgram is the acp-gateway this machine runs in place of npx, for a
// machine with no npm registry to fetch it from; blank means npx.
var gatewayProgram string

// SetGatewayProgram names the acp-gateway every launch and lookup runs, blank
// for npx. Called once by serve, before any link connects, with a path
// [CheckGatewayProgram] accepted.
func SetGatewayProgram(path string) { gatewayProgram = path }

// CheckGatewayProgram refuses a program the launch path could not run as
// given: it must be a full path, as a custom agent's is, to an executable.
func CheckGatewayProgram(path string) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("%w, such as /opt/acp-gateway/bin/acp-gateway: %q", ErrNotFullPath, path)
	}
	if len(path) > 1024 || unsafeCommandWord.MatchString(path) {
		return fmt.Errorf("%w: %q", ErrBadParameter, path)
	}
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	if fi.IsDir() || (runtime.GOOS != "windows" && fi.Mode()&0o111 == 0) {
		return fmt.Errorf("%w: %q is not an executable file", ErrBadParameter, path)
	}
	return nil
}

// gatewayArgv is how acp-gateway is started: the program given, or npx.
func gatewayArgv() []string {
	if gatewayProgram != "" {
		return []string{gatewayProgram}
	}
	return append([]string(nil), gatewayNpx...)
}

// gatewayCommand runs acp-gateway with args in env, npx found on env's PATH.
func gatewayCommand(ctx context.Context, env []string, args ...string) *exec.Cmd {
	argv := append(gatewayArgv(), args...)
	cmd := exec.CommandContext(ctx, commandIn(env, argv[0]), argv[1:]...)
	cmd.Env = env
	return cmd
}

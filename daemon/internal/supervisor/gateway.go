// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package supervisor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"sync"
	"time"
)

// gatewayNpx is how acp-gateway is started when no program is given.
var gatewayNpx = []string{"npx", "-y", "@agentrq/acp-gateway@latest"}

// Keep in step with @agentrq/acp-gateway's engines.node.
const gatewayNodeMajor = 22

// nodeRelease is the line naming the version, wherever a wrapper's own lines
// put it, and whatever suffix a nightly or a custom build adds.
var nodeRelease = regexp.MustCompile(`(?m)^(v([0-9]+)\.[0-9]+\.[0-9]+)(?:[-+][0-9A-Za-z.+-]+)?\r?$`)

// gatewayNodeWait is how long Node is given to say its version.
var gatewayNodeWait = 5 * time.Second

// GatewayNodeVersion runs on the gateway's PATH and in its folder, where a
// version manager may select a different Node. Tests with fake terminals replace it.
var GatewayNodeVersion = func(ctx context.Context, dir string, env []string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, gatewayNodeWait)
	defer cancel()
	cmd := exec.CommandContext(ctx, commandIn(env, "node"), "--version")
	cmd.Dir, cmd.Env = dir, env
	cmd.WaitDelay = time.Second
	ownGroup(cmd)
	out, err := cmd.Output()
	if ctx.Err() != nil {
		err = ctx.Err() // it was killed: how it exited says nothing about Node
	}
	return out, err
}

// checkGatewayNode refuses a Node that is missing, broken or too old. A check
// that settles nothing refuses nothing: a version manager may still be
// downloading the Node that npx would have waited for.
func checkGatewayNode(ctx context.Context, dir string, env []string) error {
	out, err := GatewayNodeVersion(ctx, dir, env)
	if ctx.Err() != nil {
		return ErrStoppedWhileStarting
	}
	// Only a version may travel back to the server, never a wrapper's output.
	match := nodeRelease.FindStringSubmatch(string(out))
	var exit *exec.ExitError
	if errors.Is(err, exec.ErrNotFound) || errors.As(err, &exit) {
		return fmt.Errorf("acp-gateway requires Node.js %d or newer. Check that node --version works on this machine and restart agentrqd", gatewayNodeMajor)
	}
	if match == nil {
		slog.Default().Warn("could not tell the Node.js version, starting acp-gateway anyway", "dir", dir, "error", err)
		return nil
	}
	if major, err := strconv.Atoi(match[2]); err != nil || major < gatewayNodeMajor {
		return fmt.Errorf("acp-gateway requires Node.js %d or newer. Found %s. Update Node.js and restart agentrqd", gatewayNodeMajor, match[1])
	}
	return nil
}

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

// An account can also name its own acp-gateway, from the machine page. It is
// kept on the machine, one file per profile like custom agents, so one
// account's program is never run for another enrolled on the same machine.

var (
	// gatewayDir holds a <profile>.json per profile that names a program;
	// blank, as in tests and before serve sets it, means none does.
	gatewayDir string
	// gatewayMu serialises writes across the profiles' links.
	gatewayMu sync.Mutex
)

// ErrNoGatewayFile is a setting asked of a daemon that was given no folder
// to keep it in, or for a profile it cannot name a file for.
var ErrNoGatewayFile = errors.New("supervisor: no acp-gateway settings file")

// SetGatewayDir names the folder the profiles' acp-gateway settings are kept
// in. Called once by serve, before any link connects.
func SetGatewayDir(dir string) { gatewayDir = dir }

// gatewayFile is profile's file, or blank when there is none to name.
func gatewayFile(profile string) string {
	if gatewayDir == "" || !safeParam.MatchString(profile) {
		return ""
	}
	return filepath.Join(gatewayDir, profile+".json")
}

type gatewayDoc struct {
	Program string `json:"program"`
}

// ProfileGateway is the acp-gateway profile named, blank when it named none.
// Read on every launch and lookup, so a change needs no restart.
func ProfileGateway(profile string) (string, error) {
	path := gatewayFile(profile)
	if path == "" {
		return "", nil
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	var doc gatewayDoc
	if err := json.Unmarshal(b, &doc); err != nil {
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	if doc.Program != "" {
		// A hand edit the launch path could not run is no setting at all.
		if err := CheckGatewayProgram(doc.Program); err != nil {
			return "", fmt.Errorf("%s: %w", path, err)
		}
	}
	return doc.Program, nil
}

// SetProfileGateway names the acp-gateway profile runs, which must already
// be on this machine; blank goes back to the machine's own.
func SetProfileGateway(profile, program string) error {
	if program != "" {
		if err := CheckGatewayProgram(program); err != nil {
			return err
		}
	}
	path := gatewayFile(profile)
	if path == "" {
		return ErrNoGatewayFile
	}
	gatewayMu.Lock()
	defer gatewayMu.Unlock()
	if program == "" {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove %s: %w", path, err)
		}
		return nil
	}
	b, _ := json.MarshalIndent(gatewayDoc{Program: program}, "", "  ")
	return writeFileAtomic(path, ".gateway-*", append(b, '\n'))
}

// GatewayDefault is the acp-gateway a profile with no setting runs: the
// machine's --acp-gateway, blank for npx.
func GatewayDefault() string { return gatewayProgram }

// gatewayArgv is how acp-gateway is started for profile: the program it
// named, else the machine's, else npx. A setting that cannot be read is no
// setting, and the page says why.
func gatewayArgv(profile string) []string {
	if p, _ := ProfileGateway(profile); p != "" {
		return []string{p}
	}
	if gatewayProgram != "" {
		return []string{gatewayProgram}
	}
	return append([]string(nil), gatewayNpx...)
}

// gatewayCommand runs profile's acp-gateway with args in env, npx found on
// env's PATH.
func gatewayCommand(ctx context.Context, profile string, env []string, args ...string) *exec.Cmd {
	argv := append(gatewayArgv(profile), args...)
	cmd := exec.CommandContext(ctx, commandIn(env, argv[0]), argv[1:]...)
	cmd.Env = env
	return cmd
}

// ForgetProfile removes what the machine page saved for profile: its custom
// agents, its acp-gateway and its agents' keys. Enrolment calls it when the profile id is
// taken by another account, whose launches must never run what the last one
// saved. Nothing to remove is no error.
func ForgetProfile(profile string) error {
	var errs []error
	for _, path := range []string{customAgentsFile(profile), gatewayFile(profile), agentKeysFile(profile)} {
		if path == "" {
			continue
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, fmt.Errorf("remove %s: %w", path, err))
		}
	}
	return errors.Join(errs...)
}

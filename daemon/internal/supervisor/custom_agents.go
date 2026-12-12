// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package supervisor

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/agentrq/agentrq/daemon/wire"
)

// Custom agents are ACP agents the registry does not list, which the machine
// page adds with the command that starts each one. They live on the machine,
// one file per profile, and only there: a launch names one by id, so the
// command is resolved here, as a registry agent's is by the gateway. Per
// profile, because a profile is an account: one account's agent must never be
// listed to, or started by, another enrolled on the same machine.

// CustomAgentRuntime is the runtime a custom agent is listed with, so the
// launch forms show it was added to this machine.
const CustomAgentRuntime = "custom"

// MaxCustomAgents bounds a profile's file, which every launch reads.
const MaxCustomAgents = 64

// ErrNoCustomAgentsFile is a change asked of a daemon that was given no
// folder to keep custom agents in, or for a profile it cannot name a file for.
var ErrNoCustomAgentsFile = errors.New("supervisor: no custom agents file")

var (
	// customAgentsDir holds a <profile>.json per profile; blank, as in tests
	// and before serve sets it, means there are none.
	customAgentsDir string
	// customAgentsMu serialises read-modify-write across the profiles' links.
	customAgentsMu sync.Mutex
)

// SetCustomAgentsDir names the folder custom agents are kept in. Called once
// by serve, before any link connects.
func SetCustomAgentsDir(dir string) { customAgentsDir = dir }

// customAgentsFile is profile's file, or blank when there is none to name.
func customAgentsFile(profile string) string {
	if customAgentsDir == "" || !safeParam.MatchString(profile) {
		return ""
	}
	return filepath.Join(customAgentsDir, profile+".json")
}

type customAgentsDoc struct {
	Agents []wire.CustomAgent `json:"agents"`
}

// ErrNotFullPath is a custom agent whose program is not named by its full
// path. Only a full path means one program: a name would be looked up on a
// PATH the machine page cannot see, and a relative path in each workspace.
var ErrNotFullPath = errors.New("supervisor: give the program's full path")

// unsafeCommandWord holds a control character, or a character cmd.exe gives
// a meaning: npx is npx.cmd on Windows, so the command reaches cmd.exe.
var unsafeCommandWord = regexp.MustCompile("[\\x00-\\x1f\\x7f\"%^&|<>!`]")

// CheckCustomAgent refuses an agent the launch path could not run as given.
func CheckCustomAgent(a wire.CustomAgent) error {
	if err := checkParam("id", a.ID); err != nil {
		return err
	}
	if a.Name != "" {
		if err := checkName("name", a.Name); err != nil {
			return err
		}
	}
	if len(a.Command) == 0 || a.Command[0] == "" {
		return fmt.Errorf("%w: command", ErrMissingParam)
	}
	if len(a.Command) > 64 {
		return fmt.Errorf("%w: command has %d words, at most 64", ErrBadParameter, len(a.Command))
	}
	// A full path, which also never reads as one of the gateway's flags.
	if !filepath.IsAbs(a.Command[0]) {
		return fmt.Errorf("%w, such as /usr/local/bin/my-agent: %q", ErrNotFullPath, a.Command[0])
	}
	for _, w := range a.Command {
		if w == "" || len(w) > 1024 || unsafeCommandWord.MatchString(w) {
			return fmt.Errorf("%w: command=%q", ErrBadParameter, w)
		}
	}
	return nil
}

// loadCustomAgents reads the custom agents in path. A missing file is no
// agents: it is every profile nobody has added one to. An entry that fails
// [CheckCustomAgent], such as a hand edit, is left out rather than taking
// every other agent with it, and the error names it; a file that is not JSON
// at all is an error with no agents.
func loadCustomAgents(path string) ([]wire.CustomAgent, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var doc customAgentsDoc
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var (
		agents  []wire.CustomAgent
		skipped []error
	)
	for _, a := range doc.Agents {
		if err := CheckCustomAgent(a); err != nil {
			skipped = append(skipped, err)
			continue
		}
		agents = append(agents, a)
	}
	if len(skipped) > 0 {
		return agents, fmt.Errorf("%s: left out %d agent(s) that cannot run: %w", path, len(skipped), errors.Join(skipped...))
	}
	return agents, nil
}

// saveCustomAgents writes agents to path atomically, so a crash midway
// leaves the previous list rather than a file no launch can read.
func saveCustomAgents(path string, agents []wire.CustomAgent) error {
	b, _ := json.MarshalIndent(customAgentsDoc{Agents: agents}, "", "  ")
	return writeFileAtomic(path, ".agents-*", append(b, '\n'))
}

// writeFileAtomic replaces path with b through a temporary file named by
// pattern in its folder, which it makes if it is missing.
func writeFileAtomic(path, pattern string, b []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return fmt.Errorf("create temp file for %s: %w", path, err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if err := writeAndClose(tmp, b); err != nil {
		return fmt.Errorf("write temp file for %s: %w", path, err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("replace %s: %w", path, err)
	}
	return nil
}

// writeAndClose writes b to f and closes it, reporting either failure.
var writeAndClose = func(f *os.File, b []byte) error {
	_, err := f.Write(b)
	return errors.Join(err, f.Close())
}

// CustomAgents lists profile's custom agents: those that can run, and an
// error saying why the rest, or the whole file, could not be read.
func CustomAgents(profile string) ([]wire.CustomAgent, error) {
	path := customAgentsFile(profile)
	if path == "" {
		return nil, nil
	}
	customAgentsMu.Lock()
	defer customAgentsMu.Unlock()
	return loadCustomAgents(path)
}

// ErrProgramNotFound is a custom agent whose program is not on this machine.
var ErrProgramNotFound = errors.New("supervisor: program not found on this machine")

// programExists reports whether an agent's program is on this machine.
var programExists = func(name string) bool { return findProgram(runtime.GOOS, name) }

// windowsProgramExts are the files Windows runs by their extension: an
// extensionless one, such as npm's shell shim beside its .cmd, it never does.
var windowsProgramExts = []string{".com", ".exe", ".bat", ".cmd"}

// findProgram reports whether the full path name is a program goos can run.
func findProgram(goos, name string) bool {
	// Only ever a stat, but of a path from the request: never one that
	// climbs out of where it names.
	if !filepath.IsAbs(name) || strings.Contains(name, "..") {
		return false
	}
	if goos == "windows" && !slices.Contains(windowsProgramExts, strings.ToLower(filepath.Ext(name))) {
		return false
	}
	fi, err := os.Stat(name)
	// Windows has no mode bit to ask.
	return err == nil && !fi.IsDir() && (goos == "windows" || fi.Mode()&0o111 != 0)
}

// SaveCustomAgent adds a to profile's agents, or replaces the one with its
// id, and answers the list as it now stands. The program must already be on
// this machine: a launch is the wrong time to learn it is not.
func SaveCustomAgent(profile string, a wire.CustomAgent) ([]wire.CustomAgent, error) {
	if err := CheckCustomAgent(a); err != nil {
		return nil, err
	}
	if customAgentsFile(profile) == "" {
		return nil, ErrNoCustomAgentsFile
	}
	if !programExists(a.Command[0]) {
		return nil, fmt.Errorf("%w: %q", ErrProgramNotFound, a.Command[0])
	}
	return changeCustomAgents(profile, func(agents []wire.CustomAgent) ([]wire.CustomAgent, error) {
		for i := range agents {
			if agents[i].ID == a.ID {
				agents[i] = a
				return agents, nil
			}
		}
		if len(agents) >= MaxCustomAgents {
			return nil, fmt.Errorf("%w: at most %d custom agents", ErrBadParameter, MaxCustomAgents)
		}
		return append(agents, a), nil
	})
}

// RemoveCustomAgent removes profile's custom agent with id, if there is one,
// and answers the list as it now stands.
func RemoveCustomAgent(profile, id string) ([]wire.CustomAgent, error) {
	return changeCustomAgents(profile, func(agents []wire.CustomAgent) ([]wire.CustomAgent, error) {
		return slices.DeleteFunc(agents, func(a wire.CustomAgent) bool { return a.ID == id }), nil
	})
}

// changeCustomAgents rewrites profile's file with change applied. Entries
// that cannot run are not written back: a change is how a person clears one
// the page has said it left out. A file that is not JSON is left alone.
func changeCustomAgents(profile string, change func([]wire.CustomAgent) ([]wire.CustomAgent, error)) ([]wire.CustomAgent, error) {
	path := customAgentsFile(profile)
	if path == "" {
		return nil, ErrNoCustomAgentsFile
	}
	customAgentsMu.Lock()
	defer customAgentsMu.Unlock()
	agents, err := loadCustomAgents(path)
	if err != nil && agents == nil {
		if b, rerr := os.ReadFile(path); rerr != nil || !json.Valid(b) {
			return nil, err
		}
	}
	if agents, err = change(agents); err != nil {
		return nil, err
	}
	if err := saveCustomAgents(path, agents); err != nil {
		return nil, err
	}
	return agents, nil
}

// findCustomAgent is profile's custom agent with id, if it has one that can
// run: anything else is a registry agent.
func findCustomAgent(profile, id string) (wire.CustomAgent, bool) {
	agents, _ := CustomAgents(profile)
	for _, a := range agents {
		if a.ID == id {
			return a, true
		}
	}
	return wire.CustomAgent{}, false
}

// withCustomAgents lists profile's custom agents after the gateway's own. A
// custom agent replaces a registry agent with the same id, since that is the
// one a launch with the id starts for this profile.
func withCustomAgents(profile string, listed []wire.AcpAgent) []wire.AcpAgent {
	custom, _ := CustomAgents(profile)
	if len(custom) == 0 {
		return listed
	}
	mine := make(map[string]bool, len(custom))
	for _, a := range custom {
		mine[a.ID] = true
	}
	out := make([]wire.AcpAgent, 0, len(listed)+len(custom))
	for _, a := range listed {
		if !mine[a.ID] {
			out = append(out, a)
		}
	}
	for _, a := range custom {
		out = append(out, wire.AcpAgent{ID: a.ID, Name: a.Name, Runtimes: []string{CustomAgentRuntime}})
	}
	return out
}

// gatewayAgentArgs is how the gateway is told which agent to run: a registry
// id, or a custom agent's own command after `--`, which must come last.
func gatewayAgentArgs(profile, agent string) (head, tail []string) {
	if a, ok := findCustomAgent(profile, agent); ok {
		return nil, append([]string{"--"}, a.Command...)
	}
	return []string{"--agent", agent}, nil
}

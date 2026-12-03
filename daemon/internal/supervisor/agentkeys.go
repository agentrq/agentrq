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
	"sort"
	"strings"
	"sync"
)

// AgentKeys keeps the API keys a person saved for an agent's env_var login,
// in one file per profile, readable only by this user. The server passes a key
// on and keeps nothing; the daemon sets an agent's variables only in that
// agent's acp-gateway sessions.
type AgentKeys struct {
	Dir string
	mu  sync.Mutex
}

// ErrBadKey is a variable name or value the store refuses.
var ErrBadKey = errors.New("supervisor: key is not acceptable")

// keyName is how agents name their keys: capitals, digits and underscores.
var keyName = regexp.MustCompile(`^[A-Z_][A-Z0-9_]{0,127}$`)

// maxKeyValue bounds one value; real API keys are well under it.
const maxKeyValue = 4096

// reservedKey is a variable no key may set, whatever an agent declares: each
// changes what runs, or how, rather than who the agent signs in as.
func reservedKey(name string) bool {
	switch name {
	case "PATH", "HOME", "SHELL", "USER", "LOGNAME", "TMPDIR", "PWD", "NODE_OPTIONS", "NODE_PATH", "GIT_TERMINAL_PROMPT":
		return true
	}
	for _, prefix := range []string{"LD_", "DYLD_", "NPM_CONFIG_"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

// checkKey refuses a name or value that cannot be an agent's key.
func checkKey(name, value string) error {
	if !keyName.MatchString(name) || reservedKey(name) {
		return fmt.Errorf("%w: %s cannot be set", ErrBadKey, name)
	}
	if len(value) > maxKeyValue || strings.ContainsFunc(value, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return fmt.Errorf("%w: the value for %s is not a key", ErrBadKey, name)
	}
	return nil
}

// keyFile is what one profile's file holds: each agent's variables.
type keyFile struct {
	Agents map[string]map[string]string `json:"agents"`
}

func (k *AgentKeys) path(profile string) (string, error) {
	if profile == "" || strings.ContainsAny(profile, `/\`) || strings.Contains(profile, "..") {
		return "", fmt.Errorf("supervisor: profile %q cannot be a filename", profile)
	}
	return filepath.Join(k.Dir, profile+".json"), nil
}

// read is the keys in the file at p; none when nothing was saved. Called with
// mu held.
func read(p string) (keyFile, error) {
	f := keyFile{}
	b, err := os.ReadFile(p)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return f, fmt.Errorf("supervisor: read keys: %w", err)
	}
	if err == nil {
		if err := json.Unmarshal(b, &f); err != nil {
			return f, fmt.Errorf("supervisor: read keys: %w", err)
		}
	}
	if f.Agents == nil {
		f.Agents = map[string]map[string]string{}
	}
	return f, nil
}

// vars is one agent's saved variables, none on any failure: a key that cannot
// be read is one the agent goes without, and asks for again.
func (k *AgentKeys) vars(profile, agent string) map[string]string {
	if k == nil {
		return nil
	}
	p, err := k.path(profile)
	if err != nil {
		return nil
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	f, err := read(p)
	if err != nil {
		return nil
	}
	return f.Agents[agent]
}

// Env is an agent's saved variables as NAME=value, sorted by name.
func (k *AgentKeys) Env(profile, agent string) []string {
	vars := k.vars(profile, agent)
	env := make([]string, 0, len(vars))
	for name, value := range vars {
		env = append(env, name+"="+value)
	}
	sort.Strings(env)
	return env
}

// IsSet reports whether one of an agent's variables has a saved value.
func (k *AgentKeys) IsSet(profile, agent, name string) bool {
	_, ok := k.vars(profile, agent)[name]
	return ok
}

// Set saves an agent's variables; an empty value removes one. All of them are
// checked before anything is written.
func (k *AgentKeys) Set(profile, agent string, values map[string]string) error {
	if err := checkParam("agent", agent); err != nil {
		return err
	}
	for name, value := range values {
		if err := checkKey(name, value); err != nil {
			return err
		}
	}
	p, err := k.path(profile)
	if err != nil {
		return err
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	f, err := read(p)
	if err != nil {
		return err
	}
	vars := f.Agents[agent]
	if vars == nil {
		vars = map[string]string{}
	}
	for name, value := range values {
		if value == "" {
			delete(vars, name)
		} else {
			vars[name] = value
		}
	}
	f.Agents[agent] = vars
	if len(vars) == 0 {
		delete(f.Agents, agent)
	}
	return k.write(p, f)
}

// write replaces the file at p through a temporary one beside it, so a crash
// leaves the old keys rather than half of the new. The folder is this user's
// alone, and mu is held, so the temporary name needs nothing random.
func (k *AgentKeys) write(p string, f keyFile) error {
	if err := os.MkdirAll(k.Dir, 0o700); err != nil {
		return fmt.Errorf("supervisor: save keys: %w", err)
	}
	b, _ := json.Marshal(f) // maps of strings always marshal
	tmp := p + ".tmp"
	_ = os.Remove(tmp) // a crash's leftover would keep its old mode
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return fmt.Errorf("supervisor: save keys: %w", err)
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("supervisor: save keys: %w", err)
	}
	return nil
}

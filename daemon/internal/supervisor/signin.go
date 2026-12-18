// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package supervisor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/agentrq/agentrq/daemon/wire"
)

// Signing an acp-gateway agent in from another device.
//
// The person is almost never at the machine, so a sign-in that opens a
// browser here and waits for its redirect to this machine's localhost cannot
// finish. Two ways can: the agent's own login run in a terminal session,
// which prints a link to open anywhere and takes back a code or an Enter (a
// "terminal" method, or a device code), and an API key kept here and set in
// the agent's environment when it starts, with the gateway told to sign in
// with that key's method.

// loginDeadline is how long a login may wait for its code: longer than a
// sign-in page's code or device code lives. A variable so a test need not
// wait it out.
var loginDeadline = 15 * time.Minute

// listAuthTimeout bounds the gateway's --list-auth-methods, which starts the
// agent for its handshake.
const listAuthTimeout = 45 * time.Second

// ErrBadKey is a key or a way the store refuses.
var ErrBadKey = errors.New("supervisor: not a key this agent reads")

// ErrNoKeysFile is a key saved on a daemon given no folder to keep it in.
var ErrNoKeysFile = errors.New("supervisor: no agent keys file")

// keyVars are the variables the agents' own API key methods read, which they
// declare as an ordinary method rather than an env_var one, so the gateway
// cannot say. Only these, and an env_var method's own variable, may be set:
// a server could otherwise set any variable an agent starts with.
var keyVars = map[string]string{
	"antigravity-acp/gemini-api-key": "GEMINI_API_KEY",
	"gemini/gemini-api-key":          "GEMINI_API_KEY",
	"codex-acp/api-key":              "CODEX_API_KEY",
}

// authMethod is one entry of `acp-gateway --list-auth-methods --json`.
type authMethod struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
	Vars []struct {
		Name     string `json:"name"`
		Optional bool   `json:"optional"`
	} `json:"vars"`
}

type jsonAuthMethods struct {
	AuthMethods []authMethod `json:"authMethods"`
}

// keyVar is the variable a key way of method sets for agent, blank when the
// method is not one.
func keyVar(agent string, m authMethod) string {
	if v, ok := keyVars[agent+"/"+m.ID]; ok {
		return v
	}
	if m.Type != "env_var" {
		return ""
	}
	var required []string
	for _, v := range m.Vars {
		if !v.Optional {
			required = append(required, v.Name)
		}
	}
	if len(required) != 1 {
		return ""
	}
	return required[0]
}

// isLink says a method finishes from another device: a terminal login, which
// prints its link and reads the code back, or a device code.
func isLink(m authMethod) bool {
	return m.Type == "terminal" || strings.HasSuffix(m.ID, "device-code")
}

// signInWays are the ways agent can be signed in from another device, at most
// one of each kind, the agent's own order kept.
func signInWays(agent string, methods []authMethod) []wire.SignInWay {
	var link, key *wire.SignInWay
	for _, m := range methods {
		if checkParam("method", m.ID) != nil {
			continue
		}
		if v := keyVar(agent, m); v != "" && key == nil && checkKeyVar(v) == nil {
			key = &wire.SignInWay{Method: m.ID, Kind: wire.SignInKey, Name: m.Name, KeyVar: v}
		} else if isLink(m) && link == nil {
			link = &wire.SignInWay{Method: m.ID, Kind: wire.SignInLink, Name: m.Name}
		}
	}
	var ways []wire.SignInWay
	for _, w := range []*wire.SignInWay{link, key} {
		if w != nil {
			ways = append(ways, *w)
		}
	}
	return ways
}

// listAuthMethods is the agent's methods as the gateway lists them; ok false
// when it could not say.
var listAuthMethods = func(ctx context.Context, profile, agent string) ([]authMethod, bool) {
	ctx, cancel := context.WithTimeout(ctx, listAuthTimeout)
	defer cancel()
	head, tail := gatewayAgentArgs(profile, agent)
	args := append(append([]string{"--list-auth-methods"}, head...), "--json")
	cmd := gatewayCommand(ctx, profile, gitEnv(), append(args, tail...)...)
	out, err := cmd.Output()
	if err != nil {
		return nil, false
	}
	var parsed jsonAuthMethods
	if err := json.Unmarshal(out, &parsed); err != nil {
		return nil, false
	}
	return parsed.AuthMethods, true
}

// ListAgentSignIn answers how agent can be signed in from another device, and
// whether a key is kept for it. Every failure is an unlisted answer.
func ListAgentSignIn(ctx context.Context, profile, agent string) wire.AgentSignIn {
	out := wire.AgentSignIn{Agent: agent}
	if checkParam("agent", agent) != nil {
		return out
	}
	methods, ok := listAuthMethods(ctx, profile, agent)
	if !ok {
		return out
	}
	return answer(profile, agent, methods)
}

// answer is the ways methods offer for agent, with whether a key is kept.
func answer(profile, agent string, methods []authMethod) wire.AgentSignIn {
	out := wire.AgentSignIn{Agent: agent, Listed: true, Ways: signInWays(agent, methods)}
	saved, _ := savedKey(profile, agent)
	for i := range out.Ways {
		w := &out.Ways[i]
		w.Saved = w.Kind == wire.SignInKey && saved.Method == w.Method && saved.Var == w.KeyVar
	}
	return out
}

// SaveAgentKey keeps key for agent's key way method, or removes the kept one
// when key is empty, and answers the ways as they now stand. The way must be
// one [ListAgentSignIn] offers. The agent is asked once: each asking starts
// it, and the server waits for one answer, not two.
func SaveAgentKey(ctx context.Context, profile string, req wire.SaveAgentKey) (wire.AgentSignIn, error) {
	none := wire.AgentSignIn{Agent: req.Agent}
	if err := checkParam("agent", req.Agent); err != nil {
		return none, err
	}
	if req.Key == "" {
		if err := setKey(profile, req.Agent, nil); err != nil {
			return none, err
		}
		// Removed whether or not the agent can be asked again: an answer
		// with no ways says so, where an unlisted one would read as failed.
		out := ListAgentSignIn(ctx, profile, req.Agent)
		out.Listed = true
		return out, nil
	}
	if err := checkKeyValue(req.Key); err != nil {
		return none, err
	}
	methods, ok := listAuthMethods(ctx, profile, req.Agent)
	if !ok {
		return none, fmt.Errorf("%w: could not ask %s how it signs in", ErrBadKey, req.Agent)
	}
	for _, w := range signInWays(req.Agent, methods) {
		if w.Kind == wire.SignInKey && w.Method == req.Method {
			if err := setKey(profile, req.Agent, &agentKey{Method: w.Method, Var: w.KeyVar, Key: req.Key}); err != nil {
				return none, err
			}
			return answer(profile, req.Agent, methods), nil
		}
	}
	return none, fmt.Errorf("%w: %s has no API key sign-in called %q", ErrBadKey, req.Agent, req.Method)
}

// agentKey is one agent's kept key: the method it signs in with, and the
// variable it is set in.
type agentKey struct {
	Method string `json:"method"`
	Var    string `json:"var"`
	Key    string `json:"key"`
}

type agentKeysDoc struct {
	Agents map[string]agentKey `json:"agents"`
}

var (
	// agentKeysDir holds a <profile>.json per profile, readable by this user
	// alone; blank, as in tests and before serve sets it, keeps none.
	agentKeysDir string
	agentKeysMu  sync.Mutex
)

// SetAgentKeysDir names the folder agents' keys are kept in. Called once by
// serve, before any link connects.
func SetAgentKeysDir(dir string) { agentKeysDir = dir }

func agentKeysFile(profile string) string {
	if agentKeysDir == "" || !safeParam.MatchString(profile) {
		return ""
	}
	return filepath.Join(agentKeysDir, profile+".json")
}

// keyVarName is how agents name their keys, and reserved what no key may set
// whatever an agent declares: each changes what runs, not who signs in.
var (
	keyVarName = regexp.MustCompile(`^[A-Z_][A-Z0-9_]{0,127}$`)
	reserved   = regexp.MustCompile(`^(PATH|HOME|SHELL|USER|LOGNAME|TMPDIR|PWD|NODE_OPTIONS|NODE_PATH|GIT_.*|LD_.*|DYLD_.*|NPM_CONFIG_.*)$`)
)

func checkKeyVar(name string) error {
	if !keyVarName.MatchString(name) || reserved.MatchString(name) {
		return fmt.Errorf("%w: %s", ErrBadKey, name)
	}
	return nil
}

// maxKey bounds a key; real ones are far shorter.
const maxKey = 4096

func checkKeyValue(key string) error {
	if len(key) > maxKey || strings.ContainsFunc(key, func(r rune) bool { return r <= ' ' || r == 0x7f }) {
		return fmt.Errorf("%w: that is not a key", ErrBadKey)
	}
	return nil
}

func readAgentKeys(path string) (agentKeysDoc, error) {
	doc := agentKeysDoc{Agents: map[string]agentKey{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return doc, nil
	}
	if err != nil {
		return doc, fmt.Errorf("read %s: %w", path, err)
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return agentKeysDoc{Agents: map[string]agentKey{}}, fmt.Errorf("read %s: %w", path, err)
	}
	if doc.Agents == nil {
		doc.Agents = map[string]agentKey{}
	}
	return doc, nil
}

// savedKey is the key kept for agent; ok false when there is none, or none
// that could be read, which the agent then goes without.
func savedKey(profile, agent string) (agentKey, bool) {
	path := agentKeysFile(profile)
	if path == "" {
		return agentKey{}, false
	}
	agentKeysMu.Lock()
	defer agentKeysMu.Unlock()
	doc, err := readAgentKeys(path)
	if err != nil {
		return agentKey{}, false
	}
	k, ok := doc.Agents[agent]
	if !ok || checkKeyVar(k.Var) != nil || checkParam("method", k.Method) != nil {
		return agentKey{}, false
	}
	return k, true
}

// setKey keeps k for agent, or forgets agent's key when k is nil, replacing
// the file through a temporary one so a crash leaves the old keys whole.
func setKey(profile, agent string, k *agentKey) error {
	path := agentKeysFile(profile)
	if path == "" {
		return ErrNoKeysFile
	}
	agentKeysMu.Lock()
	defer agentKeysMu.Unlock()
	// An unreadable file is replaced: its keys could not be used anyway.
	doc, _ := readAgentKeys(path)
	if k == nil {
		delete(doc.Agents, agent)
	} else {
		doc.Agents[agent] = *k
	}
	if err := os.MkdirAll(agentKeysDir, 0o700); err != nil {
		return fmt.Errorf("save keys: %w", err)
	}
	b, _ := json.Marshal(doc) // strings only: always marshals
	tmp := path + ".tmp"
	_ = os.Remove(tmp) // a crash's leftover would keep its mode
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return fmt.Errorf("save keys: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("save keys: %w", err)
	}
	return nil
}

// keySignIn is what an agent with a kept key starts with: the variable, and
// the method the gateway signs it in with. Empty when none is kept.
func keySignIn(profile, agent string) (env []string, method string) {
	k, ok := savedKey(profile, agent)
	if !ok {
		return nil, ""
	}
	return []string{k.Var + "=" + k.Key}, k.Method
}

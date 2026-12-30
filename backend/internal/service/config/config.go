// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package config

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/agentrq/agentrq/backend/addon"
)

const (
	_configPath   = "_config"
	_envDefault   = "development"
	_envVar       = "ENV"
	_appName      = "AgentRQ"
	_appShortName = "agentrq"
	_appVersion   = "v0.37.3"

	// ErrMissingAppConfig error that shares the app configuration is not provided
	ErrMissingAppConfig err = "[config] app configuration must be provided in " + _configPath + "/<>.yaml file"
)

// ProVersion is the agentrq-pro release this server was built as, empty in a
// plain AgentRQ build. agentrq-pro's Dockerfile sets it by this name with
// -ldflags -X, which ignores a name it can't find: never rename or move it
// here alone.
var ProVersion string

// Commit is the agentrq commit this server was built from, set like
// ProVersion with -ldflags -X: by this repository's Dockerfile, and by
// agentrq-pro's from its agentrq submodule. Empty in a build given none.
var Commit string

type (
	// Service is a config service
	Service interface {
		Populate(key string, cfg any) error
		// Keys lists the config's top-level blocks, sorted.
		Keys() []string
		Env() string
		App() string
		AppShortName() string
		Version() string
	}

	service struct {
		content map[string][]byte
		env     string
	}
)

// New inits a new Config based on env name, from the working directory's
// _config.
func New() (Service, error) {
	return NewFS(os.DirFS("."))
}

// NewFS inits a new Config based on env name, from fsys's _config: the server
// passes the copy built into its binary.
func NewFS(fsys fs.FS) (Service, error) {
	baseCfg, err := load(fsys, _configPath+"/base.yaml")
	if err != nil {
		return nil, err
	}

	env := env()
	envCfg, err := load(fsys, fmt.Sprintf(_configPath+"/%s.yaml", env))
	if err != nil {
		return nil, err
	}

	if err := checkRenamedEnv(); err != nil {
		return nil, err
	}
	if err := checkSecretsKey(); err != nil {
		return nil, err
	}

	merged := mergeMaps(baseCfg, envCfg)

	content := make(map[string][]byte, len(merged))
	for k, v := range merged {
		content[k], _ = yaml.Marshal(v)
	}

	s := &service{
		content: content,
		env:     env,
	}

	return s, nil
}

// Populate populates configuration
func (s *service) Populate(key string, cfg any) error {
	if val, ok := s.content[key]; ok {
		if err := yaml.Unmarshal(val, cfg); err != nil {
			return err
		}
		return nil
	}
	return nil
}

// Keys lists the config's top-level blocks, sorted.
func (s *service) Keys() []string {
	keys := make([]string, 0, len(s.content))
	for k := range s.content {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// overlay is a Service whose named blocks are replaced, each merged over the
// block it replaces.
type overlay struct {
	Service
	content map[string][]byte
}

// Overlay returns base with each block in blocks laid over its own: a field
// the block sets wins, and a field it leaves out keeps base's value, so a
// setting added after the block was written still has its default. A block
// is yaml, or JSON, which yaml reads too.
func Overlay(base Service, blocks map[string][]byte) (Service, error) {
	o := &overlay{Service: base, content: make(map[string][]byte, len(blocks))}
	if prev, ok := base.(*overlay); ok {
		o.Service = prev.Service
		for k, v := range prev.content {
			o.content[k] = v
		}
	}
	for key, raw := range blocks {
		over := map[string]any{}
		if err := yaml.Unmarshal(raw, &over); err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		own := map[string]any{}
		if err := o.Populate(key, &own); err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		o.content[key], _ = yaml.Marshal(mergeMaps(own, over))
	}
	return o, nil
}

// Defaults returns base with each block in blocks under its own: a field
// base sets wins, and the block fills in what base leaves out, or stands
// alone where base has no such block. An add-on's defaults are read so.
func Defaults(base Service, blocks map[string][]byte) (Service, error) {
	under := make(map[string][]byte, len(blocks))
	for key, raw := range blocks {
		def, err := parse(raw)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		own := map[string]any{}
		if err := base.Populate(key, &own); err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		under[key], _ = yaml.Marshal(mergeMaps(def, own))
	}
	return Overlay(base, under)
}

// Populate reads a replaced block from the overlay, and any other from base.
func (o *overlay) Populate(key string, cfg any) error {
	if val, ok := o.content[key]; ok {
		return yaml.Unmarshal(val, cfg)
	}
	return o.Service.Populate(key, cfg)
}

// Keys lists base's blocks and the overlay's, sorted.
func (o *overlay) Keys() []string {
	keys := o.Service.Keys()
	for k := range o.content {
		if !slices.Contains(keys, k) {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	return keys
}

// Env return current config environment
func (s *service) Env() string {
	if s.env != "" {
		return s.env
	}
	return env()
}

// App return current app name
func (s *service) App() string {
	return string(_appName)
}

// AppShortName return current app short name
func (s *service) AppShortName() string {
	return string(_appShortName)
}

// Version return current app version with v prefix
func (s *service) Version() string {
	return string(_appVersion)
}

// Running names the releases a server runs, for its logs and metrics: the
// agentrq-pro release when it runs licensed under one, then agentrq's version,
// as v0.3.5-0.27.13; agentrq's alone, v0.27.13, without. One leading "v", the
// first part's.
func Running(version string, licensed bool) string {
	if licensed && ProVersion != "" {
		return ProVersion + "-" + strings.TrimPrefix(version, "v")
	}
	return version
}

// Release is the app version without its v prefix, as semver, for the MCP
// servers' serverInfo.version so a client can tell which release it reached.
func Release() string {
	return strings.TrimPrefix(_appVersion, "v")
}

// Env return current config environment
func env() string {
	env := os.Getenv(_envVar)
	if env != "" {
		return env
	}
	return _envDefault
}

// load parses a yaml file and only then fills in its ${VAR:default}
// placeholders, so an env value is always taken as a literal string: a quote,
// colon or newline in it cannot break the parse.
func load(fsys fs.FS, name string) (map[string]any, error) {
	raw, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, err
	}
	return parse(raw)
}

// parse reads yaml as load does, its placeholders filled in after the parse.
func parse(raw []byte) (map[string]any, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	expandNode(&doc, false)

	cfg := map[string]any{}
	if doc.Kind == 0 {
		return cfg, nil
	}
	if err := doc.Decode(&cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

// expandNode fills in the placeholders under n, secret when n is the value of
// a setting whose name says it holds one, or anything in a list that is; a
// group's settings go by their own names.
func expandNode(n *yaml.Node, secret bool) {
	for i, c := range n.Content {
		s := secret
		if n.Kind == yaml.MappingNode { // each key, then its value
			s = i%2 == 1 && (secret || c.Kind != yaml.MappingNode && addon.IsSecret(n.Content[i-1].Value))
		}
		expandNode(c, s)
	}
	if n.Kind != yaml.ScalarNode || !strings.Contains(n.Value, "$") {
		return
	}
	n.Value = os.Expand(n.Value, lookupEnv)
	if n.Style == 0 {
		// An unquoted value is typed by what it expands to, e.g. a port.
		n.Tag = ""
		if secret && !keepsText(n) {
			n.Tag = "!!str"
		}
	}
}

// keepsText is whether a value reads back as it was written once yaml has
// typed it: 0012345 is the number 5349, and a long one is rounded, which for
// a secret is another secret. A switch or a null counts as kept, however it
// is spelled. The value is written as JSON when stored and as yaml when read.
func keepsText(n *yaml.Node) bool {
	var v any
	_ = n.Decode(&v) // a scalar with no tag reads as text at worst
	switch v.(type) {
	case nil, bool:
		return true
	}
	asJSON, _ := json.Marshal(v)
	asYAML, _ := yaml.Marshal(v)
	return string(asJSON) == n.Value && strings.TrimSpace(string(asYAML)) == n.Value
}

// lookupEnv resolves VAR or VAR:default. Of two encryption keys it answers the
// first, so that nothing after it sees both: SecretsOtherKey is the second.
func lookupEnv(placeholder string) string {
	name, def, _ := strings.Cut(placeholder, ":")
	val, ok := renamedEnvValue(name)
	if name == SecretsKeyEnv {
		val, _, _ = splitSecretsKey(val) // checkSecretsKey refuses what fails
	}
	if !ok {
		return def
	}
	return val
}

// renamedEnvValue is envValue, but a renamed variable that is unset or empty
// takes its old name's value: Compose passes one missing from .env on as empty.
func renamedEnvValue(name string) (string, bool) {
	val, ok := envValue(name)
	if old, renamed := renamedEnv[name]; renamed && val == "" {
		if oldVal, oldOK := envValue(old); oldOK {
			return oldVal, true
		}
	}
	return val, ok
}

// ErrNotTrueOrFalse is an env var that turns something on set to a value that
// says neither. The value is never named: a secret may have been put there.
const ErrNotTrueOrFalse err = "it is neither true nor false"

// EnvSwitch is whether an env var turns something on: unset or empty does not.
func EnvSwitch(name string) (bool, error) {
	val, _ := envValue(name)
	if val = strings.TrimSpace(val); val == "" {
		return false, nil
	}
	on, err := strconv.ParseBool(val)
	if err != nil {
		return false, ErrNotTrueOrFalse
	}
	return on, nil
}

// envValue is a variable's value, and whether it is set. One pair of
// surrounding quotes is dropped, as `docker run --env-file` passes them
// through verbatim.
func envValue(name string) (string, bool) {
	val, ok := os.LookupEnv(name)
	return unquote(val), ok
}

// unquote drops one pair of quotes around val.
func unquote(val string) string {
	if len(val) >= 2 && (val[0] == '"' || val[0] == '\'') && val[len(val)-1] == val[0] {
		return val[1 : len(val)-1]
	}
	return val
}

func mergeMaps(a, b map[string]any) map[string]any {
	out := make(map[string]any, len(a))
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		if v, ok := v.(map[string]any); ok {
			if bv, ok := out[k]; ok {
				if bv, ok := bv.(map[string]any); ok {
					out[k] = mergeMaps(bv, v)
					continue
				}
			}
		}
		out[k] = v
	}
	return out
}

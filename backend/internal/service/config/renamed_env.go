// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package config

import (
	"fmt"
	"maps"
	"slices"
)

// ErrRenamedEnvConflict is a renamed env var set to one value under its new
// name and another under its old one.
const ErrRenamedEnvConflict err = "[config] an env var is set to different values under its new and old names"

// renamedEnv is each renamed env var's old name, by its new one. The old name
// still works, or an upgrade would stop a server that sets it.
var renamedEnv = map[string]string{
	"AGENTRQ_NODE_ID": "MONOFLAKE_NODE",
	SecretsKeyEnv:     "AGENTRQ_AUTH_WORKSPACE_TOKEN_KEY",
}

// EnvRename is an env var's old name and the one that replaced it.
type EnvRename struct {
	Old, New string
}

// OldEnvInUse lists the renamed env vars still set under their old names,
// sorted by the new one.
func OldEnvInUse() []EnvRename {
	var out []EnvRename
	for _, name := range slices.Sorted(maps.Keys(renamedEnv)) {
		if val, _ := envValue(renamedEnv[name]); val != "" {
			out = append(out, EnvRename{Old: renamedEnv[name], New: name})
		}
	}
	return out
}

// checkRenamedEnv refuses a var set to two values: picking one could start the
// server with a key that can't read what it stored. It never names the values,
// which may be secrets.
func checkRenamedEnv() error {
	for _, r := range OldEnvInUse() {
		oldVal, _ := envValue(r.Old)
		if val, _ := envValue(r.New); val != "" && val != oldVal {
			keep := "the value the server has run with"
			if r.New == SecretsKeyEnv {
				keep = "the key the server has run with, alone or as one of two"
			}
			return fmt.Errorf("%w: remove %s, the old name of %s, and see that %s holds %s", ErrRenamedEnvConflict, r.Old, r.New, r.New, keep)
		}
	}
	return nil
}

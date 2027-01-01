// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package config

import (
	"errors"
	"os"
	"strings"
	"testing"
	"testing/fstest"
)

func TestRenamedEnv(t *testing.T) {
	const (
		newName, oldName = "AGENTRQ_SECRETS_ENCRYPTION_KEY", "AGENTRQ_AUTH_WORKSPACE_TOKEN_KEY"
		unset            = "-"
		k1               = "k1-01234567890123456789012345678"
	)
	fsys := fstest.MapFS{
		"_config/base.yaml":        {Data: []byte("auth:\n  key: ${" + newName + ":the-default}\n")},
		"_config/development.yaml": {Data: []byte("{}\n")},
	}
	for name, tc := range map[string]struct {
		newVal, oldVal, want string
		conflict             bool
		oldInUse             int
	}{
		"neither":                   {unset, unset, "the-default", false, 0},
		"the new name":              {k1, unset, k1, false, 0},
		"the old name":              {unset, k1, k1, false, 1},
		"the new name empty":        {"", k1, k1, false, 1},
		"the old name empty":        {k1, "", k1, false, 0},
		"only the old name, empty":  {unset, "", "", false, 0},
		"only the new name, empty":  {"", unset, "", false, 0},
		"both empty":                {"", "", "", false, 0},
		"both the same":             {k1, k1, k1, false, 1},
		"both the same, one quoted": {`"` + k1 + `"`, k1, k1, false, 1},
		"both, to different values": {"new-secret-012345678901234567890", "old-secret-012345678901234567890", "", true, 1},
	} {
		t.Run(name, func(t *testing.T) {
			for k, v := range map[string]string{"ENV": "development", newName: tc.newVal, oldName: tc.oldVal} {
				t.Setenv(k, v) // restores it after the test, unset too
				if v == unset {
					os.Unsetenv(k)
				}
			}
			if got := OldEnvInUse(); len(got) != tc.oldInUse || tc.oldInUse == 1 && got[0] != (EnvRename{Old: oldName, New: newName}) {
				t.Errorf("OldEnvInUse = %v", got)
			}
			svc, err := NewFS(fsys)
			if tc.conflict {
				if !errors.Is(err, ErrRenamedEnvConflict) || strings.Contains(err.Error(), "-secret") || !strings.Contains(err.Error(), "remove "+oldName+",") || !strings.Contains(err.Error(), "alone or as one of two") {
					t.Fatalf("NewFS: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var auth struct{ Key string }
			if err := svc.Populate("auth", &auth); err != nil || auth.Key != tc.want {
				t.Fatalf("key = %q, want %q (%v)", auth.Key, tc.want, err)
			}
		})
	}
}

// The refusal says which variable to remove, for one that is not the key too.
func TestRenamedEnvConflictSaysWhatToRemove(t *testing.T) {
	t.Setenv("AGENTRQ_NODE_ID", "4711")
	t.Setenv("MONOFLAKE_NODE", "4712")
	err := checkRenamedEnv()
	if !errors.Is(err, ErrRenamedEnvConflict) || !strings.Contains(err.Error(), "remove MONOFLAKE_NODE,") || strings.Contains(err.Error(), "471") || strings.Contains(err.Error(), "one of two") {
		t.Errorf("checkRenamedEnv: %v", err)
	}
}

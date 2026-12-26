// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package access

import (
	"bytes"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"
)

// The setting counts only while an add-on signs people in and runs, and the
// start says nobody can sign in only when nobody can.
func TestRootSignIn(t *testing.T) {
	var log bytes.Buffer
	old := zlog.Logger
	zlog.Logger = zerolog.New(&log)
	t.Cleanup(func() { zlog.Logger = old })

	const nobody, closed = "Nobody can sign in", "The admin pages and root sign-in are closed"
	for name, tc := range map[string]struct {
		addOn, off bool
		// onWhenUnset is root sign-in with the setting off.
		onWhenUnset bool
		says        string
	}{
		"no add-on":         {onWhenUnset: true, says: nobody},
		"one not running":   {addOn: true, off: true, onWhenUnset: true, says: nobody},
		"one that signs in": {addOn: true, says: closed},
		"off without one":   {off: true, onWhenUnset: true, says: nobody},
	} {
		for _, enabled := range []bool{true, false} {
			if on := RootSignInOn(enabled, tc.addOn, tc.off); on != (enabled || tc.onWhenUnset) {
				t.Errorf("%s, enabled %v: on %v", name, enabled, on)
			}
		}
		log.Reset()
		WarnRootToken("", tc.addOn, tc.off)
		if got := log.String(); !strings.Contains(got, tc.says) || strings.Count(got, "\n") != 1 {
			t.Errorf("%s: logged %q, want %q", name, got, tc.says)
		}
		log.Reset()
		WarnRootToken("a-token-of-the-operators-own", tc.addOn, tc.off)
		if log.Len() != 0 {
			t.Errorf("%s: a token of one's own logged %q", name, log.String())
		}
	}
}

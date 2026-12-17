// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package hosts

import (
	"net/http/httptest"
	"testing"
)

func TestKindOwn(t *testing.T) {
	for k, want := range map[Kind]bool{
		NotOurs: false, Unchecked: false,
		Domain: true, App: true, CoreMCP: true, GoneMCP: true, Allowed: true, OtherRegion: true,
	} {
		if k.Own() != want {
			t.Errorf("Kind %d Own() = %v, want %v", k, !want, want)
		}
	}
}

func TestOwnHostMark(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	if IsOwnHost(r) {
		t.Fatal("an unmarked request is the deployment's own")
	}
	if !IsOwnHost(r.WithContext(WithOwnHost(r.Context()))) {
		t.Fatal("a marked request is not the deployment's own")
	}
}

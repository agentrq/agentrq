// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	"reflect"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// A stored share reads back with its JSON columns decoded; one that does not
// parse is left empty rather than failing the read.
func TestFromSiteShareModelToSiteShareEntity(t *testing.T) {
	got := FromSiteShareModelToSiteShareEntity(model.SiteShare{
		ID: 9, UserID: 7, WorkspaceID: 70, ForkWorkspaceID: 71, Origin: "https://a.test", BrowserID: "b1", InstanceID: "here",
		LastURL: "https://a.test/x", Tools: `[{"name":"search","description":"Find"}]`, AlwaysAllow: `["search"]`, Holders: `["b1"]`,
	})
	want := entity.SiteShare{
		UserID: 7, WorkspaceID: 70, ForkWorkspaceID: 71, Origin: "https://a.test", BrowserID: "b1", InstanceID: "here",
		LastURL: "https://a.test/x", Tools: []entity.SiteTool{{Name: "search", Description: "Find"}}, AlwaysAllow: []string{"search"}, Holders: []string{"b1"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("share = %+v, want %+v", got, want)
	}

	got = FromSiteShareModelToSiteShareEntity(model.SiteShare{Origin: "https://b.test", Tools: "{", AlwaysAllow: "nope"})
	if got.Tools != nil || got.AlwaysAllow != nil || got.Origin != "https://b.test" {
		t.Errorf("unreadable columns came back as %+v", got)
	}
}

// A share is written under the id given, with its tools as announced (an empty
// list, never null) and nothing always allowed.
func TestFromSiteShareEntityToSiteShareModel(t *testing.T) {
	got := FromSiteShareEntityToSiteShareModel(9, entity.SiteShare{
		UserID: 7, WorkspaceID: 70, ForkWorkspaceID: 71, Origin: "https://a.test", BrowserID: "b1", InstanceID: "here", LastURL: "https://a.test/x",
		Tools: []entity.SiteTool{{Name: "search"}}, AlwaysAllow: []string{"search"}, Holders: []string{"b1"}, Online: true,
	})
	want := model.SiteShare{
		ID: 9, UserID: 7, WorkspaceID: 70, ForkWorkspaceID: 71, Origin: "https://a.test", BrowserID: "b1", InstanceID: "here", LastURL: "https://a.test/x",
		Tools: `[{"name":"search","description":""}]`, AlwaysAllow: "[]", Holders: `["b1"]`,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("row = %+v, want %+v", got, want)
	}
	if m := FromSiteShareEntityToSiteShareModel(1, entity.SiteShare{}); m.Tools != "[]" || m.Holders != "[]" {
		t.Errorf("no tools and holders stored as %q and %q, want []", m.Tools, m.Holders)
	}
}

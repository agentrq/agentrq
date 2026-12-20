// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package siteshare

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/controller/sitetools"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// A site tool's use is audited by the workspace and the tool's name: never the
// site's address, nor what the tool was given or answered.
func TestAudit_SiteTools(t *testing.T) {
	ws := monoflake.ID(70).String()
	agentCtx := auditCtx(audit.ActorAgent, audit.RequestSourceMCP, "")
	by := func(more map[string]any) map[string]any {
		out := auditBy(audit.ActorAgent, audit.RequestSourceMCP, monoflake.ID(7).String(), more)
		out["workspace_id"], out["origin"], out["arguments"] = ws, nil, nil
		return out
	}
	l := auditCapture(t)
	b, repo, hub := newTools(t)

	repo.EXPECT().GetSiteShare(gomock.Any(), int64(70), int64(7), "https://a.test").Return(model.SiteShare{ID: 9, AlwaysAllow: `[]`}, nil)
	repo.EXPECT().SetSiteShareAlwaysAllow(gomock.Any(), int64(9), []string{"star"}).Return(nil)
	if err := b.AllowAlways(agentCtx, 70, 7, "https://a.test", "star"); err != nil {
		t.Fatal(err)
	}
	l.only(t, audit.SiteToolAllowAlways, by(map[string]any{"tool": "star"}))

	conn := &browserConn{hub: hub, reply: sitetools.Frame{Text: "3 results"}}
	hub.Add(7, "b1", conn)
	share := entity.SiteShare{WorkspaceID: 70, Origin: "https://a.test", BrowserID: "b1", InstanceID: "here"}
	if _, _, err := b.Call(agentCtx, 7, share, "search", json.RawMessage(`{"q":"secret"}`)); err != nil {
		t.Fatal(err)
	}
	l.only(t, audit.SiteToolCall, by(map[string]any{"tool": "search", "tool_failed": false}))

	// The page ran it and said it failed: still a call.
	conn.reply = sitetools.Frame{Error: "not signed in"}
	_, _, _ = b.Call(agentCtx, 7, share, "search", nil)
	l.only(t, audit.SiteToolCall, by(map[string]any{"tool": "search", "tool_failed": true}))

	// Never reached a page: not a call.
	share.BrowserID = "gone"
	_, _, _ = b.Call(agentCtx, 7, share, "search", nil)
	l.none(t)

	// With the person named on ctx, theirs is the user_id.
	repo.EXPECT().GetSiteShare(gomock.Any(), int64(70), int64(7), "https://a.test").Return(model.SiteShare{ID: 9, AlwaysAllow: `[]`}, nil)
	repo.EXPECT().SetSiteShareAlwaysAllow(gomock.Any(), int64(9), []string{"fork"}).Return(nil)
	if err := b.AllowAlways(auditCtx(audit.ActorUser, audit.RequestSourceAPI, "u"), 70, 7, "https://a.test", "fork"); err != nil {
		t.Fatal(err)
	}
	l.only(t, audit.SiteToolAllowAlways, auditBy(audit.ActorUser, audit.RequestSourceAPI, "u", map[string]any{"workspace_id": ws, "tool": "fork"}))
}

func TestAudit_SiteToolAllowAlwaysNotSaved(t *testing.T) {
	l := auditCapture(t)
	b, repo, _ := newTools(t)
	repo.EXPECT().GetSiteShare(gomock.Any(), int64(70), int64(7), "https://a.test").Return(model.SiteShare{ID: 9, AlwaysAllow: `[]`}, nil)
	repo.EXPECT().SetSiteShareAlwaysAllow(gomock.Any(), int64(9), []string{"star"}).Return(errRepo)
	if err := b.AllowAlways(context.Background(), 70, 7, "https://a.test", "star"); !errors.Is(err, errRepo) {
		t.Fatalf("err = %v, want the repository's", err)
	}
	l.none(t)
}

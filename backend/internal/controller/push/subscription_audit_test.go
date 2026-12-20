// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package push

import (
	"errors"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// Subscribing and unsubscribing are audited by ids; the endpoint and its
// keys, the browser's credentials, never are.
func TestAudit_PushSubscriptions(t *testing.T) {
	user := monoflake.ID(5).String()
	ctx := auditCtx(audit.ActorUser, audit.RequestSourceAPI, user)
	by := func(more map[string]any) map[string]any {
		more["endpoint"], more["auth"], more["p256dh"] = nil, nil, nil
		return auditBy(audit.ActorUser, audit.RequestSourceAPI, user, more)
	}
	l := auditCapture(t)
	c, repo, ids := newTestController(t, Config{})

	ids.EXPECT().NextID().Return(int64(31))
	repo.EXPECT().SavePushSubscription(gomock.Any(), gomock.Any()).Return(nil)
	if err := c.SaveSubscription(ctx, entity.SavePushSubscriptionRequest{UserID: 5, WorkspaceID: 10, Endpoint: "https://push.example/s", P256dh: "k", Auth: "a"}); err != nil {
		t.Fatal(err)
	}
	l.only(t, audit.WorkspacePushSubscribe, by(map[string]any{"workspace_id": monoflake.ID(10).String(), "subscription_id": monoflake.ID(31).String()}))

	repo.EXPECT().DeletePushSubscription(gomock.Any(), int64(5), "https://push.example/s").Return(nil)
	if err := c.DeleteSubscription(ctx, entity.DeletePushSubscriptionRequest{UserID: 5, Endpoint: "https://push.example/s"}); err != nil {
		t.Fatal(err)
	}
	l.only(t, audit.WorkspacePushUnsubscribe, by(map[string]any{"workspace_id": nil}))

	repo.EXPECT().DeletePushSubscriptionByWorkspace(gomock.Any(), int64(5), int64(10), "https://push.example/s").Return(nil)
	if err := c.DeleteSubscriptionByWorkspace(ctx, entity.DeletePushSubscriptionByWorkspaceRequest{UserID: 5, WorkspaceID: 10, Endpoint: "https://push.example/s"}); err != nil {
		t.Fatal(err)
	}
	l.only(t, audit.WorkspacePushUnsubscribe, by(map[string]any{"workspace_id": monoflake.ID(10).String()}))
}

// A delete that fails is answered with its error, and nothing is audited.
func TestAudit_PushUnsubscribeFailures(t *testing.T) {
	l := auditCapture(t)
	c, repo, _ := newTestController(t, Config{})
	failed := errors.New("database unavailable")
	ctx := auditCtx(audit.ActorUser, audit.RequestSourceAPI, "u")

	repo.EXPECT().DeletePushSubscription(gomock.Any(), int64(5), "e").Return(failed)
	if err := c.DeleteSubscription(ctx, entity.DeletePushSubscriptionRequest{UserID: 5, Endpoint: "e"}); !errors.Is(err, failed) {
		t.Errorf("DeleteSubscription returned %v, want the repository's error", err)
	}
	repo.EXPECT().DeletePushSubscriptionByWorkspace(gomock.Any(), int64(5), int64(10), "e").Return(failed)
	if err := c.DeleteSubscriptionByWorkspace(ctx, entity.DeletePushSubscriptionByWorkspaceRequest{UserID: 5, WorkspaceID: 10, Endpoint: "e"}); !errors.Is(err, failed) {
		t.Errorf("DeleteSubscriptionByWorkspace returned %v, want the repository's error", err)
	}
	l.none(t)
}

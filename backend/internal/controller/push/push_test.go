// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package push

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"

	webpush "github.com/SherClockHolmes/webpush-go"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	mock_idgen "github.com/agentrq/agentrq/backend/internal/service/mocks/idgen"
	mock_repo "github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"
)

func newTestController(t *testing.T, cfg Config) (*controller, *mock_repo.MockRepository, *mock_idgen.MockService) {
	t.Helper()
	ctrl := gomock.NewController(t)
	mockRepo := mock_repo.NewMockRepository(ctrl)
	mockIDGen := mock_idgen.NewMockService(ctrl)
	c := &controller{
		cfg:   cfg,
		repo:  mockRepo,
		ids:   mockIDGen,
		vapid: newVAPIDTokens(&http.Client{}),
	}
	return c, mockRepo, mockIDGen
}

// ── IsEnabled ────────────────────────────────────────────────────────────────

func TestIsEnabled(t *testing.T) {
	tests := []struct {
		name    string
		cfg     Config
		enabled bool
	}{
		{"both keys set", Config{VAPIDPublicKey: "pub", VAPIDPrivateKey: "priv"}, true},
		{"no public key", Config{VAPIDPrivateKey: "priv"}, false},
		{"no private key", Config{VAPIDPublicKey: "pub"}, false},
		{"no keys", Config{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, _, _ := newTestController(t, tt.cfg)
			if got := c.IsEnabled(); got != tt.enabled {
				t.Errorf("IsEnabled() = %v, want %v", got, tt.enabled)
			}
		})
	}
}

// ── VAPIDPublicKey ───────────────────────────────────────────────────────────

func TestVAPIDPublicKey(t *testing.T) {
	c, _, _ := newTestController(t, Config{VAPIDPublicKey: "mypubkey"})
	if got := c.VAPIDPublicKey(); got != "mypubkey" {
		t.Errorf("VAPIDPublicKey() = %q, want %q", got, "mypubkey")
	}
}

// ── SaveSubscription ─────────────────────────────────────────────────────────

func TestSaveSubscription_NoTypes(t *testing.T) {
	c, mockRepo, mockIDGen := newTestController(t, Config{})
	mockIDGen.EXPECT().NextID().Return(int64(42))
	mockRepo.EXPECT().SavePushSubscription(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, sub model.PushSubscription) error {
			if sub.ID != 42 {
				t.Errorf("expected ID 42, got %d", sub.ID)
			}
			if sub.UserID != 1 || sub.WorkspaceID != 10 {
				t.Errorf("unexpected userID/workspaceID: %d/%d", sub.UserID, sub.WorkspaceID)
			}
			if sub.Endpoint != "https://push.example.com/sub" {
				t.Errorf("unexpected endpoint: %s", sub.Endpoint)
			}
			if sub.Types != "" {
				t.Errorf("expected empty types, got %q", sub.Types)
			}
			return nil
		},
	)

	err := c.SaveSubscription(context.Background(), entity.SavePushSubscriptionRequest{
		UserID:      1,
		WorkspaceID: 10,
		Endpoint:    "https://push.example.com/sub",
		P256dh:      "key",
		Auth:        "auth",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestSaveSubscription_WithTypes(t *testing.T) {
	c, mockRepo, mockIDGen := newTestController(t, Config{})
	mockIDGen.EXPECT().NextID().Return(int64(1))
	mockRepo.EXPECT().SavePushSubscription(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, sub model.PushSubscription) error {
			if sub.Types != "task_create,message_create" {
				t.Errorf("unexpected types: %q", sub.Types)
			}
			return nil
		},
	)

	err := c.SaveSubscription(context.Background(), entity.SavePushSubscriptionRequest{
		UserID:   1,
		Endpoint: "https://push.example.com/sub",
		Types:    []string{"task_create", "message_create"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestSaveSubscription_RepoError(t *testing.T) {
	c, mockRepo, mockIDGen := newTestController(t, Config{})
	mockIDGen.EXPECT().NextID().Return(int64(1))
	mockRepo.EXPECT().SavePushSubscription(gomock.Any(), gomock.Any()).Return(errors.New("database unavailable"))

	err := c.SaveSubscription(context.Background(), entity.SavePushSubscriptionRequest{Endpoint: "https://push.example.com/sub"})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

// ── DeleteSubscription ───────────────────────────────────────────────────────

func TestDeleteSubscription(t *testing.T) {
	c, mockRepo, _ := newTestController(t, Config{})
	mockRepo.EXPECT().DeletePushSubscription(gomock.Any(), int64(5), "https://push.example.com/sub").Return(nil)

	err := c.DeleteSubscription(context.Background(), entity.DeletePushSubscriptionRequest{
		UserID:   5,
		Endpoint: "https://push.example.com/sub",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// ── DeleteSubscriptionByWorkspace ────────────────────────────────────────────

func TestDeleteSubscriptionByWorkspace(t *testing.T) {
	c, mockRepo, _ := newTestController(t, Config{})
	mockRepo.EXPECT().DeletePushSubscriptionByWorkspace(gomock.Any(), int64(5), int64(10), "https://push.example.com/sub").Return(nil)

	err := c.DeleteSubscriptionByWorkspace(context.Background(), entity.DeletePushSubscriptionByWorkspaceRequest{
		UserID:      5,
		WorkspaceID: 10,
		Endpoint:    "https://push.example.com/sub",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// ── CheckSubscription ────────────────────────────────────────────────────────

func TestCheckSubscription_Subscribed(t *testing.T) {
	c, mockRepo, _ := newTestController(t, Config{})
	mockRepo.EXPECT().GetPushSubscriptionForWorkspace(gomock.Any(), int64(1), int64(10), "https://push.example.com/sub").Return(true, nil)

	subscribed, err := c.CheckSubscription(context.Background(), entity.CheckPushSubscriptionRequest{
		UserID:      1,
		WorkspaceID: 10,
		Endpoint:    "https://push.example.com/sub",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !subscribed {
		t.Error("expected subscribed=true")
	}
}

func TestCheckSubscription_NotSubscribed(t *testing.T) {
	c, mockRepo, _ := newTestController(t, Config{})
	mockRepo.EXPECT().GetPushSubscriptionForWorkspace(gomock.Any(), int64(1), int64(10), "https://push.example.com/sub").Return(false, nil)

	subscribed, err := c.CheckSubscription(context.Background(), entity.CheckPushSubscriptionRequest{
		UserID:      1,
		WorkspaceID: 10,
		Endpoint:    "https://push.example.com/sub",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if subscribed {
		t.Error("expected subscribed=false")
	}
}

// ── subscriptionAllowsType ───────────────────────────────────────────────────

func TestSubscriptionAllowsType(t *testing.T) {
	tests := []struct {
		storedTypes string
		eventType   string
		want        bool
	}{
		{"", PushTypeTaskCreate, true},
		{"", PushTypeMessageCreate, true},
		{PushTypeTaskCreate, PushTypeTaskCreate, true},
		{PushTypeTaskCreate, PushTypeTaskUpdate, false},
		{"task_create,message_create", PushTypeTaskCreate, true},
		{"task_create,message_create", PushTypeMessageCreate, true},
		{"task_create,message_create", PushTypeTaskUpdate, false},
		{" task_create ", PushTypeTaskCreate, true},
	}
	for _, tt := range tests {
		got := subscriptionAllowsType(tt.storedTypes, tt.eventType)
		if got != tt.want {
			t.Errorf("subscriptionAllowsType(%q, %q) = %v, want %v",
				tt.storedTypes, tt.eventType, got, tt.want)
		}
	}
}

// ── task/reply payload URLs ──────────────────────────────────────────────────
//
// Every notification a user can click must land on the task it is about, not
// just the workspace — otherwise the notification isn't actionable.

func TestTaskCreatePayload_LinksToTask(t *testing.T) {
	p := taskCreatePayload("", "My Workspace", "0000000000A", model.Task{ID: 5, Title: "Fix bug"})
	want := "/workspaces/0000000000A/tasks/00000000005"
	if p.URL != want {
		t.Errorf("URL = %q, want %q", p.URL, want)
	}
	if p.Body != "My Workspace" {
		t.Errorf("Body = %q, want workspace name", p.Body)
	}
}

func TestTaskStatusPayload_LinksToTask(t *testing.T) {
	p := taskStatusPayload("", "My Workspace", "0000000000A", model.Task{ID: 5, Title: "Fix bug", Status: "completed"})
	want := "/workspaces/0000000000A/tasks/00000000005"
	if p.URL != want {
		t.Errorf("URL = %q, want %q", p.URL, want)
	}
}

func TestReplyPayload_LinksToTask(t *testing.T) {
	p := replyPayload("", "0000000000A", model.Task{ID: 5, Title: "Fix bug"}, model.Message{ID: 20, Text: "Done!"})
	want := "/workspaces/0000000000A/tasks/00000000005"
	if p.URL != want {
		t.Errorf("URL = %q, want %q", p.URL, want)
	}
}

// A deployment served under a reverse-proxy prefix (cfg.App.BasePath) needs
// that prefix baked into the URL: clients.openWindow in the service worker
// has no router and resolves an absolute path against the origin root, not
// wherever the app happens to be mounted.
func TestTaskURL_HonoursBasePath(t *testing.T) {
	tests := []struct {
		basePath string
		want     string
	}{
		{"", "/workspaces/0000000000A/tasks/00000000005"},
		{"/abc/def", "/abc/def/workspaces/0000000000A/tasks/00000000005"},
	}
	for _, tt := range tests {
		if got := taskURL(tt.basePath, "0000000000A", 5); got != tt.want {
			t.Errorf("taskURL(%q, ...) = %q, want %q", tt.basePath, got, tt.want)
		}
	}
}

func TestTaskCreatePayload_HonoursBasePath(t *testing.T) {
	p := taskCreatePayload("/abc/def", "My Workspace", "0000000000A", model.Task{ID: 5, Title: "Fix bug"})
	want := "/abc/def/workspaces/0000000000A/tasks/00000000005"
	if p.URL != want {
		t.Errorf("URL = %q, want %q", p.URL, want)
	}
}

func TestTaskStatusPayload_HonoursBasePath(t *testing.T) {
	p := taskStatusPayload("/abc/def", "My Workspace", "0000000000A", model.Task{ID: 5, Title: "Fix bug"})
	want := "/abc/def/workspaces/0000000000A/tasks/00000000005"
	if p.URL != want {
		t.Errorf("URL = %q, want %q", p.URL, want)
	}
}

func TestReplyPayload_HonoursBasePath(t *testing.T) {
	p := replyPayload("/abc/def", "0000000000A", model.Task{ID: 5, Title: "Fix bug"}, model.Message{ID: 20, Text: "Done!"})
	want := "/abc/def/workspaces/0000000000A/tasks/00000000005"
	if p.URL != want {
		t.Errorf("URL = %q, want %q", p.URL, want)
	}
}

// ── truncate ─────────────────────────────────────────────────────────────────

func TestTruncate(t *testing.T) {
	tests := []struct {
		input string
		n     int
		want  string
	}{
		{"hello", 10, "hello"},
		{"hello", 5, "hello"},
		{"hello world", 5, "hello…"},
		{"", 5, ""},
	}
	for _, tt := range tests {
		got := truncate(tt.input, tt.n)
		if got != tt.want {
			t.Errorf("truncate(%q, %d) = %q, want %q", tt.input, tt.n, got, tt.want)
		}
	}
}

// ── sendToUser (stale-subscription pruning) ──────────────────────────────────

// newTestSubscriptionKeys returns a valid P-256 ECDH public key (p256dh) and a
// 16-byte auth secret, base64url-encoded exactly as a browser PushSubscription
// provides them. Real keys are required because webpush.SendNotification encrypts
// the payload before sending, so bogus keys would fail before any HTTP round-trip.
func newTestSubscriptionKeys(t *testing.T) (p256dh, auth string) {
	t.Helper()
	priv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate ECDH key: %v", err)
	}
	authBytes := make([]byte, 16)
	if _, err := rand.Read(authBytes); err != nil {
		t.Fatalf("generate auth secret: %v", err)
	}
	return base64.RawURLEncoding.EncodeToString(priv.PublicKey().Bytes()),
		base64.RawURLEncoding.EncodeToString(authBytes)
}

func newPushTestController(t *testing.T) (*controller, *mock_repo.MockRepository) {
	t.Helper()
	vapidPriv, vapidPub, err := webpush.GenerateVAPIDKeys()
	if err != nil {
		t.Fatalf("generate VAPID keys: %v", err)
	}
	c, mockRepo, _ := newTestController(t, Config{
		VAPIDPublicKey:  vapidPub,
		VAPIDPrivateKey: vapidPriv,
		Subscriber:      "mailto:test@example.com",
	})
	return c, mockRepo
}

// A push service returns 404 Not Found or 410 Gone once a subscription no longer
// exists (RFC 8030 §7.3). Those responses arrive with a nil error, so sendToUser
// must inspect the status code and delete the dead subscription.
func TestSendToUser_PrunesExpiredSubscription(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusGone} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(status)
			}))
			defer srv.Close()

			c, mockRepo := newPushTestController(t)
			p256dh, auth := newTestSubscriptionKeys(t)

			mockRepo.EXPECT().
				ListPushSubscriptionsByUserAndWorkspace(gomock.Any(), int64(7), int64(3)).
				Return([]model.PushSubscription{
					{Endpoint: srv.URL, P256dh: p256dh, Auth: auth, Types: PushTypeTaskCreate},
				}, nil)
			mockRepo.EXPECT().
				DeletePushSubscription(gomock.Any(), int64(7), srv.URL).
				Return(nil)

			c.sendToUser(context.Background(), 7, 3, 0, PushTypeTaskCreate, pushPayload{Title: "hi", Body: "body"})
		})
	}
}

// A successful delivery must leave the subscription in place. gomock fails the
// test if DeletePushSubscription is called, since no such call is expected.
func TestSendToUser_KeepsSubscriptionOnSuccess(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()

	c, mockRepo := newPushTestController(t)
	p256dh, auth := newTestSubscriptionKeys(t)

	mockRepo.EXPECT().
		ListPushSubscriptionsByUserAndWorkspace(gomock.Any(), int64(7), int64(3)).
		Return([]model.PushSubscription{
			{Endpoint: srv.URL, P256dh: p256dh, Auth: auth, Types: PushTypeTaskCreate},
		}, nil)

	c.sendToUser(context.Background(), 7, 3, 0, PushTypeTaskCreate, pushPayload{Title: "hi", Body: "body"})
}

// An account the sign-in add-on keeps out is sent nothing, and keeps its
// subscription for when it is let back in.
func TestSendToUser_SkipsAnAccountKeptOut(t *testing.T) {
	sent := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		sent++
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()
	c, mockRepo := newPushTestController(t)
	p256dh, auth := newTestSubscriptionKeys(t)
	mockRepo.EXPECT().ListPushSubscriptionsByUserAndWorkspace(gomock.Any(), int64(7), int64(3)).
		Return([]model.PushSubscription{{Endpoint: srv.URL, P256dh: p256dh, Auth: auth, Types: PushTypeTaskCreate}}, nil).Times(2)
	for want, out := range []bool{true, false} {
		c.keptOut = func(_ context.Context, userID int64) bool { return userID == 7 && out }
		c.sendToUser(context.Background(), 7, 3, 0, PushTypeTaskCreate, pushPayload{Title: "hi"})
		if sent != want {
			t.Errorf("kept out %v: sent %d, want %d", out, sent, want)
		}
	}
}

// vapidSub returns the sub claim of the VAPID JWT in an Authorization header.
func vapidSub(t *testing.T, header string) string {
	t.Helper()
	token := strings.TrimPrefix(strings.SplitN(header, ",", 2)[0], "vapid t=")
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("authorization header %q carries no JWT", header)
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatalf("decode JWT claims: %v", err)
	}
	var claims struct {
		Sub string `json:"sub"`
	}
	if err := json.Unmarshal(raw, &claims); err != nil {
		t.Fatalf("parse JWT claims: %v", err)
	}
	return claims.Sub
}

// Apple's push service refuses a sub that is not a mailto: or https URL, so the
// configured subscriber must reach the JWT exactly once prefixed, never as
// "mailto:mailto:…".
func TestSendToUser_VAPIDSubClaim(t *testing.T) {
	tests := []struct{ subscriber, want string }{
		{"mailto:ops@agentrq.com", "mailto:ops@agentrq.com"},
		{"MAILTO: ops@agentrq.com ", "mailto:ops@agentrq.com"},
		{"ops@agentrq.com", "mailto:ops@agentrq.com"},
		{"https://agentrq.com", "https://agentrq.com"},
		{"", "mailto:hi@example.com"},
		{"mailto:", "mailto:hi@example.com"},
	}
	for _, tt := range tests {
		t.Run(tt.subscriber, func(t *testing.T) {
			var got string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got = vapidSub(t, r.Header.Get("Authorization"))
				w.WriteHeader(http.StatusCreated)
			}))
			defer srv.Close()

			c, mockRepo := newPushTestController(t)
			c.cfg.Subscriber = tt.subscriber
			p256dh, auth := newTestSubscriptionKeys(t)
			mockRepo.EXPECT().
				ListPushSubscriptionsByUserAndWorkspace(gomock.Any(), int64(7), int64(3)).
				Return([]model.PushSubscription{{Endpoint: srv.URL, P256dh: p256dh, Auth: auth}}, nil)

			c.sendToUser(context.Background(), 7, 3, 0, PushTypeTaskCreate, pushPayload{Title: "hi"})
			if got != tt.want {
				t.Errorf("sub = %q, want %q", got, tt.want)
			}
		})
	}
}

// A refusal other than 404/410 keeps the subscription and is logged with the
// push service's reason, or a broken setup fails without a trace.
func TestSendToUser_LogsRefusal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"reason":"BadJwtToken"}`))
	}))
	defer srv.Close()

	var logs bytes.Buffer
	prev := zlog.Logger
	zlog.Logger = zerolog.New(&logs)
	defer func() { zlog.Logger = prev }()

	c, mockRepo := newPushTestController(t)
	p256dh, auth := newTestSubscriptionKeys(t)
	mockRepo.EXPECT().
		ListPushSubscriptionsByUserAndWorkspace(gomock.Any(), int64(7), int64(3)).
		Return([]model.PushSubscription{{Endpoint: srv.URL, P256dh: p256dh, Auth: auth}}, nil)

	c.sendToUser(context.Background(), 7, 3, 0, PushTypeTaskCreate, pushPayload{Title: "hi"})

	out := logs.String()
	for _, want := range []string{`"status":403`, `BadJwtToken`, "push service refused notification"} {
		if !strings.Contains(out, want) {
			t.Errorf("log %q does not contain %q", out, want)
		}
	}
}

// An endpoint lets its holder send to the browser: a line about a failed or
// refused send names its host only.
func TestSendToUser_LogsNoEndpoint(t *testing.T) {
	refusing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer refusing.Close()
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()

	for name, host := range map[string]string{"refused": refusing.URL, "unreachable": gone.URL} {
		t.Run(name, func(t *testing.T) {
			var logs bytes.Buffer
			prev := zlog.Logger
			zlog.Logger = zerolog.New(&logs)
			defer func() { zlog.Logger = prev }()

			c, mockRepo := newPushTestController(t)
			p256dh, auth := newTestSubscriptionKeys(t)
			mockRepo.EXPECT().
				ListPushSubscriptionsByUserAndWorkspace(gomock.Any(), int64(7), int64(3)).
				Return([]model.PushSubscription{{Endpoint: host + "/send/kept-out", P256dh: p256dh, Auth: auth}}, nil)

			c.sendToUser(context.Background(), 7, 3, 0, PushTypeTaskCreate, pushPayload{Title: "hi"})

			out := logs.String()
			if strings.Contains(out, "kept-out") || !strings.Contains(out, `"endpoint":"`+host+`"`) {
				t.Errorf("log = %s", out)
			}
		})
	}
}

// ── processEvent ─────────────────────────────────────────────────────────────

// allTriggers turns on every Event Trigger push follows.
var allTriggers = []byte(`{"TaskCreated":true,"TaskStatusUpdated":true,"TaskReceivedMessage":true,"AgentNeedsInput":true,"Channels":["email"]}`)

func TestProcessEvent_WorkspaceNotFound(t *testing.T) {
	c, mockRepo, _ := newTestController(t, Config{VAPIDPublicKey: "pub", VAPIDPrivateKey: "priv"})
	mockRepo.EXPECT().
		SystemGetWorkspace(gomock.Any(), int64(99)).
		Return(model.Workspace{}, errors.New("not found"))

	// Should return silently — no panic, no further repo calls.
	c.processEvent(context.Background(), entity.CRUDEvent{
		WorkspaceID:  99,
		ResourceType: entity.ResourceTask,
		ResourceID:   1,
		Action:       entity.ActionTaskCreate,
		Actor:        entity.ActorAgent,
	})
}

func TestProcessEvent_TaskCreate_HumanActor_NoNotification(t *testing.T) {
	c, mockRepo, _ := newTestController(t, Config{VAPIDPublicKey: "pub", VAPIDPrivateKey: "priv"})
	mockRepo.EXPECT().
		SystemGetWorkspace(gomock.Any(), int64(10)).
		Return(model.Workspace{ID: 10, UserID: 1, Name: "ws"}, nil)
	mockRepo.EXPECT().
		SystemGetTask(gomock.Any(), int64(5)).
		Return(model.Task{ID: 5, Title: "Fix bug"}, nil)
	// ListPushSubscriptions must NOT be called for human-actor events

	c.processEvent(context.Background(), entity.CRUDEvent{
		WorkspaceID:  10,
		ResourceType: entity.ResourceTask,
		ResourceID:   5,
		Action:       entity.ActionTaskCreate,
		Actor:        entity.ActorHuman,
	})
}

func TestProcessEvent_TaskCreate_AgentActor(t *testing.T) {
	c, mockRepo, _ := newTestController(t, Config{VAPIDPublicKey: "pub", VAPIDPrivateKey: "priv"})
	mockRepo.EXPECT().
		SystemGetWorkspace(gomock.Any(), int64(10)).
		Return(model.Workspace{ID: 10, UserID: 1, Name: "ws", NotificationSettings: allTriggers}, nil)
	mockRepo.EXPECT().
		SystemGetTask(gomock.Any(), int64(5)).
		Return(model.Task{ID: 5, Title: "Fix bug"}, nil)
	mockRepo.EXPECT().
		ListPushSubscriptionsByUserAndWorkspace(gomock.Any(), int64(1), int64(10)).
		Return([]model.PushSubscription{}, nil)

	c.processEvent(context.Background(), entity.CRUDEvent{
		WorkspaceID:  10,
		ResourceType: entity.ResourceTask,
		ResourceID:   5,
		Action:       entity.ActionTaskCreate,
		Actor:        entity.ActorAgent,
	})
}

func TestProcessEvent_TaskUpdate_AgentActor(t *testing.T) {
	c, mockRepo, _ := newTestController(t, Config{VAPIDPublicKey: "pub", VAPIDPrivateKey: "priv"})
	mockRepo.EXPECT().
		SystemGetWorkspace(gomock.Any(), int64(10)).
		Return(model.Workspace{ID: 10, UserID: 1, Name: "ws", NotificationSettings: allTriggers}, nil)
	mockRepo.EXPECT().
		SystemGetTask(gomock.Any(), int64(5)).
		Return(model.Task{ID: 5, Title: "Fix bug", Status: "completed"}, nil)
	mockRepo.EXPECT().
		ListPushSubscriptionsByUserAndWorkspace(gomock.Any(), int64(1), int64(10)).
		Return([]model.PushSubscription{}, nil)

	c.processEvent(context.Background(), entity.CRUDEvent{
		WorkspaceID:  10,
		ResourceType: entity.ResourceTask,
		ResourceID:   5,
		Action:       entity.ActionTaskUpdate,
		Actor:        entity.ActorAgent,

		StatusChanged: true,
	})
}

// An agent's edit of a task is an update that changed no status: gomock fails
// the test if the subscriptions are listed.
func TestProcessEvent_TaskUpdate_SameStatus_NoNotification(t *testing.T) {
	c, mockRepo, _ := newTestController(t, Config{VAPIDPublicKey: "pub", VAPIDPrivateKey: "priv"})
	mockRepo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(10)).
		Return(model.Workspace{ID: 10, UserID: 1, Name: "ws", NotificationSettings: allTriggers}, nil)
	mockRepo.EXPECT().SystemGetTask(gomock.Any(), int64(5)).Return(model.Task{ID: 5, Title: "Fix bug"}, nil)
	c.processEvent(context.Background(), entity.CRUDEvent{WorkspaceID: 10, ResourceType: entity.ResourceTask, ResourceID: 5, Action: entity.ActionTaskUpdate, Actor: entity.ActorAgent})
}

// A completion raises ActionTaskUpdate as well, which already notifies: the
// complete event must send nothing, or every completion arrives twice. gomock
// fails the test if the subscriptions are listed.
func TestProcessEvent_TaskComplete_NoSecondNotification(t *testing.T) {
	c, mockRepo, _ := newTestController(t, Config{VAPIDPublicKey: "pub", VAPIDPrivateKey: "priv"})
	mockRepo.EXPECT().
		SystemGetWorkspace(gomock.Any(), int64(10)).
		Return(model.Workspace{ID: 10, UserID: 1, Name: "ws"}, nil)
	mockRepo.EXPECT().
		SystemGetTask(gomock.Any(), int64(5)).
		Return(model.Task{ID: 5, Title: "Fix bug", Status: "completed"}, nil)

	c.processEvent(context.Background(), entity.CRUDEvent{
		WorkspaceID:  10,
		ResourceType: entity.ResourceTask,
		ResourceID:   5,
		Action:       entity.ActionTaskComplete,
		Actor:        entity.ActorAgent,
	})
}

func TestProcessEvent_MessageCreate_AgentSender(t *testing.T) {
	c, mockRepo, _ := newTestController(t, Config{VAPIDPublicKey: "pub", VAPIDPrivateKey: "priv"})
	mockRepo.EXPECT().
		SystemGetWorkspace(gomock.Any(), int64(10)).
		Return(model.Workspace{ID: 10, UserID: 1, Name: "ws", NotificationSettings: allTriggers}, nil)
	mockRepo.EXPECT().
		SystemGetMessage(gomock.Any(), int64(20)).
		Return(model.Message{ID: 20, TaskID: 5, Sender: "agent", Text: "Done!"}, nil)
	mockRepo.EXPECT().
		SystemGetTask(gomock.Any(), int64(5)).
		Return(model.Task{ID: 5, Title: "Fix bug"}, nil)
	mockRepo.EXPECT().
		ListPushSubscriptionsByUserAndWorkspace(gomock.Any(), int64(1), int64(10)).
		Return([]model.PushSubscription{}, nil)

	c.processEvent(context.Background(), entity.CRUDEvent{
		WorkspaceID:  10,
		ResourceType: entity.ResourceMessage,
		ResourceID:   20,
		Action:       entity.ActionMessageCreate,
		Actor:        entity.ActorAgent,
	})
}

func TestProcessEvent_MessageCreate_AgentTelemetry_NoNotification(t *testing.T) {
	for _, kind := range []string{"agent_thought", "agent_plan", "agent_usage"} {
		t.Run(kind, func(t *testing.T) {
			c, mockRepo, _ := newTestController(t, Config{VAPIDPublicKey: "pub", VAPIDPrivateKey: "priv"})
			mockRepo.EXPECT().
				SystemGetWorkspace(gomock.Any(), int64(10)).
				Return(model.Workspace{ID: 10, UserID: 1, Name: "ws"}, nil)
			mockRepo.EXPECT().
				SystemGetMessage(gomock.Any(), int64(20)).
				Return(model.Message{ID: 20, TaskID: 5, Sender: "agent", Text: "hmm", Metadata: []byte(`{"type":"` + kind + `"}`)}, nil)
			// ListPushSubscriptions must NOT be called for agent telemetry

			c.processEvent(context.Background(), entity.CRUDEvent{
				WorkspaceID:  10,
				ResourceType: entity.ResourceMessage,
				ResourceID:   20,
				Action:       entity.ActionMessageCreate,
				Actor:        entity.ActorAgent,
			})
		})
	}
}

func TestProcessEvent_MessageCreate_AgentNoticeOrOtherMetadata_Notifies(t *testing.T) {
	for _, metadata := range []string{`{"type":"agent_notice"}`, `not json`} {
		t.Run(metadata, func(t *testing.T) {
			c, mockRepo, _ := newTestController(t, Config{VAPIDPublicKey: "pub", VAPIDPrivateKey: "priv"})
			mockRepo.EXPECT().
				SystemGetWorkspace(gomock.Any(), int64(10)).
				Return(model.Workspace{ID: 10, UserID: 1, Name: "ws", NotificationSettings: allTriggers}, nil)
			mockRepo.EXPECT().
				SystemGetMessage(gomock.Any(), int64(20)).
				Return(model.Message{ID: 20, TaskID: 5, Sender: "agent", Text: "rate limited", Metadata: []byte(metadata)}, nil)
			mockRepo.EXPECT().
				SystemGetTask(gomock.Any(), int64(5)).
				Return(model.Task{ID: 5, Title: "Fix bug"}, nil)
			mockRepo.EXPECT().
				ListPushSubscriptionsByUserAndWorkspace(gomock.Any(), int64(1), int64(10)).
				Return([]model.PushSubscription{}, nil)

			c.processEvent(context.Background(), entity.CRUDEvent{
				WorkspaceID:  10,
				ResourceType: entity.ResourceMessage,
				ResourceID:   20,
				Action:       entity.ActionMessageCreate,
				Actor:        entity.ActorAgent,
			})
		})
	}
}

func TestProcessEvent_MessageCreate_HumanSender_NoNotification(t *testing.T) {
	c, mockRepo, _ := newTestController(t, Config{VAPIDPublicKey: "pub", VAPIDPrivateKey: "priv"})
	mockRepo.EXPECT().
		SystemGetWorkspace(gomock.Any(), int64(10)).
		Return(model.Workspace{ID: 10, UserID: 1, Name: "ws"}, nil)
	mockRepo.EXPECT().
		SystemGetMessage(gomock.Any(), int64(20)).
		Return(model.Message{ID: 20, TaskID: 5, Sender: "human", Text: "Please do X"}, nil)
	// ListPushSubscriptions must NOT be called for human messages

	c.processEvent(context.Background(), entity.CRUDEvent{
		WorkspaceID:  10,
		ResourceType: entity.ResourceMessage,
		ResourceID:   20,
		Action:       entity.ActionMessageCreate,
		Actor:        entity.ActorHuman,
	})
}

func TestProcessEvent_TypeFiltering_SkipsNonMatchingSub(t *testing.T) {
	c, mockRepo, _ := newTestController(t, Config{VAPIDPublicKey: "pub", VAPIDPrivateKey: "priv"})
	mockRepo.EXPECT().
		SystemGetWorkspace(gomock.Any(), int64(10)).
		Return(model.Workspace{ID: 10, UserID: 1, Name: "ws", NotificationSettings: allTriggers}, nil)
	mockRepo.EXPECT().
		SystemGetTask(gomock.Any(), int64(5)).
		Return(model.Task{ID: 5, Title: "Fix bug"}, nil)
	// Subscription only allows message_create — task_create should be filtered out,
	// so no HTTP push is attempted (no crash expected with this fake endpoint).
	mockRepo.EXPECT().
		ListPushSubscriptionsByUserAndWorkspace(gomock.Any(), int64(1), int64(10)).
		Return([]model.PushSubscription{
			{Endpoint: "https://push.example.com/sub", P256dh: "key", Auth: "auth", Types: PushTypeMessageCreate},
		}, nil)

	c.processEvent(context.Background(), entity.CRUDEvent{
		WorkspaceID:  10,
		ResourceType: entity.ResourceTask,
		ResourceID:   5,
		Action:       entity.ActionTaskCreate,
		Actor:        entity.ActorAgent,
	})
}

func TestProcessEvent_Fork_FallsBackToParentSubscriptions(t *testing.T) {
	c, mockRepo, _ := newTestController(t, Config{VAPIDPublicKey: "pub", VAPIDPrivateKey: "priv"})
	mockRepo.EXPECT().
		SystemGetWorkspace(gomock.Any(), int64(10)).
		Return(model.Workspace{ID: 10, UserID: 1, Name: "fork", ForkOfID: 4, NotificationSettings: allTriggers}, nil)
	mockRepo.EXPECT().
		SystemGetTask(gomock.Any(), int64(5)).
		Return(model.Task{ID: 5, Title: "Fix bug"}, nil)
	gomock.InOrder(
		mockRepo.EXPECT().
			ListPushSubscriptionsByUserAndWorkspace(gomock.Any(), int64(1), int64(10)).
			Return([]model.PushSubscription{}, nil),
		mockRepo.EXPECT().
			ListPushSubscriptionsByUserAndWorkspace(gomock.Any(), int64(1), int64(4)).
			Return([]model.PushSubscription{}, nil),
	)

	c.processEvent(context.Background(), entity.CRUDEvent{
		WorkspaceID:  10,
		ResourceType: entity.ResourceTask,
		ResourceID:   5,
		Action:       entity.ActionTaskCreate,
		Actor:        entity.ActorAgent,
	})
}

func TestSendToUser_FallbackListError(t *testing.T) {
	c, mockRepo, _ := newTestController(t, Config{VAPIDPublicKey: "pub", VAPIDPrivateKey: "priv"})
	mockRepo.EXPECT().
		ListPushSubscriptionsByUserAndWorkspace(gomock.Any(), int64(1), int64(10)).
		Return(nil, nil)
	mockRepo.EXPECT().
		ListPushSubscriptionsByUserAndWorkspace(gomock.Any(), int64(1), int64(4)).
		Return(nil, errors.New("boom"))

	c.sendToUser(context.Background(), 1, 10, 4, PushTypeTaskCreate, pushPayload{Title: "hi"})
}

// ── An agent waiting on a person ─────────────────────────────────────────────

func askingEvent() entity.CRUDEvent {
	return entity.CRUDEvent{WorkspaceID: 10, ResourceType: entity.ResourceSession, ResourceID: 9, Action: entity.ActionSessionAsking, Actor: entity.ActorAgent}
}

// The agent's question on its terminal is pushed when the workspace asks for
// it, whether or not the agent's task can be read.
func TestProcessEvent_AgentAsking_Notifies(t *testing.T) {
	for name, tasks := range map[string]func() (map[int64]int64, error){
		"with a task": func() (map[int64]int64, error) { return map[int64]int64{10: 5}, nil },
		"failed read": func() (map[int64]int64, error) { return nil, errors.New("down") },
	} {
		t.Run(name, func(t *testing.T) {
			c, mockRepo, _ := newTestController(t, Config{VAPIDPublicKey: "pub", VAPIDPrivateKey: "priv"})
			mockRepo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(10)).
				Return(model.Workspace{ID: 10, UserID: 1, Name: "ws", NotificationSettings: []byte(`{"AgentNeedsInput":true}`)}, nil)
			mockRepo.EXPECT().LatestOngoingAgentTasks(gomock.Any(), int64(1)).DoAndReturn(func(context.Context, int64) (map[int64]int64, error) { return tasks() })
			mockRepo.EXPECT().ListPushSubscriptionsByUserAndWorkspace(gomock.Any(), int64(1), int64(10)).Return([]model.PushSubscription{}, nil)
			c.processEvent(context.Background(), askingEvent())
		})
	}
}

// With the setting off, unset or unreadable, or for another session action,
// nothing is pushed: no subscription is even read.
func TestProcessEvent_AgentAsking_NotWanted(t *testing.T) {
	for name, settings := range map[string]string{"off": `{"TaskCreated":true}`, "unset": ``, "unreadable": `{`} {
		t.Run(name, func(t *testing.T) {
			c, mockRepo, _ := newTestController(t, Config{VAPIDPublicKey: "pub", VAPIDPrivateKey: "priv"})
			mockRepo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(10)).
				Return(model.Workspace{ID: 10, UserID: 1, NotificationSettings: []byte(settings)}, nil)
			c.processEvent(context.Background(), askingEvent())
		})
	}
	t.Run("another session action", func(t *testing.T) {
		c, mockRepo, _ := newTestController(t, Config{VAPIDPublicKey: "pub", VAPIDPrivateKey: "priv"})
		mockRepo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(10)).
			Return(model.Workspace{ID: 10, UserID: 1, NotificationSettings: []byte(`{"AgentNeedsInput":true}`)}, nil)
		ev := askingEvent()
		ev.Action = entity.ActionMachineSessionClose
		c.processEvent(context.Background(), ev)
	})
}

// The push opens the agent's task, or its workspace when it has none, under
// the base path, and one session's question replaces its last.
func TestAgentAskingPayload(t *testing.T) {
	ws := monoflake.ID(10).String()
	p := agentAskingPayload("/app", "Ops", ws, 5, 9)
	want := pushPayload{Title: "Agent needs you", Body: "Ops: a question is waiting in the terminal",
		URL: "/app/workspaces/" + ws + "/tasks/" + monoflake.ID(5).String(), Tag: "agent-asking-9"}
	if p != want {
		t.Errorf("payload = %+v, want %+v", p, want)
	}
	if p := agentAskingPayload("", "Ops", ws, 0, 9); p.URL != "/workspaces/"+ws {
		t.Errorf("url = %q, want the workspace", p.URL)
	}
}

// ── The workspace's Event Triggers ───────────────────────────────────────────

// An agent's task change is not pushed when its trigger is off, or the
// workspace's triggers are unset or unreadable: no subscription is read.
func TestProcessEvent_Task_TriggerOff_NoNotification(t *testing.T) {
	for name, tc := range map[string]struct {
		action   entity.Action
		settings string
	}{
		"create, trigger off": {entity.ActionTaskCreate, `{"TaskStatusUpdated":true,"TaskReceivedMessage":true,"AgentNeedsInput":true}`},
		"update, trigger off": {entity.ActionTaskUpdate, `{"TaskCreated":true,"TaskReceivedMessage":true,"AgentNeedsInput":true}`},
		"create, unset":       {entity.ActionTaskCreate, ``},
		"update, unreadable":  {entity.ActionTaskUpdate, `{`},
		"create, wrong type":  {entity.ActionTaskCreate, `{"TaskCreated":"yes"}`},
	} {
		t.Run(name, func(t *testing.T) {
			c, mockRepo, _ := newTestController(t, Config{VAPIDPublicKey: "pub", VAPIDPrivateKey: "priv"})
			mockRepo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(10)).
				Return(model.Workspace{ID: 10, UserID: 1, Name: "ws", NotificationSettings: []byte(tc.settings)}, nil)
			mockRepo.EXPECT().SystemGetTask(gomock.Any(), int64(5)).Return(model.Task{ID: 5, Title: "Fix bug"}, nil)
			c.processEvent(context.Background(), entity.CRUDEvent{WorkspaceID: 10, ResourceType: entity.ResourceTask, ResourceID: 5, Action: tc.action, Actor: entity.ActorAgent, StatusChanged: true})
		})
	}
}

func messageEvent() entity.CRUDEvent {
	return entity.CRUDEvent{WorkspaceID: 10, ResourceType: entity.ResourceMessage, ResourceID: 20, Action: entity.ActionMessageCreate, Actor: entity.ActorAgent}
}

// With New Message off, an agent's reply is not pushed, nor is its approval
// request unless Agent Needs You is on.
func TestProcessEvent_Message_TriggerOff_NoNotification(t *testing.T) {
	for name, tc := range map[string]struct{ settings, metadata string }{
		"reply":                     {`{"TaskCreated":true,"TaskStatusUpdated":true,"AgentNeedsInput":true}`, ``},
		"approval, needs input off": {`{"TaskCreated":true,"TaskStatusUpdated":true}`, `{"type":"permission_request"}`},
	} {
		t.Run(name, func(t *testing.T) {
			c, mockRepo, _ := newTestController(t, Config{VAPIDPublicKey: "pub", VAPIDPrivateKey: "priv"})
			mockRepo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(10)).
				Return(model.Workspace{ID: 10, UserID: 1, Name: "ws", NotificationSettings: []byte(tc.settings)}, nil)
			mockRepo.EXPECT().SystemGetMessage(gomock.Any(), int64(20)).
				Return(model.Message{ID: 20, TaskID: 5, Sender: "agent", Text: "May I run ls?", Metadata: []byte(tc.metadata)}, nil)
			c.processEvent(context.Background(), messageEvent())
		})
	}
}

// An approval request is the agent needing you: Agent Needs You alone pushes
// it, as it emails it.
func TestProcessEvent_PermissionRequest_AgentNeedsInput_Notifies(t *testing.T) {
	c, mockRepo, _ := newTestController(t, Config{VAPIDPublicKey: "pub", VAPIDPrivateKey: "priv"})
	mockRepo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(10)).
		Return(model.Workspace{ID: 10, UserID: 1, Name: "ws", NotificationSettings: []byte(`{"AgentNeedsInput":true}`)}, nil)
	mockRepo.EXPECT().SystemGetMessage(gomock.Any(), int64(20)).
		Return(model.Message{ID: 20, TaskID: 5, Sender: "agent", Text: "May I run ls?", Metadata: []byte(`{"type":"permission_request"}`)}, nil)
	mockRepo.EXPECT().SystemGetTask(gomock.Any(), int64(5)).Return(model.Task{ID: 5, Title: "Fix bug"}, nil)
	mockRepo.EXPECT().ListPushSubscriptionsByUserAndWorkspace(gomock.Any(), int64(1), int64(10)).Return([]model.PushSubscription{}, nil)
	c.processEvent(context.Background(), messageEvent())
}

// The push of an approval names the tool and says where its input is: the
// agent's description could be taken for what will run.
func TestReplyPayload_PermissionRequest(t *testing.T) {
	m := model.Message{ID: 20, Text: "Lists files", Metadata: []byte(`{"type":"permission_request","toolName":"Bash","description":"Lists files"}`)}
	got := replyPayload("", "w", model.Task{ID: 5, Title: "Fix bug"}, m)
	want := pushPayload{Title: "Approval needed: Fix bug", Body: "The agent asks to use Bash. Open the task to see what will run.", URL: got.URL, Tag: "reply-20"}
	if got != want || !strings.HasSuffix(got.URL, "/tasks/"+monoflake.ID(5).String()) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// The triggers are read from the settings as the workspace stores them.
func TestEventTriggers(t *testing.T) {
	got := eventTriggers(model.Workspace{NotificationSettings: allTriggers})
	if got != (pushTriggers{TaskCreated: true, TaskStatusUpdated: true, TaskReceivedMessage: true, AgentNeedsInput: true}) {
		t.Fatalf("eventTriggers = %+v", got)
	}
	b, _ := json.Marshal(entity.NotificationSettings{TaskReceivedMessage: true})
	if got := eventTriggers(model.Workspace{NotificationSettings: b}); got != (pushTriggers{TaskReceivedMessage: true}) {
		t.Fatalf("eventTriggers(stored) = %+v", got)
	}
}

// A browser's User-Agent is cut to its column: in-app browsers send longer.
func TestSaveSubscription_LongUserAgentFits(t *testing.T) {
	c, mockRepo, mockIDGen := newTestController(t, Config{})
	mockIDGen.EXPECT().NextID().Return(int64(1))
	mockRepo.EXPECT().SavePushSubscription(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, sub model.PushSubscription) error {
			if n := utf8.RuneCountInString(sub.UserAgent); n != 255 {
				t.Errorf("user agent is %d characters, want 255", n)
			}
			return nil
		},
	)
	if err := c.SaveSubscription(context.Background(), entity.SavePushSubscriptionRequest{
		UserID: 1, WorkspaceID: 10, Endpoint: "https://push.example.com/sub", P256dh: "key", Auth: "auth",
		UserAgent: strings.Repeat("ü", 400),
	}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// A push shows on a locked phone: nothing the tool is given is in it.
func TestReplyPayload_PermissionRequestShowsNoInput(t *testing.T) {
	m := model.Message{Metadata: []byte(`{"type":"permission_request","toolName":"Bash","inputPreview":"{\\"command\\":\\"curl -u me:hunter2 https://x/storage/artifacts/ab\\"}"}`)}
	if got := replyPayload("", "w", model.Task{ID: 5}, m).Body; strings.Contains(got, "hunter2") || strings.Contains(got, "artifacts") {
		t.Errorf("the input is in the push: %q", got)
	}
}

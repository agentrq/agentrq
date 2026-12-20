// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package push

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// Deleting a subscription its push service says is gone is audited as the
// server's own work for its owner, without the endpoint; a delete that failed
// is not.
func TestPruningADeadSubscriptionIsAudited(t *testing.T) {
	for name, deleteErr := range map[string]error{"deleted": nil, "not deleted": errors.New("database unavailable")} {
		t.Run(name, func(t *testing.T) {
			old := zlog.Logger
			t.Cleanup(func() { zlog.Logger = old })
			var buf bytes.Buffer
			zlog.Logger = zerolog.New(&buf)

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusGone)
			}))
			defer srv.Close()
			c, repo := newPushTestController(t)
			p256dh, auth := newTestSubscriptionKeys(t)
			repo.EXPECT().ListPushSubscriptionsByUserAndWorkspace(gomock.Any(), int64(7), int64(3)).
				Return([]model.PushSubscription{{ID: 11, Endpoint: srv.URL, P256dh: p256dh, Auth: auth, Types: PushTypeTaskCreate}}, nil)
			repo.EXPECT().DeletePushSubscription(gomock.Any(), int64(7), srv.URL).Return(deleteErr)

			c.sendToUser(context.Background(), 7, 3, 0, PushTypeTaskCreate, pushPayload{Title: "hi", Body: "body"})

			var lines []map[string]any
			sc := bufio.NewScanner(bytes.NewReader(buf.Bytes()))
			for sc.Scan() {
				var l map[string]any
				if json.Unmarshal(sc.Bytes(), &l) == nil && l["audit"] == float64(1) {
					lines = append(lines, l)
					if strings.Contains(sc.Text(), srv.URL) {
						t.Errorf("the endpoint reached the log: %s", sc.Text())
					}
				}
			}
			if deleteErr != nil {
				if len(lines) != 0 {
					t.Errorf("lines %v", lines)
				}
				return
			}
			want := map[string]any{"action": "workspace.push.unsubscribe", "outcome": "success", "actor": "system", "request_source": "internal",
				"user_id": monoflake.ID(7).String(), "push_subscription_id": monoflake.ID(11).String(), "cause": "gone", "status": float64(410)}
			if len(lines) != 1 {
				t.Fatalf("lines %v", lines)
			}
			for k, v := range want {
				if lines[0][k] != v {
					t.Errorf("%s = %v, want %v", k, lines[0][k], v)
				}
			}
		})
	}
}

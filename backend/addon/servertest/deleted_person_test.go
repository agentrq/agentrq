// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon/addontest"
)

// sharedDatabase is the config of a new database two servers can be on.
func sharedDatabase(t *testing.T, onPostgres bool) map[string]string {
	t.Helper()
	if onPostgres {
		return map[string]string{"postgres": "enabled: true\ndsn: " + (&Server{t: t}).newPostgres()}
	}
	return map[string]string{"sqlite": "dsn: file:" + filepath.Join(t.TempDir(), "shared.db") + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_txlock=immediate"}
}

// Deleting a person closes the socket they hold, on the server that deletes
// them and at once on another one with the same database. The socket is the
// extension's, on their own account: none opens on another's.
func TestADeletedPersonsSocketEnds(t *testing.T) {
	const person = int64(5)
	for _, onPostgres := range []bool{false, true} {
		for _, servers := range []int{1, 2} {
			t.Run(fmt.Sprintf("postgres=%v/servers=%d", onPostgres, servers), func(t *testing.T) {
				options := Options{AddOns: keeping(addontest.SignInAddOn()), Config: sharedDatabase(t, onPostgres)}
				deletes := Start(t, options)
				holds := deletes
				if servers == 2 {
					holds = Start(t, options)
				}
				deletes.AddUser(person, "Pat")
				srv := httptest.NewServer(holds)
				t.Cleanup(srv.Close)

				ticket, err := holds.tokens.CreateBrowserTicket(monoflake.ID(person).String(), monoflake.ID(person).String())
				holds.must(err)
				ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/api/v1/browser/connect?browser=b&ticket="+url.QueryEscape(ticket),
					http.Header{"Host": {strings.TrimPrefix(Origin, "http://")}})
				holds.must(err)
				t.Cleanup(func() { ws.Close() })
				_ = ws.SetReadDeadline(time.Now().Add(10 * time.Second))
				if _, _, err := ws.ReadMessage(); err != nil {
					t.Fatalf("the list of shares: %v", err)
				}

				if code, body := deletes.Call(person, http.MethodDelete, "/account", `{"confirmation":"DELETE ALL MY DATA"}`); code != http.StatusNoContent {
					t.Fatalf("deleting the person: %d %s", code, body)
				}
				_, _, err = ws.ReadMessage()
				var timeout net.Error
				if err == nil || errors.As(err, &timeout) && timeout.Timeout() {
					t.Fatalf("the deleted person's socket stays open: %v", err)
				}
			})
		}
	}
}

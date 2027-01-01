// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// closing is one account that closes when its channel is.
type closing struct{ closed chan struct{} }

func (c closing) Closed(int64) bool                                 { return false }
func (c closing) Notice(int64) *entity.AccountClosed                { return nil }
func (c closing) RefusesMethod(int64, string) *entity.AccountClosed { return nil }
func (c closing) Watch(_ context.Context, userID int64) <-chan struct{} {
	if userID != monoflake.IDFromBase62(listenUser).Int64() {
		return nil
	}
	return c.closed
}

// An app's open listen ends as its account closes, as the live events do.
func TestListen_EndsWhenItsAccountCloses(t *testing.T) {
	listeners := NewTaskListeners()
	t.Cleanup(listeners.Close)
	account := closing{closed: make(chan struct{})}
	s := newServer(&listenCrud{owned: map[int64]bool{1: true}}, "https://agentrq.example", nil, listeners, AddOns{})
	s.setClosed(account)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.Handler().ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), "user_id", listenUser)))
	}))
	t.Cleanup(srv.Close)
	ls := openListen(t, srv, 9, taskURI(1, 10))
	ls.next(t)

	close(account.closed)
	if res := ls.next(t); res["id"] != float64(9) {
		t.Fatalf("expected the listen's result, got %v", res)
	}
	select {
	case msg, open := <-ls.messages:
		if open {
			t.Errorf("unexpected message after the result: %v", msg)
		}
	case <-time.After(5 * time.Second):
		t.Error("the stream stayed open")
	}
}

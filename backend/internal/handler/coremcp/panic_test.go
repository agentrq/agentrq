// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/dberr"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
	"github.com/agentrq/agentrq/backend/internal/service/recovery/recoverytest"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestAPanicTellingOfATaskIsRecovered(t *testing.T) {
	l := &TaskListeners{held: map[string]int{taskURI(1, 2): 1}} // no server to tell
	recoverytest.Want(t, "coremcp: telling listens a task changed", func() {
		l.notify(taskChange{workspaceID: 1, taskID: 2})
	})
}

// A listen whose check of its launch panics is ended: nothing would check it.
func TestAPanicCheckingAListenEndsIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &WorkspaceServer{listeners: NewTaskListeners()} // no crud to ask
		var ended atomic.Bool
		recoverytest.Want(t, "coremcp: checking a listen", func() {
			go func() {
				_, _ = s.listen(fromTheFork(), "subscriptions/listen", &mcp.SubscriptionsListenRequest{}, waitForTheEnd)
				ended.Store(true)
			}()
			time.Sleep(listenCheckEvery + time.Second)
			synctest.Wait()
		})
		if !ended.Load() {
			t.Error("the listen is still open")
		}
	})
}

// The database's own error names the server's insides, so an agent reads a
// plain line instead, which says whether the same could work again.
func TestAToolFailureInTheDatabaseIsToldPlainly(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{
		{&pgconn.PgError{Message: `relation "tasks" does not exist`, Code: "42P01"}, dberr.ErrFailed.Error()},
		{&pgconn.PgError{Message: "value too long for type character varying(255)", Code: "22001"}, dberr.ErrRefused.Error()},
		{entity.ErrNotFound, entity.ErrNotFound.Error()},
	} {
		res := errorResponse(fmt.Errorf("list: %w", c.err))
		got := res.Content[0].(*mcp.TextContent).Text
		if c.err == entity.ErrNotFound {
			got = strings.TrimPrefix(got, "list: ")
		}
		if !res.IsError || got != c.want {
			t.Errorf("%v: answer = %q", c.err, got)
		}
	}
}

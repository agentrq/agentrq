// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package authz

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

var who = auth.Identity{PersonID: monoflake.ID(5).String(), OrganizationID: 7, Email: "a@example.com"}

// Without an add-on nothing is asked and everything is allowed.
func TestNoAddOnAllowsEverything(t *testing.T) {
	c := New(nil, 0)
	if c != nil {
		t.Fatal("a checker without an add-on")
	}
	if ok, err := c.Ask(t.Context(), addon.AuthzRequest{}); !ok || err != nil {
		t.Errorf("asked: %v %v", ok, err)
	}
	if _, err := c.Allow(t.Context(), who, "a:read"); err != nil {
		t.Error(err)
	}
	also := make(chan struct{})
	if got := c.Watch(t.Context(), also, nil); got != (<-chan struct{})(also) {
		t.Error("watched without an add-on")
	}
}

// Each object is asked about in turn, and the first refused is answered.
func TestAllowAsksAboutEachObject(t *testing.T) {
	var asked []addon.AuthzRequest
	no := int64(0)
	c := New(&addon.Authz{Check: func(_ context.Context, r addon.AuthzRequest) (bool, error) {
		asked = append(asked, r)
		return r.ObjectID != no, nil
	}}, 0)
	workspace, machine := Object{Type: addon.ObjectWorkspace, ID: 1}, Object{Type: addon.ObjectMachine, ID: 2}
	if _, err := c.Allow(t.Context(), who, "a:read", workspace, machine); err != nil {
		t.Fatal(err)
	}
	want := []addon.AuthzRequest{
		{UserID: 5, AccountID: 5, OrganizationID: 7, Scope: "a:read", ObjectType: addon.ObjectWorkspace, ObjectID: 1},
		{UserID: 5, AccountID: 5, OrganizationID: 7, Scope: "a:read", ObjectType: addon.ObjectMachine, ObjectID: 2},
	}
	if !slices.Equal(asked, want) {
		t.Errorf("asked %+v", asked)
	}
	no = 2
	if refused, err := c.Allow(t.Context(), who, "a:read", workspace, machine); !errors.Is(err, ErrForbidden) || refused != machine {
		t.Errorf("answered %+v %v", refused, err)
	}
	// No object: asked once, about none.
	asked, no = nil, -1
	if _, err := c.Allow(t.Context(), who, "a:list"); err != nil || len(asked) != 1 || asked[0].ObjectType != "" || asked[0].ObjectID != 0 {
		t.Errorf("asked %+v %v", asked, err)
	}
	asked = nil
	if _, err := c.Allow(t.Context(), auth.Identity{Email: rootaccount.Email}, "a:list"); err != nil || len(asked) != 0 {
		t.Errorf("root was asked about: %+v %v", asked, err)
	}
}

// An add-on that fails, panics or hangs says neither yes nor no.
func TestAnUnansweredQuestionIsNoYes(t *testing.T) {
	for name, check := range map[string]func(context.Context, addon.AuthzRequest) (bool, error){
		"fails":  func(context.Context, addon.AuthzRequest) (bool, error) { return true, errors.New("down") },
		"panics": func(context.Context, addon.AuthzRequest) (bool, error) { panic("oh") },
		"hangs":  func(context.Context, addon.AuthzRequest) (bool, error) { select {} },
	} {
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		ok, err := New(&addon.Authz{Check: check}, 0).Ask(ctx, addon.AuthzRequest{})
		cancel()
		if ok || !errors.Is(err, ErrUnavailable) || errors.Is(err, ErrForbidden) {
			t.Errorf("one that %s: %v %v", name, ok, err)
		}
	}
}

// An open connection ends on a no, or with what else ends it, and not when
// the add-on only fails to answer.
func TestWatch(t *testing.T) {
	c := New(&addon.Authz{}, 0)
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		answer := error(nil)
		asked := 0
		closed := c.Watch(ctx, nil, func(context.Context) error { asked++; return answer })
		open := func(after string) {
			t.Helper()
			synctest.Wait()
			select {
			case <-closed:
				t.Fatalf("closed after %s", after)
			default:
			}
		}
		time.Sleep(recheckEvery - time.Second)
		open("less than the interval")
		if asked != 0 {
			t.Error("asked early")
		}
		time.Sleep(time.Second)
		open("a yes")
		answer = ErrUnavailable
		time.Sleep(recheckEvery)
		open("no answer")
		answer = ErrForbidden
		time.Sleep(recheckEvery)
		synctest.Wait()
		select {
		case <-closed:
		default:
			t.Error("still open after a no")
		}

		also := make(chan struct{})
		closed = c.Watch(ctx, also, func(context.Context) error { return nil })
		open("nothing")
		close(also)
		synctest.Wait()
		select {
		case <-closed:
		default:
			t.Error("still open after what else ends it")
		}

		// One whose connection ended is left alone.
		closed = c.Watch(ctx, nil, func(context.Context) error { return ErrForbidden })
		cancel()
		time.Sleep(2 * recheckEvery)
		open("its connection ended")
	})
}

// A refusal's audit line names who was refused, for what and about what.
func TestRefused(t *testing.T) {
	var log bytes.Buffer
	old := zlog.Logger
	zlog.Logger = zerolog.New(&log)
	t.Cleanup(func() { zlog.Logger = old })

	for o, about := range map[Object]string{
		{Type: addon.ObjectWorkspace, ID: 1}: `"object_type":"workspace","object_id":"` + monoflake.ID(1).String() + `"`,
		{}:                                   "",
	} {
		log.Reset()
		Refused(httptest.NewRequest(http.MethodGet, "/x", nil), audit.RequestSourceAPI, "u", "a", "a:read", o)
		got := log.String()
		if !strings.Contains(got, `"user_id":"u","account_id":"a","scope":"a:read"`) || !strings.Contains(got, about) ||
			strings.Contains(got, "object_") != (about != "") {
			t.Errorf("refusing %+v logged %s", o, got)
		}
	}
}

// A question not answered stops at its object.
func TestAllowStopsAtAnUnansweredQuestion(t *testing.T) {
	c := New(&addon.Authz{Check: func(context.Context, addon.AuthzRequest) (bool, error) { return false, errors.New("down") }}, 0)
	o := Object{Type: addon.ObjectWorkspace, ID: 1}
	if refused, err := c.Allow(t.Context(), who, "a:read", o, o); !errors.Is(err, ErrUnavailable) || refused != o {
		t.Errorf("answered %+v %v", refused, err)
	}
}

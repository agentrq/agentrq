// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentworkspace

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/audit"

	"github.com/agentrq/agentrq/backend/internal/controller/event"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	mock_repository "github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
)

// An event is the owner's, found by name, and fires with
// what the agent sent and the run its task belongs to; one the owner has not
// got fires nothing.
func TestPublishEvent(t *testing.T) {
	ctrl := gomock.NewController(t)
	repo := mock_repository.NewMockRepository(ctrl)
	var events fakeEvents
	c := New(Deps{Repo: repo, Events: &events}, memParent, memParent, monoflake.ID(memUser).String(), model.Workspace{})
	ctx := context.Background()
	faq := []entity.EventFAQ{{Q: "Which build?", A: "The nightly."}}

	repo.EXPECT().GetEventByName(ctx, "build.done", memUser).Return(model.Event{ID: 9, Name: "build.done"}, nil)
	if err := c.PublishEvent(ctx, "build.done", "green", faq, entity.WorkflowRun{WorkflowID: 4, Depth: 2}); err != nil {
		t.Fatal(err)
	}
	if want := []entity.EventPublishedPayload{{EventID: 9, Name: "build.done", Payload: "green", FAQ: faq, WorkflowID: 4, Depth: 2}}; !reflect.DeepEqual(events.got, want) {
		t.Errorf("published %+v, want %+v", events.got, want)
	}

	// What failed is told, without its cause: only an event that is not there
	// is worth no second try.
	again := `event "nope" could not be published and nothing was made of it; publish it again`
	for _, tc := range []struct {
		read, publish error
		want          string
	}{
		{read: base.ErrNotFound, want: `event "nope" not found`},
		{read: errRepo, want: again},
		{publish: errRepo, want: again},
		{publish: event.ErrUnknown, want: `event "nope" may have been published, but the database gave no answer: do not publish it again, ask the human to check whether its tasks are there`},
	} {
		repo.EXPECT().GetEventByName(ctx, "nope", memUser).Return(model.Event{ID: 9}, tc.read)
		events.err = tc.publish
		if err := c.PublishEvent(ctx, "nope", "", nil, entity.WorkflowRun{}); err == nil || err.Error() != tc.want {
			t.Errorf("read %v, publish %v: err = %v, want %q", tc.read, tc.publish, err, tc.want)
		}
	}
}

// fakeEvents keeps what is published, and refuses it with err.
type fakeEvents struct {
	got []entity.EventPublishedPayload
	err error
}

func (f *fakeEvents) Publish(ev entity.EventPublishedPayload) error {
	f.got = append(f.got, ev)
	return f.err
}

// Publishing is a run, not audited: it is logged with the account, the
// event, the workspace and, in a workflow, its run, so a workflow can be
// followed. Never its payload.
func TestPublishingAnEventIsLogged(t *testing.T) {
	old := log.Logger
	t.Cleanup(func() { log.Logger = old })
	ctrl := gomock.NewController(t)
	repo := mock_repository.NewMockRepository(ctrl)
	var events fakeEvents
	c := New(Deps{Repo: repo, Events: &events}, memParent, memParent, monoflake.ID(memUser).String(), model.Workspace{})
	repo.EXPECT().GetEventByName(gomock.Any(), "build.done", memUser).Return(model.Event{ID: 9, Name: "build.done"}, nil).Times(2)

	for name, tc := range map[string]struct {
		ctx      context.Context
		run      entity.WorkflowRun
		want     map[string]any
		noFields []string
	}{
		"by the workspace's agent, in a workflow": {
			ctx: audit.ContextWithClient(context.Background(), audit.Client{Actor: audit.ActorAgent, RequestSource: audit.RequestSourceMCP, UserID: "0agentuser"}),
			run: entity.WorkflowRun{WorkflowID: 4},
			want: map[string]any{"message": "[events] event published", "level": "debug", "audit": nil, "user_id": monoflake.ID(memUser).String(),
				"event_id": monoflake.ID(9).String(), "workspace_id": monoflake.ID(memParent).String(), "workflow_id": monoflake.ID(4).String()},
		},
		"with no client": {
			ctx:      context.Background(),
			want:     map[string]any{"message": "[events] event published", "audit": nil, "user_id": monoflake.ID(memUser).String()},
			noFields: []string{"workflow_id", "payload"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			var buf bytes.Buffer
			log.Logger = zerolog.New(&buf)
			if err := c.PublishEvent(tc.ctx, "build.done", "secret payload", nil, tc.run); err != nil {
				t.Fatal(err)
			}
			var line map[string]any
			if err := json.Unmarshal(buf.Bytes(), &line); err != nil {
				t.Fatalf("%q: %v", buf.String(), err)
			}
			for k, v := range tc.want {
				if line[k] != v {
					t.Errorf("%s = %v, want %v", k, line[k], v)
				}
			}
			for _, k := range tc.noFields {
				if _, ok := line[k]; ok {
					t.Errorf("line has %s: %s", k, buf.String())
				}
			}
			if bytes.Contains(buf.Bytes(), []byte("secret payload")) {
				t.Error("the payload reached the log")
			}
		})
	}
}

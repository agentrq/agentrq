// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addonevent

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
)

type bus struct{ seen []entity.CRUDEvent }

func (b *bus) Publish(_ context.Context, rq pubsub.PublishRequest) (*pubsub.PublishResponse, error) {
	if rq.PubSubID != entity.PubSubTopicCRUD {
		return nil, errors.New("not the crud topic")
	}
	b.seen = append(b.seen, rq.Event.(entity.CRUDEvent))
	return &pubsub.PublishResponse{}, nil
}

func TestPublish(t *testing.T) {
	b := &bus{}
	err := Publish(context.Background(), b, addon.Event{
		Type: "workspace.shared", WorkspaceID: 7, UserID: 3, Resource: "team", ResourceID: 9, Actor: "human", Origin: "api",
	})
	want := entity.CRUDEvent{Action: entity.ActionWorkspaceShare, WorkspaceID: 7, UserID: 3, ResourceType: entity.ResourceTeam,
		ResourceID: 9, Actor: entity.ActorHuman, Origin: entity.OriginAPI}
	if err != nil || len(b.seen) != 1 || !reflect.DeepEqual(b.seen[0], want) {
		t.Fatalf("published %+v, %v; want %+v", b.seen, err, want)
	}
	// Left out, the resource is none, the actor system and the origin the
	// server's own.
	b.seen = nil
	if err := Publish(context.Background(), b, addon.Event{Type: "workspace.shared", WorkspaceID: 7}); err != nil ||
		!reflect.DeepEqual(b.seen, []entity.CRUDEvent{{Action: entity.ActionWorkspaceShare, WorkspaceID: 7}}) {
		t.Errorf("a bare event published %+v, %v", b.seen, err)
	}
}

func TestPublishRefuses(t *testing.T) {
	for name, e := range map[string]addon.Event{
		"a type no add-on makes": {Type: "task.created"},
		"an unknown type":        {Type: "workspace.sharedd"},
		"an unknown resource":    {Type: "workspace.shared", Resource: "teams"},
		"an unknown actor":       {Type: "workspace.shared", Actor: "robot"},
		"an unknown origin":      {Type: "workspace.shared", Origin: "email"},
	} {
		b := &bus{}
		if err := Publish(context.Background(), b, e); !errors.Is(err, ErrNotEmittable) || len(b.seen) != 0 {
			t.Errorf("%s: %v, published %+v", name, err, b.seen)
		}
	}
}

// Every name Host.Events gives maps back to what it was read from.
func TestNamesRoundTrip(t *testing.T) {
	for r := entity.ResourceUser; r <= entity.ResourceAddOn; r++ {
		if got, ok := resourceNamed(r.String()); !ok || got != r {
			t.Errorf("resource %q is %d, %v", r.String(), got, ok)
		}
	}
	for _, a := range []entity.Actor{0, entity.ActorHuman, entity.ActorAgent, entity.ActorExtension, entity.ActorHook} {
		if got, ok := actorNamed(ActorName(a)); !ok || got != a {
			t.Errorf("actor %q is %d, %v", ActorName(a), got, ok)
		}
	}
	for o := entity.OriginInvalid; o <= entity.OriginSlack; o++ {
		if got, ok := originNamed(o.String()); !ok || got != o {
			t.Errorf("origin %q is %d, %v", o.String(), got, ok)
		}
	}
}

// What the add-on API says an add-on may emit is what Publish makes, and
// each is an event Host.Events sends.
func TestEmittableMatchesTheAPI(t *testing.T) {
	var sent []string
	for _, e := range addon.EventTypes() {
		sent = append(sent, e.Type)
	}
	var made []string
	for typ := range emitted {
		made = append(made, typ)
		if !slices.Contains(sent, typ) {
			t.Errorf("%s is emitted but not an event Host.Events sends", typ)
		}
	}
	got := addon.EmittableEventTypes()
	slices.Sort(made)
	slices.Sort(got)
	if !slices.Equal(got, made) {
		t.Errorf("addon.EmittableEventTypes is %v, Publish makes %v", got, made)
	}
}

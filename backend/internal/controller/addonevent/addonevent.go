// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package addonevent makes the events an add-on makes with Host.Emit. The
// server's own code that makes one of them goes through it too, so both
// make the very same event.
package addonevent

import (
	"context"
	"fmt"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
)

type err string

func (e err) Error() string { return string(e) }

// ErrNotEmittable refuses an event an add-on may not make.
const ErrNotEmittable err = "not an event an add-on makes"

// emitted are the actions of addon.EmittableEventTypes. Published on the
// bus as the server publishes its own, the event consumer, the hooks,
// telemetry and every add-on's Events take them alike.
var emitted = map[string]entity.Action{
	"workspace.shared": entity.ActionWorkspaceShare,
}

// Publisher is the bus.
type Publisher interface {
	Publish(ctx context.Context, req pubsub.PublishRequest) (*pubsub.PublishResponse, error)
}

// Publish publishes e on the bus; ErrNotEmittable, wrapped, for a type not
// emittable or a resource, actor or origin Host.Events does not name.
func Publish(ctx context.Context, p Publisher, e addon.Event) error {
	action, ok := emitted[e.Type]
	if !ok {
		return fmt.Errorf("%w: %q", ErrNotEmittable, e.Type)
	}
	res, ok := ResourceNamed(e.Resource)
	if !ok {
		return fmt.Errorf("%w: resource %q", ErrNotEmittable, e.Resource)
	}
	actor, ok := actorNamed(e.Actor)
	if !ok {
		return fmt.Errorf("%w: actor %q", ErrNotEmittable, e.Actor)
	}
	origin, ok := originNamed(e.Origin)
	if !ok {
		return fmt.Errorf("%w: origin %q", ErrNotEmittable, e.Origin)
	}
	_, perr := p.Publish(ctx, pubsub.PublishRequest{PubSubID: entity.PubSubTopicCRUD, Event: entity.CRUDEvent{
		Action: action, WorkspaceID: e.WorkspaceID, UserID: e.UserID, ResourceType: res,
		ResourceID: e.ResourceID, Actor: actor, Origin: origin,
	}})
	return perr
}

// ActorName is an actor as an add-on reads it.
func ActorName(a entity.Actor) string {
	switch a {
	case entity.ActorHuman:
		return "human"
	case entity.ActorAgent:
		return "agent"
	case entity.ActorExtension:
		return "extension"
	case entity.ActorHook:
		return "hook"
	}
	return "system"
}

// ResourceNamed is the resource type Host.Events names name; "" is none.
func ResourceNamed(name string) (entity.ResourceType, bool) {
	if name == "" {
		return 0, true
	}
	for r := entity.ResourceUser; r <= entity.ResourceAddOn; r++ {
		if r.String() == name {
			return r, true
		}
	}
	return 0, false
}

// actorNamed is the actor ActorName names name; "" is system.
func actorNamed(name string) (entity.Actor, bool) {
	for _, a := range []entity.Actor{entity.ActorHuman, entity.ActorAgent, entity.ActorExtension, entity.ActorHook} {
		if ActorName(a) == name {
			return a, true
		}
	}
	return 0, name == "" || name == "system"
}

// originNamed is the origin Host.Events names name; "" is invalid, the
// server acting of its own accord.
func originNamed(name string) (entity.Origin, bool) {
	if name == "" {
		return entity.OriginInvalid, true
	}
	for o := entity.OriginInvalid; o <= entity.OriginSlack; o++ {
		if o.String() == name {
			return o, true
		}
	}
	return 0, false
}

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package pubsub

type (
	CreatePubSubRequest struct {
		ID int64
	}

	CreatePubSubResponse struct {
		ID int64
	}

	DeletePubSubRequest struct {
		ID int64
	}

	PublishRequest struct {
		PubSubID int64
		Event    any
	}

	// PublishResponse makes no id: publishing must work while the node
	// lease is lapsed, when none is minted.
	PublishResponse struct{}

	SubscribeRequest struct {
		PubSubID int64
		// Tells is set by a subscriber that publishes while it handles an
		// event. Close ends the highest first, so that what it publishes
		// still reaches those below it.
		Tells int
		// Buffer is how many events wait for a subscriber that may take longer
		// over one than the service waits to deliver the next.
		Buffer int
	}

	// SubscribeResponse is a subscriber's events. Who reads them calls Done
	// once it has handled the last, so that Close can wait for it.
	SubscribeResponse struct {
		ID     int64
		Events chan any

		done func()
	}

	UnsubscribeRequest struct {
		PubSubID int64
		ID       int64
	}
)

// Done says the subscriber has handled the last of its events.
func (r *SubscribeResponse) Done() {
	if r.done != nil {
		r.done()
	}
}

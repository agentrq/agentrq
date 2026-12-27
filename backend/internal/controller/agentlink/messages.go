// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentlink

import "context"

type messagesKey struct{}

// WithMessages says which of the person's messages, by id, what is delivered
// under ctx holds, so that they are known to have arrived once it is.
func WithMessages(ctx context.Context, ids ...int64) context.Context {
	return context.WithValue(ctx, messagesKey{}, ids)
}

// MessagesOf is the ids WithMessages gave ctx.
func MessagesOf(ctx context.Context) []int64 {
	ids, _ := ctx.Value(messagesKey{}).([]int64)
	return ids
}

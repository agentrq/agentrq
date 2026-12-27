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

type handOverKey struct{}

type handOver struct{ status, brief string }

// WithHandOver marks what is delivered under ctx as a task being handed over,
// with the status and the brief (its body) it has as it is.
func WithHandOver(ctx context.Context, status, brief string) context.Context {
	return context.WithValue(ctx, handOverKey{}, handOver{status, brief})
}

// HandOverOf is what WithHandOver gave ctx, "" for anything else.
func HandOverOf(ctx context.Context) (status, brief string) {
	h, _ := ctx.Value(handOverKey{}).(handOver)
	return h.status, h.brief
}

type typedKey struct{}

// WithTyped gives what is delivered under ctx as the person typed it, for an
// agent to be prompted with instead when it opens with a slash command.
func WithTyped(ctx context.Context, text string) context.Context {
	return context.WithValue(ctx, typedKey{}, text)
}

// TypedOf is the text WithTyped gave ctx.
func TypedOf(ctx context.Context) string {
	text, _ := ctx.Value(typedKey{}).(string)
	return text
}

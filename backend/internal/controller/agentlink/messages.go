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

type taskOfferKey struct{}

// WithTaskOffer marks what is delivered under ctx as a task not yet started,
// given to the agent to start; brief is what the task asks, however the
// delivery words it.
func WithTaskOffer(ctx context.Context, brief string) context.Context {
	return context.WithValue(ctx, taskOfferKey{}, brief)
}

// TaskOfferOf returns the brief WithTaskOffer put on ctx, and whether it did.
func TaskOfferOf(ctx context.Context) (string, bool) {
	brief, ok := ctx.Value(taskOfferKey{}).(string)
	return brief, ok
}

type statusCheckKey struct{}

// WithStatusCheck marks what is delivered under ctx as the server's own
// question how the task goes, which is no work anyone is waiting for.
func WithStatusCheck(ctx context.Context) context.Context {
	return context.WithValue(ctx, statusCheckKey{}, true)
}

// IsStatusCheck reports whether WithStatusCheck marked ctx.
func IsStatusCheck(ctx context.Context) bool {
	check, _ := ctx.Value(statusCheckKey{}).(bool)
	return check
}

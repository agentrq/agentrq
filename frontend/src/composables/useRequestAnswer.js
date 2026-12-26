// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// The task with the card for requestId (a question or a permission request)
// resolved as answered, once the server has confirmed the answer reached the
// agent. The live event saying so is not enough on its own: when it never
// arrives, the card would offer its buttons until a reload.
//
// `answer` holds the fields the server writes into the card's metadata.
// messageId names the card where a request id may be used again, as a permission
// request's is.
export function withRequestAnswered(task, requestId, answer, messageId) {
  if (!task?.messages || !requestId) return task;
  let found = false;
  const messages = task.messages.map((m) => {
    const id = m.metadata?.requestId ?? m.metadata?.request_id;
    if (id !== requestId || (messageId && m.id !== messageId)) return m;
    found = true;
    return { ...m, metadata: { ...m.metadata, ...answer } };
  });
  return found ? { ...task, messages } : task;
}

// The task with the agent's card on message messageId marked answered by the
// person's click, once the server has confirmed it: the card goes read-only
// with the chosen Button marked, without waiting for the live event.
export function withCardAnswered(task, messageId, answered) {
  if (!task?.messages) return task;
  let found = false;
  const messages = task.messages.map((m) => {
    if (m.id !== messageId || m.metadata?.answered) return m;
    found = true;
    return { ...m, metadata: { ...m.metadata, answered } };
  });
  return found ? { ...task, messages } : task;
}

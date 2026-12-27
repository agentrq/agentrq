// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// When a task waits for the person, asked by every list, board and dot. The
// server's Pending on Me, counts and awaitingReply follow the same rule for
// cards: backend/internal/data/card.

import { isElicitExpired } from './useElicitAnswer';

// A card of a task's thread still waiting: a pending approval, or a pending
// question whose deadline has not passed, however many messages came after it.
export function isWaitingCard(m, now = Date.now()) {
  if (m?.metadata?.status !== 'pending') return false;
  if (m.metadata.type === 'permission_request') return true;
  return m.metadata.type === 'elicitation_request' && !isElicitExpired(m, now);
}

// A finished task waits for nobody. An open one waits on a card of its thread,
// or, handed to the person and not started, on the person to act on it.
export function waitsOnPerson(task) {
  if (!task || typeof task !== 'object') return false;
  if (task.status === 'completed' || task.status === 'rejected') return false;
  if (task.status === 'notstarted' && task.assignee === 'human') return true;
  return !!task.messages?.some((m) => isWaitingCard(m));
}

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// When a task waits for the person, asked by every list, board and dot. The
// server's Pending on Me, counts and awaitingReply follow the same rule for
// cards: backend/internal/data/card.

import { ref } from 'vue';
import { onForgetPerson } from '../utils/personState';
import { elicitDeadline } from './useElicitAnswer';

// Rises when a question that was read as waiting passes its deadline. No event
// says so, so what was computed from it reads this to be computed again, and
// what was fetched from the server watches it to be fetched again.
export const expiries = ref(0);

// One timer, for the earliest deadline read; computing again reads the rest.
let timer = null;
let due = Infinity;
// A browser a little ahead of the server would otherwise fetch too early.
const EXPIRY_MARGIN_MS = 1000;
const LONGEST_TIMEOUT_MS = 2 ** 31 - 1;

function wakeAt(deadline) {
  if (!(deadline < due)) return;
  clearTimeout(timer);
  due = deadline;
  timer = setTimeout(() => {
    due = Infinity;
    expiries.value++;
  }, Math.min(deadline - Date.now() + EXPIRY_MARGIN_MS, LONGEST_TIMEOUT_MS));
}

onForgetPerson(() => {
  clearTimeout(timer);
  due = Infinity;
});

// A card of a task's thread still waiting: a pending approval, or a pending
// question whose deadline has not passed, however many messages came after it.
export function isWaitingCard(m, now = Date.now()) {
  if (m?.metadata?.status !== 'pending') return false;
  if (m.metadata.type === 'permission_request') return true;
  if (m.metadata.type !== 'elicitation_request') return false;
  void expiries.value;
  const deadline = elicitDeadline(m);
  if (now >= deadline) return false;
  wakeAt(deadline);
  return true;
}

// A finished task waits for nobody. An open one waits on a card of its thread,
// or, handed to the person and not started, on the person to act on it.
export function waitsOnPerson(task) {
  if (!task || typeof task !== 'object') return false;
  if (task.status === 'completed' || task.status === 'rejected') return false;
  if (task.status === 'notstarted' && task.assignee === 'human') return true;
  return !!task.messages?.some((m) => isWaitingCard(m));
}

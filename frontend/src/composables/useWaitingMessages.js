// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { ref } from 'vue';

// Most messages are with the agent in well under a second: only one that takes
// longer than this is worth a line.
export const WAITING_AFTER_MS = 10_000;

const OPEN = new Set(['ongoing', 'blocked']);

/**
 * Which of a task's messages the agent does not have: yet, or at all.
 *
 * What the server said was given stays given: the answer to the request that
 * sent a message is read before the agent has it, and can come after the event.
 *
 * @param {{ task: () => object|null, now: () => number }} deps
 */
export function useWaitingMessages({ task, now }) {
  const given = ref(new Set());

  function onEvent(event) {
    if (event?.type !== 'messages.given' || event.payload?.taskId !== task()?.id) return;
    given.value = new Set([...given.value, ...(event.payload.messageIds || [])]);
  }

  const notWithAgent = (m) => !!m.waitsForAgent && !given.value.has(m.id)
    && OPEN.has(task()?.status) && task().assignee !== 'human'
    && now() - Date.parse(m.createdAt) >= WAITING_AFTER_MS;

  // A Stop kept it from the agent. Unless the agent has had it since.
  const notDelivered = (m) => !!m.notDelivered && !given.value.has(m.id);

  return { onEvent, notWithAgent, notDelivered };
}

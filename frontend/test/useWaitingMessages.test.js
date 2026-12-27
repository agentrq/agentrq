// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, expect, it } from 'vitest';
import { useWaitingMessages, WAITING_AFTER_MS } from '../src/composables/useWaitingMessages';

const at = Date.parse('2026-12-27T02:00:00Z');
const message = (id, more) => ({ id, createdAt: new Date(at).toISOString(), waitsForAgent: true, ...more });

function setup(more) {
  const s = { now: at + WAITING_AFTER_MS, task: { id: 't', status: 'ongoing', assignee: 'agent', messages: [message('a'), message('b')], ...more } };
  return { s, ...useWaitingMessages({ task: () => s.task, now: () => s.now }) };
}
const event = (messageIds, taskId = 't') => ({ type: 'messages.given', payload: { taskId, messageIds } });

describe('useWaitingMessages', () => {
  it('names a message only after ten seconds', () => {
    const { s, notWithAgent } = setup();
    expect(notWithAgent(message('a'))).toBe(true);
    s.now -= 1;
    expect(notWithAgent(message('a'))).toBe(false);
  });

  it('names none that does not wait', () => {
    const { notWithAgent } = setup();
    expect(notWithAgent(message('a', { waitsForAgent: undefined }))).toBe(false);
  });

  it('forgets a message given, though a late answer still says it waits', () => {
    const { s, onEvent, notWithAgent } = setup();
    onEvent(event(['a']));
    s.task = { ...s.task, messages: [message('a'), message('b')] };
    expect(notWithAgent(message('a'))).toBe(false);
    expect(notWithAgent(message('b'))).toBe(true);
  });

  it('forgets all of them when none is named', () => {
    for (const ids of [[], undefined]) {
      const { onEvent, notWithAgent } = setup();
      onEvent(event(ids));
      expect(notWithAgent(message('b'))).toBe(false);
    }
  });

  it('heeds nothing about another task, nor another event', () => {
    const { onEvent, notWithAgent } = setup();
    onEvent(event(['a'], 'other'));
    onEvent({ type: 'task.updated', payload: { taskId: 't', messageIds: ['a'] } });
    onEvent(undefined);
    expect(notWithAgent(message('a'))).toBe(true);
  });

  it('says nothing on a task that is over, the person\'s own, or not loaded', () => {
    for (const more of [{ status: 'completed' }, { status: 'rejected' }, { status: 'notstarted' }, { assignee: 'human' }]) {
      expect(setup(more).notWithAgent(message('a'))).toBe(false);
    }
    const { s, onEvent, notWithAgent } = setup({ status: 'blocked', messages: undefined });
    expect(notWithAgent(message('a'))).toBe(true);
    onEvent(event([]));
    s.task = null;
    onEvent(event(['a']));
    expect(notWithAgent(message('a'))).toBe(false);
  });
});

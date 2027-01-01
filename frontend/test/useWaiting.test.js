// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { afterEach, describe, expect, it, vi } from 'vitest';
import { computed } from 'vue';
import { expiries, isWaitingCard, waitsOnPerson } from '../src/composables/useWaiting';
import { forgetPersonState } from '../src/utils/personState';
import { pendingOnHuman } from '../src/composables/useTaskGroups';
import { taskStatusTone } from '../src/composables/useTaskStatusStyle';

const later = () => new Date(Date.now() + 60_000).toISOString();
const approval = { metadata: { type: 'permission_request', status: 'pending' } };
const question = (expiresAt = later()) => ({ metadata: { type: 'elicitation_request', status: 'pending', expiresAt } });
const word = { text: 'By the way: thank you.' };

describe('a card that waits', () => {
  it('is a pending approval, or a pending question before its deadline', () => {
    expect(isWaitingCard(approval)).toBe(true);
    expect(isWaitingCard(question())).toBe(true);
    expect(isWaitingCard(question('2020-01-01T00:00:00Z'))).toBe(false);
    expect(isWaitingCard({ metadata: { type: 'permission_request', status: 'allow' } })).toBe(false);
    expect(isWaitingCard({ metadata: { status: 'pending' } })).toBe(false);
    expect(isWaitingCard(word)).toBe(false);
  });
});

describe('a task that waits for the person', () => {
  const task = (status, ...messages) => ({ id: 't', status, messages });

  it.each([
    ['an approval with a message after it', task('ongoing', approval, word), true],
    ['a question with a message after it', task('blocked', question(), word), true],
    ['a question past its deadline', task('ongoing', question('2020-01-01T00:00:00Z')), false],
    ['a card left on a completed task', task('completed', approval), false],
    ['a card left on a rejected task', task('rejected', question()), false],
    ['a task handed to the person and not started', { status: 'notstarted', assignee: 'human' }, true],
    ['a task with no thread', { status: 'ongoing' }, false],
    ['no task', null, false],
  ])('%s', (_, t, waits) => {
    expect(waitsOnPerson(t)).toBe(waits);
  });

  it('is the same task to the lists and to the status dot', () => {
    const waiting = task('ongoing', question(), word);
    expect(pendingOnHuman([waiting])).toEqual([waiting]);
    expect(taskStatusTone(waiting)).toBe('pending');
  });
});

// No event says a deadline passed, so what was computed from a question is
// computed again by itself.
describe('a question whose deadline passes while it is shown', () => {
  afterEach(() => {
    forgetPersonState();
    vi.useRealTimers();
  });

  const asking = (ms) => ({ status: 'ongoing', messages: [question(new Date(Date.now() + ms).toISOString())] });

  it('leaves each list at its own deadline', () => {
    vi.useFakeTimers();
    const tasks = [asking(60_000), asking(5_000)];
    const waiting = computed(() => tasks.filter(waitsOnPerson));
    const before = expiries.value;
    expect(waiting.value).toHaveLength(2);
    vi.advanceTimersByTime(6_000);
    expect(waiting.value).toEqual([tasks[0]]);
    vi.advanceTimersByTime(55_000);
    expect(waiting.value).toEqual([]);
    expect(expiries.value - before).toBe(2);
  });

  it('waits out a deadline longer than one timer can', () => {
    vi.useFakeTimers();
    const before = expiries.value;
    expect(waitsOnPerson(asking(40 * 24 * 60 * 60 * 1000))).toBe(true);
    vi.advanceTimersByTime(60_000);
    expect(expiries.value).toBe(before);
  });

  it('wakes nothing once the person has signed out', () => {
    vi.useFakeTimers();
    const before = expiries.value;
    expect(waitsOnPerson(asking(5_000))).toBe(true);
    forgetPersonState();
    vi.advanceTimersByTime(60_000);
    expect(expiries.value).toBe(before);
  });
});

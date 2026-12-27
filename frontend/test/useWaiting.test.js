// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, expect, it } from 'vitest';
import { isWaitingCard, waitsOnPerson } from '../src/composables/useWaiting';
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

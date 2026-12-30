// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/** What a task waits on, sent as the server takes it. */

import { it, expect, vi, afterEach } from 'vitest';
import { createTask, updateTaskBlockers } from '../src/api.js';

afterEach(() => vi.unstubAllGlobals());

const answering = (ok, body) => {
  const fetch = vi.fn(async () => ({ ok, status: ok ? 200 : 400, json: async () => body }));
  vi.stubGlobal('fetch', fetch);
  return () => [fetch.mock.calls[0][0], fetch.mock.calls[0][1].method, JSON.parse(fetch.mock.calls[0][1].body)];
};

it('names the blockers and the Pano doc beside the task, each only when there is one', async () => {
  let sent = answering(true, { task: { id: 't1' } });
  await createTask('w1', 'T', 'B', 'agent', [], 'notstarted', '', false, '', '', false, 'd1', null, ['t2']);
  expect(sent()[2]).toMatchObject({ panoDocId: 'd1', blockerTaskIds: ['t2'] });

  sent = answering(true, { task: { id: 't1' } });
  await createTask('w1', 'T', 'B');
  expect(Object.keys(sent()[2])).toEqual(['task']);
});

it('sends what to add and what to remove', async () => {
  const sent = answering(true, { task: { id: 't1' }, blockedBy: [], blocks: [] });
  expect(await updateTaskBlockers('w1', 't1', { addTaskIds: ['t2'] })).toEqual({ task: { id: 't1' }, blockedBy: [], blocks: [] });
  const [url, method, body] = sent();
  expect(url).toMatch(/\/workspaces\/w1\/tasks\/t1\/blockers$/);
  expect(method).toBe('PATCH');
  expect(body).toEqual({ addTaskIds: ['t2'], removeTaskIds: [] });
});

it('throws the reason the server refused it for', async () => {
  answering(false, { error: { code: 400, message: 'these tasks would wait on each other' } });
  await expect(updateTaskBlockers('w1', 't1', { removeTaskIds: ['t2'] })).rejects.toThrow('these tasks would wait on each other');
});

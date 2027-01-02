// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, vi, beforeEach } from 'vitest';

import { createToolCatalogue } from '../src/webmcp/tools';
import { queueStorageKey, useQueuedMessages } from '../src/composables/useQueuedMessages';
import { recordingApi } from './webmcpRules.js';

const KEY = queueStorageKey('ws1', 't1');
const refusal = (status) => Object.assign(new Error('no'), { status });

// The site tool's Stop is the button's: what the page has queued is held first.
describe("the site tool's stop", () => {
  const to = { workspaceId: 'ws1', taskId: 't1' };
  const stopTask = vi.fn();
  const tool = createToolCatalogue({
    api: { ...recordingApi().stub, stopTask },
    navigate: vi.fn(),
    currentPage: () => ({ path: '/', params: {}, query: {} }),
  }).find((t) => t.name === 'stopTask');
  const held = () => JSON.parse(localStorage.getItem(Object.keys(localStorage).find((k) => k.startsWith(`${KEY}:`)))).held;

  beforeEach(() => {
    localStorage.clear();
    stopTask.mockReset().mockResolvedValue({ stopped: true });
    useQueuedMessages({ target: () => to }).enqueue({ text: 'mine' });
  });

  it('holds the queue before it asks', async () => {
    let during;
    stopTask.mockImplementation(async () => { during = held(); return { stopped: true }; });
    await tool.execute(to);
    expect(during).toBeTruthy();
    expect(held()).toBeTruthy();
    expect(stopTask).toHaveBeenCalledWith('ws1', 't1');
  });

  it('lets go when the stop is refused', async () => {
    stopTask.mockRejectedValue(refusal(409));
    await tool.execute(to).catch(() => {});
    expect(held()).toBeFalsy();
  });

  it('keeps holding when the answer is lost or the server failed', async () => {
    for (const error of [new Error('lost'), refusal(502), refusal(408)]) {
      stopTask.mockRejectedValue(error);
      await tool.execute(to).catch(() => {});
      expect(held()).toBeTruthy();
    }
  });
});

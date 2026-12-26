// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/** What a person is told when their answer to a permission request fails. */

import { describe, it, expect, vi, afterEach } from 'vitest';
import { sendPermissionVerdict } from '../src/api.js';

const answer = (status, body) => {
  vi.stubGlobal('fetch', vi.fn(async () => ({ ok: false, status, json: async () => body })));
  return sendPermissionVerdict('w', 't', 'r', 'allow').catch((e) => e.message);
};

describe('a permission answer that fails', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('says that the answer is kept for an agent that is not reachable', async () => {
    expect(await answer(409, { error: { code: 409, message: 'Your answer is kept.' } })).toBe('Your answer is kept.');
  });

  it('says only that it failed when the server broke', async () => {
    expect(await answer(500, { error: { code: 500, message: 'internal server error' } })).toBe('Failed to send verdict');
  });
});

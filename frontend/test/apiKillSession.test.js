// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/** A stop says when it is for a restart, which the server may refuse. */

import { it, expect, vi, afterEach } from 'vitest';
import { killSession } from '../src/api.js';

afterEach(() => vi.unstubAllGlobals());

it('names a restart only when it is one, and passes on why it was refused', async () => {
  const fetch = vi.fn(async () => ({ ok: true, status: 202 }));
  vi.stubGlobal('fetch', fetch);
  await killSession('s1');
  await killSession('s1', { restart: true });
  expect(fetch.mock.calls.map(([url]) => url.replace(/^.*\/sessions/, '/sessions'))).toEqual(['/sessions/s1', '/sessions/s1?restart=true']);

  vi.stubGlobal('fetch', vi.fn(async () => ({ ok: false, status: 403, json: async () => ({ error: { code: 403, message: 'It could not start again.' } }) })));
  await expect(killSession('s1', { restart: true })).rejects.toThrow('It could not start again.');
});

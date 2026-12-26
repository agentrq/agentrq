// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/** A Slack channel that is refused says why, so the settings page can show it. */

import { it, expect, vi, afterEach } from 'vitest';
import { setWorkspaceSlackChannel } from '../src/api.js';

afterEach(() => vi.unstubAllGlobals());

it('throws the reason the server gave', async () => {
  vi.stubGlobal('fetch', vi.fn(async () => ({
    ok: false,
    status: 409,
    json: async () => ({ error: { code: 409, message: 'This Slack channel is already linked to another account.' } }),
  })));
  await expect(setWorkspaceSlackChannel('w1', 'C1', 'ops')).rejects.toThrow('This Slack channel is already linked to another account.');
});

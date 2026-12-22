// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The JSON call every add-on's REST call goes through: how a refusal reads,
 * whatever made it.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import * as api from '../src/api.js';

describe('an add-on\'s JSON call', () => {
  beforeEach(() => {
    vi.stubGlobal('fetch', vi.fn());
  });
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('reads a refused loop: its message, and the path it would close', async () => {
    fetch.mockResolvedValueOnce({
      ok: false,
      status: 422,
      json: async () => ({ error: { code: 'cycle', message: "B-3 already follows B-9, so B-9 can't follow B-3", path: ['B-3', 'B-9'] } }),
    });
    const err = await api.apiCall('/things/b9/order', 'Failed', { method: 'POST', body: {} }).catch((e) => e);
    expect(err.message).toBe("B-3 already follows B-9, so B-9 can't follow B-3");
    expect(err.status).toBe(422);
    expect(err.path).toEqual(['B-3', 'B-9']);
  });

  it('is under the app\'s base path, empty at the root', () => {
    expect(api.BASE_PATH).toBe('');
    expect(api.API_BASE_URL).toBe('/api/v1');
  });
});

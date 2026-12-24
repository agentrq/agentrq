// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, vi, afterEach } from 'vitest';

import { deleteAccount } from '../src/api';

function serve(response) {
  const seen = [];
  vi.stubGlobal('fetch', vi.fn((url, init) => {
    seen.push([url, init?.method, init?.body]);
    return Promise.resolve(response);
  }));
  return seen;
}

describe('deleteAccount', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('sends what was typed to a relative URL', async () => {
    const seen = serve(new Response(null, { status: 204 }));
    await deleteAccount('DELETE ALL MY DATA');
    expect(seen).toEqual([['/api/v1/account', 'DELETE', '{"confirmation":"DELETE ALL MY DATA"}']]);
  });

  it('throws the server\'s sentence, or its own', async () => {
    serve(new Response(JSON.stringify({ error: { message: 'Type DELETE ALL MY DATA to delete your account' } }), { status: 422 }));
    await expect(deleteAccount('no')).rejects.toThrow('Type DELETE ALL MY DATA to delete your account');
    serve(new Response('nope', { status: 500 }));
    await expect(deleteAccount('no')).rejects.toThrow('Failed to delete your account');
  });
});

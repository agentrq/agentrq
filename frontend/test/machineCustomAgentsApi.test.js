// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, vi, afterEach } from 'vitest';

import { fetchMachineCustomAgents, saveMachineCustomAgent, removeMachineCustomAgent } from '../src/api';

function serve(status, body) {
  const seen = [];
  vi.stubGlobal('fetch', vi.fn((url, init = {}) => {
    seen.push({ url, method: init.method ?? 'GET', body: init.body });
    return Promise.resolve(new Response(typeof body === 'string' ? body : JSON.stringify(body), { status }));
  }));
  return seen;
}

describe('machine custom agents API', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('lists at a relative URL', async () => {
    const seen = serve(200, { agents: [], unavailable: 'outdated' });
    await expect(fetchMachineCustomAgents('m1')).resolves.toEqual({ agents: [], unavailable: 'outdated' });
    expect(seen).toEqual([{ url: '/api/v1/machines/m1/custom-agents', method: 'GET', body: undefined }]);
  });

  it('saves by id, sending the name and the command as words', async () => {
    const seen = serve(200, { agents: [{ id: 'bub', command: ['bub-acp-server'] }] });
    const out = await saveMachineCustomAgent('m1', 'bub', { name: 'Bub', command: ['bub-acp-server'] });
    expect(out.agents).toHaveLength(1);
    expect(seen[0]).toEqual({
      url: '/api/v1/machines/m1/custom-agents/bub',
      method: 'PUT',
      body: JSON.stringify({ name: 'Bub', command: ['bub-acp-server'] }),
    });
    serve(200, { agents: [] });
    await expect(saveMachineCustomAgent('m1', 'bub', {})).resolves.toEqual({ agents: [] });
  });

  it('removes by id', async () => {
    const seen = serve(200, { agents: [] });
    await removeMachineCustomAgent('m1', 'a.b');
    expect(seen[0]).toMatchObject({ url: '/api/v1/machines/m1/custom-agents/a.b', method: 'DELETE' });
  });

  it('throws the machine\'s reason, or its own', async () => {
    serve(422, { error: { message: 'program not found on this machine: "bub"' } });
    await expect(saveMachineCustomAgent('m1', 'bub', { command: ['bub'] })).rejects.toThrow('program not found');
    serve(500, 'nope');
    await expect(fetchMachineCustomAgents('m1')).rejects.toThrow('Failed to load custom agents');
    serve(500, 'nope');
    await expect(removeMachineCustomAgent('m1', 'bub')).rejects.toThrow('Failed to remove the custom agent');
  });
});

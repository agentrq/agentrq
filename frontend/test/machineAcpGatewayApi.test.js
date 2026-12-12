// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, vi, afterEach } from 'vitest';

import { fetchMachineAcpGateway, setMachineAcpGateway } from '../src/api';

function serve(status, body) {
  const seen = [];
  vi.stubGlobal('fetch', vi.fn((url, init = {}) => {
    seen.push({ url, method: init.method ?? 'GET', body: init.body });
    return Promise.resolve(new Response(typeof body === 'string' ? body : JSON.stringify(body), { status }));
  }));
  return seen;
}

describe('machine acp-gateway API', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('reads at a relative URL', async () => {
    const seen = serve(200, { program: '', default: '' });
    await expect(fetchMachineAcpGateway('m1')).resolves.toEqual({ program: '', default: '' });
    expect(seen).toEqual([{ url: '/api/v1/machines/m1/acp-gateway', method: 'GET', body: undefined }]);
  });

  it('sets the program', async () => {
    const seen = serve(200, { program: '/gw', default: '' });
    await expect(setMachineAcpGateway('m1', '/gw')).resolves.toEqual({ program: '/gw', default: '' });
    expect(seen[0]).toEqual({ url: '/api/v1/machines/m1/acp-gateway', method: 'PUT', body: JSON.stringify({ program: '/gw' }) });
  });

  it('throws the machine\'s reason, or its own', async () => {
    serve(422, { error: { message: 'give the program\'s full path' } });
    await expect(setMachineAcpGateway('m1', 'gw')).rejects.toThrow('full path');
    serve(500, 'nope');
    await expect(fetchMachineAcpGateway('m1')).rejects.toThrow('Failed to load the acp-gateway setting');
    serve(500, 'nope');
    await expect(setMachineAcpGateway('m1', '/gw')).rejects.toThrow('Failed to save the acp-gateway setting');
  });
});

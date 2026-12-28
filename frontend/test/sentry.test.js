// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { afterEach, describe, expect, it, vi } from 'vitest';

import { startSentry } from '../src/utils/sentry.js';
import { reloadOnce } from '../src/utils/staleChunk.js';

// @sentry/vue, for the default loader alone; the other cases pass their own.
const realInit = vi.hoisted(() => vi.fn());
vi.mock('@sentry/vue', () => ({ init: realInit }));

// The server's GET /sentry, answering with `body` and `ok`.
function serve(body, ok = true) {
  const fetch = vi.fn().mockResolvedValue({ ok, json: async () => body });
  vi.stubGlobal('fetch', fetch);
  return fetch;
}

function sdk() {
  const Sentry = { init: vi.fn() };
  return { Sentry, load: vi.fn().mockResolvedValue(Sentry) };
}

afterEach(() => vi.unstubAllGlobals());

describe('startSentry', () => {
  it('starts Sentry with the server\'s DSN, reporting through the server', async () => {
    const fetch = serve({ dsn: 'https://key@sentry.example.com/1', environment: 'staging' });
    const { Sentry, load } = sdk();
    const app = {};

    await expect(startSentry(app, { load })).resolves.toBe(true);

    expect(fetch).toHaveBeenCalledWith('/api/v1/sentry', undefined);
    expect(Sentry.init).toHaveBeenCalledWith({
      app,
      dsn: 'https://key@sentry.example.com/1',
      environment: 'staging',
      release: __APP_VERSION__,
      tunnel: '/api/v1/sentry',
      transport: expect.any(Function),
      integrations: expect.any(Function),
      beforeSend: expect.any(Function),
    });
  });

  it('sends exceptions only, never a session per page load', async () => {
    serve({ dsn: 'https://key@sentry.example.com/1' });
    const { Sentry, load } = sdk();
    await startSentry({}, { load });

    const { integrations } = Sentry.init.mock.calls[0][0];
    const kept = integrations([{ name: 'GlobalHandlers' }, { name: 'BrowserSession' }, { name: 'Vue' }]);
    expect(kept.map((i) => i.name)).toEqual(['GlobalHandlers', 'Vue']);
  });

  it('drops a missing lazy file only once the tab is reloading for it', async () => {
    serve({ dsn: 'https://key@sentry.example.com/1' });
    const { Sentry, load } = sdk();
    await startSentry({}, { load });

    const { beforeSend } = Sentry.init.mock.calls[0][0];
    const event = { exception: {} };
    const missing = new TypeError('error loading dynamically imported module: https://x/assets/a.js');
    expect(beforeSend(event, { originalException: missing })).toBe(event);

    const storage = { getItem: () => null, setItem() {}, removeItem() {} };
    reloadOnce('/a', { storage, location: { assign: vi.fn() } });
    expect(beforeSend(event, { originalException: missing })).toBeNull();
    expect(beforeSend(event, { originalException: new TypeError('x is undefined') })).toBe(event);
  });

  it('loads nothing when frontend Sentry is off', async () => {
    serve(null, false);
    const off = sdk();
    await expect(startSentry({}, { load: off.load })).resolves.toBe(false);
    expect(off.load).not.toHaveBeenCalled();
  });

  it('loads nothing without a DSN', async () => {
    for (const body of [null, {}, { dsn: '' }]) {
      serve(body);
      const { load } = sdk();
      await expect(startSentry({}, { load })).resolves.toBe(false);
      expect(load).not.toHaveBeenCalled();
    }
  });

  it('loads nothing when the server does not answer', async () => {
    const { load } = sdk();
    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new Error('offline')));
    await expect(startSentry({}, { load })).resolves.toBe(false);
  });

  it('never throws, even when the SDK fails to load', async () => {
    serve({ dsn: 'https://key@sentry.example.com/1' });
    await expect(startSentry({}, { load: () => Promise.reject(new Error('chunk')) })).resolves.toBe(false);
  });

  it('loads @sentry/vue by default', async () => {
    serve({ dsn: 'https://key@sentry.example.com/1', environment: 'test' });
    await expect(startSentry({})).resolves.toBe(true);
    expect(realInit).toHaveBeenCalledWith(expect.objectContaining({ environment: 'test' }));
  });
});

describe('what Sentry sends', () => {
  it('names the page\'s account, on a fetch of its own', async () => {
    serve({ dsn: 'https://key@sentry.example.com/1' });
    const { Sentry, load } = sdk();
    Sentry.makeFetchTransport = vi.fn((options, send) => send);
    await startSentry({}, { load });
    const send = Sentry.init.mock.calls[0][0].transport({});
    await send('/api/v1/sentry', { method: 'POST' });
    expect(fetch).toHaveBeenLastCalledWith('/api/v1/sentry', { method: 'POST' });
  });
});

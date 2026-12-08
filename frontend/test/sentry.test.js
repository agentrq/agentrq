// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { afterEach, describe, expect, it, vi } from 'vitest';

import { startSentry, withoutTokens } from '../src/utils/sentry.js';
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

    expect(fetch).toHaveBeenCalledWith('/api/v1/sentry');
    expect(Sentry.init).toHaveBeenCalledWith({
      app,
      dsn: 'https://key@sentry.example.com/1',
      environment: 'staging',
      release: __APP_VERSION__,
      tunnel: '/api/v1/sentry',
      integrations: expect.any(Function),
      beforeSend: expect.any(Function),
      beforeBreadcrumb: withoutTokens,
    });
  });

  it('sends no secret request\'s token, in an event or a breadcrumb', async () => {
    serve({ dsn: 'https://key@sentry.example.com/1' });
    const { Sentry, load } = sdk();
    await startSentry({}, { load });

    const { beforeSend, beforeBreadcrumb } = Sentry.init.mock.calls[0][0];
    const event = {
      request: { url: 'https://rq.example/secrets/request/ABC234XYZ?x=1' },
      transaction: '/secrets/request/ABC234XYZ',
      breadcrumbs: [{ data: { url: '/api/v1/secret-requests/ABC234XYZ/decline', status_code: 404 } }],
      exception: { values: [{ value: 'Failed: "/api/v1/secret-requests/ABC234XYZ"' }] },
    };
    const sent = beforeSend(event, {});
    expect(sent).toBe(event);
    expect(JSON.stringify(sent)).not.toContain('ABC234XYZ');
    expect(sent.request.url).toBe('https://rq.example/secrets/request/:token?x=1');
    expect(sent.breadcrumbs[0].data).toEqual({ url: '/api/v1/secret-requests/:token/decline', status_code: 404 });
    expect(beforeBreadcrumb({ category: 'navigation', data: { from: '/', to: '/secrets/request/ABC234XYZ' } }))
      .toEqual({ category: 'navigation', data: { from: '/', to: '/secrets/request/:token' } });
    expect(withoutTokens(null)).toBeNull();
    expect(withoutTokens(['/secrets/', 3])).toEqual(['/secrets/', 3]);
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

// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Connecting Slack: the page Slack's return arrives at, which finishes the
 * connect with the session cookie, and the call it makes.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { createApp, h } from 'vue';
import { createPinia } from 'pinia';
import { createMemoryHistory, createRouter } from 'vue-router';

const connectSlack = vi.hoisted(() => vi.fn());
vi.mock('../src/api', async (importOriginal) => ({ ...(await importOriginal()), connectSlack }));

const { default: SlackCallbackView } = await import('../src/views/SlackCallbackView.vue');
const { toasts } = (await import('../src/composables/useToasts')).useToasts();
const real = await vi.importActual('../src/api');

const settle = () => new Promise((r) => setTimeout(r, 20));
const q = (el, t) => el.querySelector(`[data-test="${t}"]`);
const apps = [];

async function open(query) {
  const el = document.createElement('div');
  document.body.append(el);
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/:any(.*)*', component: { render: () => null } }] });
  await router.push(`/slack/callback?${query}`);
  const app = createApp({ render: () => h(SlackCallbackView) });
  app.use(createPinia());
  app.use(router);
  app.mount(el);
  apps.push(app);
  await settle();
  return { el, router };
}

beforeEach(() => {
  while (apps.length) apps.pop().unmount();
  document.body.innerHTML = '';
  connectSlack.mockReset();
});
afterEach(() => vi.unstubAllGlobals());

describe('the page Slack returns to', () => {
  it('finishes the connect and opens the workspace\'s Slack tab', async () => {
    connectSlack.mockResolvedValueOnce(true);
    const { router } = await open('workspace=W42&code=c1&state=s1');
    expect(connectSlack).toHaveBeenCalledWith('W42', 'c1', 's1');
    expect(router.currentRoute.value.fullPath).toBe('/workspaces/W42/settings?tab=slack');
    expect(toasts.value.at(-1).message).toBe('Slack connected.');
  });

  it('shows why the server refused, with the way back', async () => {
    connectSlack.mockRejectedValueOnce(Object.assign(new Error('This Slack link was used already.'), { status: 409 }));
    const { el } = await open('workspace=W42&code=c1&state=s1');
    expect(q(el, 'slack-callback').dataset.state).toBe('failed');
    expect(q(el, 'slack-callback-message').textContent).toBe('This Slack link was used already.');
    expect(q(el, 'slack-callback-back').getAttribute('href')).toBe('/workspaces/W42/settings?tab=slack');
  });

  it('says so when the account signed in here does not have the workspace', async () => {
    connectSlack.mockRejectedValueOnce(Object.assign(new Error('not found'), { status: 404 }));
    const { el } = await open('workspace=W42&code=c1&state=s1');
    expect(q(el, 'slack-callback-message').textContent).toBe('The account you are signed in to does not have this workspace. It may have been deleted, or you may have started with another account.');
  });

  it('has a sentence of its own for a return that connects nothing', async () => {
    for (const [query, words] of [
      ['workspace=W42&error=cancelled', 'You cancelled at Slack'],
      ['workspace=W42&error=expired', 'has expired'],
      ['workspace=W42&error=failed', 'did not finish'],
      ['workspace=W42&error=Call+this+number&error=x', 'did not finish'],
      ['workspace=W42&error=toString', 'did not finish'],
      ['workspace=W42&code=c1', 'did not finish'],
    ]) {
      const { el } = await open(query);
      expect(q(el, 'slack-callback-message').textContent).toContain(words);
      expect(q(el, 'slack-callback-back').getAttribute('href')).toBe('/workspaces/W42/settings?tab=slack');
    }
    const { el } = await open('workspace=..%2F..%2Fevil&code=c1&state=s1');
    expect(q(el, 'slack-callback-back').getAttribute('href')).toBe('/');
    expect(connectSlack).not.toHaveBeenCalled();
  });
});

describe('connectSlack', () => {
  const answer = (status, body) => vi.stubGlobal('fetch', vi.fn(async () => ({ ok: status < 300, status, json: async () => body })));

  it('posts what Slack sent', async () => {
    answer(200, { status: 'success' });
    expect(await real.connectSlack('W42', 'c1', 's1')).toBe(true);
    const [url, init] = fetch.mock.calls[0];
    expect(url).toBe('/api/v1/workspaces/W42/slack');
    expect([init.method, JSON.parse(init.body)]).toEqual(['POST', { code: 'c1', state: 's1' }]);
  });

  it('keeps the server\'s reason for a refusal, and its status', async () => {
    answer(422, { error: { message: 'started by another account' } });
    await expect(real.connectSlack('W42', 'c1', 's1')).rejects.toMatchObject({ message: 'started by another account', status: 422 });
    answer(500, { error: { message: 'internal server error' } });
    await expect(real.connectSlack('W42', 'c1', 's1')).rejects.toMatchObject({ message: expect.stringContaining('Slack did not finish'), status: 500 });
  });
});

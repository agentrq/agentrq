// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, afterEach, vi } from 'vitest';
import { createApp, h, nextTick } from 'vue';
import { createPinia, setActivePinia } from 'pinia';
import AccountStats from '../src/components/AccountStats.vue';
import * as api from '../src/api';

const settle = async () => {
  for (let i = 0; i < 5; i++) {
    await Promise.resolve();
    await nextTick();
  }
};

const row = (workspaceId, name, tasksCompleted) => ({ workspaceId, name, tasksCompleted, messages: 0 });

let app;
let container;

afterEach(() => {
  app?.unmount();
  container?.remove();
  vi.restoreAllMocks();
});

async function mount(breakdown) {
  const pinia = createPinia();
  setActivePinia(pinia);
  vi.spyOn(api, 'fetchUserStats').mockResolvedValue({ summary: null, workspaces: breakdown });
  vi.spyOn(api, 'fetchUserTaskLatency').mockResolvedValue({ points: [], summary: { closed: 0 } });
  container = document.createElement('div');
  document.body.appendChild(container);
  app = createApp({ render: () => h(AccountStats) });
  app.use(pinia);
  app.component('RouterLink', { props: ['to'], render() { return h('a', this.$slots.default?.()); } });
  app.mount(container);
  await settle();
}

const names = () => [...container.querySelectorAll('a, div.group')]
  .map((el) => el.querySelector('span span:last-child')?.textContent.trim());

describe('AccountStats by workspace', () => {
  it('lists the workspaces as the server orders them, a deleted one without a link', async () => {
    await mount([row('a', 'agentrq-code', 182), row('m', 'mesher', 109), row('gone', '', 1)]);

    expect(names()).toEqual(['agentrq-code', 'mesher', 'Deleted workspace']);
    expect(container.querySelectorAll('a')).toHaveLength(2);
  });
});

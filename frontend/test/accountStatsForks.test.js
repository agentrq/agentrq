// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, afterEach, vi } from 'vitest';
import { createApp, h, nextTick } from 'vue';
import { createPinia, setActivePinia } from 'pinia';
import AccountStats from '../src/components/AccountStats.vue';
import { useWorkspaceStore } from '../src/stores/workspaceStore';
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

async function mount(workspaces, breakdown) {
  const pinia = createPinia();
  setActivePinia(pinia);
  useWorkspaceStore(pinia).workspaces = workspaces;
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
  it('lists each fork under its parent, by its short name, busiest first', async () => {
    await mount(
      [
        { id: 'a', name: 'agentrq-code' },
        { id: 'a1', name: 'agentrq-code-fork001', forkOfId: 'a' },
        { id: 'a2', name: 'agentrq-code-fork002', forkOfId: 'a' },
        { id: 'm', name: 'mesher' },
        { id: 'm1', name: 'mesher-fork001', forkOfId: 'm' },
        { id: 'o1', name: 'orphan-fork', forkOfId: 'quiet' },
        { id: 'quiet', name: 'quiet' },
      ],
      [
        row('a', 'agentrq-code', 182),
        row('m', 'mesher', 109),
        row('m1', 'mesher-fork001', 51),
        row('o1', 'orphan-fork', 30),
        row('a1', 'agentrq-code-fork001', 7),
        row('a2', 'agentrq-code-fork002', 2),
        row('gone', '', 1),
      ]
    );

    expect(names()).toEqual(['agentrq-code', 'fork001', 'fork002', 'mesher', 'fork001', 'orphan-fork', 'Deleted workspace']);
    expect(container.querySelectorAll('[data-test=stats-fork]')).toHaveLength(3);
  });
});

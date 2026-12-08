// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// A menu opened by a click leaves the focus on its trigger, outside the menu:
// Escape must close it all the same, and close nothing under it.

import { describe, it, expect, vi, afterEach } from 'vitest';
import { createApp, nextTick, ref } from 'vue';
import { useMenuEscape } from '../src/composables/useMenuEscape';

const apps = [];
afterEach(() => {
  while (apps.length) apps.pop().unmount();
  document.body.innerHTML = '';
});

function mount(open, close) {
  const app = createApp({ setup() { useMenuEscape(open, close); return () => null; } });
  app.mount(document.createElement('div'));
  apps.push(app);
}

const press = (key, target = document.body) => {
  const e = new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true });
  target.dispatchEvent(e);
  return e;
};

describe('useMenuEscape', () => {
  it('closes only while open, and only the menu', async () => {
    const open = ref(false);
    const close = vi.fn(() => { open.value = false; });
    const page = vi.fn();
    const trigger = document.createElement('button');
    document.body.appendChild(trigger);
    trigger.addEventListener('keydown', page);
    mount(open, close);

    press('Escape', trigger);
    expect(close).not.toHaveBeenCalled();
    expect(page).toHaveBeenCalledTimes(1);

    open.value = true;
    await nextTick();
    press('a', trigger);
    expect(close).not.toHaveBeenCalled();
    const e = press('Escape', trigger);
    expect(close).toHaveBeenCalledTimes(1);
    expect(e.defaultPrevented).toBe(true);
    expect(page).toHaveBeenCalledTimes(2); // The first Escape and the "a".

    await nextTick();
    press('Escape', trigger);
    expect(close).toHaveBeenCalledTimes(1);
  });

  it('lets go of the window when unmounted open', () => {
    const close = vi.fn();
    mount(() => true, close);
    apps.pop().unmount();
    press('Escape');
    expect(close).not.toHaveBeenCalled();
  });
});

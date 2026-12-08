// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Opened by a click, the focus stays on the button that opened the picker,
// outside it: Escape must still close it, and close only it.

import { describe, it, expect, vi, afterEach } from 'vitest';
import { createApp, h } from 'vue';
import EmojiPicker from '../src/components/EmojiPicker.vue';

const apps = [];
afterEach(() => {
  while (apps.length) apps.pop().unmount();
  document.body.innerHTML = '';
});

function mount(onClose) {
  const el = document.createElement('div');
  document.body.appendChild(el);
  const app = createApp({ render: () => h(EmojiPicker, { onClose }) });
  app.directive('click-outside', {});
  app.mount(el);
  apps.push(app);
  return app;
}

describe('EmojiPicker', () => {
  it('closes on Escape with the focus outside it, and only it', () => {
    const onClose = vi.fn();
    const page = vi.fn();
    const opener = document.createElement('button');
    document.body.appendChild(opener);
    opener.focus();
    opener.addEventListener('keydown', page);
    mount(onClose);

    opener.dispatchEvent(new KeyboardEvent('keydown', { key: 'a', bubbles: true }));
    expect(onClose).not.toHaveBeenCalled();
    const esc = new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true });
    opener.dispatchEvent(esc);
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(esc.defaultPrevented).toBe(true);
    expect(page).toHaveBeenCalledTimes(1); // Only the "a".

    apps.pop().unmount();
    opener.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    expect(onClose).toHaveBeenCalledTimes(1);
  });
});

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { afterEach, beforeEach, describe, it, expect, vi } from 'vitest';
import { createApp, h, nextTick } from 'vue';
import { createPinia } from 'pinia';

import MarkdownBody from '../src/components/MarkdownBody.vue';
import { resetRenderers } from '../src/composables/useExtensionRenderers';
import { MAX_SOURCE } from '../src/composables/useExtensionView';

const fence = (language, body) => ['```' + language, body, '```'].join('\n');

let app;
let el;

async function mount(text) {
  el = document.createElement('div');
  document.body.appendChild(el);
  app = createApp({ render: () => h(MarkdownBody, { text, workspaceId: 'ws1' }) });
  app.use(createPinia());
  app.mount(el);
  await new Promise((resolve) => setTimeout(resolve, 30));
  await nextTick();
}

beforeEach(() => {
  resetRenderers();
});

afterEach(() => {
  app?.unmount();
  el?.remove();
  delete window.agentrq;
});

describe('a message body with math in it', () => {
  // On the web: no extensions bridge at all.
  it('draws each equation in a sandboxed frame of its own, without any extension', async () => {
    await mount(['Before.', fence('math', 'e^{i\\pi}+1=0'), 'Between.', fence('math', 'a^2+b^2=c^2'), 'After.'].join('\n\n'));

    const frames = [...el.querySelectorAll('iframe')];
    expect(frames.map((frame) => frame.getAttribute('src'))).toEqual(['/drawers/math.html', '/drawers/math.html']);
    for (const frame of frames) expect(frame.getAttribute('sandbox')).toBe('allow-scripts');
    expect([...el.querySelectorAll('[data-test="diagram-label"]')].map((label) => label.textContent.trim())).toEqual(['math', 'math']);
    expect(el.textContent).toContain('Between.');
    expect(el.textContent).toContain('After.');
  });

  it('keeps the source one click away', async () => {
    await mount(fence('math', '\\frac{a}{b}'));

    el.querySelector('[data-test="diagram-view-code"] input').click();
    await nextTick();

    expect(el.querySelector('figure pre code').textContent).toBe('\\frac{a}{b}');
    expect(el.querySelector('.rich-gutter'), 'one line, unnumbered').toBeNull();
    expect(el.querySelector('iframe')).toBeNull();
  });

  it('numbers the source lines in a gutter outside the code', async () => {
    await mount(fence('math', 'a\\\\\nb\\\\\nc'));

    el.querySelector('[data-test="diagram-view-code"] input').click();
    await nextTick();

    const pre = el.querySelector('[data-test="diagram-code"]');
    expect(pre.querySelector('.rich-gutter').textContent).toBe('1\n2\n3');
    expect(pre.querySelector('.rich-gutter').getAttribute('aria-hidden')).toBe('true');
    expect(pre.querySelector('code').textContent).toBe('a\\\\\nb\\\\\nc');
  });

  it('copies the source through the app\'s own copy handler', async () => {
    await mount(fence('math', 'x^2'));

    const copy = el.querySelector('[data-test="diagram-copy"]');
    expect(copy.getAttribute('data-copy-text')).toBe('x^2');
    expect(copy.getAttribute('data-copy-kind')).toBe('code');
    expect(copy.querySelector('.rich-btn-label').textContent).toBe('Copy');
  });

  it('opens the drawing wide in a dialog on the page, and closes it', async () => {
    await mount(fence('math', 'x^2'));
    expect(document.querySelector('[data-test="diagram-expanded"]')).toBeNull();

    el.querySelector('[data-test="diagram-expand"]').click();
    await nextTick();

    const dialog = document.querySelector('[data-test="diagram-expanded"]');
    expect(el.contains(dialog), 'teleported out of the message').toBe(false);
    expect(dialog.textContent).toContain('math');
    expect(dialog.querySelector('iframe').getAttribute('src')).toBe('/drawers/math.html');
    expect(dialog.querySelector('iframe').getAttribute('sandbox')).toBe('allow-scripts');

    dialog.querySelector('[data-test="modal-close"]').click();
    await nextTick();
    expect(document.querySelector('[data-test="diagram-expanded"]')).toBeNull();
  });

  it('leaves a refused fence as the code block it was', async () => {
    await mount(fence('math', 'x'.repeat(MAX_SOURCE + 1)));

    expect(el.querySelector('iframe')).toBeNull();
    expect(el.querySelector('pre code').textContent.trim()).toBe('x'.repeat(MAX_SOURCE + 1));
  });

  // An installed math extension is not consulted; other languages still are.
  it('asks no extension about math, and still asks about the rest', async () => {
    const invoke = vi.fn(async () => ({ ok: true, view: { nodes: [{ type: 'text', value: 'drawn by the extension' }] } }));
    window.agentrq = {
      extensions: {
        entries: vi.fn(async () => [
          { owner: 'math-agentrq', id: 'math', language: 'math' },
          { owner: 'mermaid-agentrq', id: 'mermaid', language: 'mermaid' },
        ]),
        invoke,
      },
    };

    await mount([fence('math', 'x^2'), fence('mermaid', 'graph TD;')].join('\n\n'));

    expect(invoke).toHaveBeenCalledTimes(1);
    expect(invoke.mock.calls[0][1]).toMatchObject({ language: 'mermaid' });
    expect(el.querySelector('iframe').getAttribute('src')).toBe('/drawers/math.html');
    expect(el.textContent).toContain('drawn by the extension');
  });
});

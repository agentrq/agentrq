// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { afterEach, describe, it, expect } from 'vitest';
import { createApp, h, nextTick, ref } from 'vue';
import { createPinia } from 'pinia';

import MarkdownBody from '../src/components/MarkdownBody.vue';

const fence = (language, body) => ['```' + language, body, '```'].join('\n');

let app;
let el;

async function mount(text) {
  el = document.createElement('div');
  document.body.appendChild(el);
  app = createApp({ render: () => h(MarkdownBody, { text: typeof text === 'function' ? text() : text }) });
  app.use(createPinia());
  app.mount(el);
  await new Promise((resolve) => setTimeout(resolve, 30));
  await nextTick();
}

afterEach(() => {
  app?.unmount();
  el?.remove();
});

describe('a message body with mermaid and math in it', () => {
  it('draws both in sandboxed frames of their own', async () => {
    await mount(['Before.', fence('mermaid', 'graph TD;\n  A-->B;'), 'Between.', fence('math', 'a^2+b^2=c^2'), 'After.'].join('\n\n'));

    const frames = [...el.querySelectorAll('iframe')];
    expect(frames.map((frame) => frame.getAttribute('src'))).toEqual(['/drawers/mermaid.html', '/drawers/math.html']);
    for (const frame of frames) expect(frame.getAttribute('sandbox')).toBe('allow-scripts');
    expect([...el.querySelectorAll('[data-test="diagram-label"]')].map((label) => label.textContent.trim())).toEqual(['mermaid', 'math']);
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
    await mount(fence('mermaid', '%%{init: {"securityLevel": "loose"}}%%\ngraph TD;'));

    expect(el.querySelector('iframe')).toBeNull();
    expect(el.querySelector('pre code').textContent).toContain('securityLevel');
  });

  it('leaves a fence in any other language as code', async () => {
    await mount([fence('mermaid', 'graph TD;'), fence('vega', '{"a": 1}')].join('\n\n'));

    expect([...el.querySelectorAll('iframe')].map((frame) => frame.getAttribute('src'))).toEqual(['/drawers/mermaid.html']);
    expect(el.querySelector('pre code').textContent).toContain('"a": 1');
  });

  it('says why a drawing failed, shows its source, and draws the next one', async () => {
    const text = ref(fence('math', '\\frac{a'));
    await mount(() => text.value);

    const frame = el.querySelector('iframe');
    window.dispatchEvent(new MessageEvent('message', { source: frame.contentWindow, data: { type: 'failed', reason: 'Expected a brace' } }));
    await nextTick();
    expect(el.querySelector('iframe')).toBeNull();
    expect(el.textContent).toContain('Expected a brace');
    expect(el.textContent).toContain('\\frac{a');

    text.value = fence('math', '\\frac{a}{b}');
    await nextTick();
    await nextTick();
    expect(el.textContent).not.toContain('Expected a brace');
    expect(el.querySelector('iframe').getAttribute('src')).toBe('/drawers/math.html');
  });

  it('takes no late answer about the last source for the new one', async () => {
    const text = ref(fence('math', '\\frac{a'));
    await mount(() => text.value);
    const last = el.querySelector('iframe').contentWindow;

    text.value = fence('math', '\\frac{a}{b}');
    await nextTick();
    await nextTick();
    window.dispatchEvent(new MessageEvent('message', { source: last, data: { type: 'failed', reason: 'Expected a brace' } }));
    await nextTick();

    expect(el.textContent).not.toContain('Expected a brace');
    expect(el.querySelector('iframe')).not.toBeNull();
  });
});

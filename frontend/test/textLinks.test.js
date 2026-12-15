// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Bare text an add-on recognises, such as an issue key, rendered as a link to
 * its page and listed in a task's Links panel.
 */
import { afterEach, describe, expect, it, vi } from 'vitest';
import { computed, nextTick } from 'vue';

import { APP_LINK_ATTR, setTextLinks, textLinkStart, textLinkToken, textLinkers } from '../src/utils/textLinks';
import { renderMarkdown } from '../src/utils/markdown';
import { linksInText, taskLinks } from '../src/composables/useTaskLinks';
import { appLinkFromEvent } from '../src/composables/useMarkdownLinks';

// Issue keys of the one team the person is in, `ENG`, as the Projects add-on would link them.
const keys = { ENG: 'tm1' };
const issues = {
  pattern: /[A-Z]{3}-\d+/,
  resolve: (m) => {
    const team = keys[m[0].slice(0, 3)];
    return team ? { to: `/teams/${team}/issues/${m[0]}` } : null;
  },
};
// A project's id, linked with its name as the tooltip.
const projects = {
  pattern: /[0-9A-Za-z]{11}/,
  resolve: (m) => (m[0] === '0kP3aRt7Qwz' ? { to: '/teams/tm1/projects/0kP3aRt7Qwz', title: 'Website' } : null),
};

afterEach(() => setTextLinks([]));

function anchors(html) {
  const holder = document.createElement('div');
  holder.innerHTML = html;
  return [...holder.querySelectorAll('a')];
}

describe('bare text an add-on links', () => {
  it('renders as a link to its page, its text as written, with no copy button', () => {
    setTextLinks([issues]);
    const html = renderMarkdown('Fixed ENG-42, see ENG-7.');
    const [first, second] = anchors(html);
    expect(first.getAttribute('href')).toBe('/teams/tm1/issues/ENG-42');
    expect(first.textContent).toBe('ENG-42');
    expect(first.hasAttribute(APP_LINK_ATTR)).toBe(true);
    expect(first.className).toBe('md-app-link');
    expect(first.hasAttribute('title')).toBe(false);
    expect(second.getAttribute('href')).toBe('/teams/tm1/issues/ENG-7');
    expect(html).not.toContain('md-copy-link');
  });

  it('carries the title the add-on gives it', () => {
    setTextLinks([projects]);
    const [a] = anchors(renderMarkdown('Project 0kP3aRt7Qwz is on track'));
    expect(a.getAttribute('href')).toBe('/teams/tm1/projects/0kP3aRt7Qwz');
    expect(a.getAttribute('title')).toBe('Website');
  });

  it('leaves text the add-on does not know, and text inside a word, code, a link or a URL', () => {
    setTextLinks([issues]);
    for (const text of [
      'OPS-1 is another team',
      'abcENG-42 and ENG-42x and X-ENG-42 and ENG-42-b and ENG-42.md and a/ENG-42 and v.ENG-42 and me@ENG-42',
      '`ENG-42` and\n\n```\nENG-42\n```',
      '[the bug ENG-42](https://example.com/x)',
      'https://example.com/ENG-42 and https://example.com/a?ENG-42',
    ]) {
      expect(anchors(renderMarkdown(text)).filter((a) => a.hasAttribute(APP_LINK_ATTR))).toEqual([]);
    }
  });

  it('leaves a candidate joined to the text before it, wherever that text was cut', () => {
    setTextLinks([issues, projects]);
    for (const text of [
      'my_ENG-42', '_ENG-42', '/ENG-42', '-ENG-42', 'xENG-42', '\u00e9ENG-42', 'line\nxENG-42', 'foo\\_ENG-42',
      '(/a/b_ENG-42)', 'me@example.com/ENG-42', 'id_0kP3aRt7Qwz',
    ]) {
      expect(anchors(renderMarkdown(text)).filter((a) => a.hasAttribute(APP_LINK_ATTR)), text).toEqual([]);
      expect(linksInText(text).filter((l) => l.href.startsWith('/teams/')), text).toEqual([]);
    }
    expect(anchors(renderMarkdown('my_ENG-42 then ENG-7, **bold** ENG-8')).map((a) => a.textContent)).toEqual(['ENG-7', 'ENG-8']);
  });

  it('links a candidate at a sentence end or in emphasis', () => {
    setTextLinks([issues]);
    expect(anchors(renderMarkdown('ENG-1. **ENG-2**, (ENG-3) #ENG-4-')).map((a) => a.textContent)).toEqual(['ENG-1', 'ENG-2', 'ENG-3', 'ENG-4']);
  });

  it('renders nothing new with no linker installed', () => {
    expect(renderMarkdown('ENG-42')).toBe('<p>ENG-42</p>\n');
  });

  it('skips a linker that throws, and one that names no page', () => {
    setTextLinks([{ pattern: /ENG-\d+/, resolve: () => { throw new Error('boom'); } }, { pattern: /ENG-\d+/, resolve: () => ({ to: '' }) }, issues]);
    expect(anchors(renderMarkdown('ENG-42')).map((a) => a.getAttribute('href'))).toEqual(['/teams/tm1/issues/ENG-42']);
  });

  it('never loops on a pattern that matches nothing at all', () => {
    setTextLinks([{ pattern: /x*/, resolve: () => ({ to: '/x' }) }, issues]);
    expect(textLinkStart('ab ENG-1')).toBe(3);
    expect(textLinkToken('ab')).toBeUndefined();
  });

  it('starts at the earliest linkable candidate of any linker', () => {
    setTextLinks([issues, projects]);
    expect(textLinkStart('see 0kP3aRt7Qwz then ENG-1')).toBe(4);
    expect(textLinkStart('see ENG-1 then 0kP3aRt7Qwz')).toBe(4);
    expect(textLinkStart('OPS-1 then ENG-1')).toBe(11);
    expect(textLinkStart('nothing here')).toBeUndefined();
    expect(textLinkToken('ENG-1', { inLink: true })).toBeUndefined();
    expect(textLinkToken('ENG-1')).toMatchObject({ type: 'link', raw: 'ENG-1', href: '/teams/tm1/issues/ENG-1', title: null, appLink: true });
  });

  it('is drawn again once what the linker knows changes', async () => {
    let changed;
    const known = {};
    setTextLinks([{
      pattern: /[A-Z]{3}-\d+/,
      resolve: (m) => (known[m[0]] ? { to: known[m[0]] } : null),
      load: (c) => { changed = c; },
    }]);
    const html = computed(() => renderMarkdown('ENG-42'));
    expect(anchors(html.value)).toEqual([]);
    const before = textLinkers();
    known['ENG-42'] = '/teams/tm1/issues/ENG-42';
    changed();
    await nextTick();
    expect(textLinkers()).not.toBe(before);
    expect(anchors(html.value).map((a) => a.getAttribute('href'))).toEqual(['/teams/tm1/issues/ENG-42']);
  });

  it('keeps going when a linker cannot load', async () => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => {});
    setTextLinks([
      { ...issues, load: () => { throw new Error('offline'); } },
      { ...projects, load: () => Promise.reject(new Error('offline')) },
    ]);
    await Promise.resolve();
    expect(anchors(renderMarkdown('ENG-1 0kP3aRt7Qwz')).length).toBe(2);
    expect(error).not.toHaveBeenCalled();
    error.mockRestore();
  });
});

describe('in a task\'s Links panel', () => {
  const origin = 'https://app.agentrq.com';
  const linkPaths = [
    { kind: 'issue', pattern: /^\/teams\/([^/]+)\/issues\/([A-Z]{3}-\d+)\/?$/ },
    { kind: 'project', pattern: /^\/teams\/([^/]+)\/projects\/([^/]+)\/?$/ },
  ];

  it('lists an issue under Issues and a project under Projects, by its name', () => {
    setTextLinks([issues, projects]);
    expect(linksInText('ENG-42 in 0kP3aRt7Qwz')).toEqual([
      { href: '/teams/tm1/issues/ENG-42', text: 'ENG-42' },
      { href: '/teams/tm1/projects/0kP3aRt7Qwz', text: 'Website' },
    ]);
    const { groups } = taskLinks({ messages: [{ text: 'ENG-42 in 0kP3aRt7Qwz' }] }, { origin, linkPaths });
    expect(groups.map((g) => [g.label, g.links.map((l) => [l.label, l.to])])).toEqual([
      ['Issues', [['ENG-42', '/teams/tm1/issues/ENG-42']]],
      ['Projects', [['Website', '/teams/tm1/projects/0kP3aRt7Qwz']]],
    ]);
  });

  it('reads a message again once what the linkers know changes', () => {
    const message = { text: 'ENG-42' };
    setTextLinks([]);
    expect(taskLinks({ messages: [message] }, { origin, linkPaths }).total).toBe(0);
    expect(taskLinks({ messages: [message] }, { origin, linkPaths }).total).toBe(0);
    setTextLinks([issues]);
    expect(taskLinks({ messages: [message] }, { origin, linkPaths }).total).toBe(1);
  });
});

describe('appLinkFromEvent', () => {
  function click(html, init = {}) {
    const body = document.createElement('div');
    body.className = 'md-body';
    body.innerHTML = html;
    document.body.append(body);
    const event = new MouseEvent('click', { bubbles: true, cancelable: true, button: 0, ...init });
    let seen;
    body.addEventListener('click', (e) => { seen = appLinkFromEvent(e); });
    body.querySelector('a').dispatchEvent(event);
    body.remove();
    return seen;
  }

  it('gives the page of a linked issue on a plain click', () => {
    expect(click(`<a href="/teams/tm1/issues/ENG-42" ${APP_LINK_ATTR}="">ENG-42</a>`)).toBe('/teams/tm1/issues/ENG-42');
  });

  it('gives nothing for any other link, or a click asking for the page elsewhere', () => {
    expect(click('<a href="https://example.com">x</a>')).toBe('');
    expect(click(`<a href="/teams/tm1/issues/ENG-42" ${APP_LINK_ATTR}="">ENG-42</a>`, { metaKey: true })).toBe('');
  });
});

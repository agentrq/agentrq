// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, vi } from 'vitest';

import {
  COPIED_ATTR,
  COPIED_MS,
  COPY_KIND_ATTR,
  COPY_KIND_CODE,
  COPY_TEXT_ATTR,
  FILE_LINK_ATTR,
  FileLinkAction,
  copyLinkTarget,
  copyTargetFromEvent,
  isCodeCopyEvent,
  showCopied,
  writeClipboard,
  fileLinkAction,
  fileLinkFromEvent,
  filePathFromUrl,
  followFileLink,
} from '../src/composables/useMarkdownLinks';
import { renderMarkdown } from '../src/utils/markdown';

describe('filePathFromUrl', () => {
  it('decodes an ordinary local file URL', () => {
    expect(filePathFromUrl('file:///Users/mt/.gemini/brain/skills_support_plan.md'))
      .toBe('/Users/mt/.gemini/brain/skills_support_plan.md');
  });

  it('decodes percent-escapes so the path is the one on disk', () => {
    expect(filePathFromUrl('file:///Users/mt/My%20Notes/a%2Bb.md')).toBe('/Users/mt/My Notes/a+b.md');
  });

  it('treats localhost as this machine', () => {
    expect(filePathFromUrl('file://localhost/etc/hosts')).toBe('/etc/hosts');
  });

  it('refuses a URL naming another machine', () => {
    expect(filePathFromUrl('file://fileserver/share/report.pdf')).toBe('');
  });

  it('refuses schemes that are not file', () => {
    expect(filePathFromUrl('https://example.com/a.md')).toBe('');
    expect(filePathFromUrl('javascript:alert(1)')).toBe('');
  });

  it('returns empty for junk', () => {
    expect(filePathFromUrl('not a url')).toBe('');
    expect(filePathFromUrl(null)).toBe('');
    expect(filePathFromUrl(undefined)).toBe('');
  });

  it('keeps a malformed escape rather than losing the link', () => {
    expect(filePathFromUrl('file:///tmp/100%.md')).toBe('/tmp/100%.md');
  });

  it('drops the slash the URL form adds to a Windows drive path', () => {
    expect(filePathFromUrl('file:///C:/Users/mt/plan.md')).toBe('C:/Users/mt/plan.md');
  });
});

describe('fileLinkAction', () => {
  it('opens through the shell on the desktop', () => {
    expect(fileLinkAction({ isDesktop: true, bridge: { open: () => {} } })).toBe(FileLinkAction.Open);
  });

  it('copies in the browser, which cannot open a local file', () => {
    expect(fileLinkAction({ isDesktop: false, bridge: undefined })).toBe(FileLinkAction.Copy);
  });

  it('copies on a desktop build whose bridge predates the feature', () => {
    expect(fileLinkAction({ isDesktop: true, bridge: {} })).toBe(FileLinkAction.Copy);
  });
});

describe('followFileLink', () => {
  const desktop = (open) => ({ isDesktop: true, bridge: { open } });

  it('opens the file and says nothing when it worked', async () => {
    const open = vi.fn().mockResolvedValue({ ok: true, revealed: false });
    const result = await followFileLink('file:///Users/mt/plan.md', desktop(open));

    expect(open).toHaveBeenCalledWith('file:///Users/mt/plan.md');
    expect(result).toEqual({ tone: 'success', message: '' });
  });

  it('explains when the shell revealed the file instead of opening it', async () => {
    const result = await followFileLink(
      'file:///Users/mt/install.sh',
      desktop(vi.fn().mockResolvedValue({ ok: true, revealed: true }))
    );

    expect(result.tone).toBe('info');
    expect(result.message).toContain('/Users/mt/install.sh');
    expect(result.message).toContain('file manager');
  });

  it('reports what the shell said went wrong', async () => {
    const result = await followFileLink(
      'file:///Users/mt/gone.md',
      desktop(vi.fn().mockResolvedValue({ ok: false, error: 'No such file: /Users/mt/gone.md' }))
    );

    expect(result).toEqual({ tone: 'error', message: 'No such file: /Users/mt/gone.md' });
  });

  it('reports a bridge that threw', async () => {
    const result = await followFileLink(
      'file:///Users/mt/plan.md',
      desktop(vi.fn().mockRejectedValue(new Error('bridge is gone')))
    );

    expect(result).toEqual({ tone: 'error', message: 'bridge is gone' });
  });

  it('names the file when the bridge threw something with no message', async () => {
    const result = await followFileLink(
      'file:///Users/mt/plan.md',
      desktop(vi.fn().mockRejectedValue('bridge rejected with a bare string'))
    );

    expect(result.tone).toBe('error');
    expect(result.message).toContain('/Users/mt/plan.md');
  });

  it('falls back to a generic message when the shell gave no reason', async () => {
    const result = await followFileLink(
      'file:///Users/mt/plan.md',
      desktop(vi.fn().mockResolvedValue({ ok: false }))
    );

    expect(result.tone).toBe('error');
    expect(result.message).toContain('/Users/mt/plan.md');
  });

  it('copies the path in the browser and says where it went', async () => {
    const copyText = vi.fn().mockResolvedValue(undefined);
    const result = await followFileLink('file:///Users/mt/plan.md', { isDesktop: false, copyText });

    expect(copyText).toHaveBeenCalledWith('/Users/mt/plan.md');
    expect(result.tone).toBe('info');
    expect(result.message).toContain('clipboard');
    expect(result.message).toContain('/Users/mt/plan.md');
  });

  it('still shows the path when the clipboard is denied', async () => {
    const result = await followFileLink('file:///Users/mt/plan.md', {
      isDesktop: false,
      copyText: vi.fn().mockRejectedValue(new Error('denied')),
    });

    expect(result.tone).toBe('info');
    expect(result.message).toContain('/Users/mt/plan.md');
  });

  it('refuses a link that names no local file', async () => {
    const open = vi.fn();
    const result = await followFileLink('file://fileserver/share/x.md', desktop(open));

    expect(open).not.toHaveBeenCalled();
    expect(result.tone).toBe('error');
  });
});

describe('renderMarkdown', () => {
  it('keeps a local file link reachable, which the sanitizer would otherwise strip', () => {
    const html = renderMarkdown('[plan](file:///Users/mt/skills%20support.md)');

    // The bug: DOMPurify drops a `file:` href, leaving an anchor that does nothing.
    expect(html).not.toContain('href');
    expect(html).toContain(`${FILE_LINK_ATTR}="file:///Users/mt/skills%20support.md"`);
    expect(html).toContain('class="md-file-link"');
    expect(html).toContain('>plan</a>');
  });

  it('titles the link with the path, since the text is usually just a filename', () => {
    expect(renderMarkdown('[plan](file:///Users/mt/deep/skills%20support.md)'))
      .toContain('title="/Users/mt/deep/skills support.md"');
  });

  it('renders markdown inside the link text', () => {
    expect(renderMarkdown('[**plan**](file:///a.md)')).toContain('<strong>plan</strong>');
  });

  it('leaves ordinary links to the default renderer', () => {
    const html = renderMarkdown('[docs](https://agentrq.com/docs)');

    expect(html).toContain('href="https://agentrq.com/docs"');
    expect(html).not.toContain(FILE_LINK_ATTR);
  });

  it('still refuses a javascript: link', () => {
    const html = renderMarkdown('[x](javascript:alert(1))');

    // Nothing navigable survives: it is not even an anchor now, since a scheme
    // the app cannot follow renders as text. The URL appears only as an escaped
    // tooltip, which is inert — the property that matters is that there is no
    // href and nothing to click.
    const doc = new DOMParser().parseFromString(html, 'text/html');
    expect(doc.querySelector('a')).toBeNull();
    expect(html).not.toContain('href');
  });

  it('escapes a quote in the file URL rather than breaking out of the attribute', () => {
    const html = renderMarkdown('[x](file:///tmp/a"onmouseover="alert(1).md)');

    // The quote has to stay inside the attribute value; escaped, the rest of
    // the URL is an odd filename and not a second attribute.
    const anchor = new DOMParser().parseFromString(html, 'text/html').querySelector('a');
    expect(anchor.getAttributeNames()).not.toContain('onmouseover');
    expect(anchor.getAttribute(FILE_LINK_ATTR)).toBe('file:///tmp/a"onmouseover="alert(1).md');
  });

  it('leaves plain text alone', () => {
    expect(renderMarkdown('just words')).toContain('just words');
  });

  it('renders nothing for nothing', () => {
    expect(renderMarkdown('')).toBe('');
    expect(renderMarkdown(null)).toBe('');
    expect(renderMarkdown(undefined)).toBe('');
  });

  it('shows angle-bracket text rather than swallowing it as markup', () => {
    // CommonMark reads `<Item>` as raw inline HTML, which the sanitizer then
    // drops as an unknown tag.
    expect(renderMarkdown('a List<Item> of things')).toContain('List&lt;Item&gt;');
  });

  it('prefers the title the markdown itself gives the link', () => {
    expect(renderMarkdown('[plan](file:///Users/mt/plan.md "The plan")'))
      .toContain('title="The plan"');
  });

  it('titles a file link on another machine with the URL, having no path', () => {
    // `file://fileserver/share/x.md` names no path on this computer, so there
    // is nothing better to show than the URL itself.
    const html = renderMarkdown('[report](file://fileserver/share/report.pdf)');

    expect(html).toContain('title="file://fileserver/share/report.pdf"');
  });
});

describe('fileLinkFromEvent', () => {
  // Driven through real rendered markdown, so the delegation is tested against
  // the markup the app actually produces rather than a hand-written anchor.
  const mount = (markdown) => {
    document.body.innerHTML = `<div id="root">${renderMarkdown(markdown)}</div>`;
    return document.querySelector('a');
  };

  it('finds the file link a click landed on', () => {
    const anchor = mount('[plan](file:///Users/mt/plan.md)');

    expect(fileLinkFromEvent({ type: 'click', target: anchor })).toBe('file:///Users/mt/plan.md');
  });

  it('finds it from a click on the text inside the link', () => {
    const anchor = mount('[**plan**](file:///Users/mt/plan.md)');

    expect(fileLinkFromEvent({ type: 'click', target: anchor.querySelector('strong') }))
      .toBe('file:///Users/mt/plan.md');
  });

  it('ignores a click on an ordinary link, which the browser handles', () => {
    const anchor = mount('[docs](https://agentrq.com/docs)');

    expect(fileLinkFromEvent({ type: 'click', target: anchor })).toBe('');
  });

  it('ignores a click on anything else in the app', () => {
    mount('some words');

    expect(fileLinkFromEvent({ type: 'click', target: document.querySelector('#root') })).toBe('');
  });

  it('follows the link on Enter and space, as a link should', () => {
    const anchor = mount('[plan](file:///Users/mt/plan.md)');

    expect(fileLinkFromEvent({ type: 'keydown', key: 'Enter', target: anchor })).toBe('file:///Users/mt/plan.md');
    expect(fileLinkFromEvent({ type: 'keydown', key: ' ', target: anchor })).toBe('file:///Users/mt/plan.md');
  });

  it('lets every other keystroke past, including space outside a link', () => {
    const anchor = mount('[plan](file:///Users/mt/plan.md)');

    expect(fileLinkFromEvent({ type: 'keydown', key: 'a', target: anchor })).toBe('');
    // Delegation puts this handler in front of every keystroke in the app;
    // claiming space anywhere else would stop people typing.
    document.body.innerHTML = '<textarea></textarea>';
    expect(fileLinkFromEvent({ type: 'keydown', key: ' ', target: document.querySelector('textarea') })).toBe('');
  });

  it('survives an event with nothing useful on it', () => {
    expect(fileLinkFromEvent(undefined)).toBe('');
    expect(fileLinkFromEvent({ type: 'click', target: null })).toBe('');
  });
});

describe('copy buttons', () => {
  const buttons = (markdown) => {
    document.body.innerHTML = `<div id="root">${renderMarkdown(markdown)}</div>`;
    return [...document.querySelectorAll('button')];
  };

  it('offers to copy the URL of an ordinary link', () => {
    const [button] = buttons('[docs](https://agentrq.com/docs)');

    expect(button.getAttribute(COPY_TEXT_ATTR)).toBe('https://agentrq.com/docs');
    expect(button.previousElementSibling.tagName).toBe('A');
  });

  it('offers the path, not the URL form, for a local file link', () => {
    const [button] = buttons('[plan](file:///Users/mt/skills%20support.md)');

    expect(button.getAttribute(COPY_TEXT_ATTR)).toBe('/Users/mt/skills support.md');
  });

  it('gives every link its own button', () => {
    const found = buttons('[a](https://a.test) and [b](file:///b.md) and [c](https://c.test)');

    expect(found.map((b) => b.getAttribute(COPY_TEXT_ATTR))).toEqual([
      'https://a.test',
      '/b.md',
      'https://c.test',
    ]);
  });

  it('names what it copies, for a tooltip and for a screen reader', () => {
    const [button] = buttons('[plan](file:///Users/mt/plan.md)');

    expect(button.getAttribute('title')).toBe('Copy /Users/mt/plan.md');
    expect(button.getAttribute('aria-label')).toBe('Copy /Users/mt/plan.md');
    // Inside a form it must not submit anything.
    expect(button.getAttribute('type')).toBe('button');
  });

  it('adds nothing where there is no link', () => {
    expect(buttons('just words')).toHaveLength(0);
  });

  it('falls back to the URL when a file link names no local path', () => {
    const [button] = buttons('[report](file://fileserver/share/report.pdf)');

    expect(button.getAttribute(COPY_TEXT_ATTR)).toBe('file://fileserver/share/report.pdf');
  });

  it('adds nothing to a link with no target at all', () => {
    // `[x]()` is a link markdown renders with an empty href. There is nothing
    // to put on a clipboard, so it gets no button.
    document.body.innerHTML = `<div id="root">${renderMarkdown('[x]()')}</div>`;

    expect(document.querySelectorAll('button')).toHaveLength(0);
  });

  it('adds nothing to a link the sanitizer emptied', () => {
    // `javascript:` is rendered as plain text, so there is no anchor at all.
    expect(buttons('[x](javascript:alert(1))')).toHaveLength(0);
  });

  it('cannot be built out of message text', () => {
    // The buttons are DOM nodes made after sanitising, so a quote in the URL
    // stays a character in an attribute value rather than becoming markup.
    const [button] = buttons('[x](file:///tmp/a"onmouseover="alert(1).md)');

    expect(button.getAttributeNames()).not.toContain('onmouseover');
  });
});

describe('code block copy buttons', () => {
  const mount = (markdown) => {
    document.body.innerHTML = `<div id="root">${renderMarkdown(markdown)}</div>`;
    return [...document.querySelectorAll('.md-copy-code')];
  };

  it('offers to copy exactly the code, without the fence or a trailing newline', () => {
    const [button] = mount('```css\n.a {\n  color: red;\n}\n```');

    expect(button.getAttribute(COPY_TEXT_ATTR)).toBe('.a {\n  color: red;\n}');
    expect(button.getAttribute(COPY_KIND_ATTR)).toBe(COPY_KIND_CODE);
    expect(button.getAttribute('aria-label')).toBe('Copy code');
    expect(button.getAttribute('type')).toBe('button');
  });

  it('gives every code block its own button, apart from inline code', () => {
    const found = mount('```\none\n```\n\nsome `inline` code\n\n```\ntwo\n```');

    expect(found.map((b) => b.getAttribute(COPY_TEXT_ATTR))).toEqual(['one', 'two']);
    expect(document.querySelector('pre .md-copy-inline-code')).toBeNull();
  });

  it('adds nothing to an empty code block', () => {
    expect(mount('```\n```')).toHaveLength(0);
  });

  it('keeps the code in the block free of the button', () => {
    mount('```\necho hi\n```');

    expect(document.querySelector('pre code').textContent).toBe('echo hi\n');
  });

  it('frames the block under a header naming its language, "text" when it has none', () => {
    mount('```bash\nls\n```\n\n```\nplain\n```');

    const frames = [...document.querySelectorAll('.md-code')];
    expect(frames.map((frame) => frame.querySelector('.rich-head .rich-lang').textContent)).toEqual(['bash', 'text']);
    for (const frame of frames) {
      expect(frame.classList.contains('rich-block')).toBe(true);
      expect(frame.querySelector('.rich-head .md-copy-code .rich-btn-label').textContent).toBe('Copy');
      expect(frame.lastElementChild.tagName).toBe('PRE');
    }
  });

  it('numbers the lines of a longer block in a gutter outside the code', () => {
    mount('```js\na()\nb()\nc()\n```');

    const pre = document.querySelector('pre');
    expect(pre.classList.contains('rich-code')).toBe(true);
    const gutter = pre.querySelector('.rich-gutter');
    expect(gutter.textContent).toBe('1\n2\n3');
    expect(gutter.getAttribute('aria-hidden')).toBe('true');
    expect(pre.querySelector('code').textContent).toBe('a()\nb()\nc()\n');
    expect(document.querySelector('.md-copy-code').getAttribute(COPY_TEXT_ATTR)).toBe('a()\nb()\nc()');
  });

  it('leaves a one-line block unnumbered', () => {
    mount('```\nls\n```');

    expect(document.querySelector('.rich-gutter')).toBeNull();
    expect(document.querySelector('pre').classList.contains('rich-code')).toBe(false);
  });
});

describe('inline code copy buttons', () => {
  const mount = (markdown) => {
    document.body.innerHTML = `<div id="root">${renderMarkdown(markdown)}</div>`;
    return [...document.querySelectorAll('.md-copy-inline-code')];
  };

  it('sits right after the chip and copies exactly its text, as code', () => {
    const [button] = mount('Run `npm ci && make mocks` first.');

    expect(button.previousElementSibling.tagName).toBe('CODE');
    expect(button.getAttribute(COPY_TEXT_ATTR)).toBe('npm ci && make mocks');
    expect(button.getAttribute(COPY_KIND_ATTR)).toBe(COPY_KIND_CODE);
    expect(button.getAttribute('title')).toBe('Copy npm ci && make mocks');
    expect(button.getAttribute('aria-label')).toBe('Copy npm ci && make mocks');
    expect(button.getAttribute('type')).toBe('button');
    // The link's faint look, so a line of chips does not read as a row of icons.
    expect(button.classList.contains('md-copy-link')).toBe(true);
    expect(button.querySelector('svg')).not.toBeNull();
  });

  it('gives every chip its own button and leaves the chip text untouched', () => {
    const found = mount('`a` then `b`');

    expect(found.map((b) => b.getAttribute(COPY_TEXT_ATTR))).toEqual(['a', 'b']);
    expect([...document.querySelectorAll('code')].map((c) => c.textContent)).toEqual(['a', 'b']);
  });

  it('adds none to code inside a link, which already has its own', () => {
    mount('[`plan.md`](https://agentrq.com/plan.md)');

    expect(document.querySelectorAll('.md-copy-inline-code')).toHaveLength(0);
    expect(document.querySelectorAll('button')).toHaveLength(1);
  });

  it('adds none to a chip of nothing but spaces', () => {
    expect(mount('a `  ` b')).toHaveLength(0);
  });

  it('counts a click on it, icon included, as a code copy', () => {
    const [button] = mount('`ls -la`');

    expect(isCodeCopyEvent({ type: 'click', target: button.querySelector('svg') })).toBe(true);
    expect(copyTargetFromEvent({ type: 'click', target: button })).toBe('ls -la');
  });

  it('cannot be built out of message text', () => {
    const [button] = mount('`"><img src=x onerror=alert(1)>`');

    expect(button.getAttribute(COPY_TEXT_ATTR)).toBe('"><img src=x onerror=alert(1)>');
    expect(document.querySelector('img')).toBeNull();
  });
});

describe('tables', () => {
  it('sits each table in a frame of its own', () => {
    document.body.innerHTML = renderMarkdown('| a | b |\n|---|---|\n| 1 | 2 |\n\ntext\n\n| c |\n|---|\n| 3 |');

    const frames = [...document.querySelectorAll('.md-table')];
    expect(frames).toHaveLength(2);
    for (const frame of frames) {
      expect(frame.classList.contains('rich-block')).toBe(true);
      expect(frame.children).toHaveLength(1);
      expect(frame.firstElementChild.tagName).toBe('TABLE');
    }
    expect(frames[0].querySelector('th').textContent).toBe('a');
  });
});

describe('isCodeCopyEvent', () => {
  it('is true for a click on a code block copy button, icon included', () => {
    document.body.innerHTML = renderMarkdown('```\nls\n```');
    const button = document.querySelector('.md-copy-code');

    expect(isCodeCopyEvent({ type: 'click', target: button })).toBe(true);
    expect(isCodeCopyEvent({ type: 'click', target: button.querySelector('svg') })).toBe(true);
  });

  it('is false for a link copy button and for nothing at all', () => {
    document.body.innerHTML = renderMarkdown('[docs](https://agentrq.com/docs)');

    expect(isCodeCopyEvent({ type: 'click', target: document.querySelector('button') })).toBe(false);
    expect(isCodeCopyEvent(undefined)).toBe(false);
  });
});

describe('copyTargetFromEvent', () => {
  const mount = (markdown) => {
    document.body.innerHTML = `<div id="root">${renderMarkdown(markdown)}</div>`;
    return document.querySelector('button');
  };

  it('finds what a clicked button copies', () => {
    const button = mount('[docs](https://agentrq.com/docs)');

    expect(copyTargetFromEvent({ type: 'click', target: button })).toBe('https://agentrq.com/docs');
  });

  it('finds it from a click on the icon inside the button', () => {
    const button = mount('[docs](https://agentrq.com/docs)');

    expect(copyTargetFromEvent({ type: 'click', target: button.querySelector('svg') }))
      .toBe('https://agentrq.com/docs');
  });

  it('ignores a click on the link itself, which is a different action', () => {
    mount('[plan](file:///Users/mt/plan.md)');

    expect(copyTargetFromEvent({ type: 'click', target: document.querySelector('a') })).toBe('');
  });

  it('leaves keystrokes alone, since a button clicks itself on Enter and space', () => {
    const button = mount('[docs](https://agentrq.com/docs)');

    expect(copyTargetFromEvent({ type: 'keydown', key: 'Enter', target: button })).toBe('');
  });

  it('survives an event with nothing useful on it', () => {
    expect(copyTargetFromEvent(undefined)).toBe('');
    expect(copyTargetFromEvent({ type: 'click', target: null })).toBe('');
  });
});

describe('copyLinkTarget', () => {
  it('copies and reports what went to the clipboard', async () => {
    const copyText = vi.fn().mockResolvedValue(undefined);
    const result = await copyLinkTarget('/Users/mt/plan.md', { copyText });

    expect(copyText).toHaveBeenCalledWith('/Users/mt/plan.md');
    expect(result).toEqual({ tone: 'success', title: 'Copied', message: '/Users/mt/plan.md' });
  });

  it('still shows the text when the clipboard is denied', async () => {
    const result = await copyLinkTarget('/Users/mt/plan.md', {
      copyText: vi.fn().mockRejectedValue(new Error('denied')),
    });

    expect(result).toEqual({ tone: 'error', title: 'Could not copy', message: '/Users/mt/plan.md' });
  });
});

describe('copyLinkTarget for code', () => {
  it('copies all of it but names it by its first line', async () => {
    const copyText = vi.fn().mockResolvedValue(undefined);
    const result = await copyLinkTarget('\n.a {\n  color: red;\n}', { copyText, code: true });

    expect(copyText).toHaveBeenCalledWith('\n.a {\n  color: red;\n}');
    expect(result).toEqual({ tone: 'success', title: 'Copied code', message: '.a {…' });
  });

  it('shows a one-line block whole, and clips a long one', async () => {
    const copyText = vi.fn().mockResolvedValue(undefined);

    expect((await copyLinkTarget('npm test', { copyText, code: true })).message).toBe('npm test');
    expect((await copyLinkTarget('x'.repeat(80), { copyText, code: true })).message).toBe(`${'x'.repeat(60)}…`);
  });

  it('says it was code that could not be copied', async () => {
    const result = await copyLinkTarget('   ', {
      copyText: vi.fn().mockRejectedValue(new Error('denied')),
      code: true,
    });

    expect(result).toEqual({ tone: 'error', title: 'Could not copy code', message: '' });
  });
});

describe('showCopied', () => {
  it('marks the button for a moment, counted from the last copy, and gives it its label back', () => {
    vi.useFakeTimers();
    try {
      const button = document.createElement('button');
      button.setAttribute('aria-label', 'Copy code');
      const shown = () => [button.hasAttribute(COPIED_ATTR), button.getAttribute('aria-label')];

      showCopied(button);
      expect(shown()).toEqual([true, 'Copied']);
      vi.advanceTimersByTime(COPIED_MS - 1);
      showCopied(button);
      vi.advanceTimersByTime(COPIED_MS - 1);
      expect(shown()).toEqual([true, 'Copied']);
      vi.advanceTimersByTime(1);
      expect(shown()).toEqual([false, 'Copy code']);
    } finally {
      vi.useRealTimers();
    }
  });
});

describe('writeClipboard', () => {
  it('uses the shell where there is one', async () => {
    const write = vi.fn().mockResolvedValue(true);
    const writeText = vi.fn();

    await writeClipboard('/Users/mt/plan.md', { bridge: { write }, clipboard: { writeText } });

    // Not the browser's: it refuses to write from an unfocused document, which
    // is a copy button that silently does nothing.
    expect(write).toHaveBeenCalledWith('/Users/mt/plan.md');
    expect(writeText).not.toHaveBeenCalled();
  });

  it('uses the browser clipboard when there is no shell', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);

    await writeClipboard('/Users/mt/plan.md', { clipboard: { writeText } });

    expect(writeText).toHaveBeenCalledWith('/Users/mt/plan.md');
  });

  it('falls back on a desktop build whose bridge predates the feature', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);

    await writeClipboard('/x.md', { bridge: {}, clipboard: { writeText } });

    expect(writeText).toHaveBeenCalledWith('/x.md');
  });

  it('lets a failure through to the caller, which reports it', async () => {
    await expect(
      writeClipboard('/x.md', { clipboard: { writeText: vi.fn().mockRejectedValue(new Error('denied')) } })
    ).rejects.toThrow('denied');
  });
});

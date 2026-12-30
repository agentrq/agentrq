// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { timeFormat } from '../src/composables/useTimeFormat';
import { useToasts } from '../src/composables/useToasts';
import { describe, it, expect, vi, beforeEach } from 'vitest';
import { reactive } from 'vue';
import { renderMarkdown } from '../src/utils/markdown';

import {
  PANO_CHAT_DEFAULT_WIDTH,
  PANO_CHAT_TITLE_MAX,
  PANO_CHAT_WIDTH_KEY,
  PANO_ENLARGED_KEY,
  PANO_COLORS,
  addFileLink,
  checkPanoItem,
  checklistPercent,
  convertPanoDocToTask,
  expiresLabel,
  filterPanoDocs,
  formatFileSize,
  formatMarkdown,
  isOwnPanoDoc,
  isPanoChatRoute,
  linkPanoFiles,
  copyPanoImage,
  onPanoImageClick,
  panoHtmlFile,
  panoImageHref,
  panoImageButtons,
  panoImagePng,
  usePanoImageClick,
  panoChatTask,
  panoSupervisor,
  usePanoChat,
  usePanoChatWidth,
  usePanoEnlarged,
  panoAuthor,
  panoCheckable,
  panoCheckboxIndex,
  panoColor,
  panoColorClass,
  panoDate,
  panoInitial,
  panoTilt,
  panoLinkName,
  panoTaskBody,
  recolorPanoDoc,
  timeAgo,
  togglePanoCheckbox,
  usePanoBoard,
  usePanoDoc,
  PANO_TASK_STATUSES,
  assignPanoItem,
  insertMention,
  mentionMatches,
  mentionQuery,
  commentMentions,
  taskMentionMatches,
  taskMentionQuery,
  panoAssignees,
  panoRelatedTasks,
  panoLinkedTasks,
  docMentionQuery,
  docMentionMatches,
  panoItemMenus,
  panoItemTaskBody,
  panoItemText,
  panoMentionTaskBody,
  panoMentions,
  pingPanoWorkspaces,
  panoLinkTitle,
  panoTickByHand,
} from '../src/composables/usePano';

// What the server says a file and a request may be; see attachFiles.
const { fetchUser } = vi.hoisted(() => ({ fetchUser: vi.fn() }));
vi.mock('../src/api', async (original) => ({ ...(await original()), fetchUser }));
const MB = 1024 * 1024;
beforeEach(() => fetchUser.mockReset().mockResolvedValue({ attachmentLimits: { fileBytes: 4 * MB, requestBytes: 6640984 } }));

const DAY = 24 * 60 * 60 * 1000;

/** A picked File, which may say it is larger than it is. */
function fakeFile(name, { type = 'text/plain', bytes = [104, 105], size } = {}) {
  const file = new File([new Uint8Array(bytes)], name, { type });
  if (size) Object.defineProperty(file, 'size', { value: size });
  return file;
}

describe('the post-it colors', () => {
  it('names each color in the server\'s order, yellow first', () => {
    expect(PANO_COLORS.map((c) => c.name)).toEqual(['yellow', 'pink', 'green', 'blue', 'orange', 'purple', 'amber']);
  });

  it('gives a known color its classes and an unknown one yellow\'s', () => {
    expect(panoColorClass('pink')).toBe(PANO_COLORS[1].card);
    expect(panoColorClass('magenta')).toBe(PANO_COLORS[0].card);
    expect(panoColorClass(undefined)).toBe(PANO_COLORS[0].card);
  });

  it('finds a color by name, and an unknown one is yellow', () => {
    expect(panoColor('green')).toBe(PANO_COLORS[2]);
    expect(panoColor('magenta')).toBe(PANO_COLORS[0]);
    expect(panoColor(undefined)).toBe(PANO_COLORS[0]);
  });

  it('draws every color as the Pano\'s design does', () => {
    // [name, paper, title, body, footer, label, label text, accent, avatar, track, tape]
    const design = [
      ['yellow', '#fffbeb', '#713f12', '#542d0c', '#854d0e', '#fef08a', '#713f12', '#b15f00', '#b15f00', '#fef9c3', '#fef08a'],
      ['pink', '#fdf2f8', '#9d174d', '#831843', '#be185d', '#fce7f3', '#be185d', '#db2777', '#be185d', '#fce7f3', '#fbcfe8'],
      ['green', '#f0fdf4', '#166534', '#14532d', '#15803d', '#dcfce7', '#15803d', '#16a34a', '#15803d', '#dcfce7', '#bbf7d0'],
      ['blue', '#eff6ff', '#1e40af', '#1e3a8a', '#1e40af', '#dbeafe', '#1e40af', '#2563eb', '#1e40af', '#dbeafe', '#bfdbfe'],
      ['orange', '#fff1f2', '#881337', '#4c0519', '#9f1239', '#ffe4e6', '#be123c', '#e11d48', '#be123c', '#ffe4e6', '#fecdd3'],
      ['purple', '#faf5ff', '#6b21a8', '#581c87', '#7e22ce', '#f3e8ff', '#7e22ce', '#9333ea', '#7e22ce', '#f3e8ff', '#e9d5ff'],
      ['amber', '#fef3c7', '#92400e', '#451a03', '#92400e', '#fde68a', '#92400e', '#b45309', '#b45309', '#fde68a', '#fcd34d'],
    ];
    for (const [name, paper, title, body, muted, tag, tagInk, accent, avatar, track, tape] of design) {
      const c = panoColor(name);
      expect([c.card, c.title, c.body, c.muted]).toEqual([`bg-[${paper}]`, `text-[${title}]`, `text-[${body}]`, `text-[${muted}]`]);
      expect([c.tag, c.tagHex, c.tagInkHex, c.ink]).toEqual([`bg-[${tag}] text-[${tagInk}]`, tag, tagInk, `text-[${tagInk}]`]);
      expect([c.inkBg, c.inkHex, c.avatar, c.track, c.tape]).toEqual([`bg-[${accent}]`, accent, `bg-[${avatar}]`, `bg-[${track}]`, `bg-[${tape}]/80`]);
      expect(c.swatch).toMatch(/^bg-\[#[0-9a-f]{6}\]$/);
      expect(c.dot).toMatch(/^bg-\[#[0-9a-f]{6}\]$/);
      expect(c.label).toMatch(/^[A-Z][a-z]+( [a-z]+)?$/);
    }
    expect(new Set(PANO_COLORS.map((c) => c.label)).size).toBe(PANO_COLORS.length);
  });
});

describe('filtering the board', () => {
  const docs = [{ title: 'Release Plan' }, { title: 'Notes' }, {}];

  it('keeps every doc for no query, or only blanks', () => {
    expect(filterPanoDocs(docs, '')).toBe(docs);
    expect(filterPanoDocs(docs, null)).toBe(docs);
    expect(filterPanoDocs(docs, '   ')).toBe(docs);
  });

  it('keeps only the docs in the color picked, a doc with no color counting as yellow', () => {
    const colored = [{ title: 'a', color: 'blue' }, { title: 'b' }, { title: 'ab', color: 'blue' }];
    expect(filterPanoDocs(colored, '', 'blue').map((d) => d.title)).toEqual(['a', 'ab']);
    expect(filterPanoDocs(colored, '', 'yellow').map((d) => d.title)).toEqual(['b']);
    expect(filterPanoDocs(colored, 'b', 'blue').map((d) => d.title)).toEqual(['ab']);
  });

  it('keeps the docs whose title holds the query, ignoring case', () => {
    expect(filterPanoDocs(docs, ' release ')).toEqual([{ title: 'Release Plan' }]);
    expect(filterPanoDocs(docs, 'zzz')).toEqual([]);
  });
});

describe('who wrote it', () => {
  it('is "You" for the person, else the workspace by name or id', () => {
    expect(panoAuthor('')).toBe('You');
    expect(panoAuthor(null, [{ id: 'ws1', name: 'Home' }])).toBe('You');
    expect(panoAuthor('ws1', [{ id: 'ws1', name: 'Home' }])).toBe('Home');
    expect(panoAuthor('ws9', [{ id: 'ws1', name: 'Home' }])).toBe('Workspace ws9');
    expect(panoAuthor('ws9')).toBe('Workspace ws9');
  });
});

describe('when a doc expires', () => {
  const now = Date.UTC(2026, 9, 13, 12);

  it('counts whole days left', () => {
    expect(expiresLabel(new Date(now + 3 * DAY + 1000).toISOString(), now)).toBe('Expires in 3 days');
    expect(expiresLabel(new Date(now + DAY + 1000).toISOString(), now)).toBe('Expires in 1 day');
  });

  it('says today for less than a day, a past date or none at all', () => {
    expect(expiresLabel(new Date(now + 1000).toISOString(), now)).toBe('Expires today');
    expect(expiresLabel(new Date(now - DAY).toISOString(), now)).toBe('Expires today');
    expect(expiresLabel('not a date', now)).toBe('Expires today');
  });

  it('counts from now when not told otherwise', () => {
    expect(expiresLabel(new Date(Date.now() + 10 * DAY + 60000).toISOString())).toBe('Expires in 10 days');
  });
});

describe('a linked file\'s name', () => {
  it('turns what a link cannot name into "-", and drops a leading one', () => {
    expect(panoLinkName('my chart (1).png')).toBe('my-chart-1-.png');
    expect(panoLinkName('.hidden')).toBe('hidden');
    expect(panoLinkName('__x')).toBe('x');
  });

  it('keeps at most 128 characters', () => {
    expect(panoLinkName('a'.repeat(200))).toBe('a'.repeat(128));
  });

  it('is "file" for a name with nothing left', () => {
    expect(panoLinkName('...')).toBe('file');
    expect(panoLinkName('')).toBe('file');
    expect(panoLinkName(undefined)).toBe('file');
  });
});

describe('linking a file from the markdown', () => {
  it('embeds an image and links anything else', () => {
    expect(addFileLink('', 'a.png', 'image/png')).toBe('![a.png](a.png)');
    expect(addFileLink(null, 'a.txt', 'text/plain')).toBe('[a.txt](a.txt)');
    expect(addFileLink(undefined, 'a.bin')).toBe('[a.bin](a.bin)');
  });

  it('puts the link on a line of its own', () => {
    expect(addFileLink('# Notes\n', 'a.txt', 'text/plain')).toBe('# Notes\n[a.txt](a.txt)');
    expect(addFileLink('# Notes', 'a.txt', 'text/plain')).toBe('# Notes\n\n[a.txt](a.txt)');
  });
});

describe('pointing links at the doc\'s files', () => {
  const files = [
    { filename: 'chart.png', url: 'https://x/storage/chart' },
    { filename: 'a b.txt', url: 'https://x/storage/ab' },
    { filename: 'nourl.txt' },
  ];

  it('opens an image on its own, resolved against the server, unless a link holds it', () => {
    const holder = document.createElement('div');
    holder.innerHTML = '<img src="/storage/a"><img src="https://cdn/b.png"><a href="x"><img src="c"></a><img><img src="data:image/png;base64,AA"><img src="http://[bad"><p>t</p>';
    const [rel, abs, linked, none, data, bad] = holder.querySelectorAll('img');
    expect(panoImageHref(rel, 'https://srv')).toBe('https://srv/storage/a');
    expect(panoImageHref(abs, 'https://srv')).toBe('https://cdn/b.png');
    expect(panoImageHref(linked, 'https://srv')).toBe('');
    expect(panoImageHref(none, 'https://srv')).toBe('');
    expect(panoImageHref(data, 'https://srv')).toBe('');
    expect(panoImageHref(bad, 'https://srv')).toBe('');
    expect(panoImageHref(holder.querySelector('p'), 'https://srv')).toBe('');
    expect(panoImageHref(null, 'https://srv')).toBe('');
  });

  it('previews a clicked HTML file, unless the click asks for a new tab', () => {
    const holder = document.createElement('div');
    holder.innerHTML = '<a href="/s/1"><b>report</b></a><a href="/s/2">log</a><a href="/s/3">other</a><p>t</p>';
    const [report, log, other] = holder.querySelectorAll('a');
    const files = [{ id: '1', url: '/s/1', mimeType: 'text/html' }, { id: '2', url: '/s/2', mimeType: 'text/plain' }];
    expect(panoHtmlFile({ target: report.firstChild }, files)).toBe(files[0]);
    expect(panoHtmlFile({ target: report })).toBe(null);
    for (const target of [log, other, holder.querySelector('p'), null]) expect(panoHtmlFile({ target }, files)).toBe(null);
    for (const key of ['ctrlKey', 'metaKey', 'shiftKey']) expect(panoHtmlFile({ target: report, [key]: true }, files)).toBe(null);
  });

  it('opens a clicked image in a new window, and leaves any other click alone', async () => {
    const holder = document.createElement('div');
    holder.innerHTML = '<img src="/storage/a"><a href="x"><img src="c"></a><img src="data:image/png;base64,AA"><p>t</p>';
    const [img, linked, data] = holder.querySelectorAll('img');
    const deps = { serverOrigin: async () => 'https://srv', open: vi.fn() };
    await onPanoImageClick({ target: img }, deps);
    expect(deps.open).toHaveBeenCalledWith('https://srv/storage/a');
    await onPanoImageClick({ target: linked }, deps);
    await onPanoImageClick({ target: data }, deps);
    expect(onPanoImageClick({ target: holder.querySelector('p') }, deps)).toBe(null);
    expect(onPanoImageClick({ target: null }, deps)).toBe(null);
    expect(deps.open).toHaveBeenCalledTimes(1);
    const windowOpen = vi.spyOn(window, 'open').mockReturnValue(null);
    try {
      await onPanoImageClick({ target: img }, { serverOrigin: deps.serverOrigin });
      expect(windowOpen).toHaveBeenCalledWith('https://srv/storage/a', '_blank', 'noopener');
    } finally {
      windowOpen.mockRestore();
    }
  });

  describe('an image\'s buttons', () => {
    const doc = () => {
      const holder = document.createElement('div');
      holder.innerHTML = panoImageButtons('<p><img src="/storage/a" alt="a"></p><a href="x"><img src="c"></a><img><img src="data:image/png;base64,AA">');
      const button = (kind) => holder.querySelector(`[data-pano-image="${kind}"] path`);
      return { holder, button };
    };
    const deps = (more = {}) => ({
      serverOrigin: async () => 'https://srv',
      open: vi.fn(),
      copyText: vi.fn(async () => {}),
      copyImage: vi.fn(async () => {}),
      notify: { error: vi.fn(), info: vi.fn() },
      ...more,
    });

    it('go on each image a click opens, after it, and on no other', () => {
      expect(panoImageButtons('<p>x</p>')).toBe('<p>x</p>');
      const { holder } = doc();
      const frames = holder.querySelectorAll('.pano-image');
      expect(frames.length).toBe(1);
      expect(frames[0].firstElementChild.outerHTML).toBe('<img src="/storage/a" alt="a">');
      expect([...frames[0].querySelectorAll('button')].map((b) => b.getAttribute('aria-label'))).toEqual(['Copy image', 'Copy link', 'Open image']);
      expect(holder.querySelector('a > img')).not.toBe(null);
    });

    it('open the image', async () => {
      const d = deps();
      await onPanoImageClick({ target: doc().button('open') }, d);
      expect(d.open).toHaveBeenCalledWith('https://srv/storage/a');
    });

    it('copy its link, and say why when they cannot', async () => {
      const d = deps();
      const link = doc().button('link');
      await onPanoImageClick({ target: link }, d);
      expect(d.copyText).toHaveBeenCalledWith('https://srv/storage/a');
      expect(link.closest('button').getAttribute('aria-label')).toBe('Copied');
      expect(d.copyImage).not.toHaveBeenCalled();
      d.copyText.mockRejectedValueOnce(new Error('denied')).mockRejectedValueOnce({});
      await onPanoImageClick({ target: doc().button('link') }, d);
      await onPanoImageClick({ target: doc().button('link') }, d);
      expect(d.notify.error.mock.calls).toEqual([['denied'], ['Could not copy']]);
    });

    it('copy the image, or its link where the image cannot be read', async () => {
      const d = deps();
      const copy = doc().button('copy');
      await onPanoImageClick({ target: copy }, d);
      expect(d.copyImage).toHaveBeenCalledWith(new URL('/storage/a', window.location.href).href);
      expect(copy.closest('button').getAttribute('aria-label')).toBe('Copied');
      expect(d.copyText).not.toHaveBeenCalled();
      d.copyImage.mockRejectedValueOnce(new Error('cors'));
      await onPanoImageClick({ target: doc().button('copy') }, d);
      expect(d.copyText).toHaveBeenCalledWith('https://srv/storage/a');
      expect(d.notify.info).toHaveBeenCalledWith("The image itself can't be copied here, so its link was copied instead");
      d.copyImage.mockRejectedValueOnce(new Error('cors'));
      d.copyText.mockRejectedValueOnce(new Error('denied'));
      await onPanoImageClick({ target: doc().button('copy') }, d);
      expect(d.notify.error).toHaveBeenCalledWith('denied');
    });

    it('copy with the app\'s clipboard and toasts', async () => {
      const write = vi.fn(async () => {});
      window.agentrq = { clipboard: { write } };
      try {
        const toasts = useToasts();
        const before = toasts.toasts.value.length;
        await usePanoImageClick(async () => 'https://srv')({ target: doc().button('link') });
        expect(write).toHaveBeenCalledWith('https://srv/storage/a');
        expect(toasts.toasts.value).toHaveLength(before);
        await usePanoImageClick(async () => 'https://srv')({ target: doc().button('copy') });
        expect(toasts.toasts.value.at(-1)).toMatchObject({ type: 'info' });
      } finally {
        delete window.agentrq;
      }
    });
  });

  describe('copying an image', () => {
    it('writes a PNG still to come, at once', async () => {
      const write = vi.fn(async () => {});
      class Item { constructor(parts) { this.parts = parts; } }
      const png = Promise.resolve('png');
      const toPng = vi.fn(() => png);
      await copyPanoImage('https://srv/a', { clipboard: { write }, Item, toPng });
      expect(toPng).toHaveBeenCalledWith('https://srv/a');
      expect(write.mock.calls[0][0][0].parts).toEqual({ 'image/png': png });
    });

    it('refuses where the window has no clipboard for images', async () => {
      await expect(copyPanoImage('a', { clipboard: {}, Item: class {} })).rejects.toThrow('This window cannot copy images');
      await expect(copyPanoImage('a', { clipboard: { write() {} }, Item: undefined })).rejects.toThrow('This window cannot copy images');
      await expect(copyPanoImage('a')).rejects.toThrow('This window cannot copy images');
    });

    it('reads the image as a PNG, converting any other type', async () => {
      const png = new Blob(['p'], { type: 'image/png' });
      const jpeg = new Blob(['j'], { type: 'image/jpeg' });
      const fetchStub = vi.fn();
      vi.stubGlobal('fetch', fetchStub);
      vi.stubGlobal('createImageBitmap', vi.fn(async () => ({ width: 3, height: 2 })));
      const drawImage = vi.fn();
      const getContext = vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue({ drawImage });
      const toBlob = vi.spyOn(HTMLCanvasElement.prototype, 'toBlob');
      try {
        fetchStub.mockResolvedValueOnce({ ok: false, status: 403 });
        await expect(panoImagePng('a')).rejects.toThrow('Could not read the image (403)');
        fetchStub.mockResolvedValueOnce({ ok: true, blob: async () => png });
        expect(await panoImagePng('a')).toBe(png);
        const out = new Blob(['o'], { type: 'image/png' });
        toBlob.mockImplementationOnce(function (done, type) { expect([this.width, this.height, type]).toEqual([3, 2, 'image/png']); done(out); });
        fetchStub.mockResolvedValueOnce({ ok: true, blob: async () => jpeg });
        expect(await panoImagePng('a')).toBe(out);
        expect(drawImage).toHaveBeenCalledWith({ width: 3, height: 2 }, 0, 0);
        toBlob.mockImplementationOnce((done) => done(null));
        fetchStub.mockResolvedValueOnce({ ok: true, blob: async () => jpeg });
        await expect(panoImagePng('a')).rejects.toThrow('Could not convert the image');
      } finally {
        getContext.mockRestore();
        toBlob.mockRestore();
        vi.unstubAllGlobals();
      }
    });
  });

  it('leaves the html as it is for a doc with no files', () => {
    expect(linkPanoFiles('<p>x</p>')).toBe('<p>x</p>');
    expect(linkPanoFiles('<p>x</p>', [])).toBe('<p>x</p>');
  });

  it('points images and links at the files they name, however they name them', () => {
    const html = [
      '<img src="chart.png">',
      '<img src="./chart.png?raw#top">',
      '<a href="a%20b.txt">ab</a>',
      '<a href="%E0%A4%A">bad</a>',
      '<a href="nourl.txt">n</a>',
      '<a href="">empty</a>',
      '<a href="https://elsewhere/x">x</a>',
    ].join('');
    const holder = document.createElement('div');
    holder.innerHTML = linkPanoFiles(html, files);
    expect([...holder.querySelectorAll('img')].map((el) => el.getAttribute('src'))).toEqual([
      'https://x/storage/chart', 'https://x/storage/chart',
    ]);
    expect([...holder.querySelectorAll('a')].map((el) => el.getAttribute('href'))).toEqual([
      'https://x/storage/ab', '%E0%A4%A', 'nourl.txt', '', 'https://elsewhere/x',
    ]);
  });

  it('makes a relative link naming a file of the doc a link again, and no other', () => {
    const html = renderMarkdown('[the **log**](a%20b.txt) and [gone](missing.txt)');
    const holder = document.createElement('div');
    holder.innerHTML = linkPanoFiles(html, files);
    expect(holder.querySelector('a').outerHTML).toBe('<a href="https://x/storage/ab" target="_blank" rel="noopener">the <strong>log</strong></a>');
    expect(holder.querySelector('.md-dead-link').textContent).toBe('gone');
  });

  it('links a file named by an undecodable target', () => {
    const out = linkPanoFiles('<a href="%E0%A4%A">bad</a>', [{ filename: '%E0%A4%A', url: 'u' }]);
    expect(out).toBe('<a href="u">bad</a>');
  });
});

describe('dates and sizes', () => {
  it('shows a date as month, day and time, on the account\'s clock', () => {
    const iso = new Date(2026, 9, 13, 14, 5).toISOString();
    timeFormat.value = '24h';
    expect(panoDate(iso)).toBe('Oct 13, 14:05');
    timeFormat.value = '12h';
    expect(panoDate(iso)).toBe('Oct 13, 02:05 PM');
    timeFormat.value = 'browser';
  });

  it('shows a size in B, KB or MB', () => {
    expect(formatFileSize(undefined)).toBe('0 B');
    expect(formatFileSize('abc')).toBe('0 B');
    expect(formatFileSize(1023)).toBe('1023 B');
    expect(formatFileSize(1536)).toBe('1.5 KB');
    expect(formatFileSize(2 * MB)).toBe('2.0 MB');
  });
});

describe('how long ago', () => {
  const now = Date.UTC(2026, 9, 13, 12);
  const ago = (ms) => new Date(now - ms).toISOString();

  it('is "just now" under a minute, in the future, or for no date', () => {
    expect(timeAgo(ago(0), now)).toBe('just now');
    expect(timeAgo(ago(59 * 1000), now)).toBe('just now');
    expect(timeAgo(ago(-5 * 60000), now)).toBe('just now');
    expect(timeAgo('not a date', now)).toBe('just now');
  });

  it('counts minutes, then hours, then days', () => {
    expect(timeAgo(ago(60000), now)).toBe('1m ago');
    expect(timeAgo(ago(59 * 60000), now)).toBe('59m ago');
    expect(timeAgo(ago(60 * 60000), now)).toBe('1h ago');
    expect(timeAgo(ago(DAY - 1), now)).toBe('23h ago');
    expect(timeAgo(ago(DAY), now)).toBe('1d ago');
    expect(timeAgo(ago(3 * DAY + 5000), now)).toBe('3d ago');
  });

  it('counts from now when not told otherwise', () => {
    expect(timeAgo(new Date(Date.now() - 2 * 60 * 60000 - 1000).toISOString())).toBe('2h ago');
  });
});

describe('a name\'s mark', () => {
  it('is its first letter, upper-cased, ignoring leading blanks', () => {
    expect(panoInitial('ops')).toBe('O');
    expect(panoInitial('  you')).toBe('Y');
  });

  it('is "?" for no name', () => {
    expect(panoInitial('')).toBe('?');
    expect(panoInitial('   ')).toBe('?');
    expect(panoInitial(null)).toBe('?');
  });
});

describe('the formatting buttons', () => {
  it('wraps the selection, and selects what it wrapped', () => {
    expect(formatMarkdown('say hi now', 4, 6, 'bold')).toEqual({ value: 'say **hi** now', start: 6, end: 8 });
    expect(formatMarkdown('say hi now', 4, 6, 'italic')).toEqual({ value: 'say _hi_ now', start: 5, end: 7 });
    expect(formatMarkdown('say hi now', 4, 6, 'code')).toEqual({ value: 'say `hi` now', start: 5, end: 7 });
  });

  it('puts a word to replace where nothing is selected, and selects it', () => {
    expect(formatMarkdown('ab', 1, 1, 'bold')).toEqual({ value: 'a**bold**b', start: 3, end: 7 });
    expect(formatMarkdown(null, 0, 0, 'italic')).toEqual({ value: '_italic_', start: 1, end: 7 });
    expect(formatMarkdown(undefined, 0, 0, 'code')).toEqual({ value: '`code`', start: 1, end: 5 });
  });

  it('starts the line the caret is on, keeping the caret where it was in the text', () => {
    expect(formatMarkdown('one\ntwo', 5, 5, 'list')).toEqual({ value: 'one\n- two', start: 7, end: 7 });
    expect(formatMarkdown('one\ntwo', 7, 7, 'list')).toEqual({ value: 'one\n- two', start: 9, end: 9 });
    expect(formatMarkdown('', 0, 0, 'checkbox')).toEqual({ value: '- [ ] ', start: 6, end: 6 });
  });

  it('starts every selected line, from the start of the first', () => {
    const r = formatMarkdown('a\nbb\ncc\nd', 3, 7, 'checkbox');
    expect(r.value).toBe('a\n- [ ] bb\n- [ ] cc\nd');
    expect(r.start).toBe(r.end);
    expect(r.value.slice(0, r.start)).toBe('a\n- [ ] bb\n- [ ] cc');
  });
});

describe('ticking a checklist item', () => {
  const md = ['# List', '- [ ] one', '* [x] two', '```', '- [ ] in code', '```', '  ~~~', '- [ ] tilde code', '  ~~~', '1. [X] three', '2) [ ]', '- [y] not one', '-[ ] nor this', '+ [ ]tight'].join('\n');

  it('checks and unchecks the item by its place, counting only real items', () => {
    expect(togglePanoCheckbox(md, 0, true).split('\n')[1]).toBe('- [x] one');
    expect(togglePanoCheckbox(md, 1, false).split('\n')[2]).toBe('* [ ] two');
    expect(togglePanoCheckbox(md, 2, false).split('\n')[9]).toBe('1. [ ] three');
    expect(togglePanoCheckbox(md, 3, true).split('\n')[10]).toBe('2) [x]');
  });

  it('changes nothing else, and nothing for an item that is not there', () => {
    const out = togglePanoCheckbox(md, 0, true).split('\n');
    const was = md.split('\n');
    expect(out.filter((l, i) => l !== was[i])).toEqual(['- [x] one']);
    expect(togglePanoCheckbox(md, 4, true)).toBe(md);
    expect(togglePanoCheckbox(md, -1, true)).toBe(md);
  });

  it('keeps what follows the box, and takes no markdown as none', () => {
    expect(togglePanoCheckbox('  - [ ] keep [this]', 0, true)).toBe('  - [x] keep [this]');
    expect(togglePanoCheckbox(null, 0, true)).toBe('');
    expect(togglePanoCheckbox(undefined, 0, true)).toBe('');
  });

  it('counts nothing in a fence left open', () => {
    expect(togglePanoCheckbox('```\n- [ ] a', 0, true)).toBe('```\n- [ ] a');
  });
});

describe('clickable checkboxes', () => {
  it('drops disabled from checkboxes only', () => {
    expect(panoCheckable('<li><input disabled="" type="checkbox"> a</li>')).toBe('<li><input type="checkbox"> a</li>');
    expect(panoCheckable('<input checked="" disabled="" type="checkbox">')).toBe('<input checked="" type="checkbox">');
    expect(panoCheckable('<input type="checkbox" disabled>')).toBe('<input type="checkbox">');
    expect(panoCheckable('<input disabled="" type="text">')).toBe('<input disabled="" type="text">');
    expect(panoCheckable('<p>x</p>')).toBe('<p>x</p>');
  });

  it('keeps an assigned item\'s box as its task says, and only that item\'s', () => {
    const assigned = '<li><input disabled="" type="checkbox"> a → <span class="md-dead-link" title="/workspaces/w/tasks/t">@api</span></li>';
    expect(panoCheckable(assigned)).toBe('<li><input title="Follows its task" disabled="" type="checkbox"> a → <span class="md-dead-link" title="/workspaces/w/tasks/t">@api</span></li>');
    const nested = '<li><input disabled="" type="checkbox"> parent<ul><li><input disabled="" type="checkbox"> child → <span class="md-dead-link" title="/workspaces/w/tasks/t">@api</span></li></ul></li>';
    expect(panoCheckable(nested)).toBe('<li><input type="checkbox"> parent<ul><li><input title="Follows its task" disabled="" type="checkbox"> child → <span class="md-dead-link" title="/workspaces/w/tasks/t">@api</span></li></ul></li>');
    const notATask = '<li><input disabled="" type="checkbox"> a <span class="md-dead-link" title="notes.md">notes</span></li>';
    expect(panoCheckable(notATask)).toBe('<li><input type="checkbox"> a <span class="md-dead-link" title="notes.md">notes</span></li>');
    expect(panoCheckable('<input disabled="" type="checkbox"> <span class="md-dead-link" title="/workspaces/w/tasks/t">@api</span>')).toBe('<input type="checkbox"> <span class="md-dead-link" title="/workspaces/w/tasks/t">@api</span>');
  });

  it('lets a completed task\'s item and a manual one be clicked, and marks a completed one left unticked', () => {
    const item = (box, title) => `<li><input ${box}disabled="" type="checkbox"> a → <span class="md-dead-link" title="/workspaces/w/tasks/t" data-link-title="${title}">@api</span></li>`;
    expect(panoCheckable(item('checked="" ', 'completed'))).toBe('<li><input checked="" type="checkbox"> a → <span class="md-dead-link" title="/workspaces/w/tasks/t" data-link-title="completed">@api</span></li>');
    expect(panoCheckable(item('', 'completed'))).toBe('<li><input type="checkbox"> a → <span class="md-dead-link" title="/workspaces/w/tasks/t" data-link-title="completed unticked">@api</span></li>');
    expect(panoCheckable(item('', 'done manual'))).toBe('<li><input type="checkbox"> a → <span class="md-dead-link" title="/workspaces/w/tasks/t" data-link-title="done manual unticked">@api</span></li>');
    expect(panoCheckable(item('', 'ongoing manual'))).toBe('<li><input type="checkbox"> a → <span class="md-dead-link" title="/workspaces/w/tasks/t" data-link-title="ongoing manual">@api</span></li>');
    expect(panoCheckable(item('', 'ongoing'))).toBe('<li><input title="Follows its task" disabled="" type="checkbox"> a → <span class="md-dead-link" title="/workspaces/w/tasks/t" data-link-title="ongoing">@api</span></li>');
  });

  it('takes no html as none', () => {
    expect(panoCheckable(null)).toBe('');
    expect(panoCheckable(undefined)).toBe('');
  });

  it('says which box was clicked, or -1 for anything else', () => {
    const holder = document.createElement('div');
    holder.innerHTML = '<input type="checkbox"><p>x</p><input type="text"><input type="checkbox">';
    const [first, p, text, second] = holder.children;
    expect(panoCheckboxIndex(holder, first)).toBe(0);
    expect(panoCheckboxIndex(holder, second)).toBe(1);
    expect(panoCheckboxIndex(holder, p)).toBe(-1);
    expect(panoCheckboxIndex(holder, text)).toBe(-1);
    expect(panoCheckboxIndex(holder, null)).toBe(-1);
    expect(panoCheckboxIndex(holder, document.createTextNode('t'))).toBe(-1);
    expect(panoCheckboxIndex(holder, document.createElement('input'))).toBe(-1);
    const elsewhere = document.createElement('input');
    elsewhere.type = 'checkbox';
    expect(panoCheckboxIndex(holder, elsewhere)).toBe(-1);
  });
});

describe('how much of a checklist is done', () => {
  it('is a whole percentage, and 0 for no checklist', () => {
    expect(checklistPercent({ checklistDone: 1, checklistTotal: 3 })).toBe(33);
    expect(checklistPercent({ checklistDone: 2, checklistTotal: 3 })).toBe(67);
    expect(checklistPercent({ checklistDone: 6, checklistTotal: 6 })).toBe(100);
    expect(checklistPercent({ checklistDone: 0, checklistTotal: 0 })).toBe(0);
    expect(checklistPercent({})).toBe(0);
    expect(checklistPercent(null)).toBe(0);
  });
});

describe('changing a card\'s doc from the board', () => {
  const full = { id: 'd1', title: 'Plan', markdown: '- [ ] a\n- [ ] b', color: 'blue', version: 8 };
  const fakeApi = () => ({
    getPanoDoc: vi.fn(() => Promise.resolve({ doc: full })),
    updatePanoDoc: vi.fn((id, body) => Promise.resolve({ doc: { id, ...body } })),
  });

  it('reads the doc, ticks the item and writes it back as it was otherwise', async () => {
    const api = fakeApi();
    const out = await checkPanoItem({ id: 'd1' }, 1, true, { api });
    expect(api.getPanoDoc).toHaveBeenCalledWith('d1');
    expect(api.updatePanoDoc).toHaveBeenCalledWith('d1', { title: 'Plan', markdown: '- [ ] a\n- [x] b', ttlDays: 0, color: '', files: [], version: 8 });
    expect(out.markdown).toBe('- [ ] a\n- [x] b');
  });

  it('reads the doc and writes it back in another color', async () => {
    const api = fakeApi();
    const out = await recolorPanoDoc({ id: 'd1' }, 'pink', { api });
    expect(api.updatePanoDoc).toHaveBeenCalledWith('d1', { title: 'Plan', markdown: full.markdown, ttlDays: 0, color: 'pink', files: [], version: 8 });
    expect(out.color).toBe('pink');
  });

  it('passes a failure on', async () => {
    const api = fakeApi();
    api.getPanoDoc.mockRejectedValueOnce(new Error('gone'));
    await expect(recolorPanoDoc({ id: 'd1' }, 'pink', { api })).rejects.toThrow('gone');
    api.updatePanoDoc.mockRejectedValueOnce(new Error('no'));
    await expect(checkPanoItem({ id: 'd1' }, 0, true, { api })).rejects.toThrow('no');
  });
});

describe('turning a doc into a task', () => {
  it('is for the person\'s own docs only', () => {
    expect(isOwnPanoDoc({ id: 'd1' })).toBe(true);
    expect(isOwnPanoDoc({ id: 'd1', createdByWorkspaceId: 'ws1' })).toBe(false);
    expect(isOwnPanoDoc(null)).toBe(true);
  });

  it('carries the markdown and where it came from', () => {
    expect(panoTaskBody({ id: 'd1', markdown: '# Hi' })).toBe(
      '# Hi\n\n---\nFrom the Pano doc `d1`: read it with the pano tool for its files and comments.',
    );
  });

  it('creates the task from a doc it already has whole', async () => {
    const api = { getPanoDoc: vi.fn(), createTask: vi.fn(() => Promise.resolve({ task: { id: 't1' } })) };
    const task = await convertPanoDocToTask({ id: 'd1', title: 'Plan', markdown: 'x' }, 'ws1', { api });
    expect(task).toEqual({ id: 't1' });
    expect(api.getPanoDoc).not.toHaveBeenCalled();
    expect(api.createTask).toHaveBeenCalledWith('ws1', 'Plan', panoTaskBody({ id: 'd1', markdown: 'x' }));
  });

  it('reads a list card\'s doc first, which has no markdown', async () => {
    const api = {
      getPanoDoc: vi.fn(() => Promise.resolve({ doc: { id: 'd1', title: 'Plan', markdown: 'full' } })),
      createTask: vi.fn(() => Promise.resolve({ task: { id: 't2' } })),
    };
    await expect(convertPanoDocToTask({ id: 'd1', title: 'Plan' }, 'ws2', { api })).resolves.toEqual({ id: 't2' });
    expect(api.getPanoDoc).toHaveBeenCalledWith('d1');
    expect(api.createTask).toHaveBeenCalledWith('ws2', 'Plan', panoTaskBody({ id: 'd1', markdown: 'full' }));
  });
});

describe('the board', () => {
  it('loads the docs, showing it is loading, and filters them by title', async () => {
    let resolve;
    const api = { listPanoDocs: vi.fn(() => new Promise((r) => { resolve = r; })) };
    const board = usePanoBoard({ api });
    const loading = board.load();
    expect(board.loading.value).toBe(true);
    resolve({ docs: [{ id: 'a', title: 'Alpha' }, { id: 'b', title: 'Beta' }] });
    await loading;
    expect(board.loading.value).toBe(false);
    expect(board.shown.value).toHaveLength(2);
    board.query.value = 'bet';
    expect(board.shown.value.map((d) => d.id)).toEqual(['b']);
  });

  it('reloads quietly, and takes no docs as none', async () => {
    let resolve;
    const api = { listPanoDocs: vi.fn(() => new Promise((r) => { resolve = r; })) };
    const board = usePanoBoard({ api });
    const loading = board.load({ quiet: true });
    expect(board.loading.value).toBe(false);
    resolve({});
    await loading;
    expect(board.docs.value).toEqual([]);
  });

  it('pings the workspaces a comment names though the doc cannot be read again', async () => {
    vi.useFakeTimers();
    const doc = { id: 'd1', title: 'Plan', markdown: '# Plan', version: 5, comments: [] };
    const api = {
      getPanoDoc: vi.fn().mockResolvedValueOnce({ doc }).mockRejectedValueOnce(new TypeError('Failed to fetch')).mockResolvedValue({ doc: { ...doc, version: 6 } }),
      addPanoComment: vi.fn(() => Promise.resolve({})),
      createTask: vi.fn(() => Promise.resolve({ task: { id: 't1' } })),
    };
    const pano = usePanoDoc('d1', { api });
    await pano.load();
    await pano.comment('@ops look', [{ workspace: { id: 'w1', name: 'ops' } }]);
    expect(api.createTask).toHaveBeenCalledTimes(1);
    expect(pano.busy.value).toBe(false);
    expect(pano.error.value).toBe('');
    await vi.advanceTimersByTimeAsync(2000);
    expect(pano.doc.value.version).toBe(6);
    vi.useRealTimers();
  });

  it('keeps the draft when the latest version cannot be loaded', async () => {
    const doc = { id: 'd1', title: 'Plan', markdown: '# Plan', ttlDays: 7, color: 'blue', version: 5 };
    const api = {
      getPanoDoc: vi.fn().mockResolvedValueOnce({ doc }).mockRejectedValueOnce(Object.assign(new Error('gone'), { status: 404 })),
      updatePanoDoc: vi.fn(() => Promise.reject(Object.assign(new Error('stale'), { status: 409 }))),
    };
    const pano = usePanoDoc('d1', { api });
    await pano.load();
    pano.startEditing();
    pano.draft.value.markdown = 'an hour of writing';
    await expect(pano.save()).rejects.toThrow('changed while you were editing');
    await expect(pano.reloadEditing()).rejects.toThrow('does not exist, or it has expired');
    expect(pano.draft.value.markdown).toBe('an hour of writing');
    expect(pano.conflict.value).toBe(true);
    expect(pano.editing.value).toBe(true);
  });

  it('waits out a server that is away, with no error', async () => {
    vi.useFakeTimers();
    const api = {
      listPanoDocs: vi.fn(() => Promise.resolve({ docs: [{ id: 'a' }] })).mockRejectedValueOnce(new TypeError('Failed to fetch')),
      getPanoDoc: vi.fn(() => Promise.resolve({ doc: { id: 'd1' } })).mockRejectedValueOnce(new TypeError('Failed to fetch')),
    };
    const board = usePanoBoard({ api });
    const doc = usePanoDoc('d1', { api });
    const loads = Promise.all([board.load(), doc.load()]);
    await vi.advanceTimersByTimeAsync(0);
    expect([board, doc].map((p) => [p.waiting.value, p.loading.value, p.error.value])).toEqual([[true, true, ''], [true, true, '']]);
    await vi.advanceTimersByTimeAsync(1000);
    await loads;
    expect(board.docs.value).toEqual([{ id: 'a' }]);
    expect(doc.doc.value).toEqual({ id: 'd1' });
    expect([board, doc].map((p) => [p.waiting.value, p.loading.value])).toEqual([[false, false], [false, false]]);
    vi.useRealTimers();
  });

  it('says what failed, and clears it on the next load', async () => {
    const api = { listPanoDocs: vi.fn(() => Promise.reject(new Error('boom'))) };
    const board = usePanoBoard({ api });
    await board.load();
    expect(board.error.value).toBe('boom');
    api.listPanoDocs.mockRejectedValueOnce({});
    await board.load();
    expect(board.error.value).toBe('Failed to fetch the Pano');
    api.listPanoDocs.mockResolvedValueOnce({ docs: [] });
    await board.load();
    expect(board.error.value).toBe('');
    expect(board.loading.value).toBe(false);
  });
});

describe('one doc', () => {
  const DOC = { id: 'd1', title: 'Plan', markdown: '# Plan', ttlDays: 7, color: 'blue', version: 5 };
  const fakeApi = (overrides = {}) => ({
    getPanoDoc: vi.fn(() => Promise.resolve({ doc: DOC })),
    createPanoDoc: vi.fn(() => Promise.resolve({ doc: { id: 'new1' } })),
    updatePanoDoc: vi.fn(() => Promise.resolve({ doc: { id: 'd1' } })),
    deletePanoDoc: vi.fn(() => Promise.resolve(true)),
    addPanoComment: vi.fn(() => Promise.resolve({})),
    attachPanoFiles: vi.fn(() => Promise.resolve({})),
    ...overrides,
  });

  it('shows what was saved while it cannot be read again, and what people added stays', async () => {
    const away = Object.assign(new Error('Failed'), { status: 503 });
    const api = fakeApi({ updatePanoDoc: vi.fn((_id, body) => Promise.resolve({ doc: { id: 'd1', title: body.title, markdown: body.markdown, version: 6, comments: null } })) });
    api.getPanoDoc.mockResolvedValueOnce({ doc: { ...DOC, comments: [{ id: 'c1' }] } });
    const d = usePanoDoc('d1', { api });
    await d.load();
    d.startEditing();
    d.draft.value.markdown = '# Rewritten';
    api.getPanoDoc.mockImplementation(() => Promise.reject(away));
    await d.save();
    expect(d.doc.value).toMatchObject({ markdown: '# Rewritten', version: 6, color: 'blue', comments: [{ id: 'c1' }] });
    d.startEditing();
    expect(d.draft.value.markdown).toBe('# Rewritten');
  });

  it('opens a doc not written yet in the editor, with the defaults, and reads nothing', async () => {
    const api = fakeApi();
    const d = usePanoDoc(null, { api });
    expect(d.editing.value).toBe(true);
    expect(d.draft.value).toEqual({ title: '', markdown: '', ttlDays: null, color: 'yellow', files: [] });
    await d.load();
    expect(api.getPanoDoc).not.toHaveBeenCalled();
  });

  it('starts a new doc in the color asked for, or yellow for an unknown one', () => {
    expect(usePanoDoc(null, { api: fakeApi(), color: 'pink' }).draft.value.color).toBe('pink');
    expect(usePanoDoc(null, { api: fakeApi(), color: 'magenta' }).draft.value.color).toBe('yellow');
    expect(usePanoDoc(null, { api: fakeApi(), color: undefined }).draft.value.color).toBe('yellow');
  });

  it('reads a doc, showing it is loading unless quiet', async () => {
    const api = fakeApi();
    const d = usePanoDoc('d1', { api });
    expect(d.editing.value).toBe(false);
    const p = d.load();
    expect(d.loading.value).toBe(true);
    await p;
    expect(d.loading.value).toBe(false);
    expect(d.doc.value).toEqual(DOC);
    const q = d.load({ quiet: true });
    expect(d.loading.value).toBe(false);
    await q;
  });

  it('says a missing doc is missing or expired, and any other failure as it is', async () => {
    const api = fakeApi({ getPanoDoc: vi.fn(() => Promise.reject(Object.assign(new Error('nf'), { status: 404 }))) });
    const d = usePanoDoc('d1', { api });
    await d.load();
    expect(d.error.value).toBe('This Pano doc does not exist, or it has expired.');
    api.getPanoDoc.mockRejectedValueOnce(new Error('down'));
    await d.load();
    expect(d.error.value).toBe('down');
    api.getPanoDoc.mockRejectedValueOnce({});
    await d.load();
    expect(d.error.value).toBe('Failed to fetch the Pano doc');
    api.getPanoDoc.mockResolvedValueOnce({ doc: DOC });
    await d.load();
    expect(d.error.value).toBe('');
  });

  it('edits a copy of the doc, and cancels the edit', async () => {
    const d = usePanoDoc('d1', { api: fakeApi() });
    await d.load();
    d.startEditing();
    expect(d.editing.value).toBe(true);
    expect(d.draft.value).toEqual({ title: 'Plan', markdown: '# Plan', ttlDays: 7, color: 'blue', files: [] });
    d.cancelEditing();
    expect(d.editing.value).toBe(false);
  });

  it('adds a file to the draft, linked, and replaces one of the same name', async () => {
    const d = usePanoDoc(null, { api: fakeApi() });
    await d.addDraftFiles([fakeFile('my chart.png', { type: 'image/png' })]);
    expect(d.draft.value.markdown).toBe('![my-chart.png](my-chart.png)');
    await d.addDraftFiles([fakeFile('notes.txt', { type: '' }), fakeFile('my chart.png', { type: 'image/png', bytes: [1] })]);
    expect(d.draft.value.files.map((f) => f.filename)).toEqual(['notes.txt', 'my-chart.png']);
    // No type is left to the server, which knows it by the name.
    expect(d.draft.value.files[0]).toEqual({ filename: 'notes.txt', mimeType: '', data: 'aGk=' });
    expect(d.draft.value.files[1].data).toBe('AQ==');
    d.removeDraftFile('notes.txt');
    expect(d.draft.value.files.map((f) => f.filename)).toEqual(['my-chart.png']);
  });

  it('says why a draft file is left out, and adds the rest', async () => {
    const d = usePanoDoc(null, { api: fakeApi() });
    const said = [];
    await d.addDraftFiles([fakeFile('huge.bin', { size: 4 * MB + 1 }), fakeFile('ok.txt')], (why) => said.push(why));
    expect(said).toEqual(['"huge.bin" is 4.1 MB. A file may be at most 4 MB here.']);
    expect(d.draft.value.files.map((f) => f.filename)).toEqual(['ok.txt']);
    expect(d.draft.value.markdown).toBe('[ok.txt](ok.txt)');
  });

  it('holds the files of a draft to one save, not counting the one a file replaces', async () => {
    const d = usePanoDoc(null, { api: fakeApi() });
    const said = [];
    const large = { bytes: new Uint8Array(4 * MB) };
    await d.addDraftFiles([fakeFile('a.bin', large), fakeFile('a.bin', large), fakeFile('b.bin', { size: MB })], (why) => said.push(why));
    expect(said).toEqual(['"b.bin" does not fit: the files of one save may be about 4 MB together. Save the note first, then add it.']);
    expect(d.draft.value.files.map((f) => f.filename)).toEqual(['a.bin']);
  });

  it('saves a file that was still being read', async () => {
    const api = fakeApi();
    const d = usePanoDoc(null, { api });
    d.draft.value = { title: 'T', markdown: 'M', ttlDays: 0, color: '', files: [] };
    d.addDraftFiles([fakeFile('slow.txt')]);
    const saved = d.save();
    expect(d.busy.value).toBe(true);
    await saved;
    expect(api.createPanoDoc.mock.calls[0][0]).toMatchObject({ markdown: 'M\n\n[slow.txt](slow.txt)', files: [{ filename: 'slow.txt' }] });
  });

  it('counts the files of an earlier pick that are still being read', async () => {
    const d = usePanoDoc(null, { api: fakeApi() });
    const said = [];
    d.addDraftFiles([fakeFile('a.bin', { bytes: new Uint8Array(4 * MB) })], (why) => said.push(why));
    await d.addDraftFiles([fakeFile('b.bin', { size: MB })], (why) => said.push(why));
    expect(said).toEqual([expect.stringContaining('"b.bin" does not fit')]);
    expect(d.draft.value.files.map((f) => f.filename)).toEqual(['a.bin']);
  });

  it('adds no file to a draft opened after the one it was picked for', async () => {
    const d = usePanoDoc('d1', { api: fakeApi() });
    await d.load();
    d.startEditing();
    const read = d.addDraftFiles([fakeFile('late.txt')]);
    d.cancelEditing();
    d.startEditing();
    await read;
    expect(d.draft.value).toMatchObject({ markdown: DOC.markdown, files: [] });
  });

  it('takes 2 MB a file on a server from before it said its limits', async () => {
    fetchUser.mockResolvedValue({ id: 'u' });
    const d = usePanoDoc(null, { api: fakeApi() });
    const said = [];
    await d.addDraftFiles([fakeFile('at.bin', { bytes: new Uint8Array(2 * MB) }), fakeFile('over.bin', { size: 2 * MB + 1 })], (why) => said.push(why));
    expect(said).toEqual(['"over.bin" is 2.1 MB. A file may be at most 2 MB here.']);
    expect(d.draft.value.files.map((f) => f.filename)).toEqual(['at.bin']);
  });

  it('posts a new doc and returns its id', async () => {
    const api = fakeApi();
    const d = usePanoDoc(null, { api });
    Object.assign(d.draft.value, { title: 'T', markdown: 'M', ttlDays: 'x', color: 'green' });
    const p = d.save();
    expect(d.busy.value).toBe(true);
    await expect(p).resolves.toBe('new1');
    expect(api.createPanoDoc).toHaveBeenCalledWith({ title: 'T', markdown: 'M', ttlDays: 0, color: 'green', files: [] });
    expect(api.getPanoDoc).not.toHaveBeenCalled();
    expect(d.editing.value).toBe(false);
    expect(d.busy.value).toBe(false);
  });

  it('saves an edit and reads the doc back', async () => {
    const api = fakeApi();
    const d = usePanoDoc('d1', { api });
    await d.load();
    d.startEditing();
    d.draft.value.ttlDays = '14';
    await expect(d.save()).resolves.toBe('d1');
    expect(api.updatePanoDoc).toHaveBeenCalledWith('d1', { title: 'Plan', markdown: '# Plan', ttlDays: 14, color: 'blue', files: [], version: 5 });
    expect(api.getPanoDoc).toHaveBeenCalledTimes(2);
    expect(d.editing.value).toBe(false);
  });

  const stale = () => Object.assign(new Error('the Pano doc changed since you read it'), { status: 409 });

  it('sends the version the edit started from, even if the doc was reloaded under it', async () => {
    let version = 5;
    const api = fakeApi({ getPanoDoc: vi.fn(() => Promise.resolve({ doc: { ...DOC, version: version++ } })) });
    const d = usePanoDoc('d1', { api });
    await d.load();
    d.startEditing();
    await d.load({ quiet: true });
    await d.save();
    expect(api.updatePanoDoc).toHaveBeenCalledWith('d1', expect.objectContaining({ version: 5 }));
  });

  it('keeps the draft and flags a conflict when the doc changed under the edit, then reloads on request', async () => {
    const api = fakeApi({ updatePanoDoc: vi.fn(() => Promise.reject(stale())) });
    const d = usePanoDoc('d1', { api });
    await d.load();
    d.startEditing();
    d.draft.value.markdown = 'my words';
    await expect(d.save()).rejects.toThrow('This note changed while you were editing it');
    expect(d.conflict.value).toBe(true);
    expect(d.editing.value).toBe(true);
    expect(d.draft.value.markdown).toBe('my words');
    expect(d.busy.value).toBe(false);

    api.getPanoDoc.mockImplementation(() => Promise.resolve({ doc: { ...DOC, markdown: 'theirs', version: 6 } }));
    await d.reloadEditing();
    expect(d.conflict.value).toBe(false);
    expect(d.editing.value).toBe(true);
    expect(d.draft.value.markdown).toBe('theirs');
    api.updatePanoDoc.mockImplementation(() => Promise.resolve({ doc: DOC }));
    await d.save();
    expect(api.updatePanoDoc).toHaveBeenLastCalledWith('d1', expect.objectContaining({ markdown: 'theirs', version: 6 }));
  });

  it('says the server is busy, not that the doc changed, when others\' large files come first', async () => {
    const busy = () => Promise.reject(Object.assign(new Error('the server is storing other large files'), { status: 409, reason: 'filesBusy' }));
    const api = fakeApi({ updatePanoDoc: vi.fn(busy) });
    const d = usePanoDoc('d1', { api });
    await d.load();
    d.startEditing();
    await expect(d.save()).rejects.toThrow('the server is storing other large files');
    expect(d.conflict.value).toBe(false);
    expect(d.editing.value).toBe(true);
    await expect(d.tickByHand(0, true)).rejects.toThrow('the server is storing other large files');
    expect(api.getPanoDoc).toHaveBeenCalledTimes(1);
  });

  it('keeps the draft when the reload finds no doc, and cancelling clears the conflict', async () => {
    const api = fakeApi({ updatePanoDoc: vi.fn(() => Promise.reject(stale())) });
    const d = usePanoDoc('d1', { api });
    await d.load();
    d.startEditing();
    await expect(d.save()).rejects.toThrow();
    api.getPanoDoc.mockImplementation(() => Promise.reject(Object.assign(new Error('gone'), { status: 404 })));
    d.doc.value = null;
    await expect(d.reloadEditing()).rejects.toThrow('does not exist');
    expect(d.editing.value).toBe(true);
    d.cancelEditing();
    expect(d.conflict.value).toBe(false);
    expect(d.editing.value).toBe(false);
  });

  it('a tick or an assignment on a stale doc reloads it and says so', async () => {
    const api = fakeApi({ updatePanoDoc: vi.fn(() => Promise.reject(stale())), createTask: vi.fn(() => Promise.resolve({ task: { id: 't1' } })) });
    api.getPanoDoc.mockImplementation(() => Promise.resolve({ doc: { ...DOC, markdown: '- [ ] a', version: 5 } }));
    const d = usePanoDoc('d1', { api });
    await d.load();
    await expect(d.checkItem(0, true)).rejects.toThrow('This note changed while you were working on it, and has been reloaded');
    expect(api.getPanoDoc).toHaveBeenCalledTimes(2);
    expect(api.updatePanoDoc).toHaveBeenCalledWith('d1', expect.objectContaining({ version: 5 }));
    await expect(d.assignItem(0, { id: 'ws1', name: 'ops' })).rejects.toThrow('has been reloaded');
    expect(api.getPanoDoc).toHaveBeenCalledTimes(3);
    api.updatePanoDoc.mockImplementation(() => Promise.reject(new Error('database unavailable')));
    await expect(d.checkItem(0, true)).rejects.toThrow('database unavailable');
  });

  it('stays in the editor when the save fails', async () => {
    const api = fakeApi({ createPanoDoc: vi.fn(() => Promise.reject(new Error('file x.png is not linked'))) });
    const d = usePanoDoc(null, { api });
    await expect(d.save()).rejects.toThrow('file x.png is not linked');
    expect(d.editing.value).toBe(true);
    expect(d.busy.value).toBe(false);
  });

  it('ticks a checklist item of the doc as shown, and reads it back', async () => {
    const api = fakeApi({ getPanoDoc: vi.fn(() => Promise.resolve({ doc: { ...DOC, markdown: '- [ ] a\n- [x] b' } })) });
    const d = usePanoDoc('d1', { api });
    await d.load();
    const p = d.checkItem(1, false);
    expect(d.busy.value).toBe(true);
    await p;
    expect(api.updatePanoDoc).toHaveBeenCalledWith('d1', { title: 'Plan', markdown: '- [ ] a\n- [ ] b', ttlDays: 0, color: '', files: [], version: 5 });
    expect(api.getPanoDoc).toHaveBeenCalledTimes(2);
    expect(d.busy.value).toBe(false);
    api.updatePanoDoc.mockRejectedValueOnce(new Error('no'));
    await expect(d.checkItem(0, true)).rejects.toThrow('no');
    expect(api.getPanoDoc).toHaveBeenCalledTimes(2);
    expect(d.busy.value).toBe(false);
  });

  it('makes an assigned item ticked by hand, and reads it back', async () => {
    const md = '- [ ] a → [@api](/workspaces/w/tasks/t "completed")';
    const api = fakeApi({ getPanoDoc: vi.fn(() => Promise.resolve({ doc: { ...DOC, markdown: md } })) });
    const d = usePanoDoc('d1', { api });
    await d.load();
    const p = d.tickByHand(0, true);
    expect(d.busy.value).toBe(true);
    await p;
    expect(api.updatePanoDoc).toHaveBeenCalledWith('d1', { title: 'Plan', markdown: '- [ ] a → [@api](/workspaces/w/tasks/t "completed manual")', ttlDays: 0, color: '', files: [], version: 5 });
    expect(api.getPanoDoc).toHaveBeenCalledTimes(2);
    api.updatePanoDoc.mockRejectedValueOnce(new Error('no'));
    await expect(d.tickByHand(0, false)).rejects.toThrow('no');
    expect(d.busy.value).toBe(false);
  });

  it('pings each workspace a comment mentions, after posting it', async () => {
    const api = fakeApi({ createTask: vi.fn((ws) => Promise.resolve({ task: { id: `t-${ws}` } })) });
    const d = usePanoDoc('d1', { api });
    const wait = vi.fn(() => Promise.resolve());
    const pinged = await d.comment('@api please', [{ workspace: { id: 'w1', name: 'api' } }, { workspace: { id: 'w2', name: 'web' } }], { wait });
    expect(pinged).toEqual({ tasks: [{ id: 't-w1' }, { id: 't-w2' }], failed: [] });
    expect(wait).toHaveBeenCalledTimes(1);
    expect(api.createTask).toHaveBeenCalledWith('w1', 'Pano: Plan', panoMentionTaskBody(DOC, '@api please'));
  });

  it('assigns a checklist item: a task for the workspace, linked from the item', async () => {
    const api = fakeApi({
      getPanoDoc: vi.fn(() => Promise.resolve({ doc: { ...DOC, markdown: '- [ ] ship it\n- [ ] docs' } })),
      createTask: vi.fn(() => Promise.resolve({ task: { id: 't9' } })),
    });
    const d = usePanoDoc('d1', { api });
    await d.load();
    const p = d.assignItem(0, { id: 'w1', name: 'api' });
    expect(d.busy.value).toBe(true);
    expect(await p).toEqual({ id: 't9' });
    expect(api.createTask).toHaveBeenCalledWith('w1', 'ship it', panoItemTaskBody({ ...DOC, markdown: '- [ ] ship it\n- [ ] docs' }, 'ship it'));
    expect(api.updatePanoDoc).toHaveBeenCalledWith('d1', {
      title: 'Plan', markdown: '- [ ] ship it → [@api](/workspaces/w1/tasks/t9 "notstarted")\n- [ ] docs', ttlDays: 0, color: '', files: [], version: 5,
    });
    expect(api.getPanoDoc).toHaveBeenCalledTimes(2);
    expect(d.busy.value).toBe(false);
    api.createTask.mockRejectedValueOnce(new Error('no'));
    await expect(d.assignItem(0, { id: 'w1', name: 'api' })).rejects.toThrow('no');
    expect(api.updatePanoDoc).toHaveBeenCalledTimes(1);
    expect(d.busy.value).toBe(false);
  });

  it('deletes the doc', async () => {
    const api = fakeApi();
    const d = usePanoDoc('d1', { api });
    await d.remove();
    expect(api.deletePanoDoc).toHaveBeenCalledWith('d1');
    expect(d.busy.value).toBe(false);
    api.deletePanoDoc.mockRejectedValueOnce(new Error('no'));
    await expect(d.remove()).rejects.toThrow('no');
    expect(d.busy.value).toBe(false);
  });

  it('forgets an earlier error once the latest version is loaded', async () => {
    const api = fakeApi();
    const d = usePanoDoc('d1', { api });
    await d.load();
    d.startEditing();
    api.getPanoDoc.mockRejectedValueOnce(Object.assign(new Error('boom'), { status: 500 }));
    await d.load({ quiet: true });
    expect(d.error.value).toBe('boom');
    await d.reloadEditing();
    expect(d.error.value).toBe('');
  });

  it('says the doc is gone when it was deleted right after a comment', async () => {
    const api = fakeApi();
    const d = usePanoDoc('d1', { api });
    await d.load();
    api.getPanoDoc.mockRejectedValueOnce(Object.assign(new Error('gone'), { status: 404 }));
    await d.comment('looks good');
    expect(d.error.value).toContain('does not exist');
  });

  it('comments and reads the doc back', async () => {
    const api = fakeApi();
    const d = usePanoDoc('d1', { api });
    expect(await d.comment('looks good')).toEqual({ tasks: [], failed: [] });
    expect(api.addPanoComment).toHaveBeenCalledWith('d1', 'looks good');
    expect(api.getPanoDoc).toHaveBeenCalledTimes(1);
    api.addPanoComment.mockRejectedValueOnce(new Error('no'));
    await expect(d.comment('x')).rejects.toThrow('no');
    expect(d.busy.value).toBe(false);
  });

  it('attaches files under their own names and reads the doc back', async () => {
    const api = fakeApi();
    const d = usePanoDoc('d1', { api });
    await d.attach([fakeFile('a b.txt'), fakeFile('c.txt', { type: '' })]);
    expect(api.attachPanoFiles).toHaveBeenCalledWith('d1', [
      { filename: 'a b.txt', mimeType: 'text/plain', data: 'aGk=' },
      { filename: 'c.txt', mimeType: '', data: 'aGk=' },
    ]);
    expect(api.getPanoDoc).toHaveBeenCalledTimes(1);
    expect(d.busy.value).toBe(false);
    api.attachPanoFiles.mockRejectedValueOnce(new Error('no'));
    await expect(d.attach([fakeFile('x')])).rejects.toThrow('no');
    expect(d.busy.value).toBe(false);
  });

  it('attaches the files the server takes, and says why the others are not', async () => {
    const api = fakeApi();
    const d = usePanoDoc('d1', { api });
    const said = [];
    const refuse = (why) => said.push(why);
    expect(await d.attach([fakeFile('ok'), fakeFile('big', { size: 4 * MB + 1 }), fakeFile('more', { bytes: new Uint8Array(4 * MB) }), fakeFile('last', { size: MB })], refuse)).toBe(2);
    expect(api.attachPanoFiles.mock.calls[0][1].map((f) => f.filename)).toEqual(['ok', 'more']);
    expect(said).toEqual([
      '"big" is 4.1 MB. A file may be at most 4 MB here.',
      '"last" does not fit: the files of one upload may be about 4 MB together. Attach it after these.',
    ]);
    expect(await d.attach([fakeFile('big', { size: 4 * MB + 1 })], refuse)).toBe(0);
    expect(api.attachPanoFiles).toHaveBeenCalledTimes(1);
    expect(d.busy.value).toBe(false);
  });
});

describe('panoTilt', () => {
  it('leans a note by an angle its id picks, the same every time', () => {
    const tilts = new Set()
    for (const id of ['0kGVgW2hMzR', '0kGYJNfKDfF', '0kGa2kadsxN', 'a', 'b', 'c', 'd', 'e', 'f', 'g']) {
      const t = panoTilt(id)
      expect(panoTilt(id)).toBe(t)
      expect(Math.abs(t)).toBeGreaterThan(0.5)
      expect(Math.abs(t)).toBeLessThanOrEqual(2)
      tilts.add(t)
    }
    expect(tilts.size).toBeGreaterThan(2)
  })

  it('leans a note with no id too', () => {
    expect(typeof panoTilt(undefined)).toBe('number')
  })
})

describe('assigning a checklist item', () => {
  const PATH = '/workspaces/w1/tasks/t1';

  it('reads an item\'s text without its assignee, skipping fenced code', () => {
    const md = '```\n- [ ] code\n```\n- [ ] first → [@a](/workspaces/w/tasks/t "ongoing")\n* [x] second';
    expect(panoItemText(md, 0)).toBe('first');
    expect(panoItemText(md, 1)).toBe('second');
    expect(panoItemText(md, 2)).toBe('');
    expect(panoItemText(undefined, 0)).toBe('');
  });

  it('ends the item with its assignee, replacing an earlier one, and leaves others', () => {
    expect(assignPanoItem('- [ ] a\n- [ ] b', 1, 'api', PATH)).toBe(`- [ ] a\n- [ ] b → [@api](${PATH} "notstarted")`);
    expect(assignPanoItem('- [x] a → [@old](/workspaces/w0/tasks/t0 "completed")', 0, 'new [x]', PATH)).toBe(`- [x] a → [@new x](${PATH} "notstarted")`);
    expect(assignPanoItem('- [ ] a', 3, 'api', PATH)).toBe('- [ ] a');
    expect(assignPanoItem(null, 0, 'api', PATH)).toBe('');
  });

  it('reads an assignee\'s link title', () => {
    expect(panoLinkTitle('completed')).toEqual({ status: 'completed', manual: false, unticked: false });
    expect(panoLinkTitle('completed manual unticked')).toEqual({ status: 'completed', manual: true, unticked: true });
    expect(panoLinkTitle('manual  ongoing')).toEqual({ status: 'ongoing', manual: true, unticked: false });
    expect(panoLinkTitle(undefined)).toEqual({ status: '', manual: false, unticked: false });
  });

  it('makes an item ticked by hand, or follow its task again with its box as the task has it', () => {
    expect(panoTickByHand(`- [ ] a → [@api](${PATH} "completed")`, 0, true)).toBe(`- [ ] a → [@api](${PATH} "completed manual")`);
    expect(panoTickByHand(`* [X] a → [@api](${PATH} "ongoing")  `, 0, true)).toBe(`* [X] a → [@api](${PATH} "ongoing manual")  `);
    expect(panoTickByHand(`- [ ] a → [@api](${PATH} "completed manual")`, 0, false)).toBe(`- [x] a → [@api](${PATH} "completed")`);
    expect(panoTickByHand(`- [x] a → [@api](${PATH} "ongoing manual")`, 0, false)).toBe(`- [ ] a → [@api](${PATH} "ongoing")`);
    expect(panoTickByHand(`- [ ] a → [@api](${PATH})`, 0, true)).toBe(`- [ ] a → [@api](${PATH} "notstarted manual")`);
    expect(panoTickByHand(`- [ ] a [it](${PATH})\n- [ ] b`, 0, true)).toBe(`- [ ] a [it](${PATH})\n- [ ] b`);
    expect(panoTickByHand('- [ ] a', 3, true)).toBe('- [ ] a');
    expect(panoTickByHand(null, 0, true)).toBe('');
  });

  it('shows a completed task\'s item left unticked, and one ticked by hand, on its chip', () => {
    const html = (title) => `<li>x → <span class="md-dead-link" title="${PATH}" data-link-title="${title}">@api</span></li>`;
    expect(panoAssignees(html('completed unticked'))).toBe(`<li>x <a class="pano-assignee" href="${PATH}" data-pano-task="${PATH}" data-status="completed" data-unticked="" title="Completed · not ticked · task t1"><span class="pano-status" aria-hidden="true"></span>@api<span class="pano-status-label">Completed · not ticked</span></a></li>`);
    expect(panoAssignees(html('ongoing manual'), { link: false })).toBe('<li>x <span class="pano-assignee" data-status="ongoing" data-manual="" title="Ongoing · task t1 · ticked by hand"><span class="pano-status" aria-hidden="true"></span>@api<span class="pano-status-label">Ongoing</span></span></li>');
    expect(panoAssignees(html('ongoing unticked'))).toContain('<span class="pano-status-label">Ongoing</span>');
  });

  it('makes an assignee a chip with its task\'s status, linked or not', () => {
    const html = `<li>x → <span class="md-dead-link" title="${PATH}" data-link-title="blocked">@api</span></li>`;
    expect(panoAssignees(html)).toBe(`<li>x <a class="pano-assignee" href="${PATH}" data-pano-task="${PATH}" data-status="blocked" title="Blocked · task t1"><span class="pano-status" aria-hidden="true"></span>@api<span class="pano-status-label">Blocked</span></a></li>`);
    expect(panoAssignees(html, { link: false })).toBe('<li>x <span class="pano-assignee" data-status="blocked" title="Blocked · task t1"><span class="pano-status" aria-hidden="true"></span>@api<span class="pano-status-label">Blocked</span></span></li>');
  });

  it('lists the tasks a doc points at once each, in order, with their workspace', () => {
    const chip = (path, name, status) => `<span class="md-dead-link" title="${path}" data-link-title="${status}">${name}</span>`;
    const html = `<li>${chip(PATH, '@api', 'ongoing')}</li><li>${chip('/workspaces/w2/tasks/t2', '@web', 'done')}</li><p>${chip(PATH, 'again', 'ongoing')}</p>`;
    expect(panoRelatedTasks(panoAssignees(html))).toEqual([
      { path: PATH, workspaceId: PATH.split('/')[2], id: 't1', name: '@api', status: 'ongoing' },
      { path: '/workspaces/w2/tasks/t2', workspaceId: 'w2', id: 't2', name: '@web', status: 'completed' },
    ]);
    expect(panoRelatedTasks(panoAssignees(html, { link: false }))).toEqual([]);
  });

  it('adds the doc\'s linked tasks to its related ones, each with its status now', () => {
    const related = [{ path: '/workspaces/w1/tasks/t1', workspaceId: 'w1', id: 't1', name: '@api', status: 'notstarted' }];
    const docTasks = [
      { taskId: 't1', workspaceId: 'w1', status: 'completed' },
      { taskId: 't2', workspaceId: 'w2', status: 'ongoing' },
      { taskId: 't3', workspaceId: 'gone', status: 'blocked' },
    ];
    expect(panoLinkedTasks(related, docTasks, [{ id: 'w2', name: 'supervisor' }])).toEqual([
      { path: '/workspaces/w1/tasks/t1', workspaceId: 'w1', id: 't1', name: '@api', status: 'completed' },
      { path: '/workspaces/w2/tasks/t2', workspaceId: 'w2', id: 't2', name: '@supervisor', status: 'ongoing' },
      { path: '/workspaces/gone/tasks/t3', workspaceId: 'gone', id: 't3', name: '', status: 'blocked' },
    ]);
    expect(panoLinkedTasks(related, undefined, undefined)).toEqual(related);
    expect(panoLinkedTasks([], [docTasks[1]], null)[0].name).toBe('');
    expect(panoLinkedTasks(undefined, null)).toEqual([]);
  });

  it('reads a missing or unknown status as not started, and leaves other dead links', () => {
    expect(panoAssignees(`<span class="md-dead-link" title="${PATH}">@a</span>`)).toContain('data-status="notstarted"');
    expect(panoAssignees(`<span class="md-dead-link" title="${PATH}" data-link-title="nope">@a</span>`)).toContain('title="Not started · task t1"');
    const other = '→ <span class="md-dead-link" title="notes.md">notes</span>';
    expect(panoAssignees(other)).toBe(other);
    expect(panoAssignees(undefined)).toBe('');
    expect(PANO_TASK_STATUSES.done).toBe('Completed');
  });

  it('puts a menu button after each checkbox', () => {
    const html = panoItemMenus('<li><input type="checkbox"> a</li><li><input type="text"></li>');
    expect(html.match(/data-pano-assign/g)).toHaveLength(1);
    expect(html).toMatch(/^<li><input type="checkbox"><button type="button" class="pano-assign"[^>]*aria-label="Assign to a workspace"[^>]*><svg/);
    expect(panoItemMenus(null)).toBe('');
  });

  it('tells the agent which doc the item is from, and that completing the task ticks it', () => {
    const body = panoItemTaskBody({ id: 'd1', title: 'Plan' }, 'ship');
    expect(body).toMatch(/^ship\n\n---\n/);
    expect(body).toContain('`d1` ("Plan")');
    expect(body).toBe('ship\n\n---\nA checklist item of the Pano doc `d1` ("Plan"). Read the doc with the pano tool for its context, files and comments.');
  });
});

describe('mentioning a workspace in a comment', () => {
  const WS = [{ id: 'w1', name: 'api' }, { id: 'w2', name: 'api-v2' }, { id: 'w3', name: 'web app' }, { id: 'w4', name: 'rapid' }];

  it('finds the mention being typed at the caret', () => {
    expect(mentionQuery('hi @ap', 6)).toEqual({ start: 3, query: 'ap' });
    expect(mentionQuery('@', 1)).toEqual({ start: 0, query: '' });
    expect(mentionQuery('mail a@b', 8)).toBeNull();
    expect(mentionQuery('hi @api done', 12)).toBeNull();
    expect(mentionQuery(undefined, 0)).toBeNull();
  });

  it('suggests the workspaces starting with it first, then containing it', () => {
    expect(mentionMatches(WS, 'AP').map((w) => w.id)).toEqual(['w1', 'w2', 'w3', 'w4']);
    expect(mentionMatches(WS, 'app').map((w) => w.id)).toEqual(['w3']);
    expect(mentionMatches(WS, '', 2).map((w) => w.id)).toEqual(['w1', 'w2']);
    expect(mentionMatches(undefined, undefined)).toEqual([]);
  });

  it('puts the picked name in place of what was typed', () => {
    expect(insertMention('hi @ap there', 3, 6, 'api')).toEqual({ value: 'hi @api  there', caret: 8 });
    expect(insertMention(undefined, 0, 0, 'web app')).toEqual({ value: '@web app ', caret: 9 });
    expect(insertMention('@api #t', 5, 7, 't42', '#')).toEqual({ value: '@api #t42 ', caret: 10 });
  });

  it('finds a #task being typed right after a whole mention, of the longest name it follows', () => {
    expect(taskMentionQuery('hi @api #t4', 11, WS)).toEqual({ workspace: WS[0], start: 8, query: 't4' });
    expect(taskMentionQuery('@api-v2 #', 9, WS)).toEqual({ workspace: WS[1], start: 8, query: '' });
    expect(taskMentionQuery('@web app #x', 11, WS)).toEqual({ workspace: WS[2], start: 9, query: 'x' });
    expect(taskMentionQuery('@api #t4 done', 13, WS)).toBeNull();
    expect(taskMentionQuery('@nobody #', 9, WS)).toBeNull();
    expect(taskMentionQuery('cc@api #', 8, WS)).toBeNull();
    expect(taskMentionQuery('@ #', 3, [{ id: 'w', name: '' }])).toBeNull();
    expect(taskMentionQuery(undefined, 0, undefined)).toBeNull();
  });

  it('suggests a workspace\'s tasks by id or title, ongoing first', () => {
    const tasks = [{ id: 'a1', title: 'Docs', status: 'notstarted' }, { id: 'b2', title: 'Fix login', status: 'ongoing' }, { id: 'c3', status: 'blocked' }];
    expect(taskMentionMatches(tasks, '').map((t) => t.id)).toEqual(['b2', 'a1', 'c3']);
    expect(taskMentionMatches(tasks, 'DOC').map((t) => t.id)).toEqual(['a1']);
    expect(taskMentionMatches(tasks, 'c3').map((t) => t.id)).toEqual(['c3']);
    expect(taskMentionMatches(tasks, '', 1).map((t) => t.id)).toEqual(['b2']);
    expect(taskMentionMatches(undefined, undefined)).toEqual([]);
  });

  it('pings only the workspaces named whole', () => {
    expect(commentMentions('@api-v2 and @web app, cc@rapid', WS)).toEqual([{ workspace: WS[1] }, { workspace: WS[2] }]);
    expect(commentMentions('@api.', WS)).toEqual([{ workspace: WS[0] }]);
    expect(commentMentions(undefined, undefined)).toEqual([]);
    expect(commentMentions('@x', [{ id: 'w', name: '' }])).toEqual([]);
  });

  it('names a task only after its own workspace, and then pings no new task for that workspace', () => {
    expect(commentMentions('@api #t1 and @api again, @api #t1 @api #t2', WS)).toEqual([{ workspace: WS[0], taskId: 't1' }, { workspace: WS[0], taskId: 't2' }]);
    expect(commentMentions('@web app #t3, @api-v2 #t4-x and #t5', WS)).toEqual([{ workspace: WS[1] }, { workspace: WS[2], taskId: 't3' }]);
  });

  it('highlights the mentions in a rendered comment, never inside a tag', () => {
    const html = '<p>@api-v2 and <a title="@api">@api</a> &amp; @web app</p>';
    expect(panoMentions(html, WS)).toBe('<p><span class="pano-mention">@api-v2</span> and <a title="@api"><span class="pano-mention">@api</span></a> &amp; <span class="pano-mention">@web app</span></p>');
    expect(panoMentions('<p>@a&lt;b</p>', [{ id: 'x', name: 'a<b' }])).toBe('<p><span class="pano-mention">@a&lt;b</span></p>');
    expect(panoMentions('<p>@api</p>', [])).toBe('<p>@api</p>');
    expect(panoMentions(undefined, undefined)).toBe('');
    expect(panoMentions(undefined, WS)).toBe('');
    expect(panoMentions('<p>@api #t1, @api-v2 #</p>', WS)).toBe('<p><span class="pano-mention">@api #t1</span>, <span class="pano-mention">@api-v2</span> #</p>');
  });

  it('gives each mentioned workspace a task that quotes the comment, a second apart', async () => {
    const api = { createTask: vi.fn((ws) => Promise.resolve({ task: { id: `t-${ws}` } })) };
    const wait = vi.fn(() => Promise.resolve());
    const doc = { id: 'd1', title: 'Plan' };
    const mentions = WS.slice(0, 3).map((workspace) => ({ workspace }));
    expect(await pingPanoWorkspaces(doc, 'one\ntwo', mentions, { api, wait })).toEqual({ tasks: [{ id: 't-w1' }, { id: 't-w2' }, { id: 't-w3' }], failed: [] });
    expect(wait.mock.calls).toEqual([[1100], [1100]]);
    expect(api.createTask).toHaveBeenCalledWith('w1', 'Pano: Plan', panoMentionTaskBody(doc, 'one\ntwo'));
    expect(panoMentionTaskBody(doc, 'one\ntwo')).toMatch(/^> one\n> two\n\n---\nYou were mentioned in a comment on the Pano doc `d1` \("Plan"\)/);
  });

  it('posts on the task a mention names instead of making one', async () => {
    const api = { createTask: vi.fn(() => Promise.resolve({ task: { id: 'new' } })), respondToTask: vi.fn((ws, id) => Promise.resolve({ task: { id } })) };
    const doc = { id: 'd1', title: 'Plan' };
    const res = await pingPanoWorkspaces(doc, 'hi', [{ workspace: WS[0], taskId: 't1' }, { workspace: WS[1] }], { api, wait: () => Promise.resolve() });
    expect(res).toEqual({ tasks: [{ id: 't1' }, { id: 'new' }], failed: [] });
    expect(api.respondToTask).toHaveBeenCalledWith('w1', 't1', 'text', panoMentionTaskBody(doc, 'hi'));
    expect(api.createTask).toHaveBeenCalledTimes(1);
    expect(api.createTask).toHaveBeenCalledWith('w2', 'Pano: Plan', panoMentionTaskBody(doc, 'hi'));
  });

  it('keeps pinging past a workspace it could not, and says which and why', async () => {
    const api = { createTask: vi.fn()
      .mockRejectedValueOnce(new Error('rate limit exceeded'))
      .mockRejectedValueOnce(new Error(''))
      .mockResolvedValueOnce({ task: { id: 't3' } }) };
    const res = await pingPanoWorkspaces({ id: 'd1', title: 'Plan' }, 'hi', WS.slice(0, 3).map((workspace) => ({ workspace })), { api, wait: () => Promise.resolve() });
    expect(res).toEqual({ tasks: [{ id: 't3' }], failed: [{ workspace: WS[0], error: 'rate limit exceeded' }, { workspace: WS[1], error: 'failed' }] });
  });

  it('waits by default, on a real timer', async () => {
    vi.useFakeTimers();
    const api = { createTask: vi.fn(() => Promise.resolve({ task: { id: 't' } })) };
    const p = pingPanoWorkspaces({ id: 'd1', title: 'Plan' }, 'hi', WS.slice(0, 2).map((workspace) => ({ workspace })), { api });
    await vi.advanceTimersByTimeAsync(1000);
    expect(api.createTask).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(100);
    expect((await p).tasks).toHaveLength(2);
    vi.useRealTimers();
  });
});

describe('the chat with the supervisor', () => {
  it('tells a chat route by its chat view', () => {
    expect(isPanoChatRoute({ matched: [{ components: { default: {}, chat: {} } }] })).toBe(true);
    expect(isPanoChatRoute({ matched: [{ components: { default: {} } }] })).toBe(false);
    expect(isPanoChatRoute({ matched: [] })).toBe(false);
    // A page of an add-on that is off says once that there is no such page,
    // not once more in the chat's column.
    const chat = { meta: { addOn: 'rooms' }, matched: [{ components: { default: {}, chat: {} } }] };
    expect(isPanoChatRoute(chat, { addons: [] })).toBe(false);
    expect(isPanoChatRoute(chat, { addons: ['rooms'] })).toBe(true);
    // Until the user is read, taken as on.
    expect(isPanoChatRoute(chat, null)).toBe(true);
    expect(isPanoChatRoute(undefined)).toBe(false);
  });

  it('finds the supervisor among the workspaces, by its name', () => {
    expect(panoSupervisor([{ id: 'a', name: 'website' }, { id: 's', name: 'supervisor' }])).toEqual({ id: 's', name: 'supervisor' });
    expect(panoSupervisor([{ id: 'a', name: 'website' }])).toBeUndefined();
    // A fork may take the name, and is not it.
    expect(panoSupervisor([{ id: 'f', name: 'supervisor', forkOfId: 'a' }, { id: 's', name: 'supervisor' }])).toEqual({ id: 's', name: 'supervisor' });
    expect(panoSupervisor()).toBeUndefined();
  });

  it('titles a message by its first line, and says in the body where it was written', () => {
    const { title, body } = panoChatTask('  What is on the board?\nThe release one.  ');
    expect(title).toBe('What is on the board?');
    expect(body.startsWith('What is on the board?\nThe release one.\n\n---\nSent from the Pano chat')).toBe(true);
    expect(body).toContain('pano tool');
  });

  it('cuts a long first line short for the title', () => {
    const { title } = panoChatTask('x'.repeat(200));
    expect(title).toHaveLength(PANO_CHAT_TITLE_MAX);
    expect(title.endsWith('…')).toBe(true);
  });

  function chatWith(workspaces, api = {}) {
    const store = reactive({ workspaces, fetchWorkspaces: vi.fn() });
    return { store, api, chat: usePanoChat({ api, store }) };
  }

  it('follows whether the supervisor is there and connected', () => {
    const { store, chat } = chatWith([]);
    expect(chat.supervisor.value).toBeUndefined();
    expect(chat.online.value).toBe(false);
    store.workspaces = [{ id: 's', name: 'supervisor', agentConnected: false }];
    expect(chat.online.value).toBe(false);
    store.workspaces[0].agentConnected = true;
    expect(chat.online.value).toBe(true);
  });

  it('makes the supervisor only when it is missing, then reads the workspaces again', async () => {
    const api = { ensureSupervisorWorkspace: vi.fn().mockResolvedValue({}) };
    const missing = chatWith([], api);
    await missing.chat.ensure();
    expect(api.ensureSupervisorWorkspace).toHaveBeenCalledTimes(1);
    expect(missing.store.fetchWorkspaces).toHaveBeenCalledTimes(1);

    const present = chatWith([{ id: 's', name: 'supervisor' }], api);
    await present.chat.ensure();
    expect(api.ensureSupervisorWorkspace).toHaveBeenCalledTimes(1);
    expect(present.store.fetchWorkspaces).not.toHaveBeenCalled();
  });

  it('sends a message as a task for the supervisor, and clears the box', async () => {
    const api = { createTask: vi.fn().mockResolvedValue({ task: { id: 't1', workspaceId: 's' } }) };
    const { chat } = chatWith([{ id: 's', name: 'supervisor', agentConnected: true }], api);
    chat.message.value = ' Post the plan ';
    const sent = chat.send();
    expect(chat.sending.value).toBe(true);
    expect(await sent).toEqual({ id: 't1', workspaceId: 's' });
    expect(api.createTask).toHaveBeenCalledWith(
      's', 'Post the plan', panoChatTask('Post the plan').body,
      'agent', [], 'notstarted', '', false, '', '', false, '', null, [],
    );
    expect(chat.message.value).toBe('');
    expect(chat.sending.value).toBe(false);
  });

  it('links the task to a tagged doc, names it in the body, and untags it once sent', async () => {
    const api = { createTask: vi.fn().mockResolvedValue({ task: { id: 't1', workspaceId: 's' } }) };
    const { chat } = chatWith([{ id: 's', name: 'supervisor', agentConnected: true }], api);
    const doc = { id: 'd1', title: 'Release plan' };
    chat.message.value = 'Add the tag step';
    chat.doc.value = doc;
    await chat.send();
    expect(api.createTask).toHaveBeenCalledWith(
      's', 'Add the tag step', panoChatTask('Add the tag step', doc).body,
      'agent', [], 'notstarted', '', false, '', '', false, 'd1', null, [],
    );
    expect(chat.doc.value).toBeNull();
  });

  it('names a tagged doc for the agent to read first', () => {
    const { body } = panoChatTask('Add the tag step', { id: 'd1', title: 'Release plan' });
    expect(body).toContain('It is about the Pano doc `d1` ("Release plan"): read it with the pano tool first.');
    expect(panoChatTask('Add the tag step').body).not.toContain('It is about');
  });

  it('finds a #doc being typed at a word start, and the docs it could name, starts first', () => {
    expect(docMentionQuery('Update #rel', 11)).toEqual({ start: 7, query: 'rel' });
    expect(docMentionQuery('#', 1)).toEqual({ start: 0, query: '' });
    expect(docMentionQuery('a#rel', 5)).toBeNull();
    expect(docMentionQuery('#rel done', 9)).toBeNull();
    expect(docMentionQuery(null, 0)).toBeNull();
    const docs = [{ id: '1', title: 'Old release notes' }, { id: '2', title: 'Release plan' }, { id: '3', title: 'Roadmap' }];
    expect(docMentionMatches(docs, 'rel').map((d) => d.id)).toEqual(['2', '1']);
    expect(docMentionMatches(docs, '', 2).map((d) => d.id)).toEqual(['1', '2']);
    expect(docMentionMatches(null, 'x')).toEqual([]);
    expect(docMentionMatches([{ id: '4' }, docs[2]], 'road').map((d) => d.id)).toEqual(['3']);
  });

  describe('with the options of a new task', () => {
    const SUP = { id: 's', name: 'supervisor', agentConnected: true, allowAllCommands: true, clearContextDefault: true };
    const settleChat = () => new Promise((r) => setTimeout(r, 0));
    const apiWith = (extra = {}) => ({
      createTask: vi.fn().mockResolvedValue({ task: { id: 't1', workspaceId: 's' } }),
      fetchEvents: vi.fn().mockResolvedValue({ events: [{ id: 'e1', name: 'shipped' }] }),
      fetchWorkflows: vi.fn().mockResolvedValue({ workflows: [{ id: 'w1', name: 'release' }] }),
      fetchWorkspaceSession: vi.fn().mockResolvedValue({ id: 'sess', kind: 'claude-code', status: 'running' }),
      ...extra,
    });

    it('starts from the supervisor\'s own defaults, and offers its events and workflows', async () => {
      const { chat } = chatWith([SUP], apiWith());
      await settleChat();
      expect(chat.opts.allowAllCommands.value).toBe(true);
      expect(chat.opts.clearContext.value).toBe(true);
      expect(chat.opts.events.value).toEqual([{ id: 'e1', name: 'shipped' }]);
      expect(chat.opts.workflows.value).toEqual([{ id: 'w1', name: 'release' }]);
      expect(chat.clearContextOffered.value).toBe(true);
    });

    it('waits for the supervisor to exist before asking for anything', async () => {
      const api = apiWith();
      const { store, chat } = chatWith([], api);
      await settleChat();
      expect(api.fetchEvents).not.toHaveBeenCalled();
      store.workspaces = [SUP];
      await settleChat();
      expect(api.fetchEvents).toHaveBeenCalledTimes(1);
      expect(chat.opts.allowAllCommands.value).toBe(true);
    });

    it('gives each option to the task it creates', async () => {
      const api = apiWith();
      const { chat } = chatWith([SUP], api);
      await settleChat();
      chat.opts.assignee.value = 'human';
      chat.opts.attachments.value = [{ filename: 'plan.md', mimeType: 'text/markdown', data: 'IyBwbGFu' }];
      chat.opts.allowAllCommands.value = false;
      chat.opts.selectedEventId.value = 'e1';
      chat.opts.selectedWorkflowId.value = 'w1';
      chat.opts.scheduleType.value = 'repeated';
      chat.opts.repeatPreset.value = 'hourly';
      await settleChat();
      chat.message.value = 'Post the plan';
      await chat.send();
      expect(api.createTask).toHaveBeenCalledWith(
        's', 'Post the plan', panoChatTask('Post the plan').body,
        'human', [{ filename: 'plan.md', mimeType: 'text/markdown', data: 'IyBwbGFu' }],
        'cron', '0 * * * *', false, 'e1', 'w1', true, '', null, [],
      );
    });

    it('sends the model and effort picked for the task, and forgets them once sent', async () => {
      const api = apiWith();
      const { chat } = chatWith([SUP], api);
      await settleChat();
      chat.opts.agentChoice.value = { agent: 'claude-acp', model: 'opus', effort: 'high' };
      chat.message.value = 'Post the plan';
      await chat.send();
      expect(api.createTask.mock.calls[0].at(-2)).toEqual({ agent: 'claude-acp', model: 'opus', effort: 'high' });
      expect(chat.opts.agentChoice.value).toBe(null);
    });

    it('asks for a clean context only where /clear can reach a session', async () => {
      const api = apiWith({ fetchWorkspaceSession: vi.fn().mockResolvedValue(null) });
      const { chat } = chatWith([SUP], api);
      await settleChat();
      expect(chat.opts.clearContext.value).toBe(true);
      chat.message.value = 'hi';
      await chat.send();
      expect(api.createTask.mock.calls[0][10]).toBe(false);
    });

    it('goes back to the supervisor\'s defaults once a task is sent', async () => {
      const { chat } = chatWith([SUP], apiWith());
      await settleChat();
      chat.opts.assignee.value = 'human';
      chat.opts.allowAllCommands.value = false;
      chat.opts.attachments.value = [{ filename: 'a' }];
      chat.message.value = 'hi';
      await chat.send();
      expect(chat.opts.assignee.value).toBe('agent');
      expect(chat.opts.allowAllCommands.value).toBe(true);
      expect(chat.opts.attachments.value).toEqual([]);
    });

    it('keeps the options when the task could not be created', async () => {
      const { chat } = chatWith([SUP], apiWith({ createTask: vi.fn().mockRejectedValue(new Error('Failed to create task')) }));
      await settleChat();
      chat.opts.assignee.value = 'human';
      chat.message.value = 'hi';
      await expect(chat.send()).rejects.toThrow('Failed to create task');
      expect(chat.opts.assignee.value).toBe('human');
    });

    it('offers no events or workflows when they cannot be read', async () => {
      const api = apiWith({ fetchEvents: vi.fn().mockRejectedValue(new Error('down')), fetchWorkflows: vi.fn().mockRejectedValue(new Error('down')) });
      const { chat } = chatWith([SUP], api);
      await settleChat();
      expect(chat.opts.events.value).toEqual([]);
      expect(chat.opts.workflows.value).toEqual([]);
    });
  });

  it('sends nothing when empty, offline, or already sending', async () => {
    const api = { createTask: vi.fn(() => new Promise(() => {})) };
    const offline = chatWith([{ id: 's', name: 'supervisor', agentConnected: false }], api);
    offline.chat.message.value = 'hi';
    expect(await offline.chat.send()).toBeNull();

    const { chat } = chatWith([{ id: 's', name: 'supervisor', agentConnected: true }], api);
    chat.message.value = '   ';
    expect(await chat.send()).toBeNull();
    chat.message.value = 'hi';
    chat.send();
    expect(await chat.send()).toBeNull();
    expect(api.createTask).toHaveBeenCalledTimes(1);
  });

  it('keeps the message when it could not be sent', async () => {
    const api = { createTask: vi.fn().mockRejectedValue(new Error('Failed to create task')) };
    const { chat } = chatWith([{ id: 's', name: 'supervisor', agentConnected: true }], api);
    chat.message.value = 'hi';
    await expect(chat.send()).rejects.toThrow('Failed to create task');
    expect(chat.message.value).toBe('hi');
    expect(chat.sending.value).toBe(false);
  });
});

describe('the chat column\'s width', () => {
  const store = (initial = {}) => {
    const items = { ...initial };
    return {
      items,
      getItem: (k) => (k in items ? items[k] : null),
      setItem: (k, v) => { items[k] = v; },
      removeItem: (k) => { delete items[k]; },
    };
  };

  it('starts at a phone\'s width, kept to what the page leaves it', () => {
    const { width, drawn } = usePanoChatWidth({ storage: store() });
    expect(width.value).toBeNull();
    expect(drawn(1600)).toBe(PANO_CHAT_DEFAULT_WIDTH);
    expect(drawn(900)).toBe(420);
  });

  it('remembers a dragged width, clamped like the side panel\'s, and forgets it on reset', () => {
    const storage = store();
    const chat = usePanoChatWidth({ storage });
    chat.set(700, 1600);
    expect(chat.drawn(1600)).toBe(700);
    expect(storage.items[PANO_CHAT_WIDTH_KEY]).toBe('700');
    expect(usePanoChatWidth({ storage }).width.value).toBe(700);
    chat.set(100, 1600);
    expect(chat.width.value).toBe(320);
    chat.reset();
    expect(chat.width.value).toBeNull();
    expect(storage.items[PANO_CHAT_WIDTH_KEY]).toBeUndefined();
  });

  it('ignores a remembered width that is not a number', () => {
    expect(usePanoChatWidth({ storage: store({ [PANO_CHAT_WIDTH_KEY]: 'wide' }) }).width.value).toBeNull();
  });

  it('still works when storage is missing or refuses', () => {
    const refusing = {
      getItem: () => { throw new Error('SecurityError: storage is blocked'); },
      setItem: () => { throw new Error('QuotaExceededError: storage is full'); },
      removeItem: () => { throw new Error('SecurityError: storage is blocked'); },
    };
    const chat = usePanoChatWidth({ storage: refusing });
    expect(chat.width.value).toBeNull();
    chat.set(500, 1600);
    expect(chat.width.value).toBe(500);
    chat.reset();
    expect(chat.width.value).toBeNull();
    const none = usePanoChatWidth({ storage: null });
    none.set(500, 1600);
    expect(none.drawn(1600)).toBe(500);
  });

  it('reads the browser\'s storage by default, and copes without it', () => {
    localStorage.setItem(PANO_CHAT_WIDTH_KEY, '400');
    expect(usePanoChatWidth().width.value).toBe(400);
    localStorage.removeItem(PANO_CHAT_WIDTH_KEY);
    const original = Object.getOwnPropertyDescriptor(globalThis, 'localStorage');
    Object.defineProperty(globalThis, 'localStorage', { configurable: true, get: () => { throw new Error('SecurityError: storage is blocked'); } });
    try {
      expect(usePanoChatWidth().width.value).toBeNull();
    } finally {
      Object.defineProperty(globalThis, 'localStorage', original);
    }
  });
});

describe('a doc\'s enlarged view', () => {
  const store = (initial = {}) => {
    const items = { ...initial };
    return {
      items,
      getItem: (k) => (k in items ? items[k] : null),
      setItem: (k, v) => { items[k] = v; },
      removeItem: (k) => { delete items[k]; },
    };
  };

  it('starts beside its side column, and remembers each toggle for the next doc', () => {
    const storage = store();
    const view = usePanoEnlarged({ storage });
    expect(view.enlarged.value).toBe(false);
    expect(view.layout.value).toBe('@min-[64rem]:grid-cols-[minmax(0,1fr)_320px]');
    expect(view.side.value).toBe('space-y-6');
    expect(view.label.value).toBe('Enlarge');
    expect(view.icon.value).toMatch(/^M3\.75 3\.75/);
    view.toggle();
    expect(view.enlarged.value).toBe(true);
    expect(view.layout.value).toBe('');
    expect(view.side.value).toContain('@min-[64rem]:grid-cols-3');
    expect(view.label.value).toBe('Shrink');
    expect(view.icon.value).toMatch(/^M9 9V4\.5/);
    expect(storage.items[PANO_ENLARGED_KEY]).toBe('true');
    expect(usePanoEnlarged({ storage }).enlarged.value).toBe(true);
    view.toggle();
    expect(view.enlarged.value).toBe(false);
    expect(storage.items[PANO_ENLARGED_KEY]).toBeUndefined();
    expect(usePanoEnlarged({ storage }).enlarged.value).toBe(false);
  });

  it('still toggles when storage is missing or refuses', () => {
    const refusing = {
      getItem: () => { throw new Error('SecurityError: storage is blocked'); },
      setItem: () => { throw new Error('QuotaExceededError: storage is full'); },
      removeItem: () => { throw new Error('SecurityError: storage is blocked'); },
    };
    const view = usePanoEnlarged({ storage: refusing });
    expect(view.enlarged.value).toBe(false);
    view.toggle();
    expect(view.enlarged.value).toBe(true);
    view.toggle();
    expect(view.enlarged.value).toBe(false);
    const none = usePanoEnlarged({ storage: null });
    none.toggle();
    expect(none.enlarged.value).toBe(true);
  });

  it('reads the browser\'s storage by default', () => {
    localStorage.setItem(PANO_ENLARGED_KEY, 'true');
    try {
      expect(usePanoEnlarged().enlarged.value).toBe(true);
    } finally {
      localStorage.removeItem(PANO_ENLARGED_KEY);
    }
  });
});

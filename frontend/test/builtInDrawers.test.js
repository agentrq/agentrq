// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { afterEach, describe, it, expect, vi } from 'vitest';

vi.mock('mermaid', () => ({
  default: {
    initialize: vi.fn(),
    render: vi.fn(async (id, text) => ({ svg: `<svg id="${id}"><text>${text.length}</text></svg>` })),
  },
}));

import mermaid from 'mermaid';

import {
  BUILT_IN_DRAWERS,
  FRAME_CSP,
  MAX_MERMAID_LINES,
  builtInBlock,
  frameDocument,
  isBuiltInDrawer,
} from '../src/drawers/builtIn';
import { MAX_SOURCE } from '../src/composables/useExtensionView';
import { serveDrawer } from '../src/drawers/frame';
import { configFor, draw as drawMermaid } from '../src/drawers/mermaid';
import {
  draw as drawMath,
  ensureStyles,
  escapeDollars,
  katexOptions,
  rewriteCopiedTex,
  setup,
  unwrapCopiedTex,
} from '../src/drawers/math';

describe('the built-in formats', () => {
  it('are mermaid and math, in any case', () => {
    expect(BUILT_IN_DRAWERS).toEqual(['mermaid', 'math']);
    expect(isBuiltInDrawer('Mermaid')).toBe(true);
    expect(isBuiltInDrawer('MATH')).toBe(true);
    expect(isBuiltInDrawer('vega-lite')).toBe(false);
    expect(isBuiltInDrawer(undefined)).toBe(false);
  });
});

describe('builtInBlock', () => {
  it('turns a fence into a diagram node of its format', () => {
    expect(builtInBlock('mermaid', 'graph TD;\n A-->B;')).toEqual({ type: 'diagram', format: 'mermaid', source: 'graph TD;\n A-->B;', label: '' });
    expect(builtInBlock('MATH', 'a^2+b^2=c^2')).toEqual({ type: 'diagram', format: 'math', source: 'a^2+b^2=c^2', label: '' });
  });

  // Each refusal leaves the code block, which is what somebody needs to fix it.
  it('leaves an empty, unknown or oversized fence as text', () => {
    expect(builtInBlock('mermaid', '  \n ')).toBeNull();
    expect(builtInBlock('math', undefined)).toBeNull();
    expect(builtInBlock('plantuml', '@startuml')).toBeNull();
    expect(builtInBlock(null, 'x')).toBeNull();
    expect(builtInBlock('math', 'x'.repeat(MAX_SOURCE + 1))).toBeNull();
  });

  // The directive could set mermaid's own security level from the source.
  it('leaves a mermaid source that reconfigures mermaid as text', () => {
    expect(builtInBlock('mermaid', '%%{init: {"securityLevel": "loose"}}%%\ngraph TD;')).toBeNull();
    expect(builtInBlock('mermaid', 'graph TD;\n  %% { INIT : {} }%%')).toBeNull();
    expect(builtInBlock('math', '%%{init: x}')).not.toBeNull();
  });

  it(`leaves a mermaid diagram over ${MAX_MERMAID_LINES} lines as text`, () => {
    const lines = (n) => Array.from({ length: n }, (_, i) => `A${i}-->B${i}`).join('\n');
    expect(builtInBlock('mermaid', lines(MAX_MERMAID_LINES))).not.toBeNull();
    expect(builtInBlock('mermaid', lines(MAX_MERMAID_LINES + 1))).toBeNull();
  });
});

describe('frameDocument', () => {
  it('loads its own format as a classic script, under its own policy', () => {
    const html = frameDocument('Mermaid');
    expect(html).toContain('<script src="./mermaid.js"></script>');
    expect(html).not.toContain('type="module"');
    expect(html).toContain(`content="${FRAME_CSP}"`);
    expect(html).toContain('<div id="root"></div>');
  });

  // A drawer reaches nothing: what it was handed cannot leave the frame.
  it('lets the frame reach no network', () => {
    expect(FRAME_CSP).toContain("default-src 'none'");
    expect(FRAME_CSP).toContain("connect-src 'none'");
    expect(FRAME_CSP).toContain('font-src data:');
    expect(FRAME_CSP).not.toContain('unsafe-eval');
    expect(FRAME_CSP).not.toMatch(/script-src[^;]*unsafe-inline/);
  });

  // WebKit's 'self' matches no app:// URL in a sandboxed frame: without the
  // scheme, nothing draws in the desktop app on macOS and Linux.
  it('runs its script from the app or the desktop app scheme, and nowhere else', () => {
    expect(FRAME_CSP).toMatch(/(^|; )script-src 'self' app:(;|$)/);
  });

  // The build names the script for its content, so a browser may keep it.
  it('loads the script the build named for its content', () => {
    expect(frameDocument('math', 'math-0123abcd.js')).toContain('<script src="./math-0123abcd.js"></script>');
  });

  it('has no document for a format it does not draw', () => {
    expect(() => frameDocument('plantuml')).toThrow('No built-in drawer for "plantuml".');
  });
});

describe('serveDrawer', () => {
  function frameWindow() {
    const listeners = [];
    const parent = { postMessage: vi.fn() };
    const observed = {};
    const win = {
      parent,
      addEventListener: (type, fn) => listeners.push(fn),
      requestAnimationFrame: vi.fn((fn) => fn()),
      ResizeObserver: class {
        constructor(fn) {
          observed.resized = fn;
        }

        observe(element) {
          observed.element = element;
        }
      },
    };
    const doc = document.implementation.createHTMLDocument('frame');
    const root = doc.createElement('div');
    root.id = 'root';
    let height = 41.2;
    root.getBoundingClientRect = () => ({ height });
    doc.body.appendChild(root);
    const send = (data, source = parent) => Promise.all(listeners.map((fn) => fn({ data, source })));
    // The frame widened or narrowed, and the drawing in it is now this tall.
    const resize = (to) => {
      height = to;
      observed.resized();
    };
    return { win, doc, root, parent, send, observed, resize };
  }

  const heights = (f) => f.parent.postMessage.mock.calls.filter(([m]) => m.type === 'drawn').map(([m]) => m.height);

  it('reports the height again when the drawing grows or shrinks with the frame', async () => {
    const f = frameWindow();
    serveDrawer(async (root) => { root.textContent = 'A-->B'; }, { win: f.win, doc: f.doc });
    expect(f.observed.element).toBe(f.root);

    // Before anything is drawn there is nothing to report.
    f.resize(10);
    expect(heights(f)).toEqual([]);

    await f.send({ type: 'draw', source: 'A-->B' });
    expect(heights(f)).toEqual([10, 10]);

    f.resize(80.4);
    f.resize(80.1);
    f.resize(30);
    expect(heights(f)).toEqual([10, 10, 81, 30]);
  });

  it('reports no height for a drawing that failed', async () => {
    const f = frameWindow();
    serveDrawer(() => Promise.reject(new Error('bad')), { win: f.win, doc: f.doc });

    await f.send({ type: 'draw', source: 'x' });
    f.resize(0);

    expect(heights(f)).toEqual([]);
  });

  it('says it is ready, draws what it is sent, and reports the height', async () => {
    const f = frameWindow();
    const draw = vi.fn(async (root, source) => {
      root.textContent = source;
    });
    serveDrawer(draw, { win: f.win, doc: f.doc });
    expect(f.parent.postMessage).toHaveBeenCalledWith({ type: 'ready' }, '*');

    await f.send({ type: 'draw', source: 'A-->B', theme: 'dark', colour: '#e4e4e7' });

    expect(draw).toHaveBeenCalledWith(f.root, 'A-->B', { theme: 'dark', wide: false });
    expect(f.root.textContent).toBe('A-->B');
    expect(f.doc.body.style.color).toBe('rgb(228, 228, 231)');
    expect(f.doc.documentElement.dataset.theme).toBe('dark');
    // Now, and again on the next frame.
    expect(f.parent.postMessage.mock.calls.filter(([m]) => m.type === 'drawn')).toEqual([
      [{ type: 'drawn', height: 42 }, '*'],
      [{ type: 'drawn', height: 42 }, '*'],
    ]);

    // In the dialog that opens it to read.
    await f.send({ type: 'draw', source: 'A-->B', theme: 'light', wide: true });
    expect(draw).toHaveBeenLastCalledWith(f.root, 'A-->B', { theme: 'light', wide: true });
    expect(f.doc.documentElement.dataset.theme).toBe('light');
  });

  it('reports a failure by its first line, and leaves nothing drawn', async () => {
    const f = frameWindow();
    serveDrawer(
      async (root) => {
        root.textContent = 'half';
        throw new Error('Parse error on line 2\n----^');
      },
      { win: f.win, doc: f.doc },
    );

    await f.send({ type: 'draw', source: 'graph' });

    expect(f.root.textContent).toBe('');
    expect(f.parent.postMessage).toHaveBeenLastCalledWith({ type: 'failed', reason: 'Parse error on line 2' }, '*');
    expect(f.doc.body.style.color).toBe('');
  });

  it('reports something thrown that is not an Error', async () => {
    const f = frameWindow();
    serveDrawer(() => Promise.reject('no'), { win: f.win, doc: f.doc });

    await f.send({ type: 'draw', source: 'x' });

    expect(f.parent.postMessage).toHaveBeenLastCalledWith({ type: 'failed', reason: 'no' }, '*');
  });

  it('listens only to the page that framed it, and only for a draw', async () => {
    const f = frameWindow();
    const draw = vi.fn();
    serveDrawer(draw, { win: f.win, doc: f.doc });

    await f.send({ type: 'draw', source: 'x' }, {});
    await f.send({ type: 'other' });
    await f.send(null);

    expect(draw).not.toHaveBeenCalled();
  });
});

describe('the mermaid drawer', () => {
  afterEach(() => {
    vi.clearAllMocks();
  });

  // The whole configuration every time: initialize replaces, it does not merge.
  it('draws strictly, with no HTML labels, in the page theme', () => {
    expect(configFor('dark')).toEqual({
      startOnLoad: false,
      securityLevel: 'strict',
      htmlLabels: false,
      flowchart: { htmlLabels: false },
      fontFamily: 'inherit',
      theme: 'dark',
    });
    expect(configFor('light').theme).toBe('default');
    expect(configFor('sepia').theme).toBe('default');
  });

  it('draws the diagram into the root, each with its own id', async () => {
    const root = document.createElement('div');
    await drawMermaid(root, '  graph TD;\n A-->B; ', { theme: 'dark' });
    await drawMermaid(root, 'graph LR;');

    expect(mermaid.initialize).toHaveBeenNthCalledWith(1, configFor('dark'));
    expect(mermaid.initialize).toHaveBeenNthCalledWith(2, configFor('light'));
    const [first, second] = mermaid.render.mock.calls;
    expect(first[1]).toBe('graph TD;\n A-->B;');
    expect(first[0]).not.toBe(second[0]);
    expect(root.querySelector('svg').id).toBe(second[0]);
  });

  it('centres the drawing, and lets it grow to twice its width when drawn wide', async () => {
    const capped = (id) => ({ svg: `<svg id="${id}" style="max-width: 300px;"></svg>` });
    const root = document.createElement('div');

    mermaid.render.mockImplementationOnce(async (id) => capped(id));
    await drawMermaid(root, 'graph LR;');
    const svg = root.querySelector('svg');
    expect(svg.style.display).toBe('block');
    expect(svg.style.margin).toBe('0px auto');
    expect(svg.style.maxWidth, 'mermaid\'s own cap, in the page').toBe('300px');

    mermaid.render.mockImplementationOnce(async (id) => capped(id));
    await drawMermaid(root, 'graph LR;', { wide: true });
    expect(root.querySelector('svg').style.maxWidth).toBe('600px');

    // One mermaid drew without a cap stays without one.
    await drawMermaid(root, 'graph LR;', { wide: true });
    expect(root.querySelector('svg').style.maxWidth).toBe('');
  });

  it('refuses an empty diagram', async () => {
    await expect(drawMermaid(document.createElement('div'), ' ')).rejects.toThrow('This diagram is empty.');
    await expect(drawMermaid(document.createElement('div'), undefined)).rejects.toThrow('This diagram is empty.');
    expect(mermaid.render).not.toHaveBeenCalled();
  });
});

describe('the math drawer', () => {
  it('typesets TeX with links, images and HTML attributes off', async () => {
    const doc = document.implementation.createHTMLDocument('frame');
    const root = doc.createElement('div');
    doc.body.appendChild(root);

    await drawMath(root, ' \\frac{a}{b} ');

    expect(root.querySelector('.katex-display')).not.toBeNull();
    expect(root.querySelector('annotation').textContent).toBe('\\frac{a}{b}');
    expect(doc.getElementById('agentrq-katex-css').textContent).toContain('.katex{}');
    expect(katexOptions()).toMatchObject({ displayMode: true, throwOnError: true, trust: false });
    // A fresh macro store each time, so one equation's \gdef cannot reach the next.
    expect(katexOptions().macros).not.toBe(katexOptions().macros);

    await drawMath(root, '\\href{https://example.com}{x}');
    expect(root.querySelector('a')).toBeNull();
  });

  it('draws larger in the dialog that opens it to read', async () => {
    const doc = document.implementation.createHTMLDocument('frame');
    const root = doc.createElement('div');
    doc.body.appendChild(root);

    await drawMath(root, 'x^2');
    expect(root.firstElementChild.style.fontSize).toBe('');

    await drawMath(root, 'x^2', { wide: true });
    expect(root.firstElementChild.style.fontSize).toBe('1.6em');
  });

  it('refuses TeX that will not parse, or nothing at all', async () => {
    const root = document.createElement('div');
    await expect(drawMath(root, '\\frac{1}{')).rejects.toThrow(/KaTeX parse error/);
    await expect(drawMath(root, '')).rejects.toThrow('This equation is empty.');
    await expect(drawMath(root, undefined)).rejects.toThrow('This equation is empty.');
  });

  it('adds its stylesheet once', () => {
    const doc = document.implementation.createHTMLDocument('frame');
    ensureStyles(doc, 'a{}');
    ensureStyles(doc, 'b{}');
    const styles = doc.querySelectorAll('style');
    expect(styles).toHaveLength(1);
    expect(styles[0].textContent).toContain('a{}');
    // The frame's `#root svg { height: auto }` would flatten KaTeX's radical sign.
    expect(styles[0].textContent).toContain('#root .katex svg { max-width: none; height: inherit; }');
  });

  // As GitHub draws it: the dollar signs of `$$a$$` show.
  it('keeps dollar signs as written', () => {
    expect(escapeDollars('$$a$$ + \\$b')).toBe('\\$\\$a\\$\\$ + \\$b');
  });

  it('copies the TeX alone, not wrapped in dollars', () => {
    expect(unwrapCopiedTex('$$\\frac{a}{b}$$')).toBe('\\frac{a}{b}');
    expect(unwrapCopiedTex('$x^2$')).toBe('x^2');
    expect(unwrapCopiedTex('$a$ + $b$')).toBe('$a$ + $b$');
    expect(unwrapCopiedTex('plain')).toBe('plain');

    const data = new Map([['text/plain', '$$x$$']]);
    const event = { clipboardData: { getData: (t) => data.get(t), setData: (t, v) => data.set(t, v) } };
    rewriteCopiedTex(event);
    expect(data.get('text/plain')).toBe('x');

    const setData = vi.fn();
    rewriteCopiedTex({ clipboardData: { getData: () => 'plain', setData } });
    rewriteCopiedTex({ clipboardData: { getData: () => '', setData } });
    rewriteCopiedTex({});
    expect(setData).not.toHaveBeenCalled();
  });

  it('rewrites copies from the frame once set up', () => {
    const doc = { addEventListener: vi.fn() };
    setup(doc);
    expect(doc.addEventListener).toHaveBeenCalledWith('copy', rewriteCopiedTex);
  });
});

// The entries of drawers/mermaid.js and drawers/math.js.
describe('the frame entries', () => {
  afterEach(() => {
    vi.doUnmock('../src/drawers/frame.js');
    vi.doUnmock('../src/drawers/panZoom.js');
    vi.resetModules();
  });

  it('serve their own drawer, math with its copy rewrite and mermaid zoomable', async () => {
    const serveDrawer = vi.fn();
    vi.resetModules();
    vi.doMock('../src/drawers/frame.js', () => ({ serveDrawer }));
    const enablePanZoom = vi.fn();
    vi.doMock('../src/drawers/panZoom.js', () => ({ enablePanZoom }));
    const copies = vi.spyOn(document, 'addEventListener');

    await import('../src/drawers/mermaidFrame.js');
    await import('../src/drawers/mathFrame.js');
    const mermaidModule = await import('../src/drawers/mermaid.js');
    const mathModule = await import('../src/drawers/math.js');

    expect(serveDrawer.mock.calls.map(([draw]) => draw)).toEqual([mermaidModule.draw, mathModule.draw]);
    expect(copies).toHaveBeenCalledWith('copy', mathModule.rewriteCopiedTex);
    // Only a diagram zooms: an equation already scrolls sideways.
    expect(enablePanZoom).toHaveBeenCalledTimes(1);
    copies.mockRestore();
  });
});

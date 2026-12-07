// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Typesetting a ```math block with KaTeX, inside its sandboxed frame.
 *
 * GitHub's rule is the specification: the fence holds TeX, and what GitHub
 * draws is drawn here, delimiters included. `$$a$$` shows its dollar signs, as
 * it does there, so a bare `$` is escaped rather than read as a mode switch.
 */
import katex from 'katex';
import 'katex/contrib/copy-tex';
import katexCss from 'virtual:katex-css';

const STYLE_ID = 'agentrq-katex-css';

const FRAME_CSS = `
.katex-display { margin: 0; overflow-x: auto; overflow-y: hidden; padding: 2px 0; }
.katex { color: inherit; }
#root .katex svg { max-width: none; height: inherit; }
`;

/** KaTeX's stylesheet, fonts inlined by the build, added once. */
export function ensureStyles(doc, css = katexCss) {
  if (doc.getElementById(STYLE_ID)) return;
  const style = doc.createElement('style');
  style.id = STYLE_ID;
  style.textContent = `${css}\n${FRAME_CSS}`;
  doc.head.appendChild(style);
}

export function katexOptions() {
  return {
    displayMode: true,
    throwOnError: true,
    output: 'htmlAndMathml',
    // No links, images or HTML attributes from inside an equation.
    trust: false,
    strict: false,
    // A fresh store per call: `\gdef` writes into it, and a shared one would
    // carry one equation's definitions into the next.
    macros: {},
    maxExpand: 1000,
  };
}

const BARE_DOLLAR = /(?<!\\)\$/g;

export function escapeDollars(text) {
  return text.replace(BARE_DOLLAR, '\\$');
}

// `copy-tex` wraps a copied equation in `$$…$$`; the fence wants the TeX alone.
const COPIED_WRAPPER = /^\$\$([\s\S]*)\$\$$|^\$([\s\S]*)\$$/;
const HAS_BARE_DOLLAR = /(?<!\\)\$/;

export function unwrapCopiedTex(text) {
  const match = COPIED_WRAPPER.exec(text);
  if (!match) return text;
  const inner = (match[1] ?? match[2]).trim();
  // `$a$ + $b$` starts and ends with `$` without being wrapped in it.
  return HAS_BARE_DOLLAR.test(inner) ? text : inner;
}

/** Runs after `copy-tex`'s own listener, so it sees the text that one wrote. */
export function rewriteCopiedTex(event) {
  const copied = event.clipboardData?.getData('text/plain');
  if (!copied) return;
  const unwrapped = unwrapCopiedTex(copied);
  if (unwrapped !== copied) event.clipboardData.setData('text/plain', unwrapped);
}

/** Called once by the frame, before anything is drawn. */
export function setup(doc) {
  doc.addEventListener('copy', rewriteCopiedTex);
}

/** Larger in the dialog that opens it to read. */
const WIDE_SIZE = '1.6em';

/** Throws on TeX that will not parse; the frame reports the reason. */
export async function draw(root, source, { wide = false } = {}) {
  const text = String(source ?? '').trim();
  if (!text) throw new Error('This equation is empty.');

  const doc = root.ownerDocument;
  ensureStyles(doc);

  const box = doc.createElement('div');
  box.innerHTML = katex.renderToString(escapeDollars(text), katexOptions());
  if (wide) box.style.fontSize = WIDE_SIZE;
  root.replaceChildren(box);

  // Measured after the fonts, or the height is the fallback font's.
  await doc.fonts?.ready;
}

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Drawing a ```mermaid block, inside its sandboxed frame.
 *
 * The whole configuration goes in on every call: `initialize` replaces rather
 * than merges, and a partial call once put `htmlLabels` back on, which drew
 * every label as an empty `foreignObject`. `securityLevel: 'strict'` holds even
 * though `%%{init}%%` sources are already left as text (`builtInBlock`).
 */
import mermaid from 'mermaid';

const THEMES = { light: 'default', dark: 'dark' };

export function configFor(theme) {
  return {
    startOnLoad: false,
    securityLevel: 'strict',
    htmlLabels: false,
    flowchart: { htmlLabels: false },
    fontFamily: 'inherit',
    theme: THEMES[theme] ?? THEMES.light,
  };
}

/** In the dialog that opens it to read, it may grow to this many times its own width. */
const WIDE_SCALE = 2;

/** Distinct per diagram: mermaid uses it as an element id while measuring. */
let nextId = 0;

/** Throws on a diagram that will not parse; the frame reports the reason. */
export async function draw(root, source, { theme = 'light', wide = false } = {}, engine = mermaid) {
  const text = String(source ?? '').trim();
  if (!text) throw new Error('This diagram is empty.');

  engine.initialize(configFor(theme));
  const { svg } = await engine.render(`agentrq-diagram-${nextId++}`, text);

  // Inside the sandbox, which is the one place this markup may go.
  root.innerHTML = svg;

  // Centred in its block. Mermaid caps the drawing at its own width; wide, the
  // cap is raised so it fills the dialog.
  const drawn = root.querySelector('svg');
  drawn.style.display = 'block';
  drawn.style.margin = '0 auto';
  const natural = parseFloat(drawn.style.maxWidth);
  if (wide && natural) drawn.style.maxWidth = `${natural * WIDE_SCALE}px`;
}

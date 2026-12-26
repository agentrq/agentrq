// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Bare text an add-on recognises, linked to the page it names: an issue key
 * like `ENG-42`, or a project's id, written plainly by an agent or a person.
 *
 * Each linker is `{ pattern, resolve, load? }`: `pattern` a RegExp, without
 * flags, for one candidate; `resolve(match)` gives `{ to, title? }`, the
 * in-app path and a tooltip, or null when the candidate names nothing the
 * person can open, which then stays text; `load(changed)` runs once when the
 * linker is installed, and calls `changed()` each time what `resolve` knows
 * changes, so what is already on screen is drawn again.
 *
 * A candidate is linked only as a whole word, never inside code, a link's
 * text or a URL. The linked text is the text as written.
 *
 * The token is marked's own `link`, so a message renders it and a task's
 * Links panel lists it from the one lexer.
 */
import { onForgetPerson } from './personState'
import { shallowRef } from 'vue';
import { marked } from 'marked';

/** Marks an anchor that goes to a page of the app, which the app's router follows. */
export const APP_LINK_ATTR = 'data-app-link';

// The installed linkers, each with its pattern compiled once. Replaced whole
// on every change: renderers that read it re-render, and caches keyed by it
// are dropped.
const installed = shallowRef([]);
onForgetPerson(() => { installed.value = []; });

/**
 * The linkers in force; a new array each time they or what they know change,
 * so it serves as a cache key.
 */
export function textLinkers() {
  return installed.value;
}

/**
 * Install the add-ons' linkers in place of any before, and start each one's
 * `load`. A `load` that throws leaves its linker resolving what it knew.
 *
 * @param {Array<{ pattern: RegExp, resolve: (m: RegExpExecArray) => ({ to: string, title?: string } | null), load?: (changed: () => void) => unknown }>} linkers
 */
export function setTextLinks(linkers) {
  installed.value = linkers.map((l) => ({
    ...l,
    sticky: new RegExp(l.pattern.source, 'y'),
    global: new RegExp(l.pattern.source, 'g'),
  }));
  const changed = () => { installed.value = [...installed.value]; };
  for (const l of linkers) {
    try {
      Promise.resolve(l.load?.(changed)).catch(() => {});
    } catch {
      // As a rejected load: the linker keeps what it knew.
    }
  }
}

// A letter, digit or one of the characters that join a word to what is
// around it: a candidate touching one is part of something longer.
const JOINED = /[\p{L}\p{N}_\-/.@]/u;
// After a candidate, a full stop or a hyphen ends a sentence or a clause,
// unless a letter or digit follows it (`ENG-42-b`, `ENG-42.md`).
const JOINED_AFTER = /[\p{L}\p{N}_/@]/u;
const WORD = /[\p{L}\p{N}]/u;

function wholeWordAfter(src, end) {
  const next = src[end];
  if (next === undefined) return true;
  if (next === '-' || next === '.') return !WORD.test(src[end + 1] ?? '');
  return !JOINED_AFTER.test(next);
}

function resolved(linker, match) {
  try {
    const hit = linker.resolve(match);
    return hit?.to ? hit : null;
  } catch {
    return null;
  }
}

/**
 * Where the first linkable candidate in `src` starts, or undefined. marked
 * stops plain text there, so the tokenizer below is asked about it.
 */
export function textLinkStart(src) {
  let first;
  for (const l of installed.value) {
    l.global.lastIndex = 0;
    let m;
    while ((m = l.global.exec(src)) && (first === undefined || m.index < first)) {
      const end = m.index + m[0].length;
      if (m[0] && (m.index === 0 || !JOINED.test(src[m.index - 1])) && wholeWordAfter(src, end) && resolved(l, m)) {
        first = m.index;
        break;
      }
      if (!m[0]) l.global.lastIndex++;
    }
  }
  return first;
}

/**
 * The link token for a candidate at the start of `src`, or undefined.
 *
 * @param {string} src
 * @param {{ inLink?: boolean }} state the lexer's: inside a link's text nothing is linked again
 */
export function textLinkToken(src, state = {}) {
  if (state.inLink) return undefined;
  for (const l of installed.value) {
    l.sticky.lastIndex = 0;
    const m = l.sticky.exec(src);
    if (!m?.[0] || !wholeWordAfter(src, m[0].length)) continue;
    const hit = resolved(l, m);
    if (!hit) continue;
    const text = m[0];
    return { type: 'link', raw: text, href: hit.to, title: hit.title || null, text, appLink: true, tokens: [{ type: 'text', raw: text, text }] };
  }
  return undefined;
}

marked.use({
  extensions: [{
    name: 'textLink',
    level: 'inline',
    start: textLinkStart,
    tokenizer(src, tokens) {
      // `src` starts at the candidate, and marked hides the character before
      // it from `start` too: only the token before tells `my_ENG-42` apart.
      if (JOINED.test(tokens.at(-1)?.raw.at(-1) ?? '')) return undefined;
      return textLinkToken(src, this.lexer.state);
    },
  }],
});

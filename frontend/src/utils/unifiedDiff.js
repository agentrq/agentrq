// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A unified diff as the diff view draws it: files, their hunks, and each line
 * with its numbers in the old and the new text.
 *
 * @typedef {{type: ' '|'-'|'+', text: string, old: number|null, new: number|null}} DiffLine
 * @typedef {{header: string, lines: DiffLine[]}} DiffHunk
 * @typedef {{path: string, hunks: DiffHunk[]}} DiffFile
 */

const HUNK = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/;

/**
 * Parse a unified diff. Lines outside a hunk (a truncation mark) are dropped.
 *
 * @param {string} text
 * @returns {DiffFile[]}
 */
export function parseUnifiedDiff(text) {
  const files = [];
  let file = null;
  let hunk = null;
  let oldNo = 0;
  let newNo = 0;
  const all = String(text ?? '').split('\n');
  for (let i = 0; i < all.length; i += 1) {
    const line = all[i];
    // A file's header is the pair; a removed line reading "-- x" is not one.
    if (line.startsWith('--- ') && all[i + 1]?.startsWith('+++ ')) {
      file = { path: all[i + 1].slice(4), hunks: [] };
      files.push(file);
      hunk = null;
      i += 1;
      continue;
    }
    const m = HUNK.exec(line);
    if (m && file) {
      oldNo = Number(m[1]);
      newNo = Number(m[2]);
      hunk = { header: line, lines: [] };
      file.hunks.push(hunk);
      continue;
    }
    const type = line.charAt(0);
    if (!hunk || !['+', '-', ' '].includes(type)) continue;
    const text = line.slice(1);
    if (type === '+') hunk.lines.push({ type, text, old: null, new: newNo++ });
    else if (type === '-') hunk.lines.push({ type, text, old: oldNo++, new: null });
    else hunk.lines.push({ type, text, old: oldNo++, new: newNo++ });
  }
  return files;
}

/**
 * A hunk's lines side by side: kept lines on both sides, and each run of
 * removed lines beside the added lines that follow it.
 *
 * @param {DiffLine[]} lines
 * @returns {Array<{left: DiffLine|null, right: DiffLine|null}>}
 */
export function splitRows(lines) {
  const rows = [];
  for (let i = 0; i < lines.length;) {
    if (lines[i].type === ' ') {
      rows.push({ left: lines[i], right: lines[i] });
      i += 1;
      continue;
    }
    const removed = [];
    const added = [];
    while (i < lines.length && lines[i].type === '-') removed.push(lines[i++]);
    while (i < lines.length && lines[i].type === '+') added.push(lines[i++]);
    for (let j = 0; j < Math.max(removed.length, added.length); j += 1) {
      rows.push({ left: removed[j] ?? null, right: added[j] ?? null });
    }
  }
  return rows;
}

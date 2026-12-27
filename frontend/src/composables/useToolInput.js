// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * What a permission card asks to run, for the places that show it beside an
 * Allow. The server reads it the same way for Slack
 * (backend/internal/service/toolinput), whose cases test both.
 */

const MAX_TOOL = 128;
const MAX_AGENT = 300;
// Where a line is taken to wrap.
const COLUMNS = 80;

// The arguments shown as they are, the first found alone, and what each is.
const MAIN_FIELDS = [
  ['command', 'Command'],
  ['file_path', 'File'], ['filePath', 'File'], ['notebook_path', 'File'], ['path', 'File'],
  ['url', 'Address'],
];

// What Claude Code writes for the middle of a long value, or for one it cannot write.
const ELIDED = /⋯ [\d,]+ code points elided ⋯|\(value unserializable\)/;

// Characters that show nothing, or change how the others are shown.
const UNSEEN = /[^\p{L}\p{M}\p{N}\p{P}\p{S} \n\t]|[\u034F\u115F\u1160\u17B4\u17B5\u2800\u3164\uFFA0\u180B-\u180F\uFE00-\uFE0F\u{E0100}-\u{E01EF}]/gu;

/** The text with every character a person could not see written out, as ⟨U+200B⟩. */
export const visible = (text) => text.replace(UNSEEN, (c) => `⟨U+${c.codePointAt(0).toString(16).toUpperCase().padStart(4, '0')}⟩`);

const oneLine = (text) => visible(text.split(/[ \n\t]+/).filter(Boolean).join(' '));

function shorten(text, most) {
  const all = [...text];
  return all.length > most ? { text: `${all.slice(0, most).join('')}…`, whole: false } : { text, whole: true };
}

function parse(text) {
  // A number the browser cannot hold would be shown as another.
  let exact = true;
  try {
    const value = JSON.parse(text, (_, v) => {
      if (Number.isInteger(v) && !Number.isSafeInteger(v)) exact = false;
      return v;
    });
    return { value, valid: true, exact };
  } catch {
    return { value: null, valid: false, exact };
  }
}

/**
 * A permission card's metadata as a person is shown it: `main`, the command, the
 * path or the address, called `label`; `args`, every other argument, one a line;
 * and `agent`, the agent's own words, never what will run. `whole` is false when
 * the agent sent no input, or less than all of it.
 */
export function readToolInput(metadata) {
  const md = metadata ?? {};
  const name = oneLine(md.toolName || md.tool_name || md.tool || '');
  const description = md.description || '';
  const preview = (md.inputPreview || md.input_preview || md.args || '').trim();
  const tool = shorten(name, MAX_TOOL);
  const { value, valid, exact } = parse(preview);
  let agent = oneLine(description);
  if (agent === name) agent = '';
  const input = { tool: tool.text, label: '', main: '', args: '', agent, whole: tool.whole && exact && !ELIDED.test(preview) };

  if (preview === '' || preview === 'null') {
    input.whole = false;
  } else if (!valid || typeof value !== 'object' || Array.isArray(value)) {
    input.label = 'Input';
    input.main = visible(preview);
    if (!valid && /^[{["]|(…|\.\.\.)$/.test(preview)) input.whole = false;
  } else {
    const isText = (key) => typeof value[key] === 'string' && value[key] !== '';
    const [key, label] = MAIN_FIELDS.find(([k]) => isText(k)) ?? ['', ''];
    if (label) Object.assign(input, { label, main: visible(value[key]) });
    // Shown in full as the agent's words.
    const repeated = (k) => k === 'description' && value[k] === description && agent !== '' && shorten(agent, MAX_AGENT).whole;
    input.args = Object.keys(value)
      .filter((k) => !(label && k === key) && !repeated(k))
      .map((k) => visible(`${/^[A-Za-z0-9_.-]+$/.test(k) ? k : JSON.stringify(k)}: ${JSON.stringify(value[k])}`))
      .join('\n');
    if (Object.keys(value).length === 0) input.whole = false;
  }
  input.agent = agent === input.main ? '' : shorten(agent, MAX_AGENT).text;
  return input;
}

// How many of the characters fit in `rows` lines.
function fitting(chars, rows) {
  let row = 1;
  let column = 0;
  for (let i = 0; i < chars.length; i++) {
    if (chars[i] === '\n') {
      row += 1;
      column = 0;
    } else {
      column += 1;
      if (column > COLUMNS) {
        row += 1;
        column = 1;
      }
    }
    if (row > rows) return i;
  }
  return chars.length;
}

/**
 * The text in at most `rows` lines: its beginning and its end, with how much is
 * left out between them. `whole` is false when it is not all of it.
 */
export function cutInput(text, rows) {
  const chars = [...text];
  if (fitting(chars, rows) === chars.length) return { text, whole: true };
  const head = fitting(chars, rows / 2);
  const tail = chars.length - fitting([...chars].reverse(), rows / 2);
  const left = tail - head;
  const more = `${left.toLocaleString('en-US')} more ${left === 1 ? 'character' : 'characters'}`;
  return { text: `${chars.slice(0, head).join('')}\n… ${more} …\n${chars.slice(tail).join('')}`, whole: false };
}

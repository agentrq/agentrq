// Copyright 2027 Contextual, Inc. https://agentrq.com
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

// What Claude Code writes for what it left out ("⋯ 40 code points elided ⋯" and
// others like it), or for a value it cannot write.
const ELIDED = /⋯[^⋯]*elided|\(value unserializable\)/;

// Characters that show nothing, or change how the others are shown.
const UNSEEN = /[^\p{L}\p{M}\p{N}\p{P}\p{S} \n\t]|[\u034F\u115F\u1160\u17B4\u17B5\u2800\u3164\uFFA0\u180B-\u180F\uFE00-\uFE0F\u{E0100}-\u{E01EF}]/gu;

// The combining marks one letter keeps: written languages need no more, and many
// are drawn over the lines around them.
const PILED = /(?<=\p{M}{4})\p{M}/gu;

const written = (c) => `⟨U+${c.codePointAt(0).toString(16).toUpperCase().padStart(4, '0')}⟩`;

/** The text with every character a person could not see, or that hides others, written out, as ⟨U+200B⟩. */
export const visible = (text) => text.replace(PILED, written).replace(UNSEEN, written);

const oneLine = (text) => visible(text.split(/[ \n\t]+/).filter(Boolean).join(' '));

function shorten(text, most) {
  const all = [...text];
  return all.length > most ? { text: `${all.slice(0, most).join('')}…`, whole: false } : { text, whole: true };
}

// Only what a shell takes as blank is cut off: String.trim would also take a
// no-break space, which at the end of a file name is a part of it.
const BLANKS = ' \t\r\n';
function trimmed(text, blanks = BLANKS) {
  let from = 0;
  let to = text.length;
  while (from < to && blanks.includes(text[from])) from += 1;
  while (to > from && blanks.includes(text[to - 1])) to -= 1;
  return text.slice(from, to);
}

// Whether the agent's words only say what runs again: they are it, or they hold
// a command of several lines joined into one.
const says = (words, main, ran) => words === main || words === oneLine(ran)
  || (trimmed(ran).includes('\n') && words.includes(oneLine(ran)));

function isJSON(text) {
  try {
    JSON.parse(text);
    return true;
  } catch {
    return false;
  }
}

/**
 * A JSON object's members in their order, each value as it was written: parsed,
 * a long number would become another. null when the text is not an object, or
 * names one twice: which of the two the tool takes is not known here.
 */
function members(text) {
  if (!text.startsWith('{')) return null;
  const found = new Map();
  let depth = 0;
  let key = null;
  let raw = '';
  for (const token of text.match(/"(?:[^"\\]|\\.)*"|[{}[\],:]|[^\s{}[\],:"]+/g)) {
    if ('}]'.includes(token)) depth -= 1;
    if (depth === 0 || (depth === 1 && token === ',')) {
      if (key !== null) {
        if (found.has(key)) return null;
        found.set(key, raw);
      }
      key = null;
      raw = '';
    } else if (key === null) {
      key = JSON.parse(token);
    } else if (raw !== '' || token !== ':') {
      raw += token;
    }
    if ('{['.includes(token)) depth += 1;
  }
  return found;
}

// How text that is JSON starts, or a string of it that never ends. Much of what
// a shell takes starts with a bracket or a quote too, but a space follows its bracket.
const CUT_JSON = /^\{\s*("|$)|^(\[(\n\s*)?)+(["{\d]|$)|^"(\\.|[^"\\])*\\?$/;

// The text of an argument that is a string, else ''.
const textOf = (args, key) => (args.get(key)?.startsWith('"') ? JSON.parse(args.get(key)) : '');
const mainField = (args) => MAIN_FIELDS.find(([key]) => textOf(args, key));

/**
 * What a copy of an input gives: the command, path or address as the agent sent
 * it, so that it can be pasted, else all that it sent.
 */
export function copyOfInput(preview) {
  const args = isJSON(preview) ? members(trimmed(preview)) : null;
  const [key] = (args && mainField(args)) ?? [];
  return key ? textOf(args, key) : preview;
}

/**
 * A permission card's metadata as a person is shown it: `main`, the command, the
 * path or the address, called `label`; `args`, every other argument, one a line;
 * and `agent`, the agent's own words, never what will run. `whole` is false when
 * the agent sent no input, or less than all of it, or a tool name too long to
 * show; `sent` is false for the first two alone.
 */
export function readToolInput(metadata) {
  const md = metadata ?? {};
  const name = oneLine(md.toolName || md.tool_name || md.tool || '');
  const description = md.description || '';
  const sent = md.inputPreview || md.input_preview || md.args || '';
  const preview = trimmed(sent);
  const tool = shorten(name, MAX_TOOL);
  const valid = isJSON(preview);
  const args = valid ? members(preview) : null;
  let agent = oneLine(description);
  if (agent === name) agent = '';
  const input = { tool: tool.text, label: '', main: '', args: '', agent, sent: !ELIDED.test(preview) };
  let ran = '';

  if (preview === '' || preview === 'null') {
    input.sent = false;
  } else if (!args) {
    input.label = 'Input';
    // A carriage return is no blank to a shell, so it stays and is shown.
    ran = trimmed(sent, ' \t\n');
    input.main = visible(ran);
    if (!valid && (preview.endsWith('…') || CUT_JSON.test(preview))) input.sent = false;
  } else {
    const text = (key) => textOf(args, key);
    const [key, label] = mainField(args) ?? ['', ''];
    if (label) {
      ran = text(key);
      Object.assign(input, { label, main: visible(ran) });
    }
    // Shown in full as the agent's words.
    // Words that only say what runs are not shown as words, so here they stay.
    const repeated = (k) => k === 'description' && text(k) === description && agent !== '' && shorten(agent, MAX_AGENT).whole
      && !says(agent, input.main, ran);
    const others = [...args.keys()].filter((k) => !(label && k === key));
    // The only argument is shown as one too.
    input.args = others.filter((k) => !repeated(k) || (!label && others.length === 1))
      .map((k) => visible(`${/^[A-Za-z0-9_.-]+$/.test(k) ? k : JSON.stringify(k)}: ${args.get(k).startsWith('"') ? JSON.stringify(text(k)) : args.get(k)}`))
      .join('\n');
    if (args.size === 0) input.sent = false;
  }
  input.whole = input.sent && tool.whole;
  // An agent may give what runs as its words, or in them ("shell · …"): joined
  // into one line, a comment in it would seem to cover what follows.
  input.agent = agent !== '' && says(agent, input.main, ran) ? '' : shorten(agent, MAX_AGENT).text;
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

const counted = (n, unit) => `${n.toLocaleString('en-US')} ${unit}${n === 1 ? '' : 's'}`;

// How much is between head and tail: lines where the cut falls between lines,
// characters within one, and both where it goes through one.
function leftOut(chars, head, tail) {
  const breaks = chars.slice(head, tail).filter((c) => c === '\n').length;
  if (breaks === 0) return counted(tail - head, 'more character');
  // A break at either end closes a line that is shown.
  const ends = [head, tail - 1].filter((i) => chars[i] === '\n').length;
  const lines = counted(breaks + 1 - ends, 'more line');
  return ends === 2 ? lines : `${lines}, ${counted(tail - head - ends, 'character')}`;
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
  return { text: `${chars.slice(0, head).join('')}\n… ${leftOut(chars, head, tail)} …\n${chars.slice(tail).join('')}`, whole: false };
}

/** Lines of each part an approval card on a task shows before it folds. */
export const CARD_ROWS = 14;

/** Whether that card folds some of the input away. */
export const foldedOnCard = (input) => [input.main, input.args].some((text) => !cutInput(text, CARD_ROWS).whole);

/** Whether a tool's name fits beside its task's title in a list, whole. A longer one is written in the box its Allow is in. */
export const fitsInRow = (tool) => tool.length <= 16;

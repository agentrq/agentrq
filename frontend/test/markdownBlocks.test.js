// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect } from 'vitest';

import { splitFences } from '../src/utils/markdownBlocks';

/**
 * Taking the fences that are drawn out of a message.
 *
 * Splitting the text rather than walking the rendered HTML is what keeps the
 * fence's source *the source*: a diagram renderer needs exactly what was
 * written, and recovering that from escaped markup is a round trip through
 * something that was never meant to be read back.
 */

const drawn = ['mermaid'];

describe('splitFences', () => {
  it('leaves a body with no such fence as one run', () => {
    expect(splitFences('just words', drawn)).toEqual([{ type: 'markdown', text: 'just words' }]);
  });

  it('pulls the fence out, keeping what is either side', () => {
    const body = ['before', '```mermaid', 'graph TD;', '  A-->B;', '```', 'after'].join('\n');

    const segments = splitFences(body, drawn);

    expect(segments).toHaveLength(3);
    expect(segments[0]).toEqual({ type: 'markdown', text: 'before' });
    expect(segments[1]).toMatchObject({ type: 'block', language: 'mermaid', source: 'graph TD;\n  A-->B;' });
    expect(segments[2]).toEqual({ type: 'markdown', text: 'after' });
  });

  // The toggle shows this, so it has to be the fence as typed rather than a
  // reconstruction of it.
  it('keeps the original fence, for showing the text again', () => {
    const body = '```mermaid\ngraph TD;\n```';

    expect(splitFences(body, drawn)[0].fence).toBe(body);
  });

  it('leaves a fence in another language alone', () => {
    const body = '```js\nconst a = 1;\n```';

    expect(splitFences(body, drawn)).toEqual([{ type: 'markdown', text: body }]);
  });

  it('takes one whatever case it was written in', () => {
    expect(splitFences('```Mermaid\ngraph TD;\n```', drawn)[0].type).toBe('block');
  });

  it('takes several out of one body', () => {
    const body = ['```mermaid', 'a', '```', 'between', '```mermaid', 'b', '```'].join('\n');

    const segments = splitFences(body, drawn);

    expect(segments.map((s) => s.type)).toEqual(['block', 'markdown', 'block']);
    expect(segments[2].source).toBe('b');
  });

  // CommonMark: a longer run closes a shorter one, which is what lets a fence
  // hold backticks. A diagram with a label in code ticks is not exotic.
  it('honours a longer closing run, and ignores a shorter one', () => {
    const body = ['````mermaid', 'graph TD;', '```', 'still inside', '````'].join('\n');

    const [block] = splitFences(body, drawn);

    expect(block.source).toBe('graph TD;\n```\nstill inside');
  });

  /**
   * A message still streaming in ends mid-fence constantly. Drawing a
   * half-written diagram that flickers into shape is worse than showing the
   * text until it is finished.
   */
  it('leaves an unclosed fence as text', () => {
    const body = '```mermaid\ngraph TD;\n  A-->B;';

    expect(splitFences(body, drawn)).toEqual([{ type: 'markdown', text: body }]);
  });

  it('dedents a tab-indented fence as well as a spaced one', () => {
    const body = ['\t```mermaid', '\tgraph TD;', '\t```'].join('\n');

    expect(splitFences(body, drawn)[0].source).toBe('graph TD;');
  });

  it('dedents by the fence indentation, not by each line', () => {
    // The diagram keeps its own shape; only the fence's offset is removed.
    const body = ['  ```mermaid', '  graph TD;', '      A-->B;', '  ```'].join('\n');

    expect(splitFences(body, drawn)[0].source).toBe('graph TD;\n    A-->B;');
  });

  it('takes a fence that is the whole body', () => {
    const segments = splitFences('```mermaid\ngraph TD;\n```', drawn);

    expect(segments).toHaveLength(1);
    expect(segments[0].type).toBe('block');
  });

  it('has nothing to say about nothing', () => {
    expect(splitFences('', drawn)).toEqual([]);
    expect(splitFences(undefined, drawn)).toEqual([]);
    expect(splitFences(null, drawn)).toEqual([]);
  });

  it('leaves a fence with no language alone', () => {
    const body = '```\ngraph TD;\n```';

    expect(splitFences(body, drawn)).toEqual([{ type: 'markdown', text: body }]);
  });

  it('keeps an empty diagram out of the markdown run it came from', () => {
    // Whether an empty source is worth drawing is the renderer's call, not the
    // splitter's — it reports what was written.
    expect(splitFences('```mermaid\n```', drawn)[0]).toMatchObject({ type: 'block', source: '' });
  });
});

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * An import asked with onProgress reads the server's event stream: progress
 * as it comes, then the answer JSON would have given.
 */

import { describe, it, expect, vi, afterEach } from 'vitest';
import { importSkills, importTeamWorkspaceSkills } from '../src/api.js';

/** A streamed answer whose text arrives in the chunks given, split anywhere. */
function stream(...chunks) {
  const enc = new TextEncoder();
  const body = new ReadableStream({
    start(c) {
      chunks.forEach((chunk) => c.enqueue(enc.encode(chunk)));
      c.close();
    },
  });
  return new Response(body, { status: 200, headers: { 'Content-Type': 'text/event-stream' } });
}

function serve(res) {
  const fetch = vi.fn(() => Promise.resolve(res));
  vi.stubGlobal('fetch', fetch);
  return fetch;
}

const progress = (done, total) => `event: progress\ndata: {"done":${done},"total":${total}}\n\n`;
const result = (status, body) => `event: result\ndata: {"status":${status},"body":${JSON.stringify(body)}}\n\n`;

afterEach(() => vi.unstubAllGlobals());

describe('an import with progress', () => {
  it('asks for the stream, tells each progress event and answers with the result', async () => {
    const fetch = serve(stream(progress(0, 3), 'event: prog', 'ress\ndata: {"done":3,"to', 'tal":3}\n\n', result(200, { imported: [{ name: 'tdd' }] })));
    const seen = [];
    const res = await importSkills('https://github.com/o/r', false, ['skills/tdd'], [], false, (p) => seen.push(p));
    expect(res).toEqual({ imported: [{ name: 'tdd' }] });
    expect(seen).toEqual([{ done: 0, total: 3 }, { done: 3, total: 3 }]);
    expect(fetch.mock.calls[0][1].headers).toEqual({ 'Content-Type': 'application/json', Accept: 'text/event-stream' });
  });

  it('throws a refusal the result carries, with its status', async () => {
    serve(stream(result(502, { error: { message: 'GitHub could not be reached' } })));
    await expect(importSkills('u', false, [], [], false, () => {})).rejects.toMatchObject({ message: 'GitHub could not be reached', status: 502 });
  });

  it('reads a refusal before the import started as JSON', async () => {
    serve(new Response(JSON.stringify({ error: { message: 'rate limit exceeded' } }), { status: 429, headers: { 'Content-Type': 'application/json' } }));
    await expect(importSkills('u', false, [], [], false, () => {})).rejects.toMatchObject({ message: 'rate limit exceeded', status: 429 });
  });

  it('says so when the stream ends without its result', async () => {
    serve(stream(progress(0, 9)));
    await expect(importSkills('u', false, [], [], false, () => {})).rejects.toThrow('The import was cut off before it finished');
  });

  it('streams a team workspace import too, and passes its refusal on', async () => {
    const fetch = serve(stream(progress(1, 1), result(200, { imported: [] })));
    const seen = [];
    expect(await importTeamWorkspaceSkills('tm1', 'tw1', 'u', true, [], false, (p) => seen.push(p))).toEqual({ imported: [] });
    expect(fetch.mock.calls[0][0]).toBe('/api/v1/teams/tm1/team-workspaces/tw1/skills/import');
    expect(seen).toEqual([{ done: 1, total: 1 }]);

    serve(stream(result(409, { error: { message: 'the team changed', code: 409 } })));
    await expect(importTeamWorkspaceSkills('tm1', 'tw1', 'u', false, [], false, () => {})).rejects.toMatchObject({ message: 'the team changed', status: 409 });
  });
});

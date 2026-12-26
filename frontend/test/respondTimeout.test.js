// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';

import { RESPOND_BYTES_PER_SECOND, RESPOND_NO_ANSWER, RESPOND_TIMED_OUT, RESPOND_TIMEOUT_MS, getTask, respondToTask } from '../src/api';

// A request the browser never sends: it answers only its abort, as fetch does.
function hang() {
  const fetchMock = vi.fn((url, init) => new Promise((_, reject) => {
    init.signal.addEventListener('abort', () => reject(new DOMException('aborted', 'AbortError')));
  }));
  vi.stubGlobal('fetch', fetchMock);
  return fetchMock;
}

// A message send that never answers used to wait forever, and a queued message
// taken off the queue for it was lost without a word.
describe('respondToTask', () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it('fails once the server has not answered in time', async () => {
    hang();
    const sent = respondToTask('w', 't', 'text', 'hello');
    const failed = expect(sent).rejects.toThrow(RESPOND_TIMED_OUT);

    await vi.advanceTimersByTimeAsync(RESPOND_TIMEOUT_MS);
    await failed;
  });

  // Sent again it is taken once, so there is nothing to check first.
  it('says no more than that of a message with a key, which it sends along', async () => {
    const fetchMock = hang();
    const sent = respondToTask('w', 't', 'text', 'hello', [], 'k1');
    const failed = expect(sent).rejects.toThrow(RESPOND_NO_ANSWER);
    expect(JSON.parse(fetchMock.mock.calls[0][1].body).response).toEqual({ action: 'text', text: 'hello', attachments: [], clientKey: 'k1' });

    await vi.advanceTimersByTimeAsync(RESPOND_TIMEOUT_MS);
    await failed;
    await expect(sent).rejects.not.toThrow(RESPOND_TIMED_OUT);
  });

  it('waits a second longer for every chunk an attachment adds', async () => {
    hang();
    const data = 'x'.repeat(RESPOND_BYTES_PER_SECOND * 2);
    let settled = false;
    const sent = respondToTask('w', 't', 'text', '', [{ fileName: 'a.bin', data }]);
    sent.catch(() => { settled = true; });

    await vi.advanceTimersByTimeAsync(RESPOND_TIMEOUT_MS + 1000);
    expect(settled).toBe(false);

    await vi.advanceTimersByTimeAsync(1000);
    await expect(sent).rejects.toThrow(RESPOND_TIMED_OUT);
  });

  // Counted in bytes, as they go up the wire: an accented letter is two.
  it('counts the bytes it uploads, not the characters', async () => {
    hang();
    let settled = false;
    const sent = respondToTask('w', 't', 'text', 'é'.repeat(RESPOND_BYTES_PER_SECOND));
    sent.catch(() => { settled = true; });

    await vi.advanceTimersByTimeAsync(RESPOND_TIMEOUT_MS + 1000);
    expect(settled).toBe(false);

    await vi.advanceTimersByTimeAsync(1000);
    await expect(sent).rejects.toThrow(RESPOND_TIMED_OUT);
  });

  it('answers as before when the server does', async () => {
    const fetchMock = vi.fn(() => Promise.resolve(new Response(JSON.stringify({ task: { id: 't' } }), { status: 200 })));
    vi.stubGlobal('fetch', fetchMock);

    await expect(respondToTask('w', 't', 'text', 'hi')).resolves.toEqual({ task: { id: 't' } });
    expect(fetchMock.mock.calls[0][0]).toBe('/api/v1/workspaces/w/tasks/t/respond');
    expect(JSON.parse(fetchMock.mock.calls[0][1].body)).toEqual({ response: { action: 'text', text: 'hi', attachments: [] } });
    expect(vi.getTimerCount()).toBe(0);
  });

  // The server has the message once it answers: a long task's answer can take
  // a while to read, and reporting that as a failure invites a resend.
  it('stops the clock once the server answers, however long its body takes', async () => {
    // As fetch does, an abort fails the body still being read.
    vi.stubGlobal('fetch', vi.fn((url, init) => Promise.resolve({
      ok: true,
      status: 200,
      json: () => new Promise((resolve, reject) => {
        setTimeout(() => resolve({ task: { id: 't' } }), RESPOND_TIMEOUT_MS * 2);
        init.signal.addEventListener('abort', () => reject(new DOMException('aborted', 'AbortError')));
      }),
    })));

    const sent = respondToTask('w', 't', 'text', 'hi');
    await vi.advanceTimersByTimeAsync(RESPOND_TIMEOUT_MS * 2);

    await expect(sent).resolves.toEqual({ task: { id: 't' } });
  });

  it('keeps a refusal, or a network failure, as it was', async () => {
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(new Response('{}', { status: 422 }))));
    await expect(respondToTask('w', 't', 'text', 'hi')).rejects.toThrow('Failed to respond to task');

    vi.stubGlobal('fetch', vi.fn(() => Promise.reject(new TypeError('Failed to fetch'))));
    await expect(respondToTask('w', 't', 'text', 'hi')).rejects.toThrow('Failed to fetch');
    expect(vi.getTimerCount()).toBe(0);
  });
});

describe('getTask', () => {
  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it('gives up in time where something waits on it', async () => {
    vi.useFakeTimers();
    hang();
    const failed = expect(getTask('w', 't', { limitMs: 1000 })).rejects.toThrow(RESPOND_NO_ANSWER);
    await vi.advanceTimersByTimeAsync(1000);
    await failed;
  });

  it('says what the server refused with', async () => {
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(new Response('{}', { status: 404 }))));
    await expect(getTask('w', 't', { limitMs: 1000 })).rejects.toMatchObject({ status: 404 });
  });
});

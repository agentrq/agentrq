// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { afterEach, describe, it, expect, vi } from 'vitest';

import {
  DRAW_TIMEOUT_MS,
  FRAME_SANDBOX,
  builtInFrameUrl,
  readFrameMessage,
} from '../src/composables/useDrawerFrame';

/**
 * A diagram's drawer runs where it cannot reach anything.
 *
 * The security of this is one attribute and one habit: a sandbox without
 * `allow-same-origin`, and never believing a message that did not come from the
 * window we made. Both are asserted here rather than left to a reviewer to
 * notice, because both are one word away from being useless.
 */

describe('FRAME_SANDBOX', () => {
  /**
   * The line that must never move. With `allow-same-origin` the frame becomes
   * same-origin with the app — it could read this page and reach the bridge,
   * and every other precaution here would be decoration.
   */
  it('allows scripts and nothing else', () => {
    expect(FRAME_SANDBOX).toBe('allow-scripts');
    expect(FRAME_SANDBOX).not.toContain('allow-same-origin');
  });

  it('never grants anything that reaches out of the frame', () => {
    for (const capability of ['allow-same-origin', 'allow-top-navigation', 'allow-popups', 'allow-downloads', 'allow-forms']) {
      expect(FRAME_SANDBOX, capability).not.toContain(capability);
    }
  });
});

describe('readFrameMessage', () => {
  const win = { name: 'the frame' };

  it('reads the three messages a frame may send', () => {
    expect(readFrameMessage({ source: win, data: { type: 'ready' } }, win)).toEqual({ type: 'ready' });
    expect(readFrameMessage({ source: win, data: { type: 'drawn', height: 120 } }, win)).toEqual({
      type: 'drawn',
      height: 120,
    });
    expect(readFrameMessage({ source: win, data: { type: 'failed', reason: 'bad' } }, win)).toEqual({
      type: 'failed',
      reason: 'bad',
    });
  });

  /**
   * The frame's origin is opaque — `event.origin` is the string "null" and
   * identifies nothing. The *source* is what says which window spoke, so every
   * message is checked against the one actually created.
   */
  it('believes only the window it was given', () => {
    const other = { name: 'somebody else' };

    expect(readFrameMessage({ source: other, data: { type: 'drawn', height: 10 } }, win)).toBeNull();
    expect(readFrameMessage({ source: win, data: { type: 'drawn', height: 10 } }, null)).toBeNull();
    expect(readFrameMessage({ source: undefined, data: { type: 'ready' } }, win)).toBeNull();
  });

  it('ignores a message that is not one of the three', () => {
    for (const data of [{ type: 'navigate' }, { type: '' }, 'a string', null, 7, undefined]) {
      expect(readFrameMessage({ source: win, data }, win)).toBeNull();
    }
  });

  // A height that is not a number, or is absurd, is not a height.
  it('refuses a height it cannot use, and caps one it could not draw', () => {
    for (const height of [undefined, 'tall', NaN, Infinity, 0, -5]) {
      expect(readFrameMessage({ source: win, data: { type: 'drawn', height } }, win)).toBeNull();
    }
    expect(readFrameMessage({ source: win, data: { type: 'drawn', height: 1e9 } }, win).height).toBe(20000);
  });

  it('bounds a reason, and always has one', () => {
    expect(readFrameMessage({ source: win, data: { type: 'failed' } }, win).reason).toBe('This could not be drawn.');
    expect(readFrameMessage({ source: win, data: { type: 'failed', reason: 'x'.repeat(500) } }, win).reason).toHaveLength(300);
  });
});

describe('builtInFrameUrl', () => {
  afterEach(() => {
    delete window.__AGENTRQ_BASE_PATH__;
  });

  // Same-origin and relative, like every other request the app makes.
  it('is a path in the app, under its base path when it has one', () => {
    expect(builtInFrameUrl('mermaid')).toBe('/drawers/mermaid.html');

    window.__AGENTRQ_BASE_PATH__ = '/agentrq/';
    expect(builtInFrameUrl('MATH')).toBe('/agentrq/drawers/math.html');
  });

  it('is a path, not a crash, with no window', () => {
    vi.stubGlobal('window', undefined);
    try {
      expect(builtInFrameUrl(undefined)).toBe('/drawers/.html');
    } finally {
      vi.unstubAllGlobals();
    }
  });
});

describe('DRAW_TIMEOUT_MS', () => {
  // A drawer that never answers must not leave "Drawing…" on screen forever.
  it('is a wait somebody would actually sit through', () => {
    expect(DRAW_TIMEOUT_MS).toBeGreaterThan(1000);
    expect(DRAW_TIMEOUT_MS).toBeLessThanOrEqual(30000);
  });
});

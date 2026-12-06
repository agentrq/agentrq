// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect } from 'vitest';

import { IDENTITY, MAX_SCALE, ZOOM_STEP, clampView, enablePanZoom, zoomAt } from '../src/drawers/panZoom';

describe('clampView', () => {
  it('keeps the drawing covering its own box', () => {
    expect(clampView({ scale: 2, x: 10, y: 10 }, 100, 50)).toEqual({ scale: 2, x: 0, y: 0 });
    expect(clampView({ scale: 2, x: -500, y: -500 }, 100, 50)).toEqual({ scale: 2, x: -100, y: -50 });
    expect(clampView({ scale: 2, x: -40, y: -20 }, 100, 50)).toEqual({ scale: 2, x: -40, y: -20 });
  });

  it('zooms neither out past fit nor in past the cap', () => {
    expect(clampView({ scale: 0.5, x: -10, y: 0 }, 100, 50)).toEqual({ scale: 1, x: 0, y: 0 });
    expect(clampView({ scale: 99, x: 0, y: 0 }, 100, 50).scale).toBe(MAX_SCALE);
  });
});

describe('zoomAt', () => {
  it('keeps the point under the fingers where it is', () => {
    // The drawing's point (30, 20) is under (30, 20) before and after.
    expect(zoomAt(IDENTITY, 2, 30, 20, 100, 50)).toEqual({ scale: 2, x: -30, y: -20 });
    expect(zoomAt({ scale: 2, x: -30, y: -20 }, 4, 30, 20, 100, 50)).toEqual({ scale: 4, x: -90, y: -60 });
  });

  it('clamps the scale it is asked for', () => {
    expect(zoomAt({ scale: 2, x: -30, y: -20 }, 0.1, 30, 20, 100, 50)).toEqual(IDENTITY);
  });
});

/** A frame document with a 200×100 drawing laid out at (10, 20). */
function frame({ withRoot = true } = {}) {
  const doc = document.implementation.createHTMLDocument('frame');
  let root = null;
  if (withRoot) {
    root = doc.createElement('div');
    root.id = 'root';
    // The box the frame shows, which the drawing fills.
    root.getBoundingClientRect = () => ({ left: 10, top: 20, width: 200, height: 100 });
    doc.body.appendChild(root);
  }
  const control = enablePanZoom({ doc });

  function draw() {
    const drawing = doc.createElement('div');
    // Where it lands on screen: its layout box, moved and scaled by the view.
    drawing.getBoundingClientRect = () => {
      const { scale, x, y } = control.view;
      return { left: 10 + x, top: 20 + y, width: 200 * scale, height: 100 * scale };
    };
    root.replaceChildren(drawing);
    return drawing;
  }

  function fire(type, props = {}) {
    const event = new Event(type, { cancelable: true });
    for (const [key, value] of Object.entries(props)) Object.defineProperty(event, key, { value });
    doc.dispatchEvent(event);
    return event;
  }

  function fireOn(element, type, props = {}) {
    const event = new Event(type, { cancelable: true, bubbles: true });
    for (const [key, value] of Object.entries(props)) Object.defineProperty(event, key, { value });
    element.dispatchEvent(event);
    return event;
  }

  const zoomOut = doc.querySelector('button[aria-label="Zoom out"]');
  const zoomIn = doc.querySelector('button[aria-label="Zoom in"]');

  const at = (x, y) => ({ clientX: 10 + x, clientY: 20 + y });
  const touch = (type, touches, timeStamp = 0) => fire(type, { touches, timeStamp });

  return { doc, root, control, draw, fire, fireOn, zoomIn, zoomOut, touch, at };
}

describe('enablePanZoom', () => {
  it('leaves one-finger panning to the browser until zoomed', () => {
    const f = frame();
    expect(f.doc.body.style.touchAction).toBe('pan-x pan-y');
    expect(f.doc.body.style.cursor).toBe('');
  });

  it('does nothing before anything is drawn', () => {
    const f = frame({ withRoot: false });
    expect(f.touch('touchstart', [f.at(0, 0), f.at(10, 0)]).defaultPrevented).toBe(false);
    expect(f.fire('wheel', { ctrlKey: true, deltaY: -100, ...f.at(0, 0) }).defaultPrevented).toBe(false);
    expect(f.fire('mousedown', { button: 0, ...f.at(0, 0) }).defaultPrevented).toBe(false);
    f.fire('gesturestart');
    f.fire('gesturechange', { scale: 3, ...f.at(0, 0) });
    f.fire('dblclick');
    expect(f.control.view).toEqual(IDENTITY);
  });

  it('pinches around the fingers, and lets the browser have neither the pinch nor the pan', () => {
    const f = frame();
    const drawing = f.draw();

    expect(f.touch('touchstart', [f.at(40, 50), f.at(60, 50)]).defaultPrevented).toBe(true);
    // Fingers twice as far apart, around the same middle: twice the size there.
    expect(f.touch('touchmove', [f.at(30, 50), f.at(70, 50)]).defaultPrevented).toBe(true);
    expect(f.control.view).toEqual({ scale: 2, x: -50, y: -50 });
    expect(drawing.style.transform).toBe('translate(-50px, -50px) scale(2)');
    expect(drawing.style.transformOrigin).toBe('0 0');
    expect(f.doc.body.style.touchAction).toBe('none');
    expect(f.doc.body.style.cursor).toBe('grab');

    // Both fingers move together: the drawing goes with them.
    f.touch('touchmove', [f.at(20, 40), f.at(60, 40)]);
    expect(f.control.view).toEqual({ scale: 2, x: -60, y: -60 });
  });

  it('carries on as a pan when one finger of a pinch lifts, and that is no tap', () => {
    const f = frame();
    f.draw();
    f.touch('touchstart', [f.at(40, 50), f.at(60, 50)]);
    f.touch('touchmove', [f.at(30, 50), f.at(70, 50)]);

    f.touch('touchend', [f.at(70, 50)]);
    // A pinch move with one finger left is the pan's to handle.
    f.touch('touchmove', [f.at(60, 50)]);
    expect(f.control.view).toEqual({ scale: 2, x: -60, y: -50 });
    f.touch('touchend', [], 100);
    f.touch('touchstart', [f.at(60, 50)], 150);
    f.touch('touchend', [], 200);
    // Not a double-tap: the first lift ended a gesture.
    expect(f.control.view.scale).toBe(2);
  });

  it('ignores a second finger moving alone in a pinch that lost one', () => {
    const f = frame();
    f.draw();
    f.touch('touchstart', [f.at(40, 50), f.at(60, 50)]);
    // A move reporting one touch while still a pinch.
    expect(f.touch('touchmove', [f.at(40, 50)]).defaultPrevented).toBe(false);
    expect(f.control.view).toEqual(IDENTITY);
  });

  it('survives two fingers landing on the same point', () => {
    const f = frame();
    f.draw();
    f.touch('touchstart', [f.at(50, 50), f.at(50, 50)]);
    // Measured from 1px apart rather than divided by nothing.
    f.touch('touchmove', [f.at(49, 50), f.at(51, 50)]);
    expect(f.control.view.scale).toBe(2);
  });

  it('pans a zoomed drawing with one finger, within its box', () => {
    const f = frame();
    f.draw();
    f.fire('wheel', { ctrlKey: true, deltaY: -200, ...f.at(0, 0) });
    expect(f.control.view).toEqual({ scale: 2, x: 0, y: 0 });

    f.touch('touchstart', [f.at(100, 50)]);
    expect(f.touch('touchmove', [f.at(70, 40)]).defaultPrevented).toBe(true);
    expect(f.control.view).toEqual({ scale: 2, x: -30, y: -10 });
    f.touch('touchmove', [f.at(-500, -500)]);
    expect(f.control.view).toEqual({ scale: 2, x: -200, y: -100 });
    f.touch('touchend', []);
    expect(f.touch('touchmove', [f.at(0, 0)]).defaultPrevented).toBe(false);
  });

  it('leaves a one-finger swipe at fit to the browser, so the page scrolls', () => {
    const f = frame();
    f.draw();
    f.touch('touchstart', [f.at(100, 50)]);
    expect(f.touch('touchmove', [f.at(100, 10)]).defaultPrevented).toBe(false);
    expect(f.control.view).toEqual(IDENTITY);
  });

  it('fits again on a double-tap, and only on a quick one in one place', () => {
    const f = frame();
    f.draw();
    f.fire('wheel', { ctrlKey: true, deltaY: -200, ...f.at(0, 0) });

    f.touch('touchstart', [f.at(50, 50)], 0);
    f.touch('touchend', [], 0);
    // Too late to pair with the first.
    f.touch('touchstart', [f.at(50, 50)], 1000);
    f.touch('touchend', [], 1000);
    // Too far from the second.
    f.touch('touchstart', [f.at(150, 50)], 1100);
    f.touch('touchend', [], 1100);
    expect(f.control.view.scale).toBe(2);

    f.touch('touchstart', [f.at(150, 52)], 1200);
    expect(f.touch('touchend', [], 1200).defaultPrevented).toBe(true);
    expect(f.control.view).toEqual(IDENTITY);
    expect(f.doc.body.style.touchAction).toBe('pan-x pan-y');
  });

  it('does not count a drag, or a lift with fingers left, as a tap', () => {
    const f = frame();
    f.draw();
    f.fire('wheel', { ctrlKey: true, deltaY: -200, ...f.at(0, 0) });

    f.touch('touchstart', [f.at(50, 50)], 0);
    f.touch('touchmove', [f.at(80, 50)], 0);
    f.touch('touchend', [], 0);
    f.touch('touchstart', [f.at(80, 50)], 100);
    f.touch('touchend', [], 100);
    expect(f.control.view.scale).toBe(2);

    // Three fingers down, one up: still touching.
    f.touch('touchstart', [f.at(0, 0), f.at(10, 0), f.at(20, 0)], 200);
    f.touch('touchend', [f.at(0, 0), f.at(10, 0)], 200);
    // A lift with no gesture under way.
    f.touch('touchcancel', [], 300);
    f.touch('touchstart', [f.at(0, 0)], 350);
    f.touch('touchend', [], 350);
    expect(f.control.view.scale).toBe(2);
  });

  it('zooms on Ctrl+wheel, which is also a trackpad pinch, and scrolls on a plain wheel', () => {
    const f = frame();
    f.draw();
    expect(f.fire('wheel', { ctrlKey: false, deltaY: -200, ...f.at(0, 0) }).defaultPrevented).toBe(false);
    expect(f.control.view).toEqual(IDENTITY);

    expect(f.fire('wheel', { ctrlKey: true, deltaY: -200, ...f.at(100, 50) }).defaultPrevented).toBe(true);
    expect(f.control.view).toEqual({ scale: 2, x: -100, y: -50 });
    f.fire('wheel', { ctrlKey: true, deltaY: 200, ...f.at(100, 50) });
    expect(f.control.view).toEqual(IDENTITY);
  });

  it("zooms on Safari's trackpad pinch, but not on its pinch that comes with touches", () => {
    const f = frame();
    f.draw();

    expect(f.fire('gesturestart').defaultPrevented).toBe(true);
    expect(f.fire('gesturechange', { scale: 3, ...f.at(0, 0) }).defaultPrevented).toBe(true);
    expect(f.control.view).toEqual({ scale: 3, x: 0, y: 0 });
    f.fire('dblclick');

    f.touch('touchstart', [f.at(40, 50), f.at(60, 50)]);
    f.fire('gesturestart');
    f.fire('gesturechange', { scale: 3, ...f.at(0, 0) });
    expect(f.control.view).toEqual(IDENTITY);
  });

  it('drags a zoomed drawing with the mouse, and fits it on a double-click', () => {
    const f = frame();
    f.draw();
    // At fit a press is the page's: text can still be selected.
    expect(f.fire('mousedown', { button: 0, ...f.at(50, 50) }).defaultPrevented).toBe(false);
    f.fire('mousemove', f.at(0, 0));
    expect(f.control.view).toEqual(IDENTITY);

    f.fire('wheel', { ctrlKey: true, deltaY: -200, ...f.at(0, 0) });
    expect(f.fire('mousedown', { button: 2, ...f.at(50, 50) }).defaultPrevented).toBe(false);
    expect(f.fire('mousedown', { button: 0, ...f.at(50, 50) }).defaultPrevented).toBe(true);
    expect(f.doc.body.style.cursor).toBe('grabbing');
    f.fire('mousemove', f.at(20, 30));
    expect(f.control.view).toEqual({ scale: 2, x: -30, y: -20 });
    f.fire('mouseup');
    expect(f.doc.body.style.cursor).toBe('grab');
    f.fire('mousemove', f.at(0, 0));
    f.fire('mouseup');
    expect(f.control.view).toEqual({ scale: 2, x: -30, y: -20 });

    f.fire('dblclick');
    expect(f.control.view).toEqual(IDENTITY);
    expect(f.doc.body.style.cursor).toBe('');
  });

  it('leaves a mouse drag alone while a finger is down', () => {
    const f = frame();
    f.draw();
    f.fire('wheel', { ctrlKey: true, deltaY: -200, ...f.at(0, 0) });
    f.touch('touchstart', [f.at(50, 50)]);
    f.fire('mousemove', f.at(0, 0));
    f.fire('mouseup');
    expect(f.control.view).toEqual({ scale: 2, x: 0, y: 0 });
  });

  it('shows a redrawn diagram at fit', () => {
    const f = frame();
    f.draw();
    f.fire('wheel', { ctrlKey: true, deltaY: -200, ...f.at(0, 0) });
    expect(f.control.view.scale).toBe(2);

    const redrawn = f.draw();
    f.touch('touchstart', [f.at(50, 50)]);
    expect(f.control.view).toEqual(IDENTITY);
    expect(redrawn.style.transform).toBe('');
    expect(f.doc.body.style.touchAction).toBe('pan-x pan-y');
  });

  it('zooms with the − and + buttons, around the middle of the box', () => {
    const f = frame();
    f.draw();
    expect(f.zoomOut.title).toBe('Zoom out');
    expect(f.zoomIn.title).toBe('Zoom in');
    expect(f.zoomOut.type).toBe('button');
    expect(f.zoomIn.querySelector('svg')).not.toBeNull();
    expect(f.doc.head.querySelector('style').textContent).toContain('.agentrq-zoom');
    // Nothing to zoom out of at fit.
    expect(f.zoomOut.disabled).toBe(true);
    expect(f.zoomIn.disabled).toBe(false);

    f.zoomIn.click();
    // The middle of the box, (100, 50) in the drawing, stays in the middle.
    expect(f.control.view).toEqual({ scale: ZOOM_STEP, x: -50, y: -25 });
    expect(f.zoomOut.disabled).toBe(false);

    f.zoomOut.click();
    expect(f.control.view).toEqual(IDENTITY);
    expect(f.zoomOut.disabled).toBe(true);
  });

  it('greys + out at the largest size', () => {
    const f = frame();
    f.draw();
    f.fire('wheel', { ctrlKey: true, deltaY: -2000, ...f.at(0, 0) });
    expect(f.control.view.scale).toBe(MAX_SCALE);
    expect(f.zoomIn.disabled).toBe(true);
  });

  it('does nothing on a button before anything is drawn', () => {
    const f = frame({ withRoot: false });
    f.zoomIn.click();
    expect(f.control.view).toEqual(IDENTITY);
  });

  it('never takes a press on a button for a pan or a double-tap', () => {
    const f = frame();
    f.draw();
    f.zoomIn.click();
    const zoomed = f.control.view;

    f.fireOn(f.zoomIn, 'touchstart', { touches: [f.at(190, 90)], timeStamp: 0 });
    f.fire('touchend', { touches: [], timeStamp: 0 });
    f.fireOn(f.zoomIn, 'touchstart', { touches: [f.at(190, 90)], timeStamp: 100 });
    f.fire('touchend', { touches: [], timeStamp: 100 });
    expect(f.control.view).toEqual(zoomed);

    expect(f.fireOn(f.zoomIn, 'mousedown', { button: 0, ...f.at(190, 90) }).defaultPrevented).toBe(false);
    expect(f.doc.body.style.cursor).toBe('grab');
    f.fireOn(f.zoomIn, 'dblclick');
    expect(f.control.view).toEqual(zoomed);
  });
});

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Zooming into a drawing inside its own box: pinch, Ctrl+wheel or the − and +
 * buttons to zoom; drag to pan once zoomed; double-tap or double-click to fit
 * again.
 *
 * Here, inside the frame, because that is where a touch on the drawing lands:
 * the page never sees it. The drawing is transformed, never `#root`, whose
 * height the frame reports — so zooming never resizes the block, and the
 * frame's `overflow: hidden` clips what grows past it.
 *
 * At 1× the frame leaves one-finger panning to the browser, so a swipe across a
 * diagram still scrolls the chat; it takes every touch only once zoomed.
 */

export const MIN_SCALE = 1;
export const MAX_SCALE = 8;

/** Two taps this close in time and space are a double-tap. */
const DOUBLE_TAP_MS = 300;
const DOUBLE_TAP_PX = 24;

/** Ctrl+wheel: this many pixels of wheel double or halve the size. */
const WHEEL_PX_PER_DOUBLING = 200;

/** Each press of − or + zooms this much, around the middle of the box. */
export const ZOOM_STEP = 1.5;

/** In the frame's corner, over the drawing: the theme comes from `serveDrawer`. */
const CONTROLS_CSS = `
.agentrq-zoom { position: fixed; right: 6px; bottom: 6px; display: flex; gap: 4px; }
.agentrq-zoom button { width: 28px; height: 28px; padding: 0; display: grid; place-items: center; border-radius: 6px; border: 1px solid #e4e4e7; background: #fff; color: inherit; cursor: pointer; }
[data-theme="dark"] .agentrq-zoom button { border-color: #3f3f46; background: #18181b; }
.agentrq-zoom button:disabled { cursor: default; }
.agentrq-zoom button:disabled svg { opacity: 0.35; }
.agentrq-zoom svg { width: 14px; height: 14px; }
`;

const icon = (path) => `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true"><path d="${path}"/></svg>`;

export const IDENTITY = Object.freeze({ scale: 1, x: 0, y: 0 });

const clamp = (value, low, high) => Math.min(high, Math.max(low, value));

/** Keeps the drawing covering its own box: no zooming out past fit, no panning off it. */
export function clampView({ scale, x, y }, width, height) {
  const s = clamp(scale, MIN_SCALE, MAX_SCALE);
  return { scale: s, x: clamp(x, width * (1 - s), 0), y: clamp(y, height * (1 - s), 0) };
}

/** Scaled to `scale`, keeping the point under (`px`, `py`) where it is. */
export function zoomAt(view, scale, px, py, width, height) {
  const s = clamp(scale, MIN_SCALE, MAX_SCALE);
  const ratio = s / view.scale;
  return clampView({ scale: s, x: px - (px - view.x) * ratio, y: py - (py - view.y) * ratio }, width, height);
}

const distance = (a, b) => Math.hypot(a.clientX - b.clientX, a.clientY - b.clientY);
const midpoint = (a, b) => ({ clientX: (a.clientX + b.clientX) / 2, clientY: (a.clientY + b.clientY) / 2 });

export function enablePanZoom({ doc = document } = {}) {
  const root = doc.getElementById('root');
  const body = doc.body;

  let view = IDENTITY;
  let drawing = null;
  // The gesture under way: what it started from.
  let gesture = null;
  let lastTap = null;
  let touching = 0;

  const style = doc.createElement('style');
  style.textContent = CONTROLS_CSS;
  doc.head.appendChild(style);
  const controls = doc.createElement('div');
  controls.className = 'agentrq-zoom';
  const button = (label, path, factor) => {
    const element = doc.createElement('button');
    element.type = 'button';
    element.title = label;
    element.setAttribute('aria-label', label);
    element.innerHTML = icon(path);
    element.addEventListener('click', () => zoomStep(factor));
    controls.appendChild(element);
    return element;
  };
  const zoomOut = button('Zoom out', 'M5 12h14', 1 / ZOOM_STEP);
  const zoomIn = button('Zoom in', 'M12 5v14M5 12h14', ZOOM_STEP);
  body.appendChild(controls);
  /** A press on − or + is the button's, never the start of a pan or a double-tap. */
  const onControls = (event) => controls.contains(event.target);

  /** The drawing now on screen; a redraw puts a new one there at 1×. */
  function current() {
    const now = root?.firstElementChild ?? null;
    if (now !== drawing) {
      drawing = now;
      view = IDENTITY;
      apply();
    }
    return drawing;
  }

  function apply() {
    const zoomed = view.scale > MIN_SCALE;
    if (drawing) {
      drawing.style.transformOrigin = '0 0';
      drawing.style.transform = zoomed ? `translate(${view.x}px, ${view.y}px) scale(${view.scale})` : '';
    }
    body.style.touchAction = zoomed ? 'none' : 'pan-x pan-y';
    body.style.cursor = zoomed ? 'grab' : '';
    zoomOut.disabled = !zoomed;
    zoomIn.disabled = view.scale >= MAX_SCALE;
  }

  /** The drawing's box as laid out, before the transform, in client pixels. */
  function box() {
    const rect = drawing.getBoundingClientRect();
    return { left: rect.left - view.x, top: rect.top - view.y, width: rect.width / view.scale, height: rect.height / view.scale };
  }

  function zoomTo(scale, point) {
    const b = box();
    view = zoomAt(view, scale, point.clientX - b.left, point.clientY - b.top, b.width, b.height);
    apply();
  }

  /** Around the middle of the box, which `#root` fills. */
  function zoomStep(factor) {
    if (!current()) return;
    const rect = root.getBoundingClientRect();
    zoomTo(view.scale * factor, { clientX: rect.left + rect.width / 2, clientY: rect.top + rect.height / 2 });
  }

  function panBy(start, from, point) {
    const b = box();
    view = clampView({ scale: view.scale, x: start.x + point.clientX - from.clientX, y: start.y + point.clientY - from.clientY }, b.width, b.height);
    apply();
  }

  function reset() {
    view = IDENTITY;
    apply();
  }

  function startPinch(a, b) {
    const b0 = box();
    const mid = midpoint(a, b);
    // The point of the drawing between the fingers, which stays between them.
    gesture = { kind: 'pinch', distance: distance(a, b) || 1, scale: view.scale, anchor: { x: (mid.clientX - b0.left - view.x) / view.scale, y: (mid.clientY - b0.top - view.y) / view.scale } };
  }

  function startPan(point) {
    gesture = { kind: 'pan', from: { clientX: point.clientX, clientY: point.clientY }, start: view, moved: false };
  }

  function onTouchStart(event) {
    touching = event.touches.length;
    if (onControls(event) || !current()) return;
    if (touching >= 2) {
      event.preventDefault();
      startPinch(event.touches[0], event.touches[1]);
    } else {
      startPan(event.touches[0]);
    }
  }

  function onTouchMove(event) {
    if (!gesture) return;
    if (gesture.kind === 'pinch' && event.touches.length >= 2) {
      event.preventDefault();
      const [a, b] = event.touches;
      const mid = midpoint(a, b);
      const b0 = box();
      const scale = clamp(gesture.scale * (distance(a, b) / gesture.distance), MIN_SCALE, MAX_SCALE);
      view = clampView({ scale, x: mid.clientX - b0.left - gesture.anchor.x * scale, y: mid.clientY - b0.top - gesture.anchor.y * scale }, b0.width, b0.height);
      apply();
      return;
    }
    if (gesture.kind !== 'pan') return;
    const point = event.touches[0];
    if (Math.hypot(point.clientX - gesture.from.clientX, point.clientY - gesture.from.clientY) > DOUBLE_TAP_PX / 2) gesture.moved = true;
    // At 1× the browser is scrolling the page, and this touch is its.
    if (view.scale <= MIN_SCALE) return;
    event.preventDefault();
    panBy(gesture.start, gesture.from, point);
  }

  function onTouchEnd(event) {
    touching = event.touches.length;
    const ended = gesture;
    if (touching === 1 && gesture) {
      // One finger lifted from a pinch: the other carries on as a pan, and
      // lifting it is not a tap.
      startPan(event.touches[0]);
      gesture.moved = true;
      return;
    }
    gesture = null;
    if (touching || ended?.kind !== 'pan' || ended.moved) {
      lastTap = null;
      return;
    }
    const tap = { at: event.timeStamp, clientX: ended.from.clientX, clientY: ended.from.clientY };
    if (lastTap && tap.at - lastTap.at < DOUBLE_TAP_MS && distance(tap, lastTap) < DOUBLE_TAP_PX) {
      event.preventDefault();
      reset();
      lastTap = null;
    } else {
      lastTap = tap;
    }
  }

  function onWheel(event) {
    // A plain wheel scrolls the page; Ctrl+wheel is also what a trackpad pinch sends.
    if (!event.ctrlKey || !current()) return;
    event.preventDefault();
    zoomTo(view.scale * 2 ** (-event.deltaY / WHEEL_PX_PER_DOUBLING), event);
  }

  // Safari's own pinch. On a phone it comes with touches, which are handled
  // above; on a Mac trackpad it comes alone.
  function onGestureStart(event) {
    event.preventDefault();
    if (!touching && current()) gesture = { kind: 'gesture', scale: view.scale };
  }

  function onGestureChange(event) {
    event.preventDefault();
    if (gesture?.kind === 'gesture') zoomTo(gesture.scale * event.scale, event);
  }

  function onMouseDown(event) {
    if (event.button !== 0 || onControls(event) || !current() || view.scale <= MIN_SCALE) return;
    event.preventDefault();
    startPan(event);
    body.style.cursor = 'grabbing';
  }

  function onMouseMove(event) {
    if (gesture?.kind === 'pan' && !touching) panBy(gesture.start, gesture.from, event);
  }

  function onMouseUp() {
    if (gesture?.kind !== 'pan' || touching) return;
    gesture = null;
    apply();
  }

  function onDoubleClick(event) {
    if (!onControls(event) && current()) reset();
  }

  const active = { passive: false };
  doc.addEventListener('touchstart', onTouchStart, active);
  doc.addEventListener('touchmove', onTouchMove, active);
  doc.addEventListener('touchend', onTouchEnd, active);
  doc.addEventListener('touchcancel', onTouchEnd, active);
  doc.addEventListener('wheel', onWheel, active);
  doc.addEventListener('gesturestart', onGestureStart, active);
  doc.addEventListener('gesturechange', onGestureChange, active);
  doc.addEventListener('mousedown', onMouseDown);
  doc.addEventListener('mousemove', onMouseMove);
  doc.addEventListener('mouseup', onMouseUp);
  doc.addEventListener('dblclick', onDoubleClick);
  apply();

  // What a test reads; the frame needs nothing back.
  return { get view() { return view; } };
}

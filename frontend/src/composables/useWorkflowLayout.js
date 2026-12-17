// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * How wide a workflow canvas box is, where each column starts, and the order
 * the boxes stack in on a phone.
 *
 * Boxes used to be a fixed 200px, which cut names to about ten characters,
 * and on a phone there is no hover to show the rest. Edges anchor to a box's
 * right edge, so they need the width the template draws; that is why it is
 * estimated from the text here rather than measured after render.
 */

export const MIN_NODE_WIDTH = 220;
// Past this a box is truncated again. Its tooltip still has the full name.
export const MAX_NODE_WIDTH = 320;
export const COLUMN_GAP = 56;

// Widths in CSS px, deliberately rounded up: a box a few pixels too wide costs
// nothing, one a few pixels too narrow cuts the name again.
const TITLE_CHAR = 7.4; // text-[13px] font-semibold
const EVENT_CHAR = 8; // text-[13px] font-mono
const NAME_CHAR = 7; // text-xs
const PADDING = 28 + 2; // px-3.5 plus the border
const LOGO = 18 + 8; // the agent's icon and gap-2
const GLOBAL_LINK = 8 + 54;

/**
 * The width a canvas box needs to show its two lines without truncating.
 *
 * @param {object} node a graph node: {kind, label, title?}
 * @returns {number}
 */
export function nodeWidth(node) {
  const label = String(node?.label ?? '').length;
  let text = label * EVENT_CHAR;
  if (node?.kind === 'step' || node?.kind === 'global') {
    const name = LOGO + label * NAME_CHAR + (node.kind === 'global' ? GLOBAL_LINK : 0);
    text = Math.max(name, String(node.title ?? '').length * TITLE_CHAR);
  }
  return Math.ceil(Math.min(MAX_NODE_WIDTH, Math.max(MIN_NODE_WIDTH, PADDING + text)));
}

/** One width for every box, the widest any of them needs, so they line up. */
export function sharedWidth(nodes) {
  return Math.max(MIN_NODE_WIDTH, ...nodes.map(nodeWidth));
}

/**
 * The boxes from top to bottom for a phone, which stacks them: each one
 * followed by what it leads to, so a branch reads to its end before the next.
 *
 * @param {Array<object>} nodes
 * @param {Array<{from: object, to: object}>} edges
 * @returns {Array<object>} every node once
 */
export function stackOrder(nodes, edges) {
  const next = new Map(nodes.map((node) => [node, []]));
  const reached = new Set();
  for (const { from, to } of edges) {
    next.get(from).push(to);
    reached.add(to);
  }
  const ordered = new Set();
  const visit = (node) => {
    if (ordered.has(node)) return;
    ordered.add(node);
    next.get(node).forEach(visit);
  };
  nodes.filter((node) => !reached.has(node)).forEach(visit);
  nodes.forEach(visit); // what only a cycle reaches
  return [...ordered];
}

/**
 * The left edge of every column, each one as far right as the widest box in
 * the column before it needs.
 *
 * @param {Array<{column: number, width: number}>} nodes
 * @param {number} padding the canvas's left padding
 * @returns {number[]} indexed by column
 */
export function columnOffsets(nodes, padding) {
  const widest = [];
  for (const node of nodes) {
    widest[node.column] = Math.max(widest[node.column] ?? 0, node.width);
  }
  const offsets = [];
  let x = padding;
  for (let column = 0; column < widest.length; column++) {
    offsets[column] = x;
    // A column nothing landed in still keeps a slot, so the spacing reads the
    // same as it did with fixed-width columns.
    x += (widest[column] ?? MIN_NODE_WIDTH) + COLUMN_GAP;
  }
  return offsets;
}

/**
 * Pushes a node right until it clears the node its edge comes from by at least
 * COLUMN_GAP, when the two sit side by side. Positions saved while boxes were a
 * fixed 200px otherwise leave today's wider boxes nearly touching, with no room
 * for the arrow. A node dragged onto another row, or to the left of its source,
 * is left where it was put.
 *
 * @param {Array<{from: object, to: object}>} edges nodes carry x, y, width, height
 */
export function enforceEdgeGaps(edges) {
  // Every pass settles at least one more link of the longest chain.
  for (let pass = 0; pass <= edges.length; pass++) {
    let moved = false;
    for (const { from, to } of edges) {
      const sideBySide = to.y < from.y + from.height && from.y < to.y + to.height;
      const minX = from.x + from.width + COLUMN_GAP;
      if (sideBySide && to.x >= from.x && to.x < minX) {
        to.x = minX;
        moved = true;
      }
    }
    if (!moved) return;
  }
}

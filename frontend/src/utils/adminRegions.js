// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * What to do about a list that leaves out the server's own region, which the
 * server refuses; empty when there is nothing to. An empty list is fine: it
 * means there are no regions.
 */
export function missingOwnRegion(list, own) {
  if (!own || !list.length || list.some((r) => r.id === own)) return '';
  return `Add a region with the id ${own}: the list must include this server's own.`;
}

/** The message beside a form's buttons, on a line of its own on a phone. */
export const ACTIONS_MESSAGE = 'w-full sm:w-auto sm:flex-1 min-w-0 break-words';

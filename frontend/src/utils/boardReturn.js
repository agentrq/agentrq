// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { stripMode } from '../pageModes';

// Every workspace's board, or one workspace's Board tab, with or without a
// card's chat open beside it; under a page mode, such as a team's, only the
// board of all its workspaces, as a mode has no workspace's Board tab.
const BOARD = /^\/kanban(?=\/|$)|^\/workspaces\/[^/]+\/board(?=\/|$)/;
const MODE_BOARD = /^\/kanban(?=\/|$)/;

/**
 * The board a form was opened from, to go back to once it is done; '' when it
 * was opened from anywhere else.
 *
 * @param {unknown} back the router's `history.state.back`: the previous path
 */
export function boardReturnPath(back) {
  if (typeof back !== 'string') return '';
  const path = back.slice(0, back.search(/[?#]|$/));
  const own = stripMode(path);
  return (own === path ? BOARD : MODE_BOARD).test(own) ? back : '';
}

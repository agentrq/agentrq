// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A focusin listener that calls fn once another field than before has the
 * focus. Going to another window and back to the same field is no move.
 */
export function onNextField(fn) {
  let last = null
  return (e) => {
    if (e.target === last) return
    last = e.target
    fn()
  }
}

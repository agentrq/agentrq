// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A focusin listener that calls fn once another field than before has the
 * focus. Going to another window and back to the same field is no move, nor is
 * going on in the element that takes its place, under the same id.
 */
export function onNextField(fn) {
  let last = null
  return (e) => {
    const same = e.target === last || (e.target.id && e.target.id === last?.id)
    last = e.target
    if (same) return
    fn()
  }
}

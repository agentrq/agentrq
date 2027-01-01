// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * While a save is on its way, closing or reloading the tab asks first: it can
 * lose the save. The browser words the question, and iOS Safari asks nothing.
 */
let pending = 0

function ask(event) {
  event.preventDefault()
  event.returnValue = ''
}

export async function whileSaving(save) {
  if (pending++ === 0) window.addEventListener('beforeunload', ask)
  try {
    return await save
  } finally {
    if (--pending === 0) window.removeEventListener('beforeunload', ask)
  }
}

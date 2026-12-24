// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/** The dialog that asks why the config changes, which is drawn on the body. */

import { nextTick } from 'vue'

export const reasonPart = (name = '') => document.querySelector(`[data-test="config-reason${name && `-${name}`}"]`)

/** Answers the dialog a Save just opened, and lets the save finish. */
export async function giveReason(text = 'why') {
  await nextTick()
  const field = reasonPart()
  field.value = text
  field.dispatchEvent(new Event('input'))
  await nextTick()
  reasonPart('confirm').click()
  await new Promise((r) => setTimeout(r, 0))
  await nextTick()
}

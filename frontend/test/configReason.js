// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/** The dialog that confirms a rollback and takes a reason, drawn on the body. */

import { nextTick } from 'vue'

export const reasonPart = (name = '') => document.querySelector(`[data-test="config-reason${name && `-${name}`}"]`)

/** Answers the dialog a Roll back just opened, and lets the rollback finish. */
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

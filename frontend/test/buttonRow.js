// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A form's or a card's own buttons, as drawn: at the right, Cancel first and
 * the primary last, each from its token. Shared by the tests of the views
 * whose rows follow the rule.
 */

import { expect } from 'vitest'

const label = (b) => b.textContent.trim() || b.getAttribute('aria-label')

/**
 * Expects `row` to be right-aligned and to hold `labels`, in that order, with
 * the last one drawn as `primary` and, when given, the first as `cancel`.
 */
export function expectButtonRow(row, { labels, primary, cancel }) {
  expect(row, 'the button row').toBeTruthy()
  expect(row.className).toMatch(/(^|\s|:)justify-end(\s|$)/)
  const buttons = [...row.querySelectorAll('button, a')]
  expect(buttons.map(label)).toEqual(labels)
  expect(buttons.at(-1).className).toContain(primary)
  if (cancel) expect(buttons.find((b) => label(b) === labels.at(-2)).className).toContain(cancel)
}

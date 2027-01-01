// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { test, expect } from '../lib/fixtures.js'
import { createTask, replyToTask, unique, watchTraffic } from '../lib/app.js'

// A ```mermaid or ```math block is drawn by the web app itself, with no
// extension: in a sandboxed frame that loads its drawer from the app's own
// drawers/ and reports back a height once it has drawn.

const MESSAGE = [
  'The plan:',
  '```mermaid',
  'graph LR;',
  '  Brief-->Build;',
  '  Build-->Review;',
  '  Review-->Ship;',
  '```',
  'and the bound it has to meet:',
  '```math',
  '\\left( \\sum_{k=1}^n a_k b_k \\right)^2 \\leq \\left( \\sum_{k=1}^n a_k^2 \\right) \\left( \\sum_{k=1}^n b_k^2 \\right)',
  '```',
  'and one that will not parse:',
  '```math',
  '\\frac{1}{',
  '```',
].join('\n')

// The drawing itself: the frame's zoom buttons are drawn with svg too.
const DIAGRAM = 'svg[id^="agentrq-diagram"]'

test('mermaid and math blocks in a message are drawn, and a broken one says why', async ({ page, workspace }) => {
  const traffic = watchTraffic(page)
  const task = await createTask(page, workspace.id, unique('a task with diagrams'))
  await replyToTask(page, workspace.id, task.id, MESSAGE)
  await page.goto(`/workspaces/${workspace.id}/tasks/${task.id}`)

  const figures = page.locator('.md-body figure')
  await expect(figures, 'one block per fence').toHaveCount(3)

  // Drawn: a frame starts one pixel tall and grows to what its drawer measured.
  for (const [i, name] of [[0, 'the mermaid diagram'], [1, 'the equation']]) {
    const frame = figures.nth(i).locator('iframe')
    await expect(frame, name).toHaveAttribute('sandbox', 'allow-scripts')
    await expect.poll(async () => (await frame.boundingBox())?.height ?? 0, { message: `${name}, drawn`, timeout: 30000 }).toBeGreaterThan(20)
  }
  await expect(figures.nth(0).locator('iframe')).toHaveAttribute('src', '/drawers/mermaid.html')
  await expect(figures.nth(0).frameLocator('iframe').locator(DIAGRAM)).toBeVisible()
  await expect(figures.nth(1).frameLocator('iframe').locator('.katex-display')).toBeVisible()

  // KaTeX's own reason, with the TeX beneath it to fix.
  await expect(figures.nth(2).getByText(/KaTeX parse error/), 'the broken equation').toBeVisible({ timeout: 30000 })
  await expect(figures.nth(2).locator('pre code')).toHaveText('\\frac{1}{')

  await figures.nth(1).screenshot({ path: test.info().outputPath('math-light.png') })
  await figures.nth(0).locator('xpath=ancestor::*[contains(@class,"md-body")]').screenshot({ path: test.info().outputPath('message-light.png') })

  // Code shows the source; Preview brings the drawing back.
  await figures.nth(0).getByText('Code', { exact: true }).click()
  await expect(figures.nth(0).getByRole('radio', { name: 'Code' })).toBeChecked()
  await expect(figures.nth(0).locator('pre code')).toContainText('Brief-->Build;')
  await expect(figures.nth(0).getByRole('button', { name: 'Copy code' })).toHaveAttribute('data-copy-text', /Brief-->Build;/)
  await figures.nth(0).getByText('Preview', { exact: true }).click()
  await expect(figures.nth(0).locator('iframe')).toBeVisible()

  // Expand opens the drawing wide in a dialog, drawn again there; Escape closes it.
  await figures.nth(0).getByRole('button', { name: 'Expand' }).click()
  const dialog = page.getByRole('dialog')
  await expect(dialog.frameLocator('iframe').locator(DIAGRAM)).toBeVisible({ timeout: 30000 })
  await dialog.screenshot({ path: test.info().outputPath('mermaid-expanded.png') })
  await page.keyboard.press('Escape')
  await expect(dialog).toHaveCount(0)

  traffic.expectClean()
})

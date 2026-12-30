// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { readFileSync } from 'node:fs'
import { gzipSync } from 'node:zlib'

import { test, expect } from '@playwright/test'
import { unique } from '../lib/app.js'
import { canRestartBackend, restartBackend } from '../lib/mcp.js'
import { signInAs } from '../lib/users.js'

async function shots(page, name, of) {
  for (const [size, width, height] of [['', 1400, 900], ['-phone', 390, 844]]) {
    await page.setViewportSize({ width, height })
    await of.scrollIntoViewIfNeeded()
    for (const dark of [false, true]) {
      await page.evaluate((d) => document.documentElement.classList.toggle('dark', d), dark)
      await page.screenshot({ path: test.info().outputPath(`${name}-${dark ? 'dark' : 'light'}${size}.png`), animations: 'disabled' })
    }
  }
  await page.evaluate(() => document.documentElement.classList.remove('dark'))
  await page.setViewportSize({ width: 1400, height: 900 })
}

// An account that imported nothing yet, so a person of the test's own: only the
// QA build's stand-in sign-in lets in anyone but root.
test.beforeEach(async () => {
  test.skip(!canRestartBackend(), 'the backend is not this run\'s to restart')
  await restartBackend({ AGENTRQ_QA_SIGNIN: 'true' })
})
test.afterEach(async () => {
  if (canRestartBackend()) await restartBackend()
})

// Two files real servers wrote: v0.28.5's, and the same server's once it was
// updated. The first says to wait, and the second completes what it left short.
test('an older server\'s file is completed by the updated one\'s', async ({ browser }) => {
  const context = await browser.newContext()
  await signInAs(context, { email: `${unique('mover')}@example.com`, name: 'Mo Mover' })
  const page = await context.newPage()
  await page.setViewportSize({ width: 1400, height: 900 })
  // A task comes in once on a server: ids of this run's own.
  const ids = new Map()
  const digits = '0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz'
  const own = (id) => {
    if (!ids.has(id)) ids.set(id, id.slice(0, 6) + Array.from({ length: 5 }, () => digits[Math.floor(Math.random() * 62)]).join(''))
    return ids.get(id)
  }
  const file = (name) => ({
    name: 'agentrq-export.json.gz',
    mimeType: 'application/gzip',
    buffer: gzipSync(readFileSync(new URL(`../../backend/internal/controller/crud/testdata/account_import/${name}.json`, import.meta.url), 'utf8').replace(/(?<=": ")0oRE\w{7}(?=")/g, own)),
  })
  const bring = async () => {
    await page.getByTestId('import-confirm').click()
    await expect(page.getByTestId('import-status')).toContainText('is done', { timeout: 30_000 })
  }

  await page.goto('/settings?tab=profile')
  await page.getByTestId('import-file').setInputFiles(file('v0.28.5'))
  await expect(page.getByTestId('import-note').first()).toContainText('Better wait until the old server is updated')
  await shots(page, 'account-settings-import-older', page.getByTestId('import-note').first())
  await bring()

  await page.getByTestId('import-file').setInputFiles(file('updated'))
  const tasks = page.getByTestId('import-completed-tasks')
  await expect(tasks).toContainText('"Weekly release", in "Site", starts workflow "release" after each run (0 9 * * 1)')
  await expect(page.getByTestId('import-completed-workspaces')).toContainText('"Site": notifications (Task Created, Agent Needs You, by email)')
  await expect(page.getByTestId('import-skipped')).toContainText('what task "Finished there" starts when it is done is left out')
  await tasks.locator('summary').first().click()
  await expect(tasks.getByTestId('import-text')).toContainText('publishEvent')
  await shots(page, 'account-settings-import-completes', tasks)
  await bring()
  const { workspaces } = await (await page.request.get('/api/v1/workspaces')).json()
  const site = workspaces.find((w) => w.name === 'Site')
  expect([site.inputSendDelaySeconds, site.clearContextDefault]).toEqual([30, false])
  const got = await (await page.request.get(`/api/v1/workspaces/${site.id}/tasks/${ids.get('0oREilPxGZB')}`)).json()
  expect(got.task.workflowId, 'the schedule starts its workflow').toBeTruthy()
})

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { test, expect } from '../lib/fixtures.js'
import { agentSession, createTask, unique, watchTraffic } from '../lib/app.js'

// An HTML file is shown in a sandbox: it draws and its script runs, but it
// reaches neither the app, nor the session, nor the network.

const base64 = (text) => Buffer.from(text).toString('base64')

const report = (leak) => `<!doctype html>
<html><head><style>
  body { font: 15px/1.6 system-ui; margin: 0; padding: 32px; color: #18181b }
  h1 { color: #1d4ed8 } td, th { padding: 6px 16px 6px 0; text-align: left }
</style></head><body>
<h1>Weekly report</h1>
<p><a id="toc" href="#end">To the end</a> · <a id="out" href="${leak}/link">Elsewhere</a></p>
<table><tr><th>Area</th><th>Done</th></tr><tr><td>Backend</td><td>12</td></tr><tr><td>Frontend</td><td>9</td></tr></table>
<p id="ran">The script did not run</p>
<img alt="" src="${leak}/image">
<div style="height: 2000px"></div><h2 id="end">The end</h2>
<script>
  const seen = []
  const tryTo = (name, read) => { try { seen.push(name + ': ' + (read() || 'nothing')) } catch { seen.push(name + ': refused') } }
  tryTo('app', () => top.document.title)
  tryTo('storage', () => localStorage.length + ' keys')
  tryTo('cookie', () => document.cookie)
  fetch('${leak}/fetch').catch(() => {})
  document.getElementById('ran').textContent = seen.join(', ')
  addEventListener('dblclick', () => { location.href = '${leak}/navigate' })
</script></body></html>`

// Everything a page asks of the address the report tries to reach.
function watchLeaks(page, leak) {
  const asked = []
  page.on('request', (req) => { if (req.url().startsWith(leak) && !req.failure()) asked.push(req) })
  return async () => (await Promise.all(asked.map(async (req) => ((await req.response().catch(() => null)) ? req.url() : '')))).filter(Boolean)
}

async function expectSandboxed(page) {
  const outer = page.locator('iframe[title="HTML preview"]')
  await expect(outer).toHaveAttribute('sandbox', 'allow-scripts')
  const file = outer.contentFrame().locator('iframe').contentFrame()
  await expect(file.getByRole('heading', { name: 'Weekly report' })).toBeVisible()
  await expect(file.locator('#ran')).toHaveText(/^app: refused, storage: refused, cookie: (refused|nothing)$/)
  return file
}

test('an HTML attachment of a task is shown in a sandbox it cannot reach out of', async ({ page, workspace, baseURL }) => {
  const leak = `${baseURL}/leak`
  const leaks = watchLeaks(page, leak)
  const task = await createTask(page, workspace.id, unique('a task with a report'), 'notstarted', {
    attachments: [{ id: 'qa-report', filename: 'report.html', mimeType: 'text/html', data: base64(report(leak)) }],
  })
  await page.goto(`/workspaces/${workspace.id}/tasks/${task.id}`)
  await page.getByText('report.html', { exact: true }).first().click()
  const file = await expectSandboxed(page)
  await page.screenshot({ path: test.info().outputPath('task-preview.png') })

  await file.locator('#out').click()
  await expect(file.getByRole('heading', { name: 'Weekly report' }), 'the file, after a link out of it').toBeVisible()
  await file.locator('#toc').click()
  await expect(file.getByRole('heading', { name: 'The end' })).toBeInViewport()
  // Full screen fills the window without loading the file again, so it stays
  // scrolled where it was; Escape goes back to the preview, then closes it.
  const frame = page.locator('iframe[title="HTML preview"]')
  await page.getByRole('button', { name: 'Full screen' }).click()
  const { width, height } = page.viewportSize()
  await expect.poll(async () => (await frame.boundingBox()).width, { message: 'the file, as wide as the window' }).toBe(width)
  expect((await frame.boundingBox()).height).toBeGreaterThan(height * 0.85)
  await expect(file.getByRole('heading', { name: 'The end' })).toBeInViewport()
  await page.screenshot({ path: test.info().outputPath('full-screen-scrolled.png') })
  await page.keyboard.press('Escape')
  await expect.poll(async () => (await frame.boundingBox()).width, { message: 'the file, back in the preview' }).toBeLessThan(width)

  // Last, since a browser may leave its own "blocked" page in the file's place.
  await file.getByRole('heading', { name: 'The end' }).dblclick()
  await page.waitForTimeout(500)
  expect(await leaks(), 'requests the file got out').toEqual([])
  expect(new URL(page.url()).pathname, 'the app, still on the task').toBe(`/workspaces/${workspace.id}/tasks/${task.id}`)

  await page.getByRole('link', { name: 'Download' }).focus()
  await page.keyboard.press('Escape')
  await expect(page.locator('iframe[title="HTML preview"]')).toHaveCount(0)
})

test('an HTML file linked from a Pano doc opens in the same sandbox', async ({ page, workspace, baseURL }) => {
  const traffic = watchTraffic(page)
  const call = await agentSession(page, workspace.id)
  const answer = await call('pano', {
    action: 'save', title: unique('Report'), markdown: 'This week: [the report](report.html).',
    files: [{ filename: 'report.html', mimeType: 'text/html', data: base64(report(`${baseURL}/leak`)) }],
  })
  const line = answer.split('\n').find((l) => l.startsWith('data: '))
  const doc = JSON.parse(JSON.parse(line.slice('data: '.length)).result.content[0].text)
  await page.goto(`/pano/${doc.id}`)
  await page.locator('[data-test=pano-body]').getByRole('link', { name: 'the report' }).click()
  await expectSandboxed(page)
  await page.screenshot({ path: test.info().outputPath('pano-preview.png') })
  expect(traffic.failures, 'API calls the page made that failed').toEqual([])
})

test('on a phone the preview opens in full screen, and one tap closes it', async ({ page, workspace, baseURL }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  const task = await createTask(page, workspace.id, unique('a report on a phone'), 'notstarted', {
    attachments: [{ id: 'qa-report', filename: 'report.html', mimeType: 'text/html', data: base64(report(`${baseURL}/leak`)) }],
  })
  await page.goto(`/workspaces/${workspace.id}/tasks/${task.id}`)
  await page.getByText('report.html', { exact: true }).first().click()
  await expectSandboxed(page)
  const frame = page.locator('iframe[title="HTML preview"]')
  expect((await frame.boundingBox()).width, 'the file, as wide as the phone').toBe(390)
  await page.screenshot({ path: test.info().outputPath('phone.png') })
  await page.getByRole('button', { name: 'Close', exact: true }).click()
  await expect(frame).toHaveCount(0)
})

test('a very long file name leaves every button of the preview on screen, and some of itself', async ({ page, workspace }) => {
  const filename = `${'quarterly-engineering-and-infrastructure-report-'.repeat(4)}final.html`
  const task = await createTask(page, workspace.id, unique('a long file name'), 'notstarted', {
    attachments: [{ id: 'qa-long', filename, mimeType: 'text/html', data: base64('<h1>Report</h1>') }],
  })
  for (const width of [390, 800, 1400]) {
    await page.setViewportSize({ width, height: 844 })
    await page.goto(`/workspaces/${workspace.id}/tasks/${task.id}`)
    await page.getByText(filename, { exact: true }).first().click()
    const panel = page.getByTestId('preview-panel')
    await expect(panel.getByRole('link', { name: 'Download' })).toBeInViewport({ ratio: 1 })
    await expect(panel.getByRole('button').last()).toBeInViewport({ ratio: 1 })
    expect((await panel.getByText(filename, { exact: true }).boundingBox()).width, `the name at ${width}px`).toBeGreaterThan(100)
  }
})

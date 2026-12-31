// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { test, expect } from '../lib/fixtures.js'
import { createTask, unique } from '../lib/app.js'

const base64 = (text) => Buffer.from(text).toString('base64')

const report = `# Weekly report

The backend moved to the new queue this week, and every
task that was waiting has been delivered since.

## Done

| Area | Done | Owner |
|---|---|---|
| Backend | 12 | api |
| Frontend | 9 | web |

- [x] Move the queue
- [ ] Remove the **old** one, see \`queue.go\`

> Nothing was lost on the way.

\`\`\`go
func main() {
	run()
}
\`\`\`

\`\`\`mermaid
graph LR
  A[Task] --> B[Queue] --> C[Agent]
\`\`\`

<script>window.leaked = true</script>

${'Another paragraph of the report.\n\n'.repeat(40)}
## The end
`

test('a markdown attachment opens as a page to read, at every size and in both themes', async ({ page, workspace }) => {
  const task = await createTask(page, workspace.id, unique('a task with notes'), 'notstarted', {
    attachments: [{ id: 'qa-notes', filename: 'report.md', mimeType: 'text/markdown', data: base64(report) }],
  })
  for (const [name, width, height, theme] of [['phone', 390, 844, 'light'], ['desktop', 1400, 900, 'light'], ['dark', 1400, 900, 'dark']]) {
    await page.setViewportSize({ width, height })
    await page.goto(`/workspaces/${workspace.id}/tasks/${task.id}`)
    await page.evaluate((dark) => document.documentElement.classList.toggle('dark', dark), theme === 'dark')
    await page.getByText('report.md', { exact: true }).first().click()

    const file = page.getByTestId('text-file')
    await expect(file.getByRole('heading', { name: 'Weekly report' })).toBeVisible()
    await expect(file.getByRole('cell', { name: 'Backend' })).toBeVisible()
    await expect(file.locator('iframe').contentFrame().locator('svg').first()).toBeVisible()
    expect(await page.evaluate(() => window.leaked), 'a script in the file').toBeUndefined()
    expect(await file.evaluate((el) => el.scrollWidth - el.clientWidth), `sideways scroll on a ${name}`).toBe(0)
    await page.waitForTimeout(400)
    await page.screenshot({ path: test.info().outputPath(`${name}.png`) })

    await page.getByTestId('text-view-source').click()
    await expect(page.getByTestId('text-source')).toHaveText(report, { useInnerText: false })
    await expect(file.getByRole('heading')).toHaveCount(0)
    expect(await file.evaluate((el) => el.scrollWidth - el.clientWidth), `sideways scroll of the source on a ${name}`).toBe(0)
    await page.waitForTimeout(400)
    await page.screenshot({ path: test.info().outputPath(`${name}-markdown.png`) })
    await page.getByTestId('text-view-preview').click()
    await expect(file.getByRole('heading', { name: 'Weekly report' })).toBeVisible()

    await file.focus()
    await page.keyboard.press('End')
    await expect(file.getByRole('heading', { name: 'The end' })).toBeInViewport()
    await page.keyboard.press('Escape')
    await expect(file).toHaveCount(0)
  }
})

const owners = `Name,Team,Note
${Array.from({ length: 40 }, (_, i) => `Owner ${i + 1},Platform,"On call, week ${i + 1}"`).join('\n')}
Ada,Web,"<img src=x onerror=""window.leaked = true"">"
`
const notes = `Release notes

  1. Indented, and kept so
  <b>not bold</b>
${'A line of the notes that is long enough to wrap on a phone, and must not push the page sideways.\n'.repeat(60)}`

test('a CSV attachment opens as a table and a text one as written, unless it is large', async ({ page, workspace }) => {
  const task = await createTask(page, workspace.id, unique('a task with text files'), 'notstarted', {
    attachments: [
      { id: 'qa-csv', filename: 'owners.csv', mimeType: 'text/csv', data: base64(owners) },
      { id: 'qa-txt', filename: 'notes.txt', mimeType: 'text/plain', data: base64(notes) },
      { id: 'qa-long', filename: 'long.txt', mimeType: 'text/plain', data: base64('x'.repeat(64 * 1024)) },
    ],
  })
  const file = page.getByTestId('text-file')
  const open = (name) => page.getByText(name, { exact: true }).first().click()
  const sideways = () => file.evaluate((el) => el.scrollWidth - el.clientWidth)
  const shoot = async (name) => {
    await page.waitForTimeout(400)
    await page.screenshot({ path: test.info().outputPath(`${name}.png`) })
  }
  for (const [name, width, height, theme] of [['phone', 390, 844, 'light'], ['desktop', 1400, 900, 'light'], ['dark', 1400, 900, 'dark']]) {
    await page.setViewportSize({ width, height })
    await page.goto(`/workspaces/${workspace.id}/tasks/${task.id}`)
    await page.evaluate((dark) => document.documentElement.classList.toggle('dark', dark), theme === 'dark')

    await open('owners.csv')
    await expect(file.getByRole('columnheader')).toHaveText(['Name', 'Team', 'Note'])
    await expect(file.getByRole('cell', { name: 'On call, week 40', exact: true })).toBeAttached()
    await expect(file.locator('img')).toHaveCount(0)
    expect(await file.getByRole('cell', { name: 'Platform', exact: true }).first().evaluate((cell) => {
      const word = document.createRange()
      word.selectNodeContents(cell)
      return word.getClientRects().length
    }), `lines a word takes on a ${name}`).toBe(1)
    expect(await page.evaluate(() => window.leaked), 'markup in a cell').toBeUndefined()
    expect(await sideways(), `sideways scroll of the table on a ${name}`).toBe(0)
    await shoot(`${name}-csv`)
    await page.getByTestId('text-view-source').click()
    await expect(page.getByTestId('text-source')).toHaveText(owners, { useInnerText: false })
    await shoot(`${name}-csv-source`)
    await page.keyboard.press('Escape')
    await expect(file).toHaveCount(0)

    await open('notes.txt')
    await expect(page.getByTestId('text-source')).toHaveText(notes, { useInnerText: false })
    await expect(page.getByTestId('text-view-source')).toHaveCount(0)
    expect(await sideways(), `sideways scroll of the text on a ${name}`).toBe(0)
    await shoot(`${name}-txt`)
    await page.keyboard.press('Escape')

    await open('long.txt')
    const panel = page.getByTestId('preview-panel')
    await expect(panel.getByText('long.txt', { exact: true })).toHaveCount(2)
    await expect(file).toHaveCount(0)
    await expect(panel.getByRole('link', { name: 'Download' })).toBeVisible()
    await page.keyboard.press('Escape')
    await expect(panel).toHaveCount(0)
  }
})

const workflow = `name: test
on: [push]
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: go test ./... ${'-tags one,two,three '.repeat(12)}
${Array.from({ length: 60 }, (_, i) => `      - run: echo "<b>step ${i + 1}</b>"`).join('\n')}
`
const main = 'package main\n\nfunc main() {\n\tif ready() {\n\t\trun()\n\t}\n}\n'
const settings = '{"name":"agentrq","ports":[3911,5912],"id":12345678901234567890}'

test('code opens with its lines numbered and JSON indented, each with a switch to the raw file', async ({ page, workspace }) => {
  const task = await createTask(page, workspace.id, unique('a task with code'), 'notstarted', {
    attachments: [
      { id: 'qa-yaml', filename: 'test.yaml', mimeType: 'application/octet-stream', data: base64(workflow) },
      { id: 'qa-go', filename: 'main.go', mimeType: 'text/x-go', data: base64(main) },
      { id: 'qa-json', filename: 'settings.json', mimeType: 'application/json', data: base64(settings) },
    ],
  })
  const file = page.getByTestId('text-file')
  const code = page.getByTestId('text-code').locator('code')
  for (const [name, width, height, theme] of [['phone', 390, 844, 'light'], ['desktop', 1400, 900, 'light'], ['dark', 1400, 900, 'dark']]) {
    await page.setViewportSize({ width, height })
    await page.goto(`/workspaces/${workspace.id}/tasks/${task.id}`)
    await page.evaluate((dark) => document.documentElement.classList.toggle('dark', dark), theme === 'dark')
    for (const [filename, shown, written] of [
      ['test.yaml', workflow.trimEnd(), workflow],
      ['main.go', main.trimEnd(), main],
      ['settings.json', '{\n  "name": "agentrq",\n  "ports": [\n    3911,\n    5912\n  ],\n  "id": 12345678901234567890\n}', settings],
    ]) {
      await page.getByText(filename, { exact: true }).first().click()
      await expect(code).toBeVisible()
      expect(await code.textContent()).toBe(shown)
      const lines = shown.split('\n').length
      const [codeHeight, lineHeight] = await code.evaluate((el) => [el.getBoundingClientRect().height, parseFloat(getComputedStyle(el).lineHeight)])
      expect(Math.round(codeHeight / lineHeight), `a line of ${filename} wraps on a ${name}`).toBe(lines)
      await page.waitForTimeout(400)
      await page.screenshot({ path: test.info().outputPath(`${name}-${filename}.png`) })

      await page.getByTestId('text-view-source').click()
      expect(await page.getByTestId('text-source').textContent()).toBe(written)
      expect(await file.evaluate((el) => el.scrollWidth - el.clientWidth), `sideways scroll of raw ${filename} on a ${name}`).toBe(0)
      await page.waitForTimeout(400)
      await page.screenshot({ path: test.info().outputPath(`${name}-${filename}-raw.png`) })
      await page.keyboard.press('Escape')
      await expect(file).toHaveCount(0)
    }
  }
})

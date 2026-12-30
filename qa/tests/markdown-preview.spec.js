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

    const file = page.getByTestId('markdown-file')
    await expect(file.getByRole('heading', { name: 'Weekly report' })).toBeVisible()
    await expect(file.getByRole('cell', { name: 'Backend' })).toBeVisible()
    await expect(file.locator('iframe').contentFrame().locator('svg').first()).toBeVisible()
    expect(await page.evaluate(() => window.leaked), 'a script in the file').toBeUndefined()
    expect(await file.evaluate((el) => el.scrollWidth - el.clientWidth), `sideways scroll on a ${name}`).toBe(0)
    await page.waitForTimeout(400)
    await page.screenshot({ path: test.info().outputPath(`${name}.png`) })

    await page.getByTestId('markdown-view-markdown').click()
    await expect(page.getByTestId('markdown-source')).toHaveText(report, { useInnerText: false })
    await expect(file.getByRole('heading')).toHaveCount(0)
    expect(await file.evaluate((el) => el.scrollWidth - el.clientWidth), `sideways scroll of the source on a ${name}`).toBe(0)
    await page.waitForTimeout(400)
    await page.screenshot({ path: test.info().outputPath(`${name}-markdown.png`) })
    await page.getByTestId('markdown-view-preview').click()
    await expect(file.getByRole('heading', { name: 'Weekly report' })).toBeVisible()

    await file.focus()
    await page.keyboard.press('End')
    await expect(file.getByRole('heading', { name: 'The end' })).toBeInViewport()
    await page.keyboard.press('Escape')
    await expect(file).toHaveCount(0)
  }
})

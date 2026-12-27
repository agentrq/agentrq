// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { test, expect } from '../lib/fixtures.js'
import { createTask, finishOngoingTasks, unique, watchTraffic } from '../lib/app.js'
import { mcpPost, openSession, openStream, workspaceToken } from '../lib/mcp.js'
import { apiPort } from '../lib/settings.js'

// An agent's requests to run something, as each place with an Allow shows them.
test('every Allow stands beside what will run, and one too long has a way to the task', async ({ page, workspace }) => {
  const origin = `http://localhost:${apiPort}`
  await finishOngoingTasks(page, workspace.id)
  const task = await createTask(page, workspace.id, unique('an approval'), 'ongoing')
  const token = await workspaceToken(page, workspace.id)
  const session = await openSession(origin, token)
  const stream = await openStream(origin, token, session)
  expect(await stream.next(5_000), 'the agent, connected').toBe(': ok')
  const asks = (request_id, tool_name, description, input) => mcpPost(origin, token, {
    jsonrpc: '2.0', method: 'notifications/claude/channel/permission_request',
    params: { request_id, task_id: task.id, tool_name, description, input_preview: JSON.stringify(input) },
  }, { session })
  const answered = async () => {
    for (;;) {
      const line = await stream.next(10_000)
      if (line === null || line.includes('"notifications/claude/channel/permission"')) return line
    }
  }

  const places = {
    card: ['/kanban', 'the board'],
    feed: [`/workspaces/${workspace.id}?filter=pending`, 'the workspace\'s list'],
    list: ['/tasks/pending', 'the list of every workspace'],
  }
  const traffic = watchTraffic(page)
  for (const [name, [path, where]] of Object.entries(places)) {
    const command = `npm test -- ${name} \u202e`
    await asks(`short-${name}`, 'Bash', 'Runs the *tests*', { command, timeout: 5000 })
    await page.goto(path)
    await expect(page.getByTestId(`${name}-input`), where).toHaveText(`npm test -- ${name} ⟨U+202E⟩`)
    await expect(page.getByTestId(`${name}-args`), where).toHaveText('timeout: 5000')
    await expect(page.getByText("The agent's own words: Runs the *tests*").first(), where).toBeVisible()
    await page.screenshot({ path: test.info().outputPath(`${name}-short.png`) })
    await page.getByTestId(`${name}-allow`).click()
    const told = await answered()
    expect(told, `what the agent hears from ${where}`).toContain(`"request_id":"short-${name}"`)
    expect(told).toContain('"behavior":"allow"')

    await asks(`long-${name}`, 'Bash', 'Prints a line', { command: `echo start; ${'x'.repeat(1500)}; echo end` })
    await page.goto(path)
    await expect(page.getByTestId(`${name}-input`), where).toContainText('… 1,202 more characters …')
    await expect(page.getByTestId(`${name}-allow`), where).toHaveCount(0)
    await expect(page.getByTestId(`${name}-open`), where).toBeVisible()
    await page.screenshot({ path: test.info().outputPath(`${name}-long.png`) })
    await page.getByTestId(`${name}-deny`).click()
    expect(await answered(), `what the agent hears from ${where}`).toContain('"behavior":"deny"')
  }

  await asks('page', 'Edit', 'Fixes the **typo**', { file_path: '/src/a.go', old_string: 'one', new_string: 'two' })
  await page.goto(`/workspaces/${workspace.id}/tasks/${task.id}`)
  await expect(page.getByTestId('agent-words').last()).toHaveText("The agent's own words: Fixes the **typo**")
  await page.screenshot({ path: test.info().outputPath('page.png') })
  await page.getByRole('button', { name: 'Allow Once' }).click()
  expect(await answered(), 'what the agent hears from the task page').toContain('"behavior":"allow"')
  // A command of several lines keeps them, folded when it is long.
  const script = [
    '# remove the build, then test',
    'rm -rf build',
    '',
    '\tnpm test',
    ...Array.from({ length: 40 }, (_, i) => `echo ${i}`),
    'echo "done" \'now\' `here`',
  ].join('\n')
  await asks('lines', 'Bash', 'Builds again', { command: script })
  await page.goto(`/workspaces/${workspace.id}/tasks/${task.id}`)
  const shown = page.getByTestId('approval-main').last()
  await expect(shown).toContainText('… 31 more lines …')
  const allow = page.getByRole('button', { name: 'Allow Once' }).last()
  await expect(allow, 'no Allow for what has not been shown').toBeDisabled()
  await page.getByTestId('approval-fold').last().click()
  await expect.poll(() => shown.evaluate((el) => el.textContent)).toBe(script)
  await expect(allow).toBeEnabled()
  await page.screenshot({ path: test.info().outputPath('lines.png') })
  await page.getByRole('button', { name: 'Deny' }).last().click()
  expect(await answered(), 'what the agent hears of the command of several lines').toContain('"behavior":"deny"')
  stream.close()
  traffic.expectClean()
})

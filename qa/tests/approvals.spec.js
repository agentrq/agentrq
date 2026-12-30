// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { test, expect } from '../lib/fixtures.js'
import { agentSession, answerCard, createTask, finishOngoingTasks, getTask, replyToTask, unique, watchTraffic } from '../lib/app.js'
import { mcpPost, openSession, openStream, workspaceToken } from '../lib/mcp.js'
import { apiPort } from '../lib/settings.js'

// An agent's requests to run something, as each place with an Allow shows them.
test('every Allow stands beside what will run, and one too long has a way to the task', async ({ page, workspace }) => {
  const origin = `http://localhost:${apiPort}`
  await finishOngoingTasks(page, workspace.id)
  const task = await createTask(page, workspace.id, unique('an approval'), 'ongoing')
  const token = await workspaceToken(page, workspace.id)
  const session = await openSession(origin, token)
  const stream = await openStream(origin, token, session, { live: true })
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
    await answerCard(page.getByTestId(`${name}-allow`))
    const told = await answered()
    expect(told, `what the agent hears from ${where}`).toContain(`"request_id":"short-${name}"`)
    expect(told).toContain('"behavior":"allow"')

    await asks(`long-${name}`, 'Bash', 'Prints a line', { command: `echo start; ${'x'.repeat(1500)}; echo end` })
    await page.goto(path)
    await expect(page.getByTestId(`${name}-input`), where).toContainText('… 1,202 more characters …')
    await expect(page.getByTestId(`${name}-allow`), where).toHaveCount(0)
    await expect(page.getByTestId(`${name}-open`), where).toBeVisible()
    await page.screenshot({ path: test.info().outputPath(`${name}-long.png`) })
    await answerCard(page.getByTestId(`${name}-deny`))
    expect(await answered(), `what the agent hears from ${where}`).toContain('"behavior":"deny"')
  }

  await asks('page', 'Edit', 'Fixes the **typo**', { file_path: '/src/a.go', old_string: 'one', new_string: 'two' })
  await page.goto(`/workspaces/${workspace.id}/tasks/${task.id}`)
  await expect(page.getByTestId('agent-words').last()).toHaveText("The agent's own words: Fixes the **typo**")
  await page.screenshot({ path: test.info().outputPath('page.png') })
  await answerCard(page.getByRole('button', { name: 'Allow Once' }))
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
  await expect(allow, 'Allow Once does not wait until all of it is shown').toBeEnabled()
  const always = page.getByRole('button', { name: 'Always Allow' }).last()
  await expect(always, 'no Always Allow for what has not been shown').toBeDisabled()
  await page.getByTestId('approval-fold').last().click()
  await expect.poll(() => shown.evaluate((el) => el.textContent)).toBe(script)
  await expect(always).toBeEnabled()
  await page.screenshot({ path: test.info().outputPath('lines.png') })
  await answerCard(page.getByRole('button', { name: 'Deny' }).last())
  expect(await answered(), 'what the agent hears of the command of several lines').toContain('"behavior":"deny"')
  stream.close()
  traffic.expectClean()
})

// The agent goes on waiting whatever is written after its approval or its
// question, so both stay on Pending on Me and in the menu's count.
test('a message written after an approval or a question leaves it waiting', async ({ page, workspace }) => {
  const origin = `http://localhost:${apiPort}`
  await finishOngoingTasks(page, workspace.id)
  const approval = await createTask(page, workspace.id, unique('an approval, then a word'), 'ongoing')
  const question = await createTask(page, workspace.id, unique('a question, then a word'), 'ongoing')
  const token = await workspaceToken(page, workspace.id)
  const session = await openSession(origin, token)
  const stream = await openStream(origin, token, session, { live: true })
  expect(await stream.next(5_000), 'the agent, connected').toBe(': ok')
  await mcpPost(origin, token, {
    jsonrpc: '2.0', method: 'notifications/claude/channel/permission_request',
    params: { request_id: 'waits', task_id: approval.id, tool_name: 'Bash', description: 'Runs the tests', input_preview: '{"command":"npm test"}' },
  }, { session })
  const call = await agentSession(page, workspace.id)
  const asked = call('elicit', { taskId: question.id, message: 'Open the link, then say when you are done.', mode: 'url', url: 'https://example.com/' })
  const thread = async (task) => (await (await getTask(page, workspace.id, task.id)).json()).task.messages?.length ?? 0
  for (const task of [approval, question]) {
    await expect.poll(() => thread(task), 'the card, posted').toBeGreaterThan(0)
    await replyToTask(page, workspace.id, task.id, 'By the way: thank you.')
  }

  const traffic = watchTraffic(page)
  await page.goto('/tasks/pending')
  for (const task of [approval, question]) {
    await expect(page.getByRole('heading', { name: task.title }), 'on Pending on Me').toBeVisible()
  }
  await page.screenshot({ path: test.info().outputPath('pending-after-a-word.png') })
  const counts = async () => (await (await page.request.get('/api/v1/tasks/overview')).json()).workspaces.find((w) => w.workspaceId === workspace.id).counts
  expect((await counts()).pending, 'the number in the menu').toBe(2)

  await answerCard(page.getByTestId('list-allow'))
  await expect(page.getByRole('heading', { name: approval.title }), 'allowed, and gone').toHaveCount(0)
  await page.goto(`/workspaces/${workspace.id}/tasks/${question.id}`)
  await answerCard(page.getByRole('button', { name: "I'm Done" }))
  expect(await asked, 'what the agent was told').toContain('accept')
  await expect.poll(async () => (await counts()).pending, 'nothing waits').toBe(0)
  stream.close()
  traffic.expectClean()
})

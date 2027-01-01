// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { test, expect } from '../lib/fixtures.js'
import { signIn, unique, watchTraffic } from '../lib/app.js'

// Two browsers on one trigger, workflow step, workflow text or scheduled task.
// What one saves, the other's Save puts nothing back.
const ok = async (res) => {
  expect(res.ok(), `${res.url()} answered ${res.status()}`).toBe(true)
  return res.json()
}

async function seed(page, workspace) {
  const name = unique('forms').replace(/[^a-z0-9]+/gi, '_').toLowerCase()
  const event = async (suffix) => (await ok(await page.request.post('/api/v1/events', { data: { name: `${name}_${suffix}`, payloadGuidelines: '' } }))).event
  const [built, reviewed] = [await event('built'), await event('reviewed')]
  const trigger = (await ok(await page.request.post(`/api/v1/events/${built.id}/triggers`, {
    data: { workspaceId: workspace.id, title: 'Triage it', body: 'Look', assignee: 'agent' },
  }))).eventTrigger
  const workflow = (await ok(await page.request.post('/api/v1/workflows', { data: { name: name.slice(0, 40), startEventId: built.id } }))).workflow
  const step = (await ok(await page.request.post(`/api/v1/workflows/${workflow.id}/steps`, {
    data: { eventId: built.id, workspaceId: workspace.id, title: 'Write the guide', body: 'do it', assignee: 'agent', emitEventId: reviewed.id },
  }))).workflowStep
  return { built, reviewed, trigger, workflow, step }
}

async function second(browser) {
  const context = await browser.newContext()
  const other = await context.newPage()
  await signIn(other)
  return { context, other }
}

test('a trigger left open does not put back what was changed elsewhere', async ({ browser, page, workspace }) => {
  const { built } = await seed(page, workspace)
  const { context, other } = await second(browser)
  const read = async () => (await ok(await page.request.get(`/api/v1/events/${built.id}/triggers`))).eventTriggers[0]
  const open = async (p) => {
    await p.goto(`/events/${built.id}`)
    await p.getByTestId('event-tab-triggers').click()
    await p.getByTestId('trigger-row').click()
    await expect(p.getByTestId('trigger-form')).toBeVisible()
  }
  const title = (p) => p.getByTestId('trigger-form').getByTestId('trigger-title')
  const body = (p) => p.getByTestId('trigger-body')
  const save = (p) => p.getByTestId('trigger-submit').click()
  await open(page)
  await open(other)
  const traffic = watchTraffic(page)

  await body(other).fill('written on the second page')
  await save(other)
  await expect(other.getByTestId('trigger-form')).toHaveCount(0)
  await title(page).fill('renamed on the first page')
  await save(page)
  await expect(page.getByTestId('trigger-form')).toHaveCount(0)
  expect(await read()).toMatchObject({ title: 'renamed on the first page', body: 'written on the second page' })

  // The same field in both: nothing is written until one is chosen.
  await open(page)
  await open(other)
  await title(other).fill('second page’s title')
  await save(other)
  await expect(other.getByTestId('trigger-form')).toHaveCount(0)
  await title(page).fill('first page’s title')
  await save(page)
  const clash = page.getByTestId('conflict-title')
  await expect(clash).toContainText('second page’s title')
  await expect(clash).toContainText('first page’s title')
  expect((await read()).title).toBe('second page’s title')
  await clash.getByRole('button', { name: 'Keep mine' }).click()
  await save(page)
  await expect.poll(async () => (await read()).title).toBe('first page’s title')

  // Closing the tab while the save is unanswered asks first.
  await open(page)
  await title(page).fill('saved as the tab closes')
  let release
  const held = new Promise((resolve) => { release = resolve })
  await page.route(`**/triggers/*`, async (route) => { await held; await route.continue() })
  await save(page)
  await expect(page.getByTestId('trigger-submit')).toHaveText(/Saving/)
  const asked = page.waitForEvent('dialog')
  void page.close({ runBeforeUnload: true })
  const dialog = await asked
  expect(dialog.type()).toBe('beforeunload')
  await dialog.dismiss()
  release()
  await expect.poll(async () => (await read()).title).toBe('saved as the tab closes')
  await context.close()
  traffic.expectClean()
})

test('a workflow step and a workflow text left open do not either', async ({ browser, page, workspace }) => {
  const { workflow } = await seed(page, workspace)
  const { context, other } = await second(browser)
  const steps = async () => (await ok(await page.request.get(`/api/v1/workflows/${workflow.id}/steps`))).workflowSteps
  const url = `/workflows/${workflow.id}`
  await page.goto(url)
  await other.goto(url)
  const traffic = watchTraffic(page)
  const edit = (p) => p.getByTestId('step-edit').click()
  const title = (p) => p.getByTestId('step-form').getByPlaceholder('Update the changelog')
  const body = (p) => p.getByTestId('step-form').locator('textarea')
  const save = (p) => p.getByTestId('step-save').click()
  const [{ id }] = await steps()

  await edit(page)
  await edit(other)
  await body(other).fill('written on the second page')
  await save(other)
  await expect(other.getByTestId('step-form')).toHaveCount(0)
  await title(page).fill('renamed on the first page')
  await save(page)
  await expect(page.getByTestId('step-form')).toHaveCount(0)
  expect(await steps()).toMatchObject([{ id, title: 'renamed on the first page', body: 'written on the second page' }])

  // The text: the second page renames the step's workspace line by writing the
  // text again, so the first page's save is refused and shows both.
  await page.getByTestId('workflow-mode-text').click()
  await other.getByTestId('workflow-mode-text').click()
  const text = (p) => p.getByTestId('workflow-text')
  await expect(text(page)).toHaveValue(/workflow:/)
  const opened = await text(page).inputValue()
  await expect(text(other)).toHaveValue(opened)
  const theirs = opened.replace(/\n\s+- event:.*$/m, '')
  await text(other).fill(theirs)
  await other.getByTestId('workflow-text-save').click()
  await expect.poll(async () => (await ok(await page.request.get(`/api/v1/workflows/${workflow.id}/text`))).text).not.toBe(opened)
  const saved = (await ok(await page.request.get(`/api/v1/workflows/${workflow.id}/text`))).text

  await text(page).fill(`${opened}\n`)
  await page.getByTestId('workflow-text-save').click()
  const clash = page.getByTestId('conflict-text')
  await expect(clash).toContainText('Also changed somewhere else')
  expect((await ok(await page.request.get(`/api/v1/workflows/${workflow.id}/text`))).text).toBe(saved)
  await clash.getByRole('button', { name: 'Keep mine' }).click()
  await page.getByTestId('workflow-text-save').click()
  await expect(clash).toHaveCount(0)
  await expect.poll(async () => (await ok(await page.request.get(`/api/v1/workflows/${workflow.id}/text`))).text).toBe(opened)
  await context.close()
  // The refused save answers 409.
  traffic.expectClean({ allow: ['409 /text'] })
})

test('a scheduled task left open does not put back what was changed elsewhere', async ({ browser, page, workspace }) => {
  const tasks = `/api/v1/workspaces/${workspace.id}/tasks`
  const { task } = await ok(await page.request.post(tasks, {
    data: { task: { title: 'Report', body: 'write it', createdBy: 'human', assignee: 'agent', status: 'cron', cronSchedule: '0 9 * * *' } },
  }))
  const read = async () => (await ok(await page.request.get(`${tasks}/${task.id}`))).task
  const { context, other } = await second(browser)
  const open = async (p, titled) => {
    await p.goto(`/workspaces/${workspace.id}/tasks/${task.id}/edit`)
    await expect(title(p)).toHaveValue(titled)
  }
  const title = (p) => p.locator('#taskForm input').first()
  const body = (p) => p.locator('#taskForm textarea')
  // The same key the form answers to.
  const save = (p) => body(p).press('Control+Enter')
  await open(page, 'Report')
  await open(other, 'Report')
  const traffic = watchTraffic(page)

  await body(other).fill('written on the second page')
  await save(other)
  await expect.poll(async () => (await read()).body).toBe('written on the second page')
  await title(page).fill('renamed on the first page')
  await save(page)
  await expect.poll(async () => (await read()).title).toBe('renamed on the first page')
  expect(await read()).toMatchObject({ body: 'written on the second page', cronSchedule: '0 9 * * *' })

  // The same field on both: nothing is written until one is chosen.
  await open(page, 'renamed on the first page')
  await open(other, 'renamed on the first page')
  await title(other).fill('the second page’s title')
  await save(other)
  await expect.poll(async () => (await read()).title).toBe('the second page’s title')
  await title(page).fill('the first page’s title')
  await save(page)
  const clash = page.getByTestId('conflict-title')
  await expect(clash).toContainText('the second page’s title')
  expect((await read()).title).toBe('the second page’s title')
  await clash.getByRole('button', { name: 'Keep mine' }).click()
  await save(page)
  await expect.poll(async () => (await read()).title).toBe('the first page’s title')
  traffic.expectClean()
  await context.close()
})

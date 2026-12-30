// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { readFileSync } from 'node:fs'
import { gunzipSync, gzipSync } from 'node:zlib'

import { test, expect } from '../lib/fixtures.js'
import { createTask, nextResponse, openSidebar, unique, watchTraffic } from '../lib/app.js'

const theme = (page, dark) => page.evaluate((d) => {
  localStorage.setItem('theme', d ? 'dark' : 'light')
  document.documentElement.classList.toggle('dark', d)
}, dark)

async function shots(page, name, scrollTo) {
  await page.screenshot({ path: test.info().outputPath(`${name}-light.png`), animations: 'disabled' })
  await theme(page, true)
  await page.screenshot({ path: test.info().outputPath(`${name}-dark.png`), animations: 'disabled' })
  await theme(page, false)
  await page.setViewportSize({ width: 390, height: 844 })
  if (scrollTo) await scrollTo.scrollIntoViewIfNeeded()
  await page.screenshot({ path: test.info().outputPath(`${name}-phone.png`), animations: 'disabled' })
  await page.setViewportSize({ width: 1400, height: 900 })
}

const CLOCK_12H = /\d{1,2}:\d{2}\s?[AP]M/
const CLOCK_24H = /^(?!.*[AP]M).*\d{2}:\d{2}/

// The account menu opens the account's settings. The clock picked there is
// saved, kept after a reload, and used for every time in the app; a preset
// added there is offered in a workspace's new task form.
test('account settings pick the clock for every time and keep presets for every workspace', async ({ page, workspace }) => {
  const task = await createTask(page, workspace.id, 'Clock check')
  await page.goto(`/workspaces/${workspace.id}`)
  await expect(page.getByText('Clock check').first()).toBeVisible()
  const userMenu = page.locator('button[aria-expanded]:has(> div.rounded-full)')
  const link = page.getByTestId('account-settings-link')
  const openMenu = async () => {
    if (!(await link.isVisible())) await userMenu.click()
    await expect(link).toBeVisible()
  }
  await openSidebar(page)
  await openMenu()
  await page.screenshot({ path: test.info().outputPath('account-menu-light.png'), animations: 'disabled' })
  await theme(page, true)
  await openMenu()
  await page.screenshot({ path: test.info().outputPath('account-menu-dark.png'), animations: 'disabled' })
  await theme(page, false)
  await page.setViewportSize({ width: 390, height: 844 })
  await page.getByRole('button', { name: /Menu/ }).last().click()
  await openMenu()
  await page.screenshot({ path: test.info().outputPath('account-menu-phone.png'), animations: 'disabled' })
  await page.setViewportSize({ width: 1400, height: 900 })
  await openMenu()
  await link.click()
  await expect(page).toHaveURL(/\/settings$/)
  await expect(page.getByTestId('account-settings')).toBeVisible()

  let saved = nextResponse(page, 'PUT', '/account/settings')
  await page.getByTestId('time-format-12h').click()
  expect((await saved).status(), 'saving 12h').toBe(200)
  await expect(page.getByTestId('time-format-example')).toHaveText(CLOCK_12H)
  await shots(page, 'account-settings-general-12h', page.getByTestId('time-format'))

  await page.reload()
  await expect(page.getByTestId('time-format-example')).toHaveText(CLOCK_12H)
  await page.goto(`/workspaces/${workspace.id}/tasks/${task.id}`)
  await expect(page.getByText(CLOCK_12H).first()).toBeVisible()
  await shots(page, 'task-12h')

  await page.goto('/settings')
  saved = nextResponse(page, 'PUT', '/account/settings')
  await page.getByTestId('time-format-24h').click()
  expect((await saved).status(), 'saving 24h').toBe(200)
  await expect(page.getByTestId('time-format-example')).toHaveText(CLOCK_24H)
  await shots(page, 'account-settings-general-24h', page.getByTestId('time-format'))
  await page.goto(`/workspaces/${workspace.id}/tasks/${task.id}`)
  await expect(page.getByText(CLOCK_12H)).toHaveCount(0)
  await shots(page, 'task-24h')

  await page.goto('/settings?tab=presets')
  await expect(page.getByTestId('presets-account-note')).toBeVisible()
  await page.getByTestId('preset-name').fill('ship-it')
  await page.getByTestId('preset-body').fill('tag the release and push it')
  const added = nextResponse(page, 'POST', '/account/presets')
  await page.getByTestId('preset-add').click()
  expect((await added).status(), 'saving the account preset').toBe(201)
  await expect(page.getByTestId('preset-row')).toHaveText(/#ship-it/)
  await shots(page, 'account-settings-presets', page.getByTestId('presets'))

  // Beside a workspace's own preset, each marked with where it is kept.
  const own = await page.request.post(`/api/v1/workspaces/${workspace.id}/presets`, { data: { name: 'ship-docs', body: 'publish the docs site' } })
  expect(own.status(), 'saving the workspace preset').toBe(201)
  await page.goto(`/workspaces/${workspace.id}/tasks/new`)
  await page.locator('#taskForm textarea').fill('Now: #sh')
  const menu = page.getByRole('listbox', { name: 'Presets' })
  await expect(menu.getByRole('option', { name: /#ship-docs/ }).getByRole('img', { name: 'Workspace preset' })).toBeVisible()
  await expect(menu.getByRole('option', { name: /#ship-it/ }).getByRole('img', { name: 'Account preset' })).toBeVisible()
  await shots(page, 'account-preset-new-task')
  // Both are this spec's own, and the workspace is every spec's: the presets
  // spec counts the workspace's presets.
  expect((await page.request.delete(`/api/v1/workspaces/${workspace.id}/presets/ship-docs`)).status(), 'removing the workspace preset').toBe(204)
  expect((await page.request.delete('/api/v1/account/presets/ship-it')).status(), 'removing the account preset').toBe(204)

  // The schedule's time fields are drawn on the account's clock too, not the
  // browser's: 24h now, then 12h.
  for (const format of ['24h', '12h']) {
    const res = await page.request.put('/api/v1/account/settings', { data: { display: { timeFormat: format } } })
    expect(res.status(), `saving ${format}`).toBe(200)
    await page.goto(`/workspaces/${workspace.id}/tasks/new`)
    await page.getByTestId('task-schedule').click()
    await page.getByTestId('task-schedule-repeated').click()
    await page.getByTestId('task-repeat-preset').selectOption('daily')
    const time = page.getByTestId('task-repeat-time')
    await expect(time.getByTestId('clock-period')).toHaveCount(format === '12h' ? 1 : 0)
    await time.getByTestId('clock-hour').selectOption(format === '12h' ? '6' : '18')
    if (format === '12h') await time.getByTestId('clock-period').selectOption('PM')
    await expect(page.getByText(/^\d+ \d+ \* \* \*$/)).toBeVisible()
    await shots(page, `schedule-repeat-${format}`)
    await page.getByTestId('task-schedule-onetime').click()
    const when = page.getByTestId('task-onetime-date')
    await when.getByTestId('datetime-date').fill('2030-03-04')
    await when.getByTestId('clock-hour').selectOption(format === '12h' ? '9' : '21')
    await shots(page, `schedule-onetime-${format}`)
  }
})

// Connections is a tab because the run's GitHub App is set up; Profile shows
// who is signed in and downloads everything the account holds as a gzipped
// JSON file, the workspace's task among it, twice a day.
test('account settings connect GitHub and download the account\'s data', async ({ page, workspace }) => {
  const traffic = watchTraffic(page)
  const task = await createTask(page, workspace.id, 'Export check')

  await page.goto('/settings?tab=connections')
  await expect(page.getByTestId('settings-tab-connections')).toHaveAttribute('aria-selected', 'true')
  await expect(page.getByTestId('github-connection')).toBeVisible()
  await expect(page.getByTestId('gitlab-connection')).toHaveCount(0)
  await shots(page, 'account-settings-connections', page.getByTestId('settings-connections'))

  await page.getByTestId('settings-tab-profile').click()
  await expect(page).toHaveURL(/tab=profile/)
  const me = await (await page.request.get('/api/v1/auth/user')).json()
  await expect(page.getByTestId('profile-email')).toHaveValue(me.email)
  await expect(page.getByTestId('profile-name')).toHaveValue(me.name)
  await expect(page.getByTestId('profile-email')).toHaveAttribute('readonly', '')
  await shots(page, 'account-settings-profile', page.getByTestId('export-data'))

  const download = page.waitForEvent('download')
  const exported = nextResponse(page, 'GET', '/account/export')
  await page.getByTestId('export-data').click()
  expect((await exported).status(), 'the export').toBe(200)
  const file = await download
  expect(file.suggestedFilename()).toMatch(/^agentrq-export-\d{4}-\d{2}-\d{2}\.json\.gz$/)
  const data = JSON.parse(gunzipSync(readFileSync(await file.path())).toString('utf-8'))
  expect(data.version).toBe(1)
  expect(data.profile.email).toBe(me.email)
  expect(data.workspaces.map((w) => w.id)).toContain(workspace.id)
  expect(data.tasks.find((t) => t.id === task.id)?.title).toBe('Export check')

  // Twice a day by default: the second is taken, the third refused, saying
  // when the next one is allowed.
  expect((await page.request.get('/api/v1/account/export')).status(), 'the second export').toBe(200)
  const refused = nextResponse(page, 'GET', '/account/export')
  await page.getByTestId('export-data').click()
  const third = await refused
  expect(third.status(), 'the third export').toBe(429)
  // Not in a Retry-After, which would stop every call of the app until then.
  expect(third.headers()['retry-after']).toBeUndefined()
  expect(new Date((await third.json()).error.retryAt) - Date.now()).toBeGreaterThan(23 * 3600_000)
  await expect(page.getByText(/^Your data can be exported 2 times a day\. Try again after \w{3} \d{2}:\d{2}( [AP]M)?\.$/)).toBeVisible()
  await shots(page, 'account-settings-export-limit', page.getByTestId('export-data'))
  // Only the export waits until then: the rest of the app goes on.
  const presets = nextResponse(page, 'GET', '/account/presets')
  await page.getByTestId('settings-tab-presets').click()
  expect((await presets).status(), 'the presets, past the limit').toBe(200)
  traffic.expectClean({ allow: ['429 /account/export'] })
})

// Another server's export, brought into an account: checked and shown, brought
// in only once approved, and refused the second time.
test('an account\'s export is imported once it is approved', async ({ page }) => {
  const traffic = watchTraffic(page)
  // Ids a server made a while ago, and others for each run.
  const id = () => {
    const digits = '0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz'
    let n = (BigInt(Date.now() - 1717200000000 - 3_600_000) << 23n) + BigInt(Math.floor(Math.random() * 2 ** 23))
    let text = ''
    for (; n > 0n; n /= 62n) text = digits[Number(n % 62n)] + text
    return text.padStart(11, '0')
  }
  const [site, task, daily, event, trigger, workflow, step, skill] = Array.from({ length: 8 }, id)
  const ago = (minutes) => new Date(Date.now() - minutes * 60_000).toISOString()
  const name = unique('moved')
  const deployed = `deployed_${event.toLowerCase()}`
  const work = { eventId: event, emitEventId: '', workspaceId: site, title: 'Check the site', body: '{{EVENT_PAYLOAD}}', assignee: 'agent', createdBy: 'human', allowAllCommands: true, paused: false }
  const data = gzipSync(JSON.stringify({
    version: 1,
    exportedAt: ago(5),
    workspaces: [{ id: site, name, description: 'From the old server', createdAt: ago(59) }],
    memories: [{ workspaceId: site, name: 'memory.md', content: '# Index', updatedAt: ago(30) }],
    tasks: [
      { id: task, workspaceId: site, title: 'Moved here', body: 'As it was', status: 'notstarted', completionTriggerType: 2, eventId: event, workflowId: workflow, assignee: 'agent', createdBy: 'human', createdAt: ago(58), updatedAt: ago(58), messages: [{ sender: 'human', text: 'Hello from there', createdAt: ago(57) }] },
      { id: daily, workspaceId: site, title: 'Daily report', body: 'Write it', status: 'cron', cronSchedule: '0 9 * * *', assignee: 'agent', createdBy: 'human', createdAt: ago(58), updatedAt: ago(58), messages: [] },
    ],
    events: [{ id: event, name: deployed, payloadGuidelines: 'The version' }],
    triggers: [{ id: trigger, ...work }],
    workflows: [{ id: workflow, name: `flow_${workflow.toLowerCase()}`, description: '', startEventId: event, layout: { [`event:${event}`]: { x: 40, y: 40 } } }],
    workflowSteps: [{ id: step, workflowId: workflow, ...work }],
    skills: [{ id: skill, name: `skill-${skill.toLowerCase()}`, disabled: false, createdAt: ago(58), updatedAt: ago(58) }],
    skillFiles: [{ skillId: skill, path: 'SKILL.md', content: `---\nname: skill-${skill.toLowerCase()}\ndescription: Checks a site\n---\n# Look at every page` }],
    skillWorkspaces: [{ skillId: skill, workspaceId: site }],
    sections: { gone: { version: 1, data: [] } },
  }))
  const file = { name: 'agentrq-export.json.gz', mimeType: 'application/gzip', buffer: data }

  await page.goto('/settings?tab=profile')
  await page.getByTestId('import-file').setInputFiles(file)
  await expect(page.getByTestId('import-counts')).toContainText('2 tasks')
  await expect(page.getByTestId('import-schedules')).toContainText(`Daily report (0 9 * * *, in "${name}")`)
  await expect(page.getByTestId('import-skipped')).toContainText('gone')
  await expect(page.getByTestId('import-triggers')).toContainText(`"Check the site", on event "${deployed}", in "${name}"`)
  await page.getByTestId('import-triggers').locator('summary').click()
  await page.getByTestId('import-schedules').locator('summary').click()
  await page.getByTestId('import-steps').locator('summary').click()
  await expect(page.getByTestId('import-steps').getByTestId('import-text')).toHaveText('{{EVENT_PAYLOAD}}')
  await expect(page.getByTestId('import-triggers').getByTestId('import-text')).toHaveText('{{EVENT_PAYLOAD}}')
  await expect(page.getByTestId('import-schedules').getByTestId('import-text')).toHaveText('Write it')
  await expect(page.getByTestId('import-skipped')).toContainText('Allow all commands of trigger "Check the site"')
  await shots(page, 'account-settings-import', page.getByTestId('import-confirm'))
  const missions = page.getByTestId('import-texts-workspace')
  await missions.locator('summary').first().click()
  await missions.getByText(name).click()
  await expect(missions.getByTestId('import-text')).toHaveText('From the old server')
  await shots(page, 'account-settings-import-texts', page.getByTestId('import-agent-texts'))
  const workspaces = async () => (await (await page.request.get('/api/v1/workspaces')).json()).workspaces
  expect((await workspaces()).map((w) => w.name), 'before it is approved').not.toContain(name)

  await page.getByTestId('import-confirm').click()
  await expect(page.getByTestId('import-status')).toContainText('is done: 1 workspace, 2 tasks, 1 message', { timeout: 30_000 })
  await shots(page, 'account-settings-imported', page.getByTestId('import-status'))
  const moved = (await workspaces()).find((w) => w.name === name)
  await page.goto(`/workspaces/${moved.id}/tasks/${task}`)
  await expect(page.getByText('Hello from there')).toBeVisible()
  const { events } = await (await page.request.get('/api/v1/events')).json()
  const { eventTriggers } = await (await page.request.get(`/api/v1/events/${events.find((e) => e.name === deployed).id}/triggers`)).json()
  expect(eventTriggers.map((t) => [t.title, t.workspaceId, t.allowAllCommands ?? false])).toEqual([['Check the site', moved.id, false]])
  const { workflows } = await (await page.request.get('/api/v1/workflows')).json()
  await page.goto(`/workflows/${workflows.find((w) => w.name.startsWith('flow_')).id}`)
  await expect(page.getByText('Check the site').first()).toBeVisible()
  await shots(page, 'account-settings-imported-workflow', page.getByText('Check the site').first())

  const read = await page.request.get(`/api/v1/skills/skill-${skill.toLowerCase()}/files/SKILL.md`)
  expect(await read.text(), 'the skill, as it was').toContain('Look at every page')

  await page.goto('/settings?tab=profile')
  await page.getByTestId('import-file').setInputFiles(file)
  await expect(page.getByTestId('import-reasons')).toContainText('no later than the file you imported last')
  await page.getByTestId('import-file').setInputFiles({ ...file, name: 'export.json', buffer: Buffer.from('{"version":1}') })
  await expect(page.getByText('Upload the .json.gz file that Export my data downloads')).toBeVisible()
  traffic.expectClean({ allow: ['422 /account/import'] })
})

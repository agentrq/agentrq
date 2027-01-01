// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { test, expect } from '../lib/fixtures.js'
import { clientAddress, unique } from '../lib/app.js'
import { canRestartBackend, restartBackend } from '../lib/mcp.js'
import { startOidc } from '../lib/oidc.js'
import { rootToken } from '../lib/settings.js'
import { startSmtp } from '../lib/smtp.js'
import { signInAs } from '../lib/users.js'

const CONFIG = '/admin/v1/configurations'

test.beforeEach(() => {
  test.skip(!canRestartBackend(), 'the backend is not this run\'s to restart')
})

test('an email to accounts calls each by their first name, and none by a wrong one', async ({ page, browser, baseURL }) => {
  const smtp = await startSmtp()
  const signIn = { AGENTRQ_QA_SIGNIN: 'true' }
  await restartBackend(signIn)
  await page.setExtraHTTPHeaders({ 'X-Real-IP': clientAddress() })
  await page.goto('/admin/login')
  await page.getByPlaceholder('Paste access token...').fill(rootToken)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page).toHaveURL(/\/admin\/hooks$/)

  // The mail server is set, and an admin whose account has a name.
  const block = async () => (await (await page.request.get(CONFIG)).json()).configurations.find((b) => b.key === 'smtp').value
  const before = await block()
  const save = async (value) => {
    const res = await page.request.put(`${CONFIG}/smtp`, { data: { value, reason: 'QA' } })
    expect(res.status(), await res.text()).toBe(200)
  }
  const email = `${unique('admin')}@example.com`
  const provider = await startOidc(email)
  const context = await browser.newContext({ baseURL })
  const people = await browser.newContext({ baseURL })
  try {
    await save({ ...before, enabled: true, host: '127.0.0.1', port: smtp.port, username: 'u', password: 'p', from: 'noreply@example.com' })
    await restartBackend(signIn)
    await signInAs(people, { email, name: 'Zoë Smith' })
    await signInAs(people, { email: `${unique('login')}@example.com`, name: 'octocat42' })

    const oidc = { enabled: true, name: 'Example ID', issuer: provider.issuer, clientId: 'agentrq-admin', clientSecret: 'qa-secret' }
    expect((await page.request.put('/admin/v1/oidc', { data: oidc })).status()).toBe(200)
    expect((await page.request.post('/admin/v1/admins', { data: { email } })).ok()).toBe(true)
    const admin = await context.newPage()
    await admin.goto('/admin/login')
    await admin.getByRole('link', { name: 'Continue with Example ID' }).click()
    await expect(admin).toHaveURL(/\/admin\/hooks$/)

    for (const [size, width] of [['computer', 1400], ['phone', 390]]) {
      await admin.setViewportSize({ width, height: 900 })
      await admin.goto('/admin/config')
      if (size === 'phone') await admin.getByTestId('config-tab-select').selectOption('smtp')
      else await admin.getByTestId('config-tab-smtp').click()
      const at = (name) => admin.getByTestId(`mailing-${name}`)
      const shot = (name, on) => on.scrollIntoViewIfNeeded().then(() => admin.screenshot({ path: test.info().outputPath(`${name}-${size}.png`), animations: 'disabled' }))
      await at('kind').selectOption('terms')
      await at('subject').fill('New terms, {{name}}')
      await at('body').fill('Hi {{nmae}},\n\nThey start in January.')
      await expect(at('name-help')).toContainText('{{name}} is the recipient’s first name')
      const sent = smtp.messages.length
      await at('test').click()
      await expect(at('error')).toContainText('{{nmae}} is not known. The only placeholder is {{name}}')
      expect(smtp.messages).toHaveLength(sent)
      await shot('refused', at('error'))

      await at('body').fill('Hi {{name}},\n\nThey start in January.')
      await at('test').click()
      await expect(at('tested')).toContainText(`The test went to ${email}`)
      expect(smtp.messages).toHaveLength(sent + 1)
      expect(smtp.messages.at(-1)).toContain('Hi Zo=C3=AB,')
      const inEmail = admin.frameLocator('[data-test="mailing-html"]')
      await expect(at('shown-subject')).toContainText('New terms, Zoë')
      await expect(inEmail.getByText('Hi Zoë,', { exact: true })).toBeVisible()
      // The run's other people have names of their own: only that some have none.
      await expect(at('nameless')).toContainText(/\d+ of them gets? it without a name\./)
      await shot('named', at('shown-subject'))
      await shot('count', at('ask'))
      await at('unnamed').click()
      await expect(at('shown-subject')).toHaveText('Subject: New terms')
      await expect(inEmail.getByText('Hi,', { exact: true })).toBeVisible()
      await shot('unnamed', at('shown-subject'))
      const wide = await at('preview').evaluate((el) => {
        const all = [...el.querySelectorAll('p, [role="radiogroup"], label')]
        return all.filter((e) => e.getBoundingClientRect().right > window.innerWidth).length
      })
      if (size === 'computer') {
        await admin.evaluate(() => document.documentElement.classList.add('dark'))
        await shot('unnamed-dark', at('shown-subject'))
      }
      expect(wide, 'parts past the edge of the page').toBe(0)
    }
  } finally {
    await save(before)
    await page.request.put('/admin/v1/oidc', { data: { enabled: false, name: 'Example ID', issuer: provider.issuer, clientId: 'agentrq-admin' } })
    await Promise.all([context.close(), people.close(), provider.close?.(), smtp.close()])
    await restartBackend()
  }
})

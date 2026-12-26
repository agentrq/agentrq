// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { test, expect } from '@playwright/test'
import { canRestartBackend, restartBackend } from '../lib/mcp.js'
import { rootToken } from '../lib/settings.js'

// The run's server has no add-on and no sign-in provider, and leaves
// AGENTRQ_AUTH_ROOT_LOGIN_ENABLED unset: root signs in with its token.
test('signs in as root on the login page', async ({ page }) => {
  await page.goto('/login')
  await page.getByPlaceholder('Paste access token...').fill(rootToken)
  await page.getByRole('button', { name: 'Access Pipeline' }).click()
  await expect(page).not.toHaveURL(/\/login/)
  expect((await page.request.get('/api/v1/auth/user')).status()).toBe(200)
})

test('a server with no root token says nobody can sign in, and signs nobody in', async ({ page }) => {
  test.skip(!canRestartBackend(), 'the backend is not this run\'s to restart')
  await restartBackend({ AGENTRQ_AUTH_ROOT_ACCESS_TOKEN: '' })
  try {
    await page.goto('/login')
    await expect(page.getByTestId('root-closed')).toContainText('Nobody can sign in')
    await expect(page.locator('form')).toHaveCount(0)
    const res = await page.request.post('/api/v1/auth/root/login', { data: { rootToken: '' } })
    expect(res.status()).toBe(401)
  } finally {
    await restartBackend()
  }
})

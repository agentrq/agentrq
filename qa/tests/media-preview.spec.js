// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { readFileSync } from 'node:fs'
import { test, expect } from '../lib/fixtures.js'
import { createTask, unique } from '../lib/app.js'

// Four seconds each, in codecs Playwright's Chromium has: it plays no H.264 or AAC.
const media = (name) => readFileSync(new URL(`../media/${name}`, import.meta.url)).toString('base64')

test('audio and video sent without a type play in the preview, and an unplayable format is only named', async ({ page, workspace }) => {
  const task = await createTask(page, workspace.id, unique('a task with media'), 'notstarted', {
    attachments: ['clip.mp4', 'voice.m4a', 'old.avi'].map((filename) => ({
      id: `qa-${filename}`, filename, mimeType: filename === 'old.avi' ? 'video/x-msvideo' : 'application/octet-stream', data: media(filename),
    })),
  })
  const panel = page.getByTestId('preview-panel')
  const open = (name) => page.getByText(name, { exact: true }).first().click()

  for (const [name, width, height] of [['phone', 390, 844], ['desktop', 1400, 900]]) {
    await page.setViewportSize({ width, height })
    await page.goto(`/workspaces/${workspace.id}/tasks/${task.id}`)

    for (const [filename, tag, type] of [['clip.mp4', 'video', 'video/mp4'], ['voice.m4a', 'audio', 'audio/mp4']]) {
      await open(filename)
      const player = panel.locator(tag)
      await expect.poll(() => player.evaluate((el) => el.readyState), `${filename} loads on a ${name}`).toBeGreaterThan(2)
      expect(await player.evaluate((el) => Math.round(el.duration))).toBe(4)
      await player.evaluate((el) => { el.pause(); el.currentTime = 3 })
      await expect.poll(() => player.evaluate((el) => el.seeking ? -1 : el.currentTime), `${filename} skips ahead on a ${name}`).toBe(3)

      const part = await page.request.get(await player.getAttribute('src'), { headers: { Range: 'bytes=0-1' } })
      expect([part.status(), part.headers()['content-type'], (await part.body()).length]).toEqual([206, type, 2])
      await page.screenshot({ path: test.info().outputPath(`${name}-${filename}.png`) })
      await page.keyboard.press('Escape')
      await expect(panel).toHaveCount(0)
    }

    await open('old.avi')
    await expect(panel.getByText('old.avi', { exact: true })).toHaveCount(2)
    await expect(panel.locator('video')).toHaveCount(0)
    await expect(panel.getByRole('link', { name: 'Download' })).toBeVisible()
    await page.screenshot({ path: test.info().outputPath(`${name}-old.avi.png`) })
    await page.keyboard.press('Escape')
  }
})

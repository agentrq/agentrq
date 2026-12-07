// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'
import ReportIssueModal from '../src/components/ReportIssueModal.vue'
import { issueKind, MAX_ISSUE_URL } from '../src/utils/githubIssue.js'

let app, el, show, open, events
beforeEach(() => {
  open = vi.fn()
  events = []
})
afterEach(() => {
  app?.unmount()
  el?.remove()
  vi.unstubAllGlobals()
})

async function mount(props = { open: (...a) => open(...a) }) {
  show = ref(true)
  el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({
    render: () => h(ReportIssueModal, {
      show: show.value, version: '0.22.6', platform: 'desktop', ...props,
      onClose: () => { events.push('close'); show.value = false },
      onSent: () => events.push('sent'),
    }),
  })
  app.mount(el)
  await nextTick()
  await nextTick()
}

const $ = (sel) => el.querySelector(sel)
async function type(sel, value) {
  const field = $(sel)
  field.value = value
  field.dispatchEvent(new Event('input'))
  await nextTick()
}
async function submit() {
  $('form').dispatchEvent(new Event('submit', { cancelable: true }))
  await nextTick()
}

describe('the Report an issue dialog', () => {
  it('opens on the title, a bug with its outline, and says where screenshots go', async () => {
    await mount()
    expect(document.activeElement).toBe($('[data-test=issue-title]'))
    expect($('[data-test=issue-description]').value).toBe(issueKind('bug').template)
    expect($('[data-test=issue-title]').placeholder).toBe('Short summary of what went wrong')
    expect(el.textContent).toContain('Screenshots: drag or paste them into GitHub\'s editor once it opens.')
  })

  it('asks for a title before opening GitHub', async () => {
    await mount()
    await submit()
    expect(open).not.toHaveBeenCalled()
    expect(el.textContent).toContain('Give the issue a title')
    await type('[data-test=issue-title]', 'Crash')
    expect(el.textContent).not.toContain('Give the issue a title')
  })

  it('opens GitHub filled in, then closes and starts again', async () => {
    await mount()
    $('[data-test=issue-kind-documentation] input').click()
    await nextTick()
    expect($('[data-test=issue-description]').value).toBe(issueKind('documentation').template)
    expect($('[data-test=issue-title]').placeholder).toBe('Which page, and what is missing or wrong')
    await type('[data-test=issue-title]', 'Install page is out of date')
    await submit()
    const url = new URL(open.mock.calls[0][0])
    expect(url.searchParams.get('labels')).toBe('documentation')
    expect(url.searchParams.get('title')).toBe('Install page is out of date')
    expect(url.searchParams.get('body')).toContain('AgentRQ v0.22.6 · desktop')
    expect(events).toEqual(['sent', 'close'])
    show.value = true
    await nextTick()
    expect($('[data-test=issue-title]').value).toBe('')
  })

  it('says when the description is too long for a GitHub link', async () => {
    await mount()
    await type('[data-test=issue-title]', 'Long')
    await type('[data-test=issue-description]', 'x'.repeat(MAX_ISSUE_URL))
    expect($('[data-test=issue-too-long]').textContent).toMatch(/shorten it by about \d+ characters/)
    expect($('[data-test=issue-submit]').disabled).toBe(true)
    await submit()
    expect(open).not.toHaveBeenCalled()
  })

  it('throws the report away on Cancel', async () => {
    await mount()
    await type('[data-test=issue-title]', 'Crash')
    ;[...el.querySelectorAll('button')].find((b) => b.textContent.trim() === 'Cancel').click()
    await nextTick()
    expect(events).toEqual(['close'])
    expect(open).not.toHaveBeenCalled()
    show.value = true
    await nextTick()
    expect($('[data-test=issue-title]').value).toBe('')
  })

  it('opens a new tab by default', async () => {
    vi.stubGlobal('open', vi.fn())
    await mount({})
    await type('[data-test=issue-title]', 'Crash')
    await submit()
    expect(window.open).toHaveBeenCalledWith(expect.stringContaining('https://github.com/agentrq/agentrq/issues/new?'), '_blank', 'noopener')
  })
})

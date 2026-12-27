// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The sidebar's Report an issue row, above Guidelines, opens the dialog that fills
 * GitHub's new-issue form, and handing it on is counted.
 */

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { createPinia, setActivePinia } from 'pinia'

const route = vi.hoisted(() => ({ params: { id: 'w1' }, path: '/workspaces/w1', fullPath: '/workspaces/w1', query: {}, meta: {}, matched: [] }))
const router = vi.hoisted(() => ({ push: () => {}, replace: () => {}, afterEach: () => {}, beforeEach: () => {}, resolve: () => ({ meta: {} }), currentRoute: { value: route }, options: { history: { location: '/' } } }))
vi.mock('vue-router', () => ({
  useRoute: () => route,
  useRouter: () => router,
  RouterView: { render: () => null },
  RouterLink: { render: () => null },
}))
vi.mock('../src/useEventBus', async () => {
  const { ref } = await import('vue')
  return { useEventBus: () => ({ connect() {}, disconnect() {}, isConnected: ref(false), events: ref([]), onEvent() {} }) }
})
vi.mock('../src/api', async (importOriginal) => {
  const real = await importOriginal()
  return Object.fromEntries(Object.entries(real).map(([name, value]) => [name, typeof value === 'function' ? vi.fn(async () => null) : value]))
})

const { default: App } = await import('../src/App.vue')
const api = await import('../src/api')

let app, el
afterEach(() => {
  app?.unmount()
  el?.remove()
  vi.unstubAllGlobals()
})

describe('Report an issue in the sidebar', () => {
  it('sits above Guidelines and opens the dialog, which counts the report handed on', async () => {
    vi.stubGlobal('open', vi.fn())
    setActivePinia(createPinia())
    el = document.createElement('div')
    document.body.appendChild(el)
    app = createApp({ render: () => h(App) })
    app.use(createPinia())
    app.component('RouterView', { render: () => null })
    app.component('RouterLink', { render: () => null })
    app.directive('click-outside', {})
    app.config.globalProperties.$route = route
    app.config.globalProperties.$router = router
    app.mount(el)
    await nextTick()

    const row = el.querySelector('[data-test=report-issue]')
    const guidelines = el.querySelector('a[href="https://agentrq.com/guidelines/"]')
    expect(row.compareDocumentPosition(guidelines) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(el.querySelector('[data-test=report-issue-modal]')).toBeNull()

    row.click()
    await nextTick()
    await nextTick()
    const dialog = el.querySelector('[data-test=report-issue-modal]')
    expect(dialog).not.toBeNull()

    const title = el.querySelector('[data-test=issue-title]')
    title.value = 'Crash'
    title.dispatchEvent(new Event('input'))
    await nextTick()
    dialog.querySelector('form').dispatchEvent(new Event('submit', { cancelable: true }))
    await nextTick()
    expect(window.open).toHaveBeenCalledWith(expect.stringContaining('title=Crash'), '_blank', 'noopener')
    expect(api.recordTelemetry).toHaveBeenCalledWith(api.TELEMETRY_UI_ISSUE_REPORT, 'w1')
    expect(el.querySelector('[data-test=report-issue-modal]')).toBeNull()
  })
})

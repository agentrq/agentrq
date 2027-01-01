// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The copy buttons in rendered messages, through the app's own handler: the
 * button itself says it copied, and only a refused copy raises a toast.
 */

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { createPinia } from 'pinia'
import { usePlatformStore } from '../src/stores/platformStore'

const route = vi.hoisted(() => ({ params: { id: 'w1' }, path: '/workspaces/w1', fullPath: '/workspaces/w1', query: {}, meta: {}, matched: [] }))
const router = vi.hoisted(() => ({ push: vi.fn(), replace: () => {}, afterEach: () => {}, beforeEach: () => {}, resolve: () => ({ meta: {} }), currentRoute: { value: route }, options: { history: { location: '/' } } }))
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
const { useToasts } = await import('../src/composables/useToasts')
const { renderMarkdown } = await import('../src/utils/markdown')

let app, el
afterEach(() => {
  app?.unmount()
  el?.remove()
  delete window.agentrq
  useToasts().toasts.value = []
})

async function mount() {
  const pinia = createPinia()
  el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(App) })
  app.use(pinia)
  usePlatformStore(pinia).setPlatform('web')
  app.component('RouterView', { render: () => null })
  app.component('RouterLink', { render: () => null })
  app.directive('click-outside', {})
  app.config.globalProperties.$route = route
  app.config.globalProperties.$router = router
  app.mount(el)
  await nextTick()
  await nextTick()
}

/** The copy button of rendered message content, clicked. */
async function clickCopy(markdown) {
  const body = document.createElement('div')
  body.className = 'md-body'
  body.innerHTML = renderMarkdown(markdown)
  el.querySelector('#app').appendChild(body)
  const button = body.querySelector('[data-copy-text]')
  button.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true, button: 0 }))
  await vi.waitFor(() => expect(write).toHaveBeenCalled())
  await nextTick()
  return button
}

let write
describe('a copy button in a message', () => {
  for (const [what, markdown, text] of [
    ['a code block', '```js\nconst a = 1\n```', 'const a = 1'],
    ['inline code', 'Run `npm test` first', 'npm test'],
    ['a link', '[docs](https://agentrq.com/docs)', 'https://agentrq.com/docs'],
  ]) {
    it(`says ${what} was copied on the button, with no toast`, async () => {
      write = vi.fn(async () => {})
      window.agentrq = { clipboard: { write } }
      await mount()
      const button = await clickCopy(markdown)
      expect(write).toHaveBeenCalledWith(text)
      expect(button.hasAttribute('data-just-copied')).toBe(true)
      expect(button.getAttribute('aria-label')).toBe('Copied')
      expect(useToasts().toasts.value).toEqual([])
    })
  }

  it('raises a toast, and no double check, when the clipboard refuses', async () => {
    write = vi.fn(async () => { throw new Error('denied') })
    window.agentrq = { clipboard: { write } }
    await mount()
    const button = await clickCopy('```js\nconst a = 1\n```')
    expect(button.hasAttribute('data-just-copied')).toBe(false)
    expect(useToasts().toasts.value.at(-1)).toMatchObject({ type: 'error', title: 'Could not copy code', message: 'const a = 1' })
  })
})

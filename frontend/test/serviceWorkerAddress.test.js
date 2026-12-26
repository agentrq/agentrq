// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// @vitest-environment node

import { fileURLToPath, URL as NodeURL } from 'node:url'
import { build } from 'vite'
import { beforeAll, describe, expect, it } from 'vitest'

import config from '../vite.config.js'

// The app's own registration code, built by the app's own PWA plugins: all
// but the ones that write the worker and the icons, which it has no use for.
const plugins = config.plugins
  .flat(Infinity)
  .filter((plugin) => /^(vite-plugin-pwa|agentrq:)/.test(plugin.name))
  .filter((plugin) => !/^vite-plugin-pwa:(build|pwa-assets|dev-sw)$/.test(plugin.name))

const virtual = {
  name: 'test:virtual',
  enforce: 'pre',
  resolveId: (id) => (id === 'test:entry' || id === 'workbox-window' ? `\0${id}` : null),
  load(id) {
    if (id === '\0test:entry') {
      return "import { useRegisterSW } from 'virtual:pwa-register/vue'\nuseRegisterSW()"
    }
    if (id === '\0workbox-window') {
      return `export class Workbox {
        constructor(url, options) { window.registered = { url, scope: options.scope } }
        addEventListener() {}
        register() { return Promise.resolve() }
      }`
    }
    return null
  },
}

let code

beforeAll(async () => {
  const { output } = await build({
    configFile: false,
    root: fileURLToPath(new NodeURL('..', import.meta.url)),
    base: config.base,
    logLevel: 'silent',
    plugins: [virtual, ...plugins],
    build: {
      write: false,
      minify: false,
      modulePreload: false,
      rollupOptions: { input: 'test:entry', output: { format: 'iife' } },
    },
  })
  code = output.find((chunk) => chunk.isEntry).code
}, 60_000)

/** Where the worker is looked for by a page at `page`, served under `basePath`. */
async function registrationFrom(page, basePath) {
  const window = { __AGENTRQ_BASE_PATH__: basePath }
  new Function('window', 'navigator', code)(window, { serviceWorker: {} })
  await expect.poll(() => window.registered).toBeTruthy()
  const { url, scope } = window.registered
  // register() resolves both against the page's address.
  return { url: new URL(url, page).href, scope: new URL(scope, page).href }
}

describe('the service worker of the built web app', () => {
  it.each([
    ['https://h/', ''],
    ['https://h/kanban', ''],
    ['https://h/tasks/active', ''],
    ['https://h/workspaces/1/tasks/2', ''],
    // The dev server and an index.html nothing was injected into.
    ['https://h/tasks/active', undefined],
  ])('is found from %s', async (page, basePath) => {
    expect(await registrationFrom(page, basePath)).toEqual({ url: 'https://h/sw.js', scope: 'https://h/' })
  })

  it.each([
    ['https://h/agentrq/', '/agentrq'],
    ['https://h/agentrq/tasks/active', '/agentrq'],
    ['https://h/a/b/workspaces/1/tasks/2', '/a/b/'],
  ])('is found under the base path from %s', async (page, basePath) => {
    const root = `https://h${basePath.replace(/\/$/, '')}/`
    expect(await registrationFrom(page, basePath)).toEqual({ url: `${root}sw.js`, scope: root })
  })
})

describe('serviceWorkerAddress', () => {
  const plugin = plugins.find((p) => p.name === 'agentrq:service-worker-address')
  const context = {
    error: (message) => {
      throw new Error(message)
    },
  }

  it('leaves every other module alone', () => {
    expect(plugin.transform.call(context, 'new Workbox("./sw.js")', '/src/main.js')).toBeNull()
  })

  // An upgrade of vite-plugin-pwa must not bring the relative address back.
  it('stops the build when the registration code is not what it rewrites', () => {
    expect(() => plugin.transform.call(context, 'new Workbox("/elsewhere.js")', '\0virtual:pwa-register/vue'))
      .toThrow(/vite-plugin-pwa/)
  })
})

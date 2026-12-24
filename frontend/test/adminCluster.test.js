// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Cluster mode on the operator's config page: a read-only tab, there only
 * when the server answers for it.
 */

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, h, nextTick } from 'vue'

vi.mock('vue-router', () => ({
  useRouter: () => ({ replace: vi.fn(), push: vi.fn() }),
  useRoute: () => ({ path: '/admin/config', query: {} }),
}))

const RouterLink = { props: ['to'], setup: (props, { slots }) => () => h('a', { href: props.to }, slots.default?.()) }

import { fetchAdminCluster } from '../src/api'
import { timeFormat, TIME_FORMAT_BROWSER, TIME_FORMAT_24H } from '../src/composables/useTimeFormat'
import AdminConfigView from '../src/views/AdminConfigView.vue'

const CONFIGS = '/admin/v1/configurations'
const CLUSTER = '/admin/v1/cluster'

const status = () => ({
  self: { instanceId: 'node-7', upstreamAddr: '10.0.0.1:8080', internalAddr: '10.0.0.1:9090', startedAt: '2026-12-15T09:00:00Z', node: { number: 7, holder: 'host-a', pinned: false } },
  now: '2026-12-15T17:00:10Z',
  instances: [
    { id: 'node-7', upstreamAddr: '10.0.0.1:8080', startedAt: '2026-12-15T09:00:00Z', lastSeen: '2026-12-15T17:00:09.600Z', draining: false, self: true },
    { id: 'node-8', upstreamAddr: '10.0.0.2:8080', startedAt: '2026-12-15T09:01:00Z', lastSeen: '2026-12-15T17:00:08Z', draining: true, self: false },
  ],
  settings: {
    secretSet: true, secretPreviousSet: false, trustedProxies: ['10.0.0.9', '10.1.0.0/16'],
    stores: [{ name: 'artifacts', storage: 's3' }, { name: 'skills', storage: 's3' }, { name: 'pano', storage: 's3' }, { name: 'hooks', storage: 's3' }],
  },
})

const blocks = () => [{ key: 'app', value: { baseUrl: 'https://x' } }, { key: 'smtp', value: { host: 'mail' } }]

// Answers each call with the next reply for its method and path.
function serve(replies) {
  vi.stubGlobal('fetch', vi.fn((url, init = {}) => {
    if (url === '/admin/v1/license') return Promise.resolve(new Response(JSON.stringify({ status: 'notNeeded' }), { status: 200 }))
    const key = `${init.method || 'GET'} ${url}`
    const [body, status] = replies[key]?.shift() ?? [{ error: 'Not Found' }, 404]
    return Promise.resolve(new Response(body === undefined ? null : JSON.stringify(body), { status }))
  }))
}

const settle = () => new Promise((r) => setTimeout(r, 0))
const apps = []

afterEach(() => {
  apps.splice(0).forEach((app) => app.unmount())
  document.body.innerHTML = ''
  vi.unstubAllGlobals()
  timeFormat.value = TIME_FORMAT_BROWSER
})

async function mount() {
  const el = document.createElement('div')
  document.body.append(el)
  const app = createApp({ render: () => h(AdminConfigView) })
  app.component('RouterLink', RouterLink)
  app.mount(el)
  apps.push(app)
  await settle()
  await nextTick()
  return el
}

const q = (el, t) => el.querySelector(`[data-test="${t}"]`)
const qa = (el, t) => [...el.querySelectorAll(`[data-test="${t}"]`)]
const text = (el, t) => q(el, t)?.textContent.trim()

async function openCluster(el) {
  q(el, 'config-tab-cluster').click()
  await nextTick()
}

describe('fetchAdminCluster', () => {
  it('is the status, false when cluster mode is off, null once signed out', async () => {
    serve({ [`GET ${CLUSTER}`]: [[status(), 200], [{ error: 'Not Found' }, 404], [{ error: 'admin session required' }, 401]] })
    expect(await fetchAdminCluster()).toEqual(status())
    expect(await fetchAdminCluster()).toBe(false)
    expect(await fetchAdminCluster()).toBeNull()
  })

  it("says why it failed, in the server's words or its own", async () => {
    serve({ [`GET ${CLUSTER}`]: [[{ error: { message: 'The live instances could not be read', code: 503 } }, 503], [null, 500]] })
    await expect(fetchAdminCluster()).rejects.toThrow('The live instances could not be read')
    await expect(fetchAdminCluster()).rejects.toThrow('Failed to read cluster mode')
  })
})

describe('the Cluster mode tab', () => {
  it('renders this instance, the live instances and the settings from the data', async () => {
    timeFormat.value = TIME_FORMAT_24H
    serve({ [`GET ${CONFIGS}`]: [[{ configurations: blocks() }, 200]], [`GET ${CLUSTER}`]: [[status(), 200]] })
    const el = await mount()
    // Under General, after the app block, and in the phone's select too.
    const tabs = [...el.querySelectorAll('[role="tab"]')].map((t) => t.textContent.trim())
    expect(tabs).toEqual(['App', 'Cluster mode', 'SMTP', 'History'])
    expect([...q(el, 'config-tab-select').options].map((o) => o.value)).toEqual(['app', 'cluster', 'smtp', 'history'])
    expect([...q(el, 'config-tab-select').options][1].textContent).toBe('Cluster mode')
    await openCluster(el)

    expect(text(el, 'cluster-env')).toBe('Set with env vars on each instance, and never stored: AGENTRQ_CLUSTER_ENABLED, AGENTRQ_INSTANCE_ID, ' +
      'AGENTRQ_CLUSTER_UPSTREAM_ADDR, AGENTRQ_CLUSTER_INTERNAL_ADDR, AGENTRQ_CLUSTER_SECRET, AGENTRQ_CLUSTER_SECRET_PREVIOUS.')
    expect(text(el, 'cluster-self-id')).toBe('node-7')
    expect(text(el, 'cluster-self-node')).toBe('7, leased')
    expect(text(el, 'cluster-self-upstream')).toBe('10.0.0.1:8080')
    expect(text(el, 'cluster-self-internal')).toBe('10.0.0.1:9090')
    expect(text(el, 'cluster-self-started')).toBe(new Date('2026-12-15T09:00:00Z').toLocaleString([], { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23' }))

    expect(text(el, 'cluster-instance-count')).toBe('2')
    const rows = qa(el, 'cluster-instance')
    expect(rows.map((r) => [...r.querySelectorAll('td')].map((td) => td.textContent.trim()))).toEqual([
      ['node-7This one', '10.0.0.1:8080', 'Just now', 'Serving'],
      ['node-8', '10.0.0.2:8080', '2 s ago', 'Draining'],
    ])
    expect(rows[0].dataset.self).toBe('true')
    expect(rows[1].dataset.self).toBeUndefined()

    expect(text(el, 'cluster-setting-secret')).toBe('Set')
    expect(text(el, 'cluster-setting-secret-previous')).toBe('Not set')
    expect(text(el, 'cluster-setting-trusted-proxies')).toBe('10.0.0.9, 10.1.0.0/16')
    expect(['artifacts', 'skills', 'pano', 'hooks'].map((s) => text(el, `cluster-setting-store-${s}`))).toEqual(['S3', 'S3', 'S3', 'S3'])
    expect(el.textContent).toContain('Artifacts store')
  })

  it('has no input, no save and no cancel: it is read-only', async () => {
    serve({ [`GET ${CONFIGS}`]: [[{ configurations: blocks() }, 200]], [`GET ${CLUSTER}`]: [[status(), 200]] })
    const el = await mount()
    await openCluster(el)
    const panel = q(el, 'config-panel')
    expect(q(el, 'cluster-panel')).not.toBeNull()
    expect(panel.querySelectorAll('input, select, textarea, [contenteditable], [role="switch"]')).toHaveLength(0)
    expect(panel.querySelectorAll('button')).toHaveLength(0)
    expect(q(el, 'config-save')).toBeNull()
    expect(q(el, 'config-reset')).toBeNull()
    // Never an unsaved mark on its tab.
    expect(q(el, 'config-tab-cluster').textContent.trim()).toBe('Cluster mode')
  })

  it('shows a node set by idgen.node, none held, and no instances or proxies', async () => {
    const s = status()
    s.self.node = { number: 3, holder: 'h', pinned: true }
    const none = status()
    Object.assign(none, { now: '', instances: [] })
    none.self.node = null
    none.settings.trustedProxies = []
    none.settings.stores = [{ name: 'hooks', storage: 'local' }]
    serve({ [`GET ${CONFIGS}`]: [[{ configurations: blocks() }, 200], [{ configurations: blocks() }, 200]], [`GET ${CLUSTER}`]: [[s, 200], [none, 200]] })
    let el = await mount()
    await openCluster(el)
    expect(text(el, 'cluster-self-node')).toBe('3, set by idgen.node')

    el = await mount()
    await openCluster(el)
    expect(text(el, 'cluster-self-node')).toBe('Not held in the database')
    expect(text(el, 'cluster-instance-count')).toBe('0')
    expect(text(el, 'cluster-no-instances')).toBe('None. This instance has not joined the live list.')
    expect(text(el, 'cluster-setting-trusted-proxies')).toBe('None')
    // Named as stored when it is not S3, which cluster mode would refuse.
    expect(text(el, 'cluster-setting-store-hooks')).toBe('local')
  })

  it('is hidden, with no error, when cluster mode is off (404)', async () => {
    serve({ [`GET ${CONFIGS}`]: [[{ configurations: blocks() }, 200]], [`GET ${CLUSTER}`]: [[{ error: 'Not Found' }, 404]] })
    const el = await mount()
    expect(q(el, 'config-tab-cluster')).toBeNull()
    expect([...q(el, 'config-tab-select').options].map((o) => o.value)).toEqual(['app', 'smtp', 'history'])
    expect(q(el, 'config-error')).toBeNull()
    expect(q(el, 'cluster-panel')).toBeNull()
    expect(el.querySelector('[role="alert"]')).toBeNull()
  })

  it('says why it could not be read, and reads again', async () => {
    serve({
      [`GET ${CONFIGS}`]: [[{ configurations: blocks() }, 200]],
      [`GET ${CLUSTER}`]: [[{ error: { message: 'The live instances could not be read from the database. Try again in a moment.', code: 503 } }, 503], [status(), 200]],
    })
    const el = await mount()
    await openCluster(el)
    expect(text(el, 'cluster-error')).toContain('The live instances could not be read from the database.')
    expect(q(el, 'config-error')).toBeNull()
    q(el, 'cluster-retry').click()
    await settle()
    await nextTick()
    expect(q(el, 'cluster-error')).toBeNull()
    expect(text(el, 'cluster-self-id')).toBe('node-7')
  })
})

// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'
import { setActivePinia, createPinia } from 'pinia'

import { loginErrorMessage } from '../src/utils/loginRedirect'
import { routes, adminRoutes, clickOutside, createAuthGuard, createAgentRQApp } from '../src/app'
import { usePlatformStore } from '../src/stores/platformStore'
import { fetchUser as signedInUser, fetchMachines } from '../src/api'
import { startSentry } from '../src/utils/sentry'
import { sessionEnded } from '../src/utils/personState'
import { OWNER_KEY, SIGNED_IN_KEY } from '../src/composables/useForgetPerson'

// Who the factory's auth guard finds signed in, and Sentry's start, recorded.
vi.mock('../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  fetchUser: vi.fn(async () => null),
  fetchMachines: vi.fn(async () => ({ machines: [{ id: 'm1' }] })),
}))
vi.mock('../src/utils/sentry', () => ({ startSentry: vi.fn() }))

/** Flatten the route tree so nested paths can be asserted on directly. */
function flatten(list, parent = '') {
  return list.flatMap((route) => {
    const full = route.path.startsWith('/')
      ? route.path
      : `${parent.replace(/\/$/, '')}/${route.path}`
    return [full, ...flatten(route.children ?? [], full)]
  })
}

describe('routes', () => {
  // This is the parity contract: both builds mount this one table, so a route
  // that disappears here disappears from the desktop app too.
  it('covers every view the app can reach', () => {
    expect(flatten(routes)).toEqual([
      '/',
      '/analytics',
      '/workspaces/new',
      '/tasks/paused',
      '/tasks/:filter',
      '/tasks/:filter/:workspaceId/:taskId',
      '/tasks/:filter/:workspaceId/:taskId/instances',
      '/workspaces/:id',
      '/workspaces/:id/board',
      '/workspaces/:id/board/chat/:taskId',
      '/workspaces/:id/analytics',
      '/workspaces/:id/settings',
      '/workspaces/:id/settings/skills/:name',
      '/workspaces/:id/tasks/:taskId',
      '/workspaces/:id/tasks/:taskId/instances',
      '/workspaces/:id/tasks/new',
      '/workspaces/:id/tasks/:taskId/edit',
      '/kanban',
      '/kanban/chat/:workspaceId/:taskId',
      '/events',
      '/events/hooks',
      '/events/hooks/new',
      '/events/hooks/:id',
      '/events/:id',
      // Desktop-only in practice, but it lives in the one route table like
      // everything else — the desktop build mounts exactly this list.
      '/extensions',
      '/extensions/:name/:pageId',
      '/machines',
      '/machines/:id',
      '/pano',
      '/pano/chat/:workspaceId/:taskId',
      '/pano/new',
      '/pano/:id',
      '/pano/:docId/chat/:workspaceId/:taskId',
      '/settings',
      '/sessions/:id',
      // GitHub's return from installing the GitHub App.
      '/github/callback',
      // GitLab's return from approving the server's GitLab application.
      '/gitlab/callback',
      '/slack/callback',
      '/workflows',
      '/workflows/:id',
      '/login',
      '/signup',
      '/license-locked',
      '/:pathMatch(.*)*',
    ])
  })

  it('opens the Hooks tab at /events/hooks, not an event with the id "hooks"', () => {
    const router = createRouter({ history: createMemoryHistory(), routes })
    expect(router.resolve('/events/hooks').matched[0].path).toBe('/events/hooks')
    expect(router.resolve('/events/hooks/new').matched[0].path).toBe('/events/hooks/new')
    expect(router.resolve('/events/hooks/abc').matched[0].path).toBe('/events/hooks/:id')
    expect(router.resolve('/events/abc').matched[0].path).toBe('/events/:id')
  })

  it('opens the create form at /workspaces/new, not a workspace with the id "new"', () => {
    const router = createRouter({ history: createMemoryHistory(), routes })
    const resolved = router.resolve('/workspaces/new')
    expect(resolved.matched).toHaveLength(1)
    expect(resolved.matched[0].path).toBe('/workspaces/new')
    expect(router.resolve('/workspaces/abc').matched[0].path).toBe('/workspaces/:id')
  })

  // The locked page is shown while everything else is refused.
  it('marks only the login and sign-up routes and the locked page public', () => {
    const publicRoutes = routes.filter((r) => r.meta?.public).map((r) => r.path)
    expect(publicRoutes).toEqual(['/login', '/signup', '/license-locked'])
  })

  it('lazy-loads every view, so no route pulls its component into the entry chunk', () => {
    // A route with named views (the Pano's chat) lazy-loads each of them.
    for (const route of routes.filter((r) => !r.redirect)) {
      for (const component of Object.values(route.components ?? { default: route.component })) {
        expect(typeof component).toBe('function')
      }
    }
  })

  // Slower than everything else here by three orders of magnitude, and the
  // timeout is deliberate rather than generous: this resolves every view in
  // the application for real, and the work is Vite transforming each one's
  // whole dependency tree. At the default 5s it sat ~30ms under the limit on
  // an idle machine, so it did not fail because something broke — it failed
  // whenever the rest of the suite was competing for the same CPU, which is
  // most runs. A long-running test asking for the time it takes is honest;
  // one that passes only on an unloaded machine teaches people to ignore red.
  it('resolves every route component', async () => {
    // Actually invoking each loader is the point: a mistyped path in a dynamic
    // import is invisible until someone navigates there, and the desktop build
    // inherits the same table, so a break here breaks both apps.
    // An add-on's page loads once its add-on is on, as the page's own
    // component: every bundled add-on is on here.
    signedInUser.mockResolvedValue({ id: 'user-1', addons: ['teams'] })
    const loaders = []
    const collect = (list) => {
      for (const route of list) {
        const loader = route.meta?.addOn && !route.meta.public
          ? async () => ({ default: await route.component() })
          : route.component
        if (route.component) loaders.push([route.path, loader])
        for (const [name, component] of Object.entries(route.components ?? {})) {
          loaders.push([`${route.path} (${name})`, route.meta?.addOn ? async () => ({ default: await component() }) : component])
        }
        collect(route.children ?? [])
      }
    }
    collect(routes)

    // Concurrently, because these are independent imports and awaiting them
    // one at a time serialised every transform in the application. The path is
    // carried alongside so a failure still names the route that broke, which
    // is the whole value of the assertion.
    const resolved = await Promise.all(
      loaders.map(async ([path, loader]) => [path, await loader()])
    )

    // Every route in the table got a loader invoked, rather than most of them:
    // a route that somehow carries no component would otherwise be skipped
    // silently, and skipping is the one failure this test cannot report.
    // A route with named views (the Pano's chat) has a loader for each.
    const records = (list) => list.flatMap((route) => [route, ...records(route.children ?? [])])
    const extraViews = records(routes).filter((route) => route.components).reduce((n, route) => n + Object.keys(route.components).length - 1, 0)
    // A redirect has none: it is no page.
    expect(resolved.length).toBe(flatten(routes.filter((r) => !r.redirect)).length + extraViews)
    for (const [path, module] of resolved) {
      expect(module.default, `${path} resolved to a module with no default export`).toBeTruthy()
      // The last route is what an unknown address shows, as such a page does.
      if (path !== '/:pathMatch(.*)*') expect(module.default.name, `${path} resolved to the page of an add-on that is off`).not.toBe('NotFoundView')
    }
    signedInUser.mockResolvedValue(null)
  }, 30_000)
})

describe('createAuthGuard', () => {
  it('lets a public route through without asking who is signed in', async () => {
    const fetchUser = vi.fn()

    const destination = await createAuthGuard(fetchUser)({ meta: { public: true } })

    expect(fetchUser).not.toHaveBeenCalled()
    expect(destination).toBeUndefined()
  })

  it('allows a signed-in user through', async () => {
    const destination = await createAuthGuard(async () => ({ id: 'user-1' }))({ meta: {} })

    expect(destination).toBeUndefined()
  })

  it('shows the locked page while the license is locked, in its words', async () => {
    const { lockMessage } = await import('../src/utils/licenseLock')
    const destination = await createAuthGuard(async () => ({ id: 'user-1', license: { locked: true, message: 'Expired.' } }))({ meta: {} })
    expect(destination).toBe('/license-locked')
    expect(lockMessage.value).toBe('Expired.')
    expect(await createAuthGuard(async () => ({ id: 'user-1', license: { locked: false } }))({ meta: {} })).toBeUndefined()
  })

  it('redirects to login when there is no user', async () => {
    const destination = await createAuthGuard(async () => null)({ meta: {} })

    expect(destination).toBe('/login')
  })

  it('redirects to login when the lookup fails', async () => {
    // A network error means we cannot confirm the session, and an unconfirmed
    // session must not be treated as a valid one.
    const destination = await createAuthGuard(async () => {
      throw new Error('offline')
    })({ meta: {} })

    expect(destination).toBe('/login')
  })

  it('brings a person back to a connect they have to sign in to finish', async () => {
    const to = { meta: { resume: true }, fullPath: '/slack/callback?workspace=w&code=c&state=s' }
    const login = { path: '/login', query: { redirect_url: '/slack/callback?workspace=w&code=c&state=s' } }
    expect(await createAuthGuard(async () => null)(to)).toEqual(login)
    expect(await createAuthGuard(async () => { throw new Error('offline') })(to)).toEqual(login)
    for (const service of ['github', 'gitlab', 'slack']) {
      expect(routes.find((r) => r.path === `/${service}/callback`).meta.resume).toBe(true)
    }
  })

  it('says that the server cannot tell who is signed in, and keeps the way back', async () => {
    const guard = createAuthGuard(async () => { throw Object.assign(new Error('busy'), { status: 503 }) })

    expect(await guard({ meta: {}, fullPath: '/workspaces/x/tasks/y?tab=files' })).toEqual({
      path: '/login',
      query: { error: 'signInUnavailable', redirect_url: '/workspaces/x/tasks/y?tab=files' },
    })
    expect(loginErrorMessage('signInUnavailable')).toContain('You may still be signed in')
  })

  it('reports a signed-in user, and nobody else', async () => {
    const onSignedIn = vi.fn()

    await createAuthGuard(async () => null, onSignedIn)({ meta: {} })
    await createAuthGuard(vi.fn(), onSignedIn)({ meta: { public: true } })
    expect(onSignedIn).not.toHaveBeenCalled()

    await createAuthGuard(async () => ({ id: 'user-1' }), onSignedIn)({ meta: {} })
    expect(onSignedIn).toHaveBeenCalledOnce()
  })

  it('treats a route with no meta as protected', async () => {
    const destination = await createAuthGuard(async () => null)({ meta: {} })

    expect(destination).toBe('/login')
  })
})

describe('clickOutside directive', () => {
  let el

  beforeEach(() => {
    el = document.createElement('div')
    document.body.appendChild(el)
  })

  afterEach(() => {
    el.remove()
  })

  it('fires when the click lands outside the element', () => {
    const handler = vi.fn()
    clickOutside.mounted(el, { value: handler })

    const outside = document.createElement('button')
    document.body.appendChild(outside)
    outside.click()

    expect(handler).toHaveBeenCalledOnce()
    outside.remove()
  })

  it('stays quiet for a click on the element itself', () => {
    const handler = vi.fn()
    clickOutside.mounted(el, { value: handler })

    el.click()

    expect(handler).not.toHaveBeenCalled()
  })

  it('stays quiet for a click on a descendant', () => {
    // Without this, clicking anything inside an open dropdown would close it.
    const handler = vi.fn()
    const child = document.createElement('span')
    el.appendChild(child)
    clickOutside.mounted(el, { value: handler })

    child.click()

    expect(handler).not.toHaveBeenCalled()
  })

  it('stops listening once unmounted', () => {
    const handler = vi.fn()
    clickOutside.mounted(el, { value: handler })
    clickOutside.unmounted(el)

    const outside = document.createElement('button')
    document.body.appendChild(outside)
    outside.click()

    expect(handler).not.toHaveBeenCalled()
    outside.remove()
  })
})

describe('createAgentRQApp', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  it('builds an app wired to the shared route table', () => {
    const { app, router, pinia } = createAgentRQApp({ history: createMemoryHistory() })

    expect(app).toBeTruthy()
    expect(pinia).toBeTruthy()
    expect(router.getRoutes().length).toBeGreaterThanOrEqual(routes.length)
    expect(router.resolve('/login').matched).toHaveLength(1)
    expect(router.resolve('/workspaces/abc/board').matched).toHaveLength(2)
  })

  it('starts Sentry once, when someone is signed in', async () => {
    startSentry.mockClear()
    const { app, router } = createAgentRQApp({ history: createMemoryHistory() })

    signedInUser.mockResolvedValue(null)
    await router.push('/login')
    await router.push('/')
    expect(startSentry).not.toHaveBeenCalled()

    signedInUser.mockResolvedValue({ id: 'user-1' })
    await router.push('/kanban')
    await router.push('/events')
    expect(startSentry).toHaveBeenCalledOnce()
    expect(startSentry).toHaveBeenCalledWith(app)
    signedInUser.mockResolvedValue(null)
  })

  // An account with no machine can start no agent, so it arrives on Machines.
  it('opens Machines on arrival while the account has no machine', async () => {
    const { router } = createAgentRQApp({ history: createMemoryHistory() })
    signedInUser.mockResolvedValue({ id: 'user-1' })
    fetchMachines.mockResolvedValueOnce({ machines: [] })
    await router.push('/')
    expect(router.currentRoute.value.path).toBe('/machines')
    // Later, the home page is a choice, and is the tasks.
    await router.push('/')
    expect(router.currentRoute.value.path).toBe('/tasks/active')
    signedInUser.mockResolvedValue(null)
  })

  it('records who is signed in before their page draws, and leaves it when the server ends the session', async () => {
    localStorage.setItem('agentrq:side-panel', JSON.stringify({ width: 400, page: '/pano/x' }))
    const { router } = createAgentRQApp({ history: createMemoryHistory() })
    signedInUser.mockResolvedValue({ id: 'user-1' })
    await router.push('/events')
    expect(localStorage.getItem(OWNER_KEY)).toBe('user-1')

    sessionEnded()

    await vi.waitFor(() => expect(router.currentRoute.value.path).toBe('/login'))
    await vi.waitFor(() => expect(JSON.parse(localStorage.getItem('agentrq:side-panel'))).toEqual({ width: 400 }))
    expect(localStorage.getItem(SIGNED_IN_KEY)).toBeNull()
    signedInUser.mockResolvedValue(null)
  })

  it('keeps what the sign-in page says when a read ends after they signed out here, and empties the caches again', async () => {
    const { forgetPerson } = await import('../src/composables/useForgetPerson')
    const { onForgetPerson } = await import('../src/utils/personState')
    createAgentRQApp({ history: createMemoryHistory() })
    const reset = vi.fn()
    const stop = onForgetPerson(reset)
    await forgetPerson({ signedOut: true })
    const wiped = vi.fn(async () => true)
    vi.stubGlobal('caches', { delete: wiped, has: async () => false })
    sessionEnded()
    await vi.waitFor(() => expect(wiped).toHaveBeenCalledWith('api-cache'))
    expect(reset).not.toHaveBeenCalled()
    vi.unstubAllGlobals()
    stop()
  })

  it('stays on a public page when the server ends the session', async () => {
    const { router } = createAgentRQApp({ history: createMemoryHistory() })
    await router.push('/signup')
    const replace = vi.spyOn(router, 'replace')
    sessionEnded()
    await new Promise((r) => setTimeout(r, 0))
    expect(replace).not.toHaveBeenCalled()
  })

  it('leaves the page when another tab signs the person out', async () => {
    const { router } = createAgentRQApp({ history: createMemoryHistory() })
    signedInUser.mockResolvedValue({ id: 'user-1' })
    await router.push('/events')
    signedInUser.mockResolvedValue(null)

    window.dispatchEvent(new StorageEvent('storage', { key: SIGNED_IN_KEY, newValue: null }))

    await vi.waitFor(() => expect(router.currentRoute.value.path).toBe('/login'))
  })

  it('moves to the locked page when a call meets the lock, once', async () => {
    const { router } = createAgentRQApp({ history: createMemoryHistory() })
    await router.push('/login')
    window.dispatchEvent(new CustomEvent('agentrq:license-locked'))
    await vi.waitFor(() => expect(router.currentRoute.value.path).toBe('/license-locked'))
    const replace = vi.spyOn(router, 'replace')
    window.dispatchEvent(new CustomEvent('agentrq:license-locked'))
    expect(replace).not.toHaveBeenCalled()
  })

  // Where the admin saves the key that unlocks the server.
  it.each(['/admin/login', '/admin/config'])('leaves %s open when a call meets the lock, on screen or still opening', async (path) => {
    const history = createMemoryHistory()
    history.replace(path)
    const { router } = createAgentRQApp({ history })
    const replace = vi.spyOn(router, 'replace')
    window.dispatchEvent(new CustomEvent('agentrq:license-locked'))
    expect(router.currentRoute.value.matched).toHaveLength(0)
    expect(replace).not.toHaveBeenCalled()

    await router.push(path)
    window.dispatchEvent(new CustomEvent('agentrq:license-locked'))
    expect(replace).not.toHaveBeenCalled()
    expect(router.currentRoute.value.path).toBe(path)
  })

  it('records the platform it was created for', () => {
    const { pinia } = createAgentRQApp({ history: createMemoryHistory(), platform: 'desktop' })

    expect(usePlatformStore(pinia).isDesktop).toBe(true)
  })

  it("adds the operator's pages, public and lazy-loaded, in the web build only", async () => {
    expect(adminRoutes.map((r) => r.path)).toEqual(['/admin', '/admin/login', '/admin/hooks', '/admin/config', '/admin/maintenance', '/admin/admins', '/admin/setup'])
    expect(adminRoutes[0].redirect).toBe('/admin/hooks')
    for (const route of adminRoutes.slice(1)) {
      expect(route.meta.public).toBe(true)
      expect(await route.component()).toHaveProperty('default')
    }
    // The sign-in is the users' own login page, in its admin mode.
    expect(adminRoutes[1].props).toEqual({ admin: true })
    const web = createAgentRQApp({ history: createMemoryHistory() }).router
    const desktop = createAgentRQApp({ history: createMemoryHistory(), platform: 'desktop' }).router
    for (const path of ['/admin/login', '/admin/hooks']) {
      expect(web.resolve(path).meta.notFound).toBeUndefined()
      expect(desktop.resolve(path).meta.notFound).toBe(true)
    }
  })

  it('defaults to the web platform', () => {
    const { pinia } = createAgentRQApp({ history: createMemoryHistory() })

    expect(usePlatformStore(pinia).isWeb).toBe(true)
  })

  it('carries the shell OS through, so the app knows it owns the window chrome', () => {
    const { pinia } = createAgentRQApp({
      history: createMemoryHistory(),
      platform: 'desktop',
      os: 'darwin',
    })

    expect(usePlatformStore(pinia).isMacDesktop).toBe(true)
  })

  it('records no OS when none is given', () => {
    const { pinia } = createAgentRQApp({ history: createMemoryHistory(), platform: 'desktop' })

    expect(usePlatformStore(pinia).os).toBe('')
  })

  it('registers the click-outside directive globally', () => {
    const { app } = createAgentRQApp({ history: createMemoryHistory() })

    expect(app.directive('click-outside')).toBe(clickOutside)
  })

  it('returns the app unmounted, so a caller can set up before it renders', () => {
    const { app } = createAgentRQApp({ history: createMemoryHistory() })

    expect(app._container).toBeFalsy()
  })

  it('guards navigation to a protected route', async () => {
    // Exercises the real guard the factory installs, rather than a stand-in:
    // with no session, a protected route must land on /login.
    const { router } = createAgentRQApp({ history: createMemoryHistory() })
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(new Response(null, { status: 401 }))

    await router.push('/events')

    expect(router.currentRoute.value.path).toBe('/login')
    vi.restoreAllMocks()
  })
})

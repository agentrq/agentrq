// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The one place the AgentRQ application is assembled.
 *
 * Both bootstraps — the browser's `main.js` and the desktop renderer's — call
 * `createAgentRQApp` rather than wiring their own router. That is what keeps
 * the two builds at parity: there is a single route table, so a view added
 * here appears in the desktop app with no change on that side. The only things
 * a bootstrap decides for itself are the history mode and which platform it is.
 */
import { createApp } from 'vue'
import { createPinia } from 'pinia'
import { createRouter } from 'vue-router'

import './style.css'
import '@fontsource-variable/inter'

import App from './App.vue'
import { BASE_PATH, fetchUser, forgetUser } from './api'
import { alreadySignedOut, forgetPerson, noteSignedIn, watchOtherTabs } from './composables/useForgetPerson'
import { reopenStreams } from './useEventBus'
import { leaveLostAccount, sayLostAccount } from './composables/useLostAccount'
import { forgetPersonState, onSessionEnded, personEpoch } from './utils/personState'
import { usePlatformStore } from './stores/platformStore'
import { firstMachineLanding } from './composables/useFirstMachine'
import { onAdminPage } from './utils/adminPages'
import { SIGN_IN_UNAVAILABLE } from './utils/loginRedirect'
import { maintenance } from './utils/maintenance'
import { LOCKED_EVENT, LOCKED_PATH, lockMessage } from './utils/licenseLock'
import { NO_ACCOUNT_EVENT, noAccount, noteNoAccount, openWithNoAccount } from './utils/noAccount'
import { CLOSED_EVENT, accountNoter, closedAccount, noteAccount, openWhileClosed } from './utils/closedAccount'
import { startSentry } from './utils/sentry'
import { adminPageRoutes } from './addons'
import { pageModeRoutes } from './pageModes'
import { shellPageRoutes, shellParts } from './shellParts'
import { tasksHome } from './composables/useTaskView'

// The pages opened most, which the web app also fetches ahead once it is idle
// (main.js), so the first click on one does not wait for its file.
const TaskListView = () => import('./views/TaskListView.vue')
const TaskDetailView = () => import('./views/TaskDetailView.vue')
export const mainPages = [TaskListView, TaskDetailView]

// The Pano's board, shared by its two routes below.
const PanoView = () => import('./views/PanoView.vue')
// The Kanban board, shared by its two routes below.
const KanbanView = () => import('./views/KanbanView.vue')
// A workspace's board, shared by its two routes below.
const KanbanBoardView = () => import('./views/KanbanBoardView.vue')

// `meta.remount` marks a page that reads its params once, in setup. Vue Router
// reuses the mounted page when only the params change, so without a fresh
// instance /events/a → /events/b keeps drawing a — see `pageKey`.
export const routes = [
  // Home is the Tasks page: see homeLanding.
  { path: '/', component: TaskListView },
  { path: '/analytics', component: () => import('./views/AnalyticsView.vue') },
  // Ranked above /workspaces/:id by the router, since a static segment wins.
  { path: '/workspaces/new', component: () => import('./views/WorkspaceFormView.vue') },
  // An account's paused work, ranked above the lists by its static segment.
  // An add-on links here: addon.PausedWorkPath.
  { path: '/tasks/paused', component: () => import('./views/PausedWorkView.vue') },
  {
    path: '/tasks/:filter',
    component: TaskListView,
    children: [
      { path: ':workspaceId/:taskId', component: TaskDetailView },
      { path: ':workspaceId/:taskId/instances', component: () => import('./views/ScheduledTaskInstancesView.vue') }
    ]
  },
  {
    path: '/workspaces/:id',
    component: () => import('./views/WorkspaceDetailView.vue'),
    children: [
      { path: 'board', component: KanbanBoardView },
      // A card opened beside the board, as on /kanban below.
      { path: 'board/chat/:taskId', components: { default: KanbanBoardView, chat: TaskDetailView } },
      { path: 'analytics', component: () => import('./views/WorkspaceAnalyticsView.vue') },
      { path: 'settings', component: () => import('./views/WorkspaceSettingsView.vue') },
      // One skill, drawn by the settings screen in place of its Skills tab.
      { path: 'settings/skills/:name', component: () => import('./views/WorkspaceSettingsView.vue') },
      { path: 'tasks/:taskId', component: TaskDetailView },
      { path: 'tasks/:taskId/instances', component: () => import('./views/ScheduledTaskInstancesView.vue') }
    ]
  },
  { path: '/workspaces/:id/tasks/new', component: () => import('./views/TaskFormView.vue'), meta: { remount: true } },
  { path: '/workspaces/:id/tasks/:taskId/edit', component: () => import('./views/TaskFormView.vue'), meta: { remount: true } },

  // Every workspace's tasks as one board: the workspace board, with no workspace.
  { path: '/kanban', component: KanbanView },
  // A card opened beside the board on a large screen, in the Pano's chat
  // column (App.vue's `chat` view). One KanbanView for both, so opening a
  // card does not reload the board.
  { path: '/kanban/chat/:workspaceId/:taskId', components: { default: KanbanView, chat: TaskDetailView } },

  { path: '/events', component: () => import('./views/EventsView.vue') },
  // The Hooks tab, ranked above an event's own page by its static segment.
  { path: '/events/hooks', component: () => import('./views/HooksView.vue') },
  { path: '/events/hooks/new', component: () => import('./views/HookNewView.vue') },
  { path: '/events/hooks/:id', component: () => import('./views/HookRegistrationView.vue'), meta: { remount: true } },
  { path: '/events/:id', component: () => import('./views/EventDetailView.vue'), meta: { remount: true } },

  // Desktop-only in practice — the view renders nothing without the bridge, and
  // the sidebar entry is hidden in the browser. The route lives here all the
  // same, because this is the only route table and the desktop build mounts it.
  { path: '/extensions', component: () => import('./desktop/ExtensionsView.vue') },
  // A page an extension contributed. Addressed by owner and id, which is what
  // the `ui` registry's owner scope already guarantees is unique.
  { path: '/extensions/:name/:pageId', component: () => import('./desktop/ExtensionPageView.vue') },

  // Machines belong to the account rather than to a workspace, which is why
  // these sit beside /events rather than under /workspaces/:id.
  { path: '/machines', component: () => import('./views/MachinesView.vue') },
  { path: '/machines/:id', component: () => import('./views/MachineDetailView.vue'), meta: { remount: true } },

  // The Pano belongs to the account: every workspace writes to it. "new" is
  // the editor for a doc not written yet, ranked above the doc's own page.
  { path: '/pano', component: PanoView },
  // A chat with the supervisor, started from the board's chat box: the board,
  // and the chat in a card of its own beside it (App.vue's `chat` view). One
  // PanoView for both, so opening a chat does not reload the board.
  { path: '/pano/chat/:workspaceId/:taskId', components: { default: PanoView, chat: TaskDetailView } },
  { path: '/pano/new', component: () => import('./views/PanoDocView.vue'), meta: { remount: true } },
  { path: '/pano/:id', component: () => import('./views/PanoDocView.vue'), meta: { remount: true } },
  // A task assigned on a doc, opened beside it on a large screen. Keyed by the
  // doc, not the path, so opening a task does not rebuild the doc. `docId`,
  // not `id`: the task view reads `id` as a workspace.
  { path: '/pano/:docId/chat/:workspaceId/:taskId', components: { default: () => import('./views/PanoDocView.vue'), chat: TaskDetailView },
    meta: { remount: true, remountKey: (r) => `/pano/${r.params.docId}` } },

  // The shell parts' own pages (shellParts.js), such as a team's and its
  // invitation link.
  ...shellPageRoutes(),
  // The account's own settings (?tab=), which hold in every workspace.
  { path: '/settings', component: () => import('./views/AccountSettingsView.vue') },

  // A session's terminal. Addressed by session rather than by machine: a
  // session is what a person is watching, and it outlives the page they
  // reached it from.
  { path: '/sessions/:id', component: () => import('./views/SessionTerminalView.vue'), meta: { remount: true } },

  // GitHub's return from installing the GitHub App, for private skill imports.
  // `meta.resume`: someone who has to sign in first comes back to it after, as
  // the browser a connect returns to may not be the one it started in.
  { path: '/github/callback', component: () => import('./views/GitHubCallbackView.vue'), meta: { resume: true } },
  { path: '/gitlab/callback', component: () => import('./views/GitLabCallbackView.vue'), meta: { resume: true } },
  { path: '/slack/callback', component: () => import('./views/SlackCallbackView.vue'), meta: { resume: true } },
  { path: '/workflows', component: () => import('./views/WorkflowsView.vue') },
  { path: '/workflows/:id', component: () => import('./views/WorkflowDetailView.vue'), meta: { remount: true } },

  { path: '/login', component: () => import('./views/LoginView.vue'), meta: { public: true, signedOut: true } },
  { path: '/signup', component: () => import('./views/LoginView.vue'), props: { signUp: true }, meta: { public: true, signedOut: true } },
  // Public, so the guard lets it through while everything else is refused.
  { path: LOCKED_PATH, component: () => import('./views/LicenseLockedView.vue'), meta: { public: true, signedOut: true } },

  // Every other address. The router ranks it below any path that fits, so a
  // page added elsewhere is not shadowed; `meta.notFound` tells it from a page.
  { path: '/:pathMatch(.*)*', component: () => import('./views/NotFoundView.vue'), meta: { notFound: true } }
]

// The pages a page mode shows too, under its prefix: the same page, of its
// work, such as a team's shared work under /teams/<teamId>. Of a workspace's
// pages only its task, which the mode's board opens. Then the mode's own
// pages, such as a team's Skills. While a mode's add-on is off they show the
// not-found page, as an unknown path does.
routes.push(...pageModeRoutes(routes))

/**
 * The operator's pages, in the web build only. Public to the user guard: they
 * sign in with the root access token or the admins' OIDC provider, as an
 * admin session of their own.
 */
export const adminRoutes = [
  { path: '/admin', redirect: '/admin/hooks' },
  { path: '/admin/login', component: () => import('./views/LoginView.vue'), props: { admin: true }, meta: { public: true } },
  { path: '/admin/hooks', component: () => import('./views/AdminHooksView.vue'), meta: { public: true } },
  { path: '/admin/config', component: () => import('./views/AdminConfigView.vue'), meta: { public: true } },
  { path: '/admin/maintenance', component: () => import('./views/AdminMaintenanceView.vue'), meta: { public: true } },
  { path: '/admin/admins', component: () => import('./views/AdminUsersView.vue'), meta: { public: true } },
  { path: '/admin/setup', component: () => import('./views/AdminSetupView.vue'), meta: { public: true } },
  // Last: an add-on's page never takes one of these over.
  ...adminPageRoutes(),
]

/**
 * Global `v-click-outside` directive: calls the bound handler when a click
 * lands anywhere that is not the element or one of its descendants.
 */
export const clickOutside = {
  mounted(el, binding) {
    el._clickOutside = (event) => {
      if (!(el === event.target || el.contains(event.target))) {
        binding.value(event)
      }
    }
    document.body.addEventListener('click', el._clickOutside)
  },
  unmounted(el) {
    document.body.removeEventListener('click', el._clickOutside)
  },
}

/** The home page opens the tasks, on the board or the list as they were last looked at. */
export function homeLanding(to) {
  return to.path === '/' ? { path: tasksHome(), query: to.query, replace: true } : undefined
}

/** How long after a refusal read as open the user is read again. */
export const CLOSED_RECHECK_MS = 10_000

/**
 * Navigation guard: every route except those marked `meta.public` requires a
 * signed-in user.
 *
 * A failed lookup is treated the same as no user — if we cannot confirm who is
 * signed in, the login page is the safe destination. A 503 is a server that
 * cannot tell right now: the page says so, and keeps where they were going.
 * Except while the account is closed, when the user is read at every page:
 * then only a 401 signs them out, and a failed read keeps what was last heard.
 *
 * `fetchUserFn` is a parameter so the guard can be tested without a network.
 */
export function createAuthGuard(fetchUserFn = fetchUser, onSignedIn = () => {}) {
  // The navigation the user was last read for, by where it first led.
  let readFor = null
  return async function authGuard(to, from) {
    if (to.meta.public) return
    // A sign-in leaves a public page without a reload, perhaps as someone else.
    // A guard sending it on, as from the home page to the tasks, is no other.
    const sentOn = !!to.redirectedFrom && to.redirectedFrom === readFor
    if (from?.meta.public && !sentOn) forgetUser()
    readFor = to.redirectedFrom || to

    const signIn = to.meta.resume ? { path: '/login', query: { redirect_url: BASE_PATH + to.fullPath } } : '/login'
    try {
      // A closed account may be open by now, and somebody with none may have
      // one: asked again, not remembered.
      const closed = closedAccount.value
      const none = noAccount.value
      const since = personEpoch()
      if (closed || none) forgetUser()
      // A read that fails, as over a network drop, is no sign-out: a 401 is none.
      const user = await fetchUserFn().catch((err) => {
        // Nor is the closing of a person who left while it was read.
        if (!(closed || none) || since !== personEpoch()) throw err
        return none ? { noAccount: none } : { closed }
      })
      // Off an account they may no longer work on, on to their own.
      if (!user) return (await leaveLostAccount()) ? false : signIn
      sayLostAccount()
      if (user.license?.locked) {
        lockMessage.value = user.license.message
        return LOCKED_PATH
      }
      noteNoAccount(user.noAccount)
      if (user.noAccount) {
        if (!openWithNoAccount(to.path, user.noAccount.pages)) return user.noAccount.pages[0]
        return
      }
      noteAccount(user.closed)
      if (user.closed && !openWhileClosed(to.path, user.closed.pages)) return user.closed.pages[0]
    } catch (err) {
      // The maintenance page lies over this one, which opens afresh after it.
      if (maintenance.value) return
      if (await leaveLostAccount()) return false
      if (err?.status !== 503) return signIn
      return { path: '/login', query: { error: SIGN_IN_UNAVAILABLE, redirect_url: BASE_PATH + to.fullPath } }
    }
    onSignedIn()
  }
}

/**
 * Assemble the application.
 *
 * @param {object} options
 * @param {import('vue-router').RouterHistory} options.history
 *        `createWebHistory` in both builds today — the desktop app is served
 *        from the root of its own origin, so it needs no hash fallback.
 * @param {'web'|'desktop'} [options.platform]
 *        Recorded in the platform store, which is the seam components use to
 *        offer a desktop-only affordance without forking.
 * @param {string} [options.os]
 *        `process.platform` from the desktop shell. Only macOS behaves
 *        differently — it hides the title bar, leaving the page to draw the
 *        window's drag handle — and the browser has no use for it at all.
 * @returns {{ app: import('vue').App, router: import('vue-router').Router, pinia: import('pinia').Pinia }}
 *          Unmounted, so the caller can do platform-specific setup first.
 */
export function createAgentRQApp({ history, platform = 'web', os = '' } = {}) {
  const router = createRouter({ history, routes: platform === 'web' ? [...routes, ...adminRoutes] : routes })
  // Sentry starts once someone is signed in, as only their errors are
  // reported; off, the server answers null and no SDK is loaded.
  let sentryStarted = false
  // Whatever another person left in this browser goes before a page draws. A
  // stream another tab still holds is of their session, so it is reopened.
  const readUser = async () => {
    // Asked around the read alone: noting a sign-in over somebody else forgets
    // them, which is no reason to drop what this read says of its own person.
    const since = personEpoch()
    const read = await fetchUser()
    const user = read && since !== personEpoch() ? { ...read, closed: undefined, noAccount: undefined } : read
    if (user) await noteSignedIn(user, { onOtherPerson: reopenStreams })
    return user
  }
  // Off a signed-out person's page. A public one, or the page still being
  // loaded, is left to itself: it asks for a sign-in if it needs one.
  const leave = async () => {
    const page = router.currentRoute.value
    if (page.matched.length && !page.meta.public) await router.replace('/login')
  }
  onSessionEnded(async () => {
    try {
      await leave()
    } finally {
      // A read still out when they signed out here: what the sign-in page now
      // says is not theirs. What another such read left in a cache is.
      if (!alreadySignedOut()) forgetPersonState()
      await forgetPerson()
    }
  })
  watchOtherTabs(leave)
  // Off a page a closed account cannot use, to the add-on's.
  const leaveClosed = () => {
    const page = router.currentRoute.value
    if (!closedAccount.value || page.meta.public || onAdminPage(router)) return
    // With no account, what is remembered of a closed one says nothing.
    if (noAccount.value) return
    const { pages } = closedAccount.value
    if (!openWhileClosed(page.path, pages)) router.replace(pages[0])
  }
  // The same for somebody with no account.
  const leaveWithNoAccount = () => {
    const page = router.currentRoute.value
    if (!noAccount.value || page.meta.public || onAdminPage(router)) return
    const { pages } = noAccount.value
    if (!openWithNoAccount(page.path, pages)) router.replace(pages[0])
  }
  // Ahead of the guards, so a refusal met while a page is opened is left to
  // them, and to afterEach for one met past them.
  let opening = false
  router.beforeEach(() => { opening = true })
  router.afterEach(() => {
    opening = false
    leaveClosed()
    leaveWithNoAccount()
  })
  router.beforeEach(createAuthGuard(readUser, () => {
    if (!sentryStarted) {
      sentryStarted = true
      startSentry(app)
    }
  }))
  // Where a shell part sends a page instead, such as the home page in team
  // mode to the team's tasks.
  for (const part of shellParts()) {
    if (part.landing) router.beforeEach((to, from) => part.landing(to, from))
  }
  // An account with no machine can start no agent, so it arrives on Machines,
  // open on the install steps, rather than on tasks nothing can run.
  router.beforeEach((to, from) => firstMachineLanding(to, from))
  // Last, so what is said of the home page above is said first.
  router.beforeEach(homeLanding)
  // Each page opened, as a shell part keeps it: where the Me | Team switch
  // returns to a mode with no page like the one on screen.
  router.afterEach((to, _from, failure) => {
    if (failure) return
    for (const part of shellParts()) part.visited?.(to)
  })

  // A call refused by the lock mid-session: the locked page, from any other
  // but the admin's, where a new key is saved.
  window.addEventListener(LOCKED_EVENT, () => {
    if (router.currentRoute.value.path !== LOCKED_PATH && !onAdminPage(router)) router.replace(LOCKED_PATH)
  })

  let recheck = null
  /** The signed-in user read anew, with `note` to record what they say; null if unread. */
  const readAgain = async () => {
    forgetUser()
    const note = accountNoter()
    const user = await fetchUser().catch(() => null)
    return user && { closed: user.closed, note }
  }

  // The account closed while a page was on screen.
  window.addEventListener(CLOSED_EVENT, async () => {
    if (opening) return
    // A refusal names one page; the signed-in user names them all.
    const user = await readAgain()
    if (user?.closed) user.note(user.closed)
    // Refused, and yet read as open: another server of the deployment may not
    // have heard. Asked again later, or the shell would load at once to be
    // refused again, for as long as they disagree.
    else if (user) {
      recheck ??= setTimeout(async () => {
        recheck = null
        const later = await readAgain()
        if (later) later.note(later.closed)
      }, CLOSED_RECHECK_MS)
    }
    leaveClosed()
  })

  // Refused as somebody with no account while a page was on screen, or while
  // it was opened beside the first read. Read again: that names the pages.
  let reading = false
  window.addEventListener(NO_ACCOUNT_EVENT, async () => {
    if (reading) return
    reading = true
    try {
      const since = personEpoch()
      forgetUser()
      const user = await fetchUser().catch(() => null)
      if (!user?.noAccount || since !== personEpoch()) return
      noteNoAccount(user.noAccount)
      if (!opening) leaveWithNoAccount()
    } finally {
      reading = false
    }
  })

  const pinia = createPinia()
  const app = createApp(App)

  app.directive('click-outside', clickOutside)
  app.use(pinia)
  app.use(router)

  // Passing the pinia instance explicitly: this runs before mount, so there is
  // no active instance for the store to infer.
  usePlatformStore(pinia).setPlatform(platform, os)

  return { app, router, pinia }
}

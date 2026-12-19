// Copyright 2026 Contextual, Inc. https://agentrq.com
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
import { fetchUser } from './api'
import { usePlatformStore } from './stores/platformStore'
import { rememberedTeam } from './stores/teamStore'
import { rememberPage, teamLanding } from './composables/useTeamMode'
import { firstMachineLanding } from './composables/useFirstMachine'
import { LOCKED_EVENT, LOCKED_PATH, lockMessage } from './utils/licenseLock'
import { startSentry } from './utils/sentry'
import { teamPageRoutes } from './addons'

// The pages opened most, which the web app also fetches ahead once it is idle
// (main.js), so the first click on one does not wait for its file.
const WorkspaceView = () => import('./views/WorkspaceView.vue')
const TaskListView = () => import('./views/TaskListView.vue')
const TaskDetailView = () => import('./views/TaskDetailView.vue')
export const mainPages = [WorkspaceView, TaskListView, TaskDetailView]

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
  { path: '/', component: WorkspaceView },
  // Ranked above /workspaces/:id by the router, since a static segment wins.
  { path: '/workspaces/new', component: () => import('./views/WorkspaceFormView.vue') },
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

  // Teams. A team's pages are under /teams/<teamId>: those it shares with Me
  // (TEAM_PAGES below) show its work read-only; see useTeamMode. It is managed
  // on its settings page. Creating one, and the invitations addressed to you,
  // need none.
  { path: '/team/new', component: () => import('./views/TeamNewView.vue') },
  { path: '/teams/:teamId', redirect: (to) => `${to.path}/tasks/active` },
  // A team's analytics, or one team workspace's (?workspace=).
  { path: '/teams/:teamId/analytics', component: () => import('./views/TeamAnalyticsView.vue') },
  // The Pano docs members shared with the team, and one of them, read-only.
  // Not a team's mirror of /pano: that board and its docs are your own, to write.
  { path: '/teams/:teamId/pano', component: () => import('./views/TeamPanoView.vue') },
  { path: '/teams/:teamId/pano/:docId', component: () => import('./views/TeamPanoDocView.vue'), meta: { remount: true } },
  // A team's settings (?tab=).
  { path: '/teams/:teamId/settings', component: () => import('./views/TeamSettingsView.vue') },
  // A team workspace's settings (?tab=general|git): any member's to change.
  { path: '/teams/:teamId/team-workspaces/:teamWorkspaceId/settings', component: () => import('./views/TeamWorkspaceSettingsView.vue'), meta: { remount: true } },
  { path: '/invitations', component: () => import('./views/InvitationsView.vue') },
  // The account's own settings (?tab=), which hold in every workspace.
  { path: '/settings', component: () => import('./views/AccountSettingsView.vue') },
  // An invitation link. Public, because it may be opened signed out: the page
  // itself offers the sign-in, and comes back here after it.
  { path: '/invite', component: () => import('./views/InvitationAcceptView.vue'), meta: { public: true } },

  // A session's terminal. Addressed by session rather than by machine: a
  // session is what a person is watching, and it outlives the page they
  // reached it from.
  { path: '/sessions/:id', component: () => import('./views/SessionTerminalView.vue'), meta: { remount: true } },

  // GitHub's return from installing the GitHub App, for private skill imports.
  { path: '/github/callback', component: () => import('./views/GitHubCallbackView.vue') },
  { path: '/gitlab/callback', component: () => import('./views/GitLabCallbackView.vue') },
  { path: '/workflows', component: () => import('./views/WorkflowsView.vue') },
  { path: '/workflows/:id', component: () => import('./views/WorkflowDetailView.vue'), meta: { remount: true } },

  { path: '/login', component: () => import('./views/LoginView.vue'), meta: { public: true } },
  { path: '/signup', component: () => import('./views/LoginView.vue'), props: { signUp: true }, meta: { public: true } },
  // Public, so the guard lets it through while everything else is refused.
  { path: LOCKED_PATH, component: () => import('./views/LicenseLockedView.vue'), meta: { public: true } }
]

// The pages a team shows too, under /teams/<teamId>: the same page, of the
// team's shared work. Of a workspace's pages only its task, which the team's
// board opens.
const TEAM_PAGES = ['/tasks/:filter', '/workspaces/:id', '/kanban', '/kanban/chat/:workspaceId/:taskId']
// A team workspace's skills. Only a team has a Skills page: your own skills
// are reached from each workspace, on its Skills tab.
const TEAM_ONLY_PAGES = [
  { path: '/skills', component: () => import('./views/SkillsView.vue') },
  { path: '/skills/:name', component: () => import('./views/SkillsView.vue'), meta: { remount: true } },
]
routes.push(...[...routes.filter((r) => TEAM_PAGES.includes(r.path)), ...TEAM_ONLY_PAGES].map((r) => ({
  ...r,
  path: `/teams/:teamId${r.path}`,
  ...(r.path === '/workspaces/:id' && { children: r.children.filter((c) => c.path === 'tasks/:taskId') }),
})))
// The add-ons' team pages, each of any add-on the bundle holds: one that is
// off draws nothing there, as an unknown path.
routes.push(...teamPageRoutes())

/**
 * The operator's pages, in the web build only. Public to the user guard: they
 * sign in with the root access token, as an admin session of their own.
 */
export const adminRoutes = [
  { path: '/admin', redirect: '/admin/stats' },
  { path: '/admin/login', component: () => import('./views/LoginView.vue'), props: { admin: true }, meta: { public: true } },
  { path: '/admin/stats', component: () => import('./views/AdminStatsView.vue'), meta: { public: true } },
  { path: '/admin/hooks', component: () => import('./views/AdminHooksView.vue'), meta: { public: true } },
  { path: '/admin/config', component: () => import('./views/AdminConfigView.vue'), meta: { public: true } },
  { path: '/admin/setup', component: () => import('./views/AdminSetupView.vue'), meta: { public: true } }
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

/**
 * Navigation guard: every route except those marked `meta.public` requires a
 * signed-in user.
 *
 * A failed lookup is treated the same as no user — if we cannot confirm who is
 * signed in, the login page is the safe destination.
 *
 * `fetchUserFn` is a parameter so the guard can be tested without a network.
 */
export function createAuthGuard(fetchUserFn = fetchUser, onSignedIn = () => {}) {
  return async function authGuard(to) {
    if (to.meta.public) return

    try {
      const user = await fetchUserFn()
      if (!user) return '/login'
      if (user.license?.locked) {
        lockMessage.value = user.license.message
        return LOCKED_PATH
      }
    } catch {
      return '/login'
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
  router.beforeEach(createAuthGuard(fetchUser, () => {
    if (!sentryStarted) {
      sentryStarted = true
      startSentry(app)
    }
  }))
  // The home page in team mode is the team's tasks, and the first page opened
  // follows the Me | Team switch's last choice in this browser.
  router.beforeEach((to, from) => teamLanding(to, from, rememberedTeam()))
  // An account with no machine can start no agent, so it arrives on Machines,
  // open on the install steps, rather than on workspaces none of which can run.
  router.beforeEach((to, from) => firstMachineLanding(to, from))
  // Where the switch returns to a mode with no page like the one on screen.
  router.afterEach((to, _from, failure) => { if (!failure) rememberPage(to) })

  // A call refused by the lock mid-session: the locked page, from any other.
  window.addEventListener(LOCKED_EVENT, () => {
    if (router.currentRoute.value.path !== LOCKED_PATH) router.replace(LOCKED_PATH)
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

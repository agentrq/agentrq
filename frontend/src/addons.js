// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The add-ons the app knows: this repository's (addons/index.js) and another
 * repository's (addons/external.js, untracked, and absent unless a build
 * writes it: the glob then finds nothing). The server says which are on, in
 * the signed-in user's `addons`, and only those show.
 *
 * An add-on is `{ name, ...slots }`, `name` the server add-on's. Every slot
 * is optional, and core reads each only here, merged across the add-ons that
 * are on, so a caller never checks for one:
 *
 * - `workspaceSettingsTabs`: `[{ id, label, icon, component, after?, keepId? }]`,
 *   drawn in a workspace's settings with `workspaceId` and `isFork`, after
 *   the built-in tab `after` names or else after every built-in one. Its
 *   `changed` event re-reads the workspace, for a change to what the
 *   workspace's answer holds. In `?tab=` it is `addon-<name>-<id>`, or its
 *   own `id` with `keepId`, for a tab people have links to: no built-in
 *   tab, nor another add-on's, may have that id.
 * - `accountSettingsTabs`: `[{ id, label, icon, component, after? }]`, drawn
 *   in the account's settings, after the built-in tab `after` names or else
 *   after every built-in one, the Danger Zone always last. In `?tab=` it is
 *   `addon-<name>-<id>`.
 * - `notificationSettings`: a component drawn in the account's settings, under
 *   Notifications, after the built-in email switch: for a setting that belongs
 *   there, where a tab of its own would hide it.
 * - `keptAtDeletion`: one sentence, about what the add-on still keeps once an
 *   account, or everything it holds, is deleted. Wherever a person is asked to
 *   confirm such a deletion reads it (see `keptAtDeletion`).
 * - `deletionDialog`: a component drawn in the place of the dialog that
 *   confirms the deletion of the person's account, for an add-on with a
 *   gentler way out to offer beside it. It has DeleteModal's `show`, `title`,
 *   `confirmText` and `confirmLabel`, its default slot (what is deleted) and
 *   its `close` and `confirm` events, and deletes only through `confirm`. One
 *   add-on's alone: a second's is not drawn.
 * - `api`: `{ name: fn }`, the REST calls its WebMCP tools make; WebMCP gets
 *   them beside src/api.js's, and its tools mirror them as core's mirror
 *   api.js (test/webmcpTools.test.js).
 * - `pages`: top-level route records, such as `/team/new`. Registered for
 *   every add-on the bundle holds: while the add-on is off, a page of it
 *   shows the not-found page, as an unknown path does. One with `meta.public`
 *   renders signed out, without asking whether the add-on is on, so the page
 *   tells an add-on that is off by its own reads, such as an invitation's
 *   preview answering 404. A page's `meta.addOn` is the add-on's name unless the page
 *   names another, as a page an add-on registers for another does (see
 *   `whileOn` in src/addOnRegistry.js).
 * - `shell`: `{ switcher, landing, visited, signedIn, signInPaths }`, its part
 *   of the app's shell, see src/shellParts.js: shown, and its guards run,
 *   only while it is on.
 * - `pageModes`: the page modes it brings, see src/pageModes.js. Registered
 *   for every add-on the bundle holds: while it is off, a page under a mode
 *   of it shows what an unknown path does, and the shell draws none of the
 *   mode's parts.
 * - `agentText(answer, key)`: the text a workspace's agent gets for `key`
 *   ('mission' or 'selfLearningLoopNote') in place of its own, read from the
 *   workspace's answer, or null; see `agentTextOf`.
 * - `workspaceTextNotices`: components drawn under a workspace's mission and
 *   self-learning strategy in its settings, given `workspace` and `field`
 *   (one of those keys); a `copy` event puts its text in the field.
 * - `skillGroups`: `[{ name, load, shown, component, cardAction, commands,
 *   events }]`, skills a workspace reaches besides its own: `load(workspaceId)`
 *   reads the group (null when it cannot be); `shown(group)` says whether
 *   the workspace's Skills tab draws it, as `component` (given `workspaceId`
 *   and `group`; `update` replaces the group, `changed` reads every list
 *   again) above "Your skills", with `cardAction` (given `workspaceId`,
 *   `skill`, `group`; `changed` too) on each of the workspace's own skills;
 *   `commands(group)` gives its entries in the slash menu (`icon`,
 *   `iconLabel` mark one); a live event whose type matches `events` reads
 *   every list again.
 * - `memorySources`: `[{ component, names, read }]`, whose memory a
 *   workspace's memory page reads besides its own: `component`, given
 *   `workspaceId` and `v-model:source` ('' for the workspace's own), picks
 *   one; `names(workspaceId, source)` lists its memories and
 *   `read(workspaceId, source, name)` reads one, as the workspace's own are.
 * - `panoDocParts`: components drawn on a Pano doc's page, below its
 *   details, given `doc`.
 * - `pausedWorkParts`: components drawn at the end of the paused work page,
 *   each with its own heading and reads, for what else somebody who left the
 *   account may still reach. Who that is: `leftUserIds` of `fetchPausedWork`.
 * - `signIn`: `{ offered, component }`, its ways to sign in, on the login and
 *   sign-up pages and never the admins': `offered(config)` says whether it
 *   has any now, from the server's answer to GET /auth/config, since nobody
 *   is signed in to ask which add-ons are on; `component` draws its buttons
 *   after the login page's own, given `config`, `redirect` (where to go after,
 *   checked, or null), `region` (the id signed up in, or undefined) and
 *   `signUp`.
 * - `signUpNote`: a component drawn on those pages under the buttons and the
 *   terms, where going on may create an account, for a line on what that
 *   means. It is no way to sign in. Drawn whether the add-on is on or off, as
 *   nobody is signed in to ask: it asks the add-on's PublicRoutes itself, and
 *   draws nothing unless they say so.
 * - `adminConfig`: `{ features, titles, order, sections, help, lists,
 *   callbacks }` for the server config's blocks: `features` are listed under
 *   Features, `titles[block]` names a block whose key does not read as a name,
 *   `order[block]` its settings in the order to show them, any other last,
 *   `sections[block]` is `{ off, sections: [{ title, help, more?, keys }] }`,
 *   `help[path]` a line of help, or `{ help, more, unit, empty, short, url }` as
 *   utils/adminConfigHelp.js says. A path holds no position in a list.
 *   `lists[path]` is a list of blocks edited one by one:
 *   `{ noun, label?, title?, secrets?, fields }`, `fields` a new entry with
 *   every setting in the order shown, `title` the one that names an entry
 *   ('name' unless said) and `secrets` those hidden. The server masks a secret
 *   by its name and keeps it by its entry's `id`.
 *   `callbacks[path]` are the addresses to copy at the top of a group, or of
 *   each entry of a list: `[{ path, hint, label?, signIn? }]`, a `{field}` in
 *   `path` filled from the block; `signIn` shows it at every address a sign-in
 *   finishes at, under its own labels.
 *   Every bundled add-on's, on or off: the admin turns it on there.
 * - `adminPage`: `{ label, icon, component }`, a page among the operator's,
 *   at `/admin/<name>`, in the web build only, listed after core's in their
 *   menu while the add-on is on. `icon` is the path of a 24 px outline
 *   drawing, and `component` draws the page in components/AdminLayout.vue, as
 *   core's do. Its calls go to `/admin/v1/addons/<name>`, the server
 *   add-on's AdminRoutes: a 401 there means signed out, and the page goes to
 *   `/admin/login`.
 * - `accounts`: `() => Promise<[{ id, name, note?, to? }]>`, the accounts its
 *   signed-in person can work on, their own among them, `id` as `/auth/user`
 *   names one; `note` says their part in it, such as a role. The profile menu
 *   lists them while there is another to work on, a tick at the current one,
 *   and choosing one switches to it. An entry with `to`, a path of the app, is
 *   not an account to work on yet, such as an invitation to answer: choosing it
 *   opens that page, and its `id` is one no account has. One add-on's alone:
 *   a second's is not read. Where accounts can be closed, the route behind it
 *   is in `ClosedAccounts.Open`, or a closed one is offered no other.
 * - `shortcutGroups`: `[{ scope, title, shortcuts: [{ id, key, label, hint? }] }]`.
 * - `triggerTargets`: where else an event's trigger may create its work, see
 *   `triggerTargets` below.
 * - `linkPaths`: `[{ kind, pattern, mark?, name? }]`, its pages a task's Links
 *   panel lists: a link to this server whose path (a page mode's prefix
 *   included) `pattern` matches goes in the group `kind` (one of useTaskLinks'
 *   LINK_GROUPS), keyed by its captures and named by `name(match)`, else the
 *   link's own text, else the last capture. `name` gives the page's title as
 *   the add-on knows it, '' until it does, from reactive state so the panel
 *   draws it once read. With `mark` (a key of useTaskLinks' LINK_MARKS, such as
 *   `agentrq`) its chip draws that mark, then the last capture, then the
 *   title muted.
 * - `textLinks`: `[{ pattern, resolve, load? }]`, bare text in messages
 *   and docs it links to a page of the app, such as an issue key: see
 *   src/utils/textLinks.js. Installed once the add-ons on are known.
 * - `webmcp(kit)`: what it adds to the WebMCP catalogue, given its building
 *   blocks, see `addOnWebMCP` below.
 *
 * An add-on may keep a registry of its own that other add-ons fill, under a
 * key of their objects core does not read: Teams' is `teams`. It reads the
 * others from src/addOnRegistry.js,
 * which holds the bundle and which add-ons are on.
 */
import inRepo from '../addons/index.js'
import { addOnIsOn, bundledAdminPages, onAddOns, readAdminSession, setRegisteredAddOns, whileOn } from './addOnRegistry'
import { addShortcutGroups } from './composables/useKeyboardShortcuts'
import { addPageModes } from './pageModes'

export { addOnIsOn, addOnsOn, onAddOns, useAddOns, whileOn } from './addOnRegistry'

const external = import.meta.glob('../addons/external.js', { eager: true, import: 'default' })

/** Every add-on the bundle holds, the external ones after this repository's. */
export function registeredAddOns(own = inRepo, more = external) {
  return [...own, ...Object.values(more).flat()]
}

/**
 * A workspace's settings tabs from the add-ons that are on, each id the
 * add-on's own unless the tab keeps the one it names (`keepId`).
 */
export function workspaceSettingsTabs(addOns) {
  return addOns.flatMap((a) => (a.workspaceSettingsTabs ?? []).map(({ keepId, ...t }) => ({ ...t, id: keepId ? t.id : addOnTabId(a, t) })))
}

/** The account's settings tabs from the add-ons that are on, each id the add-on's own. */
export function accountSettingsTabs(addOns) {
  return addOns.flatMap((a) => (a.accountSettingsTabs ?? []).map((t) => ({ ...t, id: addOnTabId(a, t) })))
}

/** Their parts of the account's Notifications settings. */
export function notificationSettings(addOns) {
  return addOns.flatMap((a) => a.notificationSettings ?? [])
}

/** What the add-ons that are on keep at a deletion, sentence after sentence; '' for nothing. */
export function keptAtDeletion(addOns) {
  return addOns.flatMap((a) => a.keptAtDeletion ?? []).join(' ')
}

/** The dialog that confirms an account's deletion, the first add-on's that has one; else null. */
export function deletionDialog(addOns) {
  return addOns.find((a) => a.deletionDialog)?.deletionDialog ?? null
}

const addOnTabId = (addOn, tab) => `addon-${addOn.name}-${tab.id}`

/** Their REST calls, in one object. */
export function addOnApi(addOns) {
  return Object.assign({}, ...addOns.map((a) => a.api ?? {}))
}

/**
 * Every bundled add-on's top-level pages, each loaded once the server is
 * known to have its add-on on, but a public one, which renders signed out.
 */
export function pageRoutes(all = registeredAddOns(), isOn = addOnIsOn) {
  return all.flatMap((a) => (a.pages ?? []).map((page) => {
    const route = {
      ...page,
      meta: { addOn: a.name, ...page.meta },
    }
    // A public page, or a redirect, stays as it is.
    if (page.component && !page.meta?.public) {
      route.component = whileOn(a.name, page.component, isOn)
    }
    return route
  }))
}

/**
 * Every bundled add-on's shell part (src/shellParts.js), its pages with it:
 * shown only while it is on, and its guards run only then, never on a
 * public page, which may be opened signed out.
 */
export function addOnShellParts(all = registeredAddOns(), isOn = addOnIsOn) {
  return all.filter((a) => a.shell || a.pages).map((a) => {
    const shell = a.shell ?? {}
    return {
      ...shell,
      name: `addon-${a.name}`,
      addOn: a.name,
      pages: pageRoutes([a], isOn),
      landing: shell.landing && (async (to, from) => (!to.meta?.public && await isOn(a.name) ? shell.landing(to, from) : undefined)),
      visited: shell.visited && ((to) => {
        if (!to.meta?.public) isOn(a.name).then((on) => on && shell.visited(to))
      }),
    }
  })
}

/**
 * What a workspace's agent gets for `key` ('mission' or 'selfLearningLoopNote'):
 * the first add-on's text in place of its own, read from the workspace's
 * answer, else its own.
 */
export function agentTextOf(addOns, workspace, key, answer = workspace) {
  for (const a of addOns) {
    const text = a.agentText?.(answer, key)
    if (text != null) return text
  }
  return (key === 'mission' ? workspace?.description : workspace?.[key]) || ''
}

/** Their notices under a workspace's mission and strategy. */
export function workspaceTextNotices(addOns) {
  return addOns.flatMap((a) => a.workspaceTextNotices ?? [])
}

/** Their skill groups. */
export function skillGroups(addOns) {
  return addOns.flatMap((a) => a.skillGroups ?? [])
}

/** The skill groups of the add-ons that are on. */
export async function skillGroupsOn() {
  return skillGroups(await onAddOns())
}

/** Their memory sources. */
export function memorySources(addOns) {
  return addOns.flatMap((a) => a.memorySources ?? [])
}

/** Their parts of the paused work page. */
export function pausedWorkParts(addOns) {
  return addOns.flatMap((a) => a.pausedWorkParts ?? [])
}

/** Their parts of a Pano doc's page. */
export function panoDocParts(addOns) {
  return addOns.flatMap((a) => a.panoDocParts ?? [])
}

/**
 * The ways to sign in that add-ons offer, by the server's sign-in config,
 * or none while it is unread: `[{ name, component }]`.
 */
export function signInOffers(config, all = registeredAddOns()) {
  if (!config) return []
  return all.filter((a) => a.signIn?.offered(config)).map((a) => ({ name: a.name, component: a.signIn.component }))
}

/** Their lines on what signing up means: every bundled add-on's. */
export function signUpNotes(all = registeredAddOns()) {
  return all.flatMap((a) => a.signUpNote ?? [])
}

/** Their config blocks for the admin pages: every bundled add-on's. */
export function adminConfig(all = registeredAddOns()) {
  const parts = all.map((a) => a.adminConfig ?? {})
  return {
    features: parts.flatMap((c) => c.features ?? []),
    titles: Object.assign({}, ...parts.map((c) => c.titles ?? {})),
    order: Object.assign({}, ...parts.map((c) => c.order ?? {})),
    sections: Object.assign({}, ...parts.map((c) => c.sections ?? {})),
    help: Object.assign({}, ...parts.map((c) => c.help ?? {})),
    lists: Object.assign({}, ...parts.map((c) => c.lists ?? {})),
    callbacks: Object.assign({}, ...parts.map((c) => c.callbacks ?? {})),
  }
}

// Nobody signed in goes to the sign-in, and with the add-on off everyone to
// the first page. Asked at each visit and never in a lazy component, which
// the router keeps: it would draw nothing still once the add-on is on. When
// it cannot be read the page opens, and says so itself.
async function enterAdminPage(addOn) {
  let session
  try {
    session = await readAdminSession()
  } catch {
    return
  }
  if (!session) return '/admin/login'
  if (!session.addons?.includes(addOn)) return '/admin'
}

/** Every bundled add-on's page of the operator's, open only while its add-on is on. */
export function adminPageRoutes(all = registeredAddOns()) {
  return bundledAdminPages(all).map(({ to, component, addOn }) => ({
    path: to, component, beforeEnter: () => enterAdminPage(addOn), meta: { public: true },
  }))
}

/** The read of the accounts, the first add-on's that lists them; else null. */
export function accountList(addOns) {
  return addOns.find((a) => a.accounts)?.accounts ?? null
}

/** Their keyboard shortcuts' groups. */
export function shortcutGroups(addOns) {
  return addOns.flatMap((a) => a.shortcutGroups ?? [])
}

/** Their pages a task's Links panel lists. */
export function linkPaths(addOns) {
  return addOns.flatMap((a) => a.linkPaths ?? [])
}

/** Their linkers of bare text, for src/utils/textLinks.js's `setTextLinks`. */
export function textLinks(addOns) {
  return addOns.flatMap((a) => a.textLinks ?? [])
}

/**
 * Where else an event's trigger may create its work: one entry per kind of
 * target, the server's `targetKind`.
 *
 * `{ kind, label, makes, help, load, find, Icon, StatusIcon, statusLabel, key, madeLabel, itemRef, itemPlace }`:
 * - `label` names one target ('board') and `makes` what each firing
 *   creates in it ('card'); `help` is the line under the picker once one is
 *   picked.
 * - `load()` reads the person's targets in groups:
 *   `[{ id, name, targets: [{ id, name, icon, color, archived }] }]`; none
 *   when they cannot be read. An archived target is offered only when it is
 *   the one already chosen.
 * - `find(groups, targetId)` gives `{ target, group }`, or null once the
 *   person cannot see it.
 * - `Icon` draws a target (`icon`, `color`, `size`), `StatusIcon` an item it
 *   made (`status`), whose status `statusLabel(status)` words.
 * - `key` is where an event's task listing puts what it made (`made.<key>`):
 *   items `{ id, title, status, createdAt }`, under the heading `madeLabel`;
 *   `itemRef(item)` is the short reference shown before the title and
 *   `itemPlace(item)` the target it is in.
 */
export function triggerTargets(addOns) {
  return addOns.flatMap((a) => a.triggerTargets ?? [])
}

// The WebMCP additions when there are none: nothing to add, and the words that
// end the sentences an add-on would go on with.
const NO_WEBMCP = {
  gitReads: () => ({}),
  gitReadsText: '',
  gitReadFields: {},
  gitWrites: () => ({}),
  gitWritesText: '',
  gitWriteFields: {},
  gitWritePage: () => null,
  gitPushesText: '',
  navigateTabsText: '',
  navigatePagesText: '',
  navigateText: '',
  triggerCreateText: '',
  triggerUpdateText: '',
  triggerTasksText: '',
  triggerFields: {},
  triggerCreateFields: {},
  tools: () => [],
}

/**
 * What the add-ons that are on add to the WebMCP catalogue, each given its
 * building blocks `kit`, and in `kit.addOns` the add-ons that are on, for
 * one that keeps a registry the others fill: their tools, their actions on
 * core's tools, and the words and fields that name them, joined in order.
 */
export function addOnWebMCP(addOns, kit) {
  return joinWebMCP(addOns.filter((a) => a.webmcp).map((a) => ({ ...NO_WEBMCP, ...a.webmcp({ ...kit, addOns }) })))
}

function joinWebMCP(parts) {
  const text = (key) => parts.map((p) => p[key]).join('')
  const fields = (key) => Object.assign({}, ...parts.map((p) => p[key]))
  const calls = (key) => (api) => Object.assign({}, ...parts.map((p) => p[key](api)))
  return {
    gitReads: calls('gitReads'),
    gitReadsText: text('gitReadsText'),
    gitReadFields: fields('gitReadFields'),
    gitWrites: calls('gitWrites'),
    gitWritesText: text('gitWritesText'),
    gitWriteFields: fields('gitWriteFields'),
    // The first part's page for the action, else none.
    gitWritePage: (input) => parts.reduce((page, p) => page ?? p.gitWritePage(input), null),
    gitPushesText: text('gitPushesText'),
    navigateTabsText: text('navigateTabsText'),
    navigatePagesText: text('navigatePagesText'),
    navigateText: text('navigateText'),
    triggerCreateText: text('triggerCreateText') || '.',
    triggerUpdateText: text('triggerUpdateText'),
    triggerTasksText: text('triggerTasksText'),
    triggerFields: fields('triggerFields'),
    triggerCreateFields: fields('triggerCreateFields'),
    tools: (api) => parts.flatMap((p) => p.tools(api)),
  }
}

// Every bundled add-on, handed over to src/addOnRegistry.js, where an
// add-on's own modules read it: an import of this file from one would run
// before the add-on is. Their shortcuts and page modes too, to the modules
// that read them, for the same reason: an add-on's own modules import those.
// A page of an add-on that is off shows the not-found page, so its keys are
// never reached; the help sheet shows only those on. The shell parts are read
// from here instead, once asked for (src/shellParts.js).
setRegisteredAddOns(registeredAddOns())
addShortcutGroups(shortcutGroups(registeredAddOns()))
addPageModes(registeredAddOns().flatMap((a) => (a.pageModes ?? []).map((m) => ({ ...m, addOn: a.name }))))

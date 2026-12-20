// Copyright 2026 Contextual, Inc. https://agentrq.com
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
 * - `workspaceSettingsTabs`: `[{ id, label, icon, component, after? }]`,
 *   drawn in a workspace's settings with `workspaceId` and `isFork`, after
 *   the built-in tab `after` names or else after every built-in one. Its
 *   `changed` event re-reads the workspace, for a change to what the
 *   workspace's answer holds. A built-in add-on's tab keeps its own id in
 *   `?tab=`; another's is made the add-on's own.
 * - `api`: `{ name: fn }`, the REST calls its WebMCP tools make; WebMCP gets
 *   them beside src/api.js's, and its tools mirror them as core's mirror
 *   api.js (test/webmcpTools.test.js).
 * - `pages`: top-level route records, such as `/team/new`. Registered for
 *   every add-on the bundle holds: while the add-on is off, a page of it
 *   shows what an unknown path does, nothing. One with `meta.public` renders
 *   signed out, without asking whether the add-on is on, so the page tells an
 *   add-on that is off by its own reads, such as an invitation's preview
 *   answering 404.
 * - `shell`: `{ switcher, landing, visited, signedIn, signInPaths }`, its part
 *   of the app's shell, see src/shellParts.js: shown, and its guards run,
 *   only while it is on.
 * - `pageModes`: the page modes it brings, see src/pageModes.js. Registered
 *   for every add-on the bundle holds: while it is off, its mode's reads
 *   answer that its key is lost.
 * - `teamPages`: route records under `/teams/:teamId`, without it. Registered
 *   for every add-on the bundle holds; while the add-on is off, a page of it
 *   shows what an unknown path does: nothing.
 * - `teamSections`: `[{ pattern, landing, editable, nav? }]`, a team's
 *   section of those pages: `pattern` matches a page's path without the
 *   team, `landing` is where another team's section opens, `editable` drops
 *   the team bar's "read-only", and `nav: { label, to, icon, grid? }` is its
 *   row in the team sidebar (`grid`: the icon's viewBox side, 24 if unset).
 * - `agentText(answer, key)`: the text a workspace's agent gets for `key`
 *   ('mission' or 'selfLearningLoopNote') in place of its own, read from the
 *   workspace's answer, or null; see `agentTextOf`.
 * - `workspaceTextNotices`: components drawn under a workspace's mission and
 *   self-learning strategy in its settings, given `workspace` and `field`
 *   (one of those keys); a `copy` event puts its text in the field.
 * - `skillGroups`: `[{ name, load, shown, component, cardAction, commands,
 *   events }]`, skills a workspace reaches besides its own, such as a
 *   team's: `load(workspaceId)` reads the group (null when it cannot be);
 *   `shown(group)` says whether the workspace's Skills tab draws it, as
 *   `component` (given `workspaceId` and `group`; `update` replaces the
 *   group, `changed` reads every list again) above "Your skills", with
 *   `cardAction` (given `workspaceId`, `skill`, `group`; `changed` too) on
 *   each of the workspace's own skills; `commands(group)` gives its
 *   entries in the slash menu (`icon`, `iconLabel` mark one); a live event
 *   whose type matches `events` reads every list again.
 * - `memorySources`: `[{ component, names, read }]`, whose memory a
 *   workspace's memory page reads besides its own, such as a teammate's:
 *   `component`, given `workspaceId` and `v-model:source` ('' for the
 *   workspace's own), picks one; `names(workspaceId, source)` lists its
 *   memories and `read(workspaceId, source, name)` reads one, as the
 *   workspace's own are.
 * - `panoDocParts`: components drawn on a Pano doc's page, below its
 *   details, given `doc`.
 * - `teamSettingsParts`: components drawn under a team's name on its
 *   settings page, given `team`.
 * - `adminConfig`: `{ features, sections, help }` for the server config's
 *   blocks: `features` are listed under Features, `sections[block]` is
 *   `{ off, sections: [{ title, help, keys }] }`, `help[path]` a line of help.
 *   Every bundled add-on's, on or off: the admin turns it on there.
 * - `shortcutGroups`: `[{ scope, title, shortcuts: [{ id, key, label, hint? }] }]`.
 * - `triggerTargets`: where else an event's trigger may create its work, see
 *   `triggerTargets` below.
 * - `linkPaths`: `[{ kind, pattern, mark? }]`, its pages a task's Links panel
 *   lists: a link to this server whose path (team included) `pattern`
 *   matches goes in the group `kind` (one of useTaskLinks' LINK_GROUPS),
 *   keyed by its captures and named by the last one, unless it has a title.
 *   With `mark` (a key of useTaskLinks' LINK_MARKS, such as `agentrq`) its
 *   chip draws that mark, then the last capture, then the title muted.
 * - `textLinks`: `[{ pattern, resolve, load? }]`, bare text in messages
 *   and docs it links to a page of the app, such as an issue key: see
 *   src/utils/textLinks.js. Installed once the add-ons on are known.
 * - `webmcp(kit)`: what it adds to the WebMCP catalogue, given its building
 *   blocks, see `addOnWebMCP` below.
 * - `webmcpKit`: building blocks it gives every add-on's `webmcp(kit)`, such
 *   as core's team code's `TEAM_ID`.
 */
import { computed, ref } from 'vue'

import inRepo from '../addons/index.js'
import { fetchUser } from './api'
import { addShortcutGroups } from './composables/useKeyboardShortcuts'
import { addTeamSections } from './composables/useTeamMode'
import teamAddOn from './composables/teamAddOn'

const external = import.meta.glob('../addons/external.js', { eager: true, import: 'default' })

/**
 * Core's own code shaped as add-ons, always on and read before the bundle's:
 * its team code (src/composables/teamAddOn.js), until Teams is an add-on of
 * its own.
 */
export const builtInAddOns = () => [teamAddOn]

/** Every add-on the bundle holds, the external ones after this repository's. */
export function registeredAddOns(own = inRepo, more = external) {
  return [...own, ...Object.values(more).flat()]
}

/** The add-ons the user's server has on, in the bundle's order. */
export function addOnsOn(user, all = registeredAddOns()) {
  const on = new Set(user?.addons ?? [])
  return all.filter((a) => on.has(a.name))
}

/** A workspace's settings tabs from the add-ons that are on, each id made the add-on's own. */
export function workspaceSettingsTabs(addOns) {
  const builtIn = builtInAddOns()
  return addOns.flatMap((a) => (a.workspaceSettingsTabs ?? []).map((t) => ({ ...t, id: builtIn.includes(a) ? t.id : `addon-${a.name}-${t.id}` })))
}

/** The add-ons that are on, once the user is read; none until then, or if it cannot be. */
export function useAddOns(all = registeredAddOns()) {
  const on = ref([])
  onAddOns(all).then((list) => { on.value = list })
  return computed(() => on.value)
}

/** The add-ons that are on, once the user is read; none if it cannot be. */
export async function onAddOns(all = registeredAddOns()) {
  try {
    return addOnsOn(await fetchUser(), all)
  } catch {
    return []
  }
}

/** Their REST calls, in one object. */
export function addOnApi(addOns) {
  return Object.assign({}, ...addOns.map((a) => a.api ?? {}))
}

// What a team page of an add-on that is off draws: nothing, as an unknown path.
const OFF_PAGE = { name: 'AddOnOff', render: () => null }

// A page's component, from `() => import(...)`, or the component itself.
async function pageComponent(c) {
  if (typeof c !== 'function') return c
  const m = await c()
  return m.default ?? m
}

/**
 * Every bundled add-on's team pages as route records under `/teams/:teamId`,
 * each loaded once the server is known to have its add-on on. `isOn(name)`
 * says whether it is.
 */
export function teamPageRoutes(all = registeredAddOns(), isOn = addOnIsOn) {
  return all.flatMap((a) => (a.teamPages ?? []).map((page) => ({
    ...page,
    path: `/teams/:teamId${page.path}`,
    component: async () => ((await isOn(a.name)) ? pageComponent(page.component) : OFF_PAGE),
    meta: { ...page.meta, addOn: a.name },
  })))
}

/**
 * Every bundled add-on's top-level pages, each loaded once the server is
 * known to have its add-on on, but a public one, which renders signed out.
 */
export function pageRoutes(all = registeredAddOns(), isOn = addOnIsOn) {
  return all.flatMap((a) => (a.pages ?? []).map((page) => {
    const route = {
      ...page,
      meta: { ...page.meta, addOn: a.name },
    }
    // A public page, or a redirect, stays as it is.
    if (page.component && !page.meta?.public) {
      route.component = async () => ((await isOn(a.name)) ? pageComponent(page.component) : OFF_PAGE)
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

/** Whether the signed-in user's server has add-on `name` on; false if that cannot be read. */
export async function addOnIsOn(name) {
  return (await onAddOns()).some((a) => a.name === name)
}

/** Their team sections. */
export function teamSections(addOns) {
  return addOns.flatMap((a) => a.teamSections ?? [])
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

/** The skill groups of core's built-in add-ons and of the add-ons that are on. */
export async function skillGroupsOn() {
  return skillGroups([...builtInAddOns(), ...(await onAddOns())])
}

/** Their memory sources. */
export function memorySources(addOns) {
  return addOns.flatMap((a) => a.memorySources ?? [])
}

/** Their parts of a Pano doc's page. */
export function panoDocParts(addOns) {
  return addOns.flatMap((a) => a.panoDocParts ?? [])
}

/** Their parts of a team's settings header. */
export function teamSettingsParts(addOns) {
  return addOns.flatMap((a) => a.teamSettingsParts ?? [])
}

/** Their config blocks for the admin pages: every bundled add-on's. */
export function adminConfig(all = [...builtInAddOns(), ...registeredAddOns()]) {
  const parts = all.map((a) => a.adminConfig ?? {})
  return {
    features: parts.flatMap((c) => c.features ?? []),
    sections: Object.assign({}, ...parts.map((c) => c.sections ?? {})),
    help: Object.assign({}, ...parts.map((c) => c.help ?? {})),
  }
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
  navigateTabsText: '',
  navigatePagesText: '',
  navigateText: '',
  teamPages: [],
  teamReads: () => ({}),
  teamReadsText: '',
  teamReadFields: {},
  teamWrites: () => ({}),
  teamWritesText: '',
  teamWriteFields: {},
  triggerCreateText: '',
  triggerUpdateText: '',
  triggerTasksText: '',
  triggerFields: {},
  triggerCreateFields: {},
  tools: () => [],
}

/**
 * What the add-ons that are on add to the WebMCP catalogue, each given its
 * building blocks `kit` and the blocks the add-ons give it (`webmcpKit`):
 * their tools, their actions on readTeams and manageTeam, and the words and
 * fields that name them, joined in order. Core's built-in ones (`builtIn`)
 * come first, and are given in `kit.addOns` what the others add: core's team
 * code holds readTeams and manageTeam (src/webmcp/teamTools.js).
 */
export function addOnWebMCP(addOns, kit, builtIn = []) {
  const blocks = { ...kit, ...Object.assign({}, ...[...builtIn, ...addOns].map((a) => a.webmcpKit)) }
  const partsOf = (list, k) => list.filter((a) => a.webmcp).map((a) => ({ ...NO_WEBMCP, ...a.webmcp(k) }))
  const own = partsOf(addOns, blocks)
  return joinWebMCP([...partsOf(builtIn, { ...blocks, addOns: joinWebMCP(own) }), ...own])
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
    navigateTabsText: text('navigateTabsText'),
    navigatePagesText: text('navigatePagesText'),
    navigateText: text('navigateText'),
    teamPages: parts.flatMap((p) => p.teamPages),
    teamReads: calls('teamReads'),
    teamReadsText: text('teamReadsText'),
    teamReadFields: fields('teamReadFields'),
    teamWrites: calls('teamWrites'),
    teamWritesText: text('teamWritesText'),
    teamWriteFields: fields('teamWriteFields'),
    triggerCreateText: text('triggerCreateText') || '.',
    triggerUpdateText: text('triggerUpdateText'),
    triggerTasksText: text('triggerTasksText'),
    triggerFields: fields('triggerFields'),
    triggerCreateFields: fields('triggerCreateFields'),
    tools: (api) => parts.flatMap((p) => p.tools(api)),
  }
}

// Every bundled add-on's shortcuts and team sections, handed to the modules
// that read them rather than read from here: an add-on's own modules import
// those, and an import of this file from one would run before the add-on is.
// A page of an add-on that is off draws nothing, so its keys and its section
// are never reached; the help sheet and the sidebar show only those on. The
// shell parts and page modes are read from here instead, once asked for
// (src/shellParts.js, src/pageModes.js): core's own are of modules that
// import this one.
addShortcutGroups(shortcutGroups(registeredAddOns()))
addTeamSections(teamSections(registeredAddOns()))


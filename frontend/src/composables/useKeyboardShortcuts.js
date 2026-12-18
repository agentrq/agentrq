// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { onMounted, onUnmounted } from 'vue';

/**
 * The application's keyboard shortcuts.
 *
 * ## Why so few of these use a modifier
 *
 * The obvious bindings — Cmd+N for a new task, Cmd+H for history, Cmd+M for
 * messages — cannot be implemented. They never reach the page:
 *
 * - **Cmd/Ctrl+N** is *New Window* in every browser, claimed by the browser's
 *   own menu. (Cmd+Shift+N is *New Incognito Window*, so shifting it does not
 *   help either; the desktop app's menu reaches the same conclusion.)
 * - **Cmd+H** is *Hide Application* on macOS, handled by the window server
 *   before any application — browser or desktop app — is offered the event.
 * - **Cmd+M** is *Minimize Window* on macOS, in the standard Window menu.
 *
 * A handler bound to those would simply never fire, which is worse than having
 * no shortcut: the app would document a key that does nothing.
 *
 * So the scheme is the one every web task tracker converges on for exactly this
 * reason — Linear, GitHub, Jira, Gmail: **Cmd/Ctrl+K for the finder, and bare
 * letters for the rest.** Cmd+K is the one modifier combination browsers leave
 * to the page, and a bare letter collides with nothing at all as long as it is
 * suppressed while the user is typing (see `isTypingTarget`).
 *
 * ## Why there is no Cmd/Ctrl+Shift alternate
 *
 * There was one, on the theory that a chord is what people reach for first. It
 * earned its keep nowhere:
 *
 * - **In a browser most of those chords never arrive.** Cmd+Shift+T reopens the
 *   last closed tab and Cmd+Shift+N opens a private window; the browser's own
 *   menu takes both before the page is offered the event.
 * - **The ones that did arrive were redundant.** The bare letter was already
 *   there, and was what the help sheet advertised.
 * - **On the desktop the one chord worth having is not the page's to bind.**
 *   Cmd/Ctrl+Shift+N opens the task form through the application menu and a
 *   global shortcut, both in the main process, so it works whether or not the
 *   window even has focus.
 *
 * So a bare letter is the whole scheme: one binding to explain, and one thing
 * that can break.
 */
export const SHORTCUTS = [
  {
    id: 'find-task',
    key: 'k',
    mod: true,
    label: 'Find task by ID',
    // The finder is how you leave a screen you are typing on, so unlike the
    // bare letters it stays live while a text box has focus.
    hint: 'Titles from your recent tasks; a full ID reaches any task you own',
    // Shown in the workspace header, where it is the one shortcut worth
    // advertising: a keystroke nobody discovers is a keystroke nobody uses.
    // Deliberately shorter and more verb-like than `label`, which titles a row
    // in the help sheet — here it has to read as an instruction at a glance.
    hintLabel: 'Search tasks',
    scope: 'global',
  },
  {
    id: 'new-task',
    key: 'n',
    label: 'New task',
    hint: 'Opens the task form for the workspace you are in, or asks which',
    scope: 'global',
  },
  {
    // `W` for workspace, and bare is the only way it could be bound: Cmd/Ctrl+W
    // closes the tab, which is about the least recoverable thing a shortcut on
    // this letter could do. Nothing here interferes with it — a bare letter is
    // ignored the moment any modifier is held — so Cmd+W still closes the tab,
    // and the page never sees the keystroke it would have to swallow to stop it.
    id: 'switch-workspace',
    key: 'w',
    label: 'Switch workspace',
    hint: 'Search your workspaces by name and jump to one',
    scope: 'global',
  },
  {
    // `M` for machines, bare for the same reason as `W`: Cmd+M minimises the
    // window on macOS, and a bare letter never fires with a modifier held.
    id: 'switch-machine',
    key: 'm',
    label: 'Switch machine',
    hint: 'Search your machines by name and open one',
    scope: 'global',
  },
  {
    // `P` for the Pano, bare like the rest: Cmd/Ctrl+P is the browser's Print.
    id: 'open-pano',
    key: 'p',
    label: 'Open the Pano',
    hint: "Your account's shared docs",
    scope: 'global',
  },
  {
    id: 'show-help',
    key: '?',
    label: 'Show keyboard shortcuts',
    scope: 'global',
  },
  {
    // `C` for chat. It is not a conflict with copying: a bare letter never
    // fires with a modifier held, so Cmd/Ctrl+C is untouched. `M` went to the
    // machine switcher.
    id: 'chat-view',
    key: 'c',
    label: 'Chat view',
    hint: 'The message thread',
    scope: 'task',
  },
  {
    id: 'trajectory-view',
    key: 't',
    label: 'Trajectory view',
    hint: "The agent's reasoning and tool calls",
    scope: 'task',
  },
  {
    id: 'search-list',
    key: '/',
    label: 'Search',
    hint: 'Then ↑ ↓ to move through the rows, Enter to open one, Esc to leave',
    scope: 'lists',
  },
  {
    // `C` for create; on a task it is the chat view, and a list page is never a task.
    id: 'new-in-list',
    key: 'c',
    label: 'New event, registration, workflow or trigger',
    scope: 'lists',
  },
];

/** The scopes the help sheet groups by, in its order. */
export const SHORTCUT_SCOPES = ['global', 'task', 'lists'];

/**
 * Adds groups of shortcuts, `[{ scope, title, shortcuts }]`, each in its own
 * scope after the ones above: the add-ons' (src/addons.js), added once as the
 * app starts. Pushed rather than imported, so this module reads nothing of
 * an add-on, whose modules import it.
 */
export function addShortcutGroups(groups) {
  for (const g of groups) {
    if (SHORTCUT_SCOPES.includes(g.scope)) continue;
    SHORTCUT_SCOPES.push(g.scope);
    SHORTCUTS.push(...g.shortcuts.map((sc) => ({ ...sc, scope: g.scope })));
  }
}

/**
 * Which physical key stands for "the command modifier" here.
 *
 * Two sources, because the two builds know different things. The desktop shell
 * passes `process.platform` down to the platform store, which is authoritative.
 * The browser build has no such value — the store deliberately leaves `os`
 * empty there — so it falls back to what the navigator reports.
 *
 * This is *not* the user-agent sniffing the frontend guide warns against. That
 * rule is about deciding which build is running, a question the platform store
 * answers. "Does this keyboard have a Command key" is a different question, and
 * in the browser the navigator is the only thing that can answer it.
 *
 * @param {{ os?: string }} [platform] the platform store's state
 * @param {{ userAgentData?: { platform?: string }, platform?: string }} [nav]
 * @returns {boolean} true when Command, false when Control
 */
export function usesCommandKey(platform = {}, nav = globalThis.navigator) {
  if (platform.os === 'darwin') return true;

  const reported = nav?.userAgentData?.platform || nav?.platform || '';
  return /mac/i.test(reported);
}

/**
 * Whether a key event is the user writing text rather than driving the app.
 *
 * This is the whole reason a bare letter is safe: `n` opens the task form from
 * the board, but typing "not started" into the reply box must stay text. A
 * `contenteditable` counts, and so does anything the page has explicitly opted
 * out with `data-shortcuts="off"`.
 *
 * @param {EventTarget | null} target
 */
export function isTypingTarget(target) {
  const el = /** @type {HTMLElement | null} */ (target);
  if (!el || typeof el !== 'object') return false;
  if (el.isContentEditable) return true;
  if (el.closest?.('[data-shortcuts="off"]')) return true;

  const tag = typeof el.tagName === 'string' ? el.tagName.toUpperCase() : '';
  // A switch's option, a box to tick or a button takes no text: a tab just
  // picked with SegmentedControl still lets `/` reach the list under it.
  if (tag === 'INPUT') return !NOT_TEXT.has(String(el.type).toLowerCase());
  return tag === 'TEXTAREA' || tag === 'SELECT';
}

// The inputs nobody types into.
const NOT_TEXT = new Set(['radio', 'checkbox', 'button', 'submit', 'reset']);

/**
 * The shortcut a key event stands for, or null.
 *
 * A modifier-less shortcut must be pressed with *no* modifier at all: that keeps
 * the app clear of every browser and OS binding built on Cmd, Ctrl or Alt, which
 * is what makes bare letters usable in the first place. It is also why a bare
 * letter is ignored while typing, whereas Cmd+K is not — the finder is how you
 * get out of a screen you are writing on.
 *
 * @param {KeyboardEvent} event
 * @param {{ mac?: boolean, shortcuts?: typeof SHORTCUTS }} [options]
 */
export function matchShortcut(event, options = {}) {
  return matchShortcuts(event, options)[0] ?? null;
}

/**
 * Every shortcut a key event stands for, in table order: one key may mean a
 * different thing on two screens (`C`), and whoever is listening decides.
 *
 * @param {KeyboardEvent} event
 * @param {{ mac?: boolean, shortcuts?: typeof SHORTCUTS }} [options]
 */
export function matchShortcuts(event, { mac = false, shortcuts = SHORTCUTS } = {}) {
  if (!event?.key) return [];

  const modPressed = mac ? Boolean(event.metaKey) : Boolean(event.ctrlKey);
  const otherMod = mac ? Boolean(event.ctrlKey) : Boolean(event.metaKey);
  const typing = isTypingTarget(event.target);
  // While a dialog is open, a bare key is the dialog's: C on its radio must
  // not open another form over it, nor / reach a search behind it.
  const dialogOpen = Boolean(globalThis.document?.querySelector?.('[aria-modal="true"]'));

  const clean = !otherMod && !event.altKey;
  const shift = Boolean(event.shiftKey);

  return shortcuts.filter((s) => {
    if (event.key.toLowerCase() !== s.key) return false;

    // A chord the table declares outright, like Cmd+K. Shift is pinned so
    // Cmd+Shift+K is not silently the same shortcut.
    if (s.mod) return modPressed && clean && !shift;

    // A bare letter is only ever bare. A held modifier means the keystroke
    // belongs to the browser or the system — Cmd+M minimises a window — and
    // answering to it here would fire the shortcut on the way past.
    //
    // `?` is Shift+/ on most layouts, so Shift is judged by the resulting
    // character rather than by the flag.
    return !modPressed && !typing && !dialogOpen && clean;
  });
}

/**
 * How a shortcut is written on screen.
 *
 * macOS spells modifiers as glyphs with no separator, which is what users there
 * expect to see next to a menu item; everywhere else they are words joined by
 * `+`.
 *
 * @param {{ key: string, mod?: boolean }} shortcut
 * @param {{ mac?: boolean }} [options]
 */
export function formatShortcut(shortcut, { mac = false } = {}) {
  const key = shortcut.key.toUpperCase();
  if (!shortcut.mod) return key;
  return mac ? `⌘${key}` : `Ctrl+${key}`;
}

/**
 * A shortcut worth showing in the interface's own chrome, or null.
 *
 * Only shortcuts that declare a `hintLabel` are advertised — a hint is a claim
 * on space beside the controls, and most of the table does not earn one. The
 * help sheet is where the rest live.
 *
 * @param {string} id
 * @param {{ mac?: boolean, shortcuts?: typeof SHORTCUTS }} [options]
 * @returns {{ keys: string, label: string } | null}
 */
export function shortcutHint(id, { mac = false, shortcuts = SHORTCUTS } = {}) {
  const shortcut = shortcuts.find((s) => s.id === id);
  if (!shortcut?.hintLabel) return null;
  return { keys: formatShortcut(shortcut, { mac }), label: shortcut.hintLabel };
}

/**
 * The registrations a key press is dispatched to, newest first.
 *
 * A stack rather than a map so a view can take over a shortcut the shell also
 * defines: the task detail mounts after the shell, so its handler sits on top
 * and wins. Module scope is deliberate — there is one keyboard, and therefore
 * one listener, however many components are listening through it.
 *
 * @type {Array<Record<string, (event: KeyboardEvent) => void>>}
 */
const registrations = [];

/**
 * Events already answered.
 *
 * Every `useShortcuts` call installs its own keydown listener, so on a screen
 * with two registrations — the shell and the task view — one keypress reaches
 * `dispatchShortcut` twice and used to run the winning handler twice with it.
 * That went unnoticed while the handlers were idempotent (opening a panel
 * twice looks like opening it once), and stopped being invisible the moment a
 * keypress started being counted: one press, two reports.
 *
 * Weak, so an event is forgotten as soon as the browser is done with it.
 */
const answered = new WeakSet();

/** Test seam: forget every registration. */
export function resetShortcuts() {
  registrations.length = 0;
}

/**
 * Run the handler for whatever `event` means, if anyone is listening for it.
 *
 * A matched shortcut has its default suppressed — without that, Cmd+K would
 * also drop the browser into its address bar — but only when it was actually
 * handled. An unclaimed shortcut is left alone so the browser keeps its
 * behaviour on screens that do not implement it.
 *
 * Counted here rather than in each handler: this is the one point every
 * shortcut passes through, so a shortcut added later cannot quietly go
 * unmeasured. Only a shortcut that actually ran is counted — a key nobody is
 * listening for is not a use of the feature.
 *
 * @param {KeyboardEvent} event
 * @param {{ mac?: boolean, shortcuts?: typeof SHORTCUTS, onUse?: (id: string) => void }} [options]
 * @returns {string | null} the id that ran, for tests and callers
 */
export function dispatchShortcut(event, { onUse, ...options } = {}) {
  const matches = matchShortcuts(event, options);
  if (!matches.length) return null;
  // The topmost handler has already had this keypress; a second listener
  // seeing the same event is the same press, not another one.
  if (answered.has(event)) return null;

  for (let i = registrations.length - 1; i >= 0; i -= 1) {
    const shortcut = matches.find((s) => registrations[i][s.id]);
    if (!shortcut) continue;
    event.preventDefault?.();
    answered.add(event);
    registrations[i][shortcut.id](event);
    onUse?.(shortcut.id);
    return shortcut.id;
  }
  return null;
}

/**
 * Listen for shortcuts for as long as the calling component is mounted.
 *
 * @param {Record<string, (event: KeyboardEvent) => void>} handlers
 *        keyed by shortcut id; ids nobody handles simply do nothing
 * @param {{ mac?: () => boolean, target?: EventTarget, onUse?: (id: string) => void,
 *           onMounted?: Function, onUnmounted?: Function }} [options]
 */
export function useShortcuts(handlers, options = {}) {
  const {
    mac = () => false,
    target = globalThis.window,
    onUse,
    onMounted: mount = onMounted,
    onUnmounted: unmount = onUnmounted,
  } = options;

  const onKeydown = (event) => dispatchShortcut(event, { mac: mac(), onUse });

  mount(() => {
    registrations.push(handlers);
    target?.addEventListener('keydown', onKeydown);
  });

  unmount(() => {
    const at = registrations.indexOf(handlers);
    if (at !== -1) registrations.splice(at, 1);
    target?.removeEventListener('keydown', onKeydown);
  });

  return { onKeydown };
}

/**
 * The workspace a route is on, if any. `id` is a workspace only under
 * /workspaces/:id; elsewhere it is a machine, doc, event, session or workflow.
 *
 * @param {{ params: Record<string, string>, matched: Array<{ path: string }> }} route
 */
export function routeWorkspaceId(route) {
  const onWorkspace = route.matched.some((r) => r.path.includes('/workspaces/:id'));
  return (onWorkspace && route.params.id) || route.params.workspaceId;
}

/**
 * Where the new-task shortcut goes.
 *
 * The task form belongs to a workspace, so the shortcut has to pick one. The
 * workspace on screen is the obvious answer; failing that, a user with a single
 * workspace can only have meant that one. With several and no way to tell, it
 * answers '' and the shell asks which — better than guessing and dropping a
 * task in the wrong place. With none, the workspace list, to make one.
 *
 * The desktop menu answers the same question from its recent-workspace list
 * (in agentrq/agentrq-desktop); this is the browser's
 * equivalent, using what the router already knows.
 *
 * @param {string | undefined} currentWorkspaceId
 * @param {Array<{ id: string }>} [workspaces]
 */
export function newTaskRoute(currentWorkspaceId, workspaces = []) {
  if (currentWorkspaceId) return `/workspaces/${currentWorkspaceId}/tasks/new`;
  if (workspaces.length === 1) return `/workspaces/${workspaces[0].id}/tasks/new`;
  return workspaces.length ? '' : '/';
}

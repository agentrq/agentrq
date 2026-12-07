// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * `window.agentrq`: the seam between the shared Vue app and the desktop shell.
 *
 * This file only describes it. The desktop app (agentrq/agentrq-desktop)
 * implements it, and its parity test holds that implementation to this list
 * member for member, so a member added here, or a command renamed, is a change
 * there too.
 *
 * A member is one of three kinds:
 * - a **call** invokes `command` with one object, whose keys are `params`
 *   taken positionally, then each of `optional` (a positional parameter with a
 *   default), then each of `options` (fields of a trailing options object, with
 *   their defaults). Its arity is the number of `params`.
 * - an **event** subscribes its one callback to `event` and returns an
 *   unsubscribe. Only the event's payload reaches the callback. With `initial`,
 *   it also invokes that command once and delivers its answer.
 * - a **value** is a property of the given `type`.
 *
 * Kept deliberately narrow: every addition here is a hole in the boundary
 * between the page and the machine. Each call is an explicit request the page
 * can make, never a handle to a shell object.
 */

const call = (command, params = [], { optional, options } = {}) =>
  Object.freeze({
    kind: 'call',
    command,
    params: Object.freeze(params),
    ...(optional && { optional: Object.freeze(optional) }),
    ...(options && { options }),
  })
const event = (name, more = {}) => Object.freeze({ kind: 'event', event: name, ...more })
const value = (type) => Object.freeze({ kind: 'value', type })

/** Every install takes what the user agreed to as an options object. */
const AGREED = Object.freeze({ grant: null, config: null })

function freeze(tree) {
  for (const member of Object.values(tree)) {
    if (!('kind' in member)) freeze(member)
  }
  return Object.freeze(tree)
}

export const agentrq = freeze({
  // The web build clears attachment bytes by messaging its service worker.
  // There is none here, so the page asks the shell instead.
  attachments: {
    forgetWorkspace: call('attachments_forget_workspace', ['workspaceId']),
    forgetTask: call('attachments_forget_task', ['workspaceId', 'taskId']),
    forgetAll: call('attachments_forget_all'),
  },

  /** Always `true`. */
  isDesktop: value('boolean'),
  /** Node's name for the operating system: `darwin`, `win32` or `linux`. */
  platform: value('string'),
  /** The shell's own component versions, keyed as that shell names them. */
  versions: value('object'),

  connection: {
    /**
     * `canCancel` is whether this screen has somewhere to go back to — true
     * for a profile that was added and never connected, false on a first run.
     *
     * @returns {Promise<{configured: boolean, serverUrl: string, locked: boolean, canCancel: boolean}>}
     */
    get: call('connection_get'),
    /** Probe a URL without storing it, so the screen can report before committing. */
    validate: call('connection_validate', ['url']),
    /** Validate, store, and reload the window on success. */
    save: call('connection_save', ['url']),
    /**
     * Discard the profile being set up and return to the previous one. The
     * shell replaces the window, so the caller does not navigate.
     *
     * @returns {Promise<boolean>} false when there was nothing to go back to
     */
    cancel: call('connection_cancel'),
  },

  notifications: {
    /** @returns {Promise<{supported: boolean, mutedWorkspaces: string[]}>} */
    get: call('notifications_get'),
    setMuted: call('notifications_set_muted', ['workspaceId', 'muted']),
  },

  profiles: {
    /**
     * Signed-in profiles and which one is in use.
     *
     * Names and servers only — a session or a cookie never crosses this
     * boundary.
     *
     * @returns {Promise<{ activeProfileId: string, profiles: Array<{id: string, label: string, serverUrl: string, active: boolean}> }>}
     */
    get: call('profiles_get'),
    /** Switch profiles. The shell replaces the window; the page does not reload itself. */
    switch: call('profiles_switch', ['id']),
    /** Add a profile and switch into it, landing on the connection screen. With no label, the profile is numbered. */
    add: call('profiles_add', ['label']),
    rename: call('profiles_rename', ['id', 'label']),
    /** Remove a profile and forget its session. */
    remove: call('profiles_remove', ['id']),
  },

  files: {
    /**
     * Open a local file that a message linked to.
     *
     * The `file:` URL crosses as-is; the shell decides what may be opened and
     * what is only revealed, because that judgement must not live on the side
     * of the boundary that renders message content.
     *
     * @returns {Promise<{ok: boolean, revealed?: boolean, error?: string}>}
     *          `revealed` is true when the file was shown in the file manager
     *          rather than opened, so the app can say which happened.
     */
    open: call('files_open', ['fileUrl']),
  },

  downloads: {
    /**
     * A download the page started has ended: `{ id, path, ok }`. `path` is
     * where it was saved, '' when the webview did not say.
     */
    onFinished: event('agentrq:downloads:finished'),
    /**
     * Show a finished download in the file manager. Only an `id` the shell
     * issued crosses, so the page cannot name a path to reveal.
     *
     * @returns {Promise<boolean>} false when the id is unknown or the file is gone
     */
    reveal: call('downloads_reveal', ['id']),
  },

  clipboard: {
    /**
     * Put text on the system clipboard.
     *
     * The page has `navigator.clipboard`, but that one refuses to write from a
     * document which is not focused. The shell's has no such condition, so a
     * copy here always lands.
     *
     * @returns {Promise<boolean>}
     */
    write: call('clipboard_write', ['text']),
  },

  emoji: {
    /**
     * Open the system's emoji keyboard on the focused field. Only macOS and
     * Windows have one the shell can open.
     *
     * @returns {Promise<boolean>} whether it opened
     */
    showPanel: call('emoji_show_panel'),
  },

  dialog: {
    /**
     * Show the platform's folder chooser, opened at `currentPath`.
     *
     * @returns {Promise<string>} the chosen path, or '' if dismissed
     */
    chooseDirectory: call('dialog_choose_directory', ['currentPath']),
  },

  navigation: {
    /**
     * An in-app route, whenever the shell asks the app to go somewhere: a
     * notification click, a deep link, the tray, the global shortcut, or the
     * menu.
     */
    onNavigate: event('agentrq:navigate'),
  },

  extensions: {
    /**
     * What is already known — the cached catalogue, and what is installed.
     *
     * Never searches. GitHub answers ten searches a minute unauthenticated, and
     * spending that on somebody opening a screen would leave nothing for the
     * person who actually asked.
     *
     * @returns {Promise<{index: object, installed: string[]}>}
     */
    state: call('extensions_state'),

    /** Go and look again. A deliberate act, from a button. */
    refresh: call('extensions_refresh'),

    /**
     * Pick a folder and read what is in it. Installs nothing.
     *
     * Two steps, because a grant is a question: this answers what the extension
     * is and what it would be allowed to reach, and the screen that follows asks
     * before anything is written. A single call would have to install first and
     * ask afterwards, which is not a permission.
     *
     * @returns {Promise<{ok: boolean, cancelled?: boolean, reason?: string, path?: string, manifest?: object, compatible?: boolean, reasons?: string[], shortcutProblems?: string[]}>}
     */
    chooseFolder: call('extensions_choose_folder'),

    /** Install what `chooseFolder` found, with what the user agreed to. */
    installLocal: call('extensions_install_local', ['path'], { options: AGREED }),

    /**
     * Install a catalogue entry, named rather than described.
     *
     * Only the repository name crosses: the shell resolves it against its own
     * index, so what gets downloaded is decided by what this app discovered,
     * never by what the page says it discovered.
     */
    installFromCatalogue: call('extensions_install_catalogue', ['fullName'], { options: AGREED }),

    /** Remove it, its settings, its grant and anything it scheduled. */
    uninstall: call('extensions_uninstall', ['name']),

    /** Stop it without removing it — including whatever it had scheduled. */
    setEnabled: call('extensions_set_enabled', ['name', 'enabled']),

    /** Save its settings and reload it, so it sees them. */
    configure: call('extensions_configure', ['name', 'values']),

    /**
     * Change what it may answer when an agent asks permission to run something.
     *
     * `none`, `deny` or `decide`, never above what its manifest asked for. This
     * is the switch that makes consent to be asked revocable without an
     * uninstall — an extension refusing every tool call has to be stoppable by
     * somebody who does not yet know it is the cause.
     */
    setHookConsent: call('extensions_set_hook_consent', ['name', 'level']),

    /**
     * Whether account-wide tools can be used.
     *
     * The supervisor needs an OAuth authorisation the app does not hold until
     * somebody gives it — so this is a question the Extensions screen asks, and
     * `authorize` is the button that answers it.
     */
    supervisor: call('extensions_supervisor'),

    /** Ask the user to authorise account-wide access. Opens a window. */
    authorize: call('extensions_authorize'),

    /** Give it back. The next account-wide call asks again. */
    deauthorize: call('extensions_deauthorize'),

    /**
     * What extensions contribute has changed underneath the app.
     *
     * The host disables an extension after three failures, and nothing about
     * that involves a navigation — so a sidebar row and the key it holds would
     * otherwise stay until the user happened to leave the Extensions screen.
     */
    onChanged: event('agentrq:extensions:changed'),

    /**
     * What extensions contribute to one surface, for this context.
     *
     * The context goes *out* rather than the entries coming *in*: an entry's
     * `when(task)` is a function in the extension host, and a function cannot
     * cross. Sending the task is what lets a menu row decide whether it belongs
     * on this particular task instead of every one of them.
     *
     * **`context` must already be a plain object.** A Vue reactive task is a
     * Proxy, which does not cross a process boundary, so the caller flattens it.
     *
     * `surface` is `page`, `workspace-action` or `task-menu`.
     *
     * @returns {Promise<Array<{owner: string, id: string, label: string, order: number}>>}
     */
    entries: call('extensions_entries', ['surface'], { optional: { context: {} } }),

    /**
     * The code for a drawer, named by format.
     *
     * Answers with text, which the page hands to a sandboxed frame to run —
     * never to itself. Only a format crosses, so the page cannot name a file.
     */
    drawer: call('extensions_drawer', ['format']),

    /**
     * Run one, and get back what it wants drawn.
     *
     * @returns {Promise<{ok: boolean, view?: object|null, reason?: string}>}
     */
    invoke: call('extensions_invoke', ['target'], { optional: { context: {} } }),
  },

  updates: {
    /** @returns {Promise<{status: string, detail: string, version: string, enabled: boolean}>} */
    get: call('update_get'),
    /** The menu's "Check for Updates…" also routes through here. */
    check: call('update_check'),
    /** Restart into the downloaded version. */
    installNow: call('update_install'),

    /**
     * Update by running the one-command installer instead.
     *
     * For the builds that cannot replace themselves, such as an unsigned macOS
     * app. The installer quits this app, installs, and reopens it, so nothing
     * after this resolves.
     */
    installViaScript: call('update_install_via_script'),

    /**
     * Every change of update state. The shell may have settled on a state
     * before this page existed — a check runs at launch — so the current one
     * is delivered at once too.
     */
    onStatus: event('agentrq:update:status', { initial: 'update_get' }),
  },

  sidePanel: {
    /** Which guest the panel shows its page in; the shell names its own. */
    guest: value('string'),
    /** The View menu's Side Panel item, and its Cmd/Ctrl+\ accelerator. */
    onToggle: event('agentrq:side-panel:toggle'),
    /** An Extension asking for the panel to show one of its pages, or a web page: its URL. */
    onOpen: event('agentrq:side-panel:open'),
    /** Cmd/Ctrl+F pressed while the page in the panel has focus. */
    onFind: event('agentrq:side-panel:find'),
    /** @returns {Promise<Array<{ owner: string, extension: string, id: string, label: string, url: string }>>} */
    pages: call('side_panel_pages'),
    /** "Open in browser": the ordinary link rule decides what leaves. */
    openExternal: call('side_panel_open_external', ['url']),
    /** A page in the panel asking for a permission: `{ id, guestId, origin, permissions }`. */
    onPermissionRequest: event('agentrq:side-panel:permission-request'),
    /** A question stopped waiting — answered, timed out, or its page went away: its id. */
    onPermissionSettled: event('agentrq:side-panel:permission-settled'),
    /** `decision` is `allow` or `block`. */
    answerPermission: call('side_panel_permission_answer', ['id', 'decision']),
    /** @returns {Promise<Array<{ origin: string, permissions: Array<{ permission: string, decision: 'allow'|'block' }> }>>} */
    permissions: call('side_panel_permissions'),
    /** Remove one decision, or every decision of a site; answers with the list after. */
    removePermission: call('side_panel_permission_remove', ['origin', 'permission']),
  },

  view: {
    /**
     * Zoom and full screen, for the title bar's window menu on macOS.
     *
     * @returns {Promise<{zoom: number, fullScreen: boolean}>}
     */
    get: call('view_get'),
    /** `direction` is `in`, `out` or `reset`. */
    zoom: call('view_zoom', ['direction']),
    toggleFullScreen: call('view_fullscreen'),
  },

  theme: {
    /**
     * Tell the shell which theme the app is using, so the native chrome follows
     * the app's own setting rather than the operating system's.
     */
    set: call('theme_set', ['theme']),
  },
})

/**
 * Every member, as `[path, member]` in declaration order: `['profiles.add',
 * { kind: 'call', … }]`.
 */
export function members(tree = agentrq, prefix = '') {
  return Object.entries(tree).flatMap(([key, member]) => {
    const path = prefix ? `${prefix}.${key}` : key
    return 'kind' in member ? [[path, member]] : members(member, path)
  })
}

/** The object a call sends its command, for the arguments it was given. */
export function payloadOf(member, args) {
  const payload = {}
  member.params.forEach((name, i) => (payload[name] = args[i]))
  let next = member.params.length
  // A default applies, as in a JS signature, only to what was not given.
  const given = (value, fallback) => (value === undefined ? structuredClone(fallback) : value)
  for (const [name, fallback] of Object.entries(member.optional ?? {})) {
    payload[name] = given(args[next++], fallback)
  }
  for (const [name, fallback] of Object.entries(member.options ?? {})) {
    payload[name] = given(args[next]?.[name], fallback)
  }
  return payload
}

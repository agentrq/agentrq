// Copyright 2027 Contextual, Inc. https://agentrq.com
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
 *   taken positionally.
 * - an **event** subscribes its one callback to `event` and returns an
 *   unsubscribe. Only the event's payload reaches the callback. With `initial`,
 *   it also invokes that command once and delivers its answer.
 * - a **value** is a property of the given `type`.
 *
 * Kept deliberately narrow: every addition here is a hole in the boundary
 * between the page and the machine. Each call is an explicit request the page
 * can make, never a handle to a shell object.
 */

const call = (command, params = []) => Object.freeze({ kind: 'call', command, params: Object.freeze(params) })
const event = (name, more = {}) => Object.freeze({ kind: 'event', event: name, ...more })
const value = (type) => Object.freeze({ kind: 'value', type })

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
    /** The shell asking for the panel to show a web page: its URL. */
    onOpen: event('agentrq:side-panel:open'),
    /** Cmd/Ctrl+F pressed while the page in the panel has focus. */
    onFind: event('agentrq:side-panel:find'),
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
  return Object.fromEntries(member.params.map((name, i) => [name, args[i]]))
}

// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Links inside rendered message content: following one to a local file, and
 * copying any of them.
 *
 * A `file:` href cannot simply be left on the anchor. DOMPurify's default URI
 * allowlist has no `file:` in it, so the sanitiser strips the href and leaves
 * `<a>plan.md</a>` — text that looks like a link and does nothing. Relaxing the
 * allowlist would not help either: a browser tab refuses to navigate to
 * `file://` from an http page, and in the desktop shell a `file:` URL arriving
 * from a message body is exactly the shape of link that must never be followed
 * (`classifyLink` blocks it, deliberately).
 *
 * So the path rides in a `data-file-url` attribute, which survives sanitising,
 * and the anchor carries no href. Clicking it is a request the app answers
 * here, not a navigation — which also means the answer can differ by platform
 * without the markdown differing.
 */
import { APP_LINK_ATTR } from '../utils/textLinks';

/** Where `renderMarkdown` parks the URL, and what the click handler looks for. */
export const FILE_LINK_ATTR = 'data-file-url';
export const FILE_LINK_SELECTOR = `[${FILE_LINK_ATTR}]`;

/**
 * The file URL a click or keypress asked for, or '' when it asked for nothing.
 *
 * Message bodies are injected as HTML in half a dozen views, so activation is
 * delegated from the app root rather than bound per view — which means this
 * sees every click and every keystroke in the application and must decide
 * quickly that almost all of them are not its business. Space in particular
 * cannot be swallowed up front: that would stop people typing.
 *
 * @param {Event} event
 * @returns {string}
 */
export function fileLinkFromEvent(event) {
  if (event?.type === 'keydown' && event.key !== 'Enter' && event.key !== ' ') return '';
  // `closest` walks up from the click target, which is usually a text node's
  // parent inside the anchor rather than the anchor itself.
  const anchor = event?.target?.closest?.(FILE_LINK_SELECTOR);
  return anchor?.getAttribute(FILE_LINK_ATTR) || '';
}

/**
 * Where `renderMarkdown` parks the text a link's copy button puts on the
 * clipboard — the decoded path for a local file, the URL for anything else.
 */
export const COPY_TEXT_ATTR = 'data-copy-text';
export const COPY_SELECTOR = `[${COPY_TEXT_ATTR}]`;

/** Marks a copy button that copies code (a block or inline) rather than a link target. */
export const COPY_KIND_ATTR = 'data-copy-kind';
export const COPY_KIND_CODE = 'code';

/**
 * Whether a copy click was for code, which is counted and announced apart
 * from a link's.
 *
 * @param {Event} event
 * @returns {boolean}
 */
export function isCodeCopyEvent(event) {
  return event?.target?.closest?.(COPY_SELECTOR)?.getAttribute(COPY_KIND_ATTR) === COPY_KIND_CODE;
}

// A code block can be long, so its toast names it by its first line instead.
function codePreview(text) {
  const lines = text.split('\n');
  const first = lines.find((line) => line.trim()) || '';
  const clipped = first.trim().slice(0, 60);
  return clipped.length < first.trim().length || lines.length > 1 ? `${clipped}…` : clipped;
}

/**
 * The text a copy button was clicked for, or '' when the click was not one.
 *
 * Buttons fire a click of their own on Enter and space, so unlike a file link
 * this needs no keyboard case.
 *
 * @param {Event} event
 * @returns {string}
 */
export function copyTargetFromEvent(event) {
  if (event?.type !== 'click') return '';
  return event?.target?.closest?.(COPY_SELECTOR)?.getAttribute(COPY_TEXT_ATTR) || '';
}

/**
 * Put text on the clipboard.
 *
 * The desktop shell is asked first, because the browser's Clipboard API
 * refuses to write from a document that is not focused — true of the window
 * behind a dialog, and true again the moment anything steals focus between the
 * click and the write. The shell's clipboard has no such condition. In the
 * browser there is nothing else to use.
 *
 * @param {string} text
 * @param {{ bridge?: unknown, clipboard?: Clipboard }} context
 */
export async function writeClipboard(text, { bridge, clipboard }) {
  if (typeof bridge?.write === 'function') {
    await bridge.write(text);
    return;
  }
  await clipboard.writeText(text);
}

/** How long a copy button shows its double check. */
export const COPIED_MS = 1500;

/** On a button for as long as it says it copied; style.css draws the double check. */
export const COPIED_ATTR = 'data-just-copied';

const copiedButtons = new WeakMap();

/**
 * Turn a rendered copy button's icon into the double check for a moment.
 *
 * An attribute and not a new icon in the DOM: a diagram's button belongs to
 * Vue, which must find the nodes it made.
 *
 * @param {Element} button
 */
export function showCopied(button) {
  const shown = copiedButtons.get(button);
  clearTimeout(shown?.timer);
  const label = shown ? shown.label : button.getAttribute('aria-label');
  button.setAttribute(COPIED_ATTR, '');
  button.setAttribute('aria-label', 'Copied');
  const timer = setTimeout(() => {
    button.removeAttribute(COPIED_ATTR);
    button.setAttribute('aria-label', label);
    copiedButtons.delete(button);
  }, COPIED_MS);
  copiedButtons.set(button, { label, timer });
}

/**
 * Put a link's target on the clipboard.
 *
 * @param {string} text
 * @param {{ copyText?: (text: string) => Promise<void>, code?: boolean }} context
 *        `code` for a code block, whose toast shows its first line, not all of it.
 * @returns {Promise<{ tone: 'success'|'error', title: string, message: string }>}
 *          the target is the message either way — on success so it is clear
 *          *what* was copied, and on failure so it can still be read off the
 *          screen and selected by hand.
 */
export async function copyLinkTarget(text, { copyText, code = false }) {
  const message = code ? codePreview(text) : text;
  try {
    await copyText?.(text);
    return { tone: 'success', title: code ? 'Copied code' : 'Copied', message };
  } catch {
    // Denied permission, or no secure context.
    return { tone: 'error', title: code ? 'Could not copy code' : 'Could not copy', message };
  }
}

/** What following the link can do, given where the app is running. */
export const FileLinkAction = {
  /** Ask the desktop shell to open or reveal it. */
  Open: 'open',
  /** No shell to ask: hand the person the path so they can open it themselves. */
  Copy: 'copy',
};

/**
 * The filesystem path a `file:` URL names, decoded for display.
 *
 * Returns '' for anything that is not a local file URL — including
 * `file://server/share/x`, which names a machine that is not this one.
 *
 * @param {string} rawUrl
 * @returns {string}
 */
export function filePathFromUrl(rawUrl) {
  let url;
  try {
    url = new URL(String(rawUrl ?? ''));
  } catch {
    return '';
  }
  if (url.protocol !== 'file:') return '';
  // An empty host is the ordinary `file:///path`; "localhost" is the same thing
  // spelled out. Any other host is a remote share this app cannot reach.
  if (url.host && url.host !== 'localhost') return '';

  let path;
  try {
    path = decodeURIComponent(url.pathname);
  } catch {
    // A stray `%` in a filename is not a reason to lose the whole link.
    path = url.pathname;
  }

  // Windows drive paths arrive as `/C:/Users/…`; the leading slash is an
  // artefact of the URL form and not part of the path.
  return /^\/[A-Za-z]:/.test(path) ? path.slice(1) : path;
}

/**
 * Which of the two things a click can do here.
 *
 * The bridge is checked as well as the platform because those are different
 * questions: a desktop build whose bridge predates this feature is still
 * "desktop", and calling a method it does not have would fail silently — the
 * very bug this is fixing. Copying the path is the honest fallback.
 *
 * @param {{ isDesktop: boolean, bridge: unknown }} context
 */
export function fileLinkAction({ isDesktop, bridge }) {
  return isDesktop && typeof bridge?.open === 'function' ? FileLinkAction.Open : FileLinkAction.Copy;
}

/**
 * Follow a local file link.
 *
 * @param {string} rawUrl the `file:` URL from the anchor
 * @param {{ isDesktop: boolean, bridge?: unknown, copyText?: (text: string) => Promise<void> }} context
 * @returns {Promise<{ tone: 'success'|'info'|'error', message: string }>} `message`
 *          is '' when the outcome speaks for itself — the file opened, and a
 *          toast saying so would only be in the way.
 */
export async function followFileLink(rawUrl, { isDesktop, bridge, copyText }) {
  const path = filePathFromUrl(rawUrl);
  if (!path) {
    return { tone: 'error', message: 'That link does not point at a file on this computer.' };
  }

  if (fileLinkAction({ isDesktop, bridge }) === FileLinkAction.Open) {
    let result;
    try {
      result = await bridge.open(rawUrl);
    } catch (err) {
      return { tone: 'error', message: err?.message || `Could not open ${path}` };
    }
    if (!result?.ok) return { tone: 'error', message: result?.error || `Could not open ${path}` };
    // Programs and scripts are shown rather than run, so say which happened —
    // otherwise a file manager appearing instead of the editor looks like a bug.
    return result.revealed
      ? { tone: 'info', message: `AgentRQ does not run files, so ${path} is shown in your file manager instead.` }
      : { tone: 'success', message: '' };
  }

  const preamble = 'A browser cannot open a file on your computer.';
  try {
    await copyText?.(path);
    return { tone: 'info', message: `${preamble} The path is on your clipboard: ${path}` };
  } catch {
    // Clipboard access is denied often enough (no permission, no secure
    // context) that the path itself has to be the fallback.
    return { tone: 'info', message: `${preamble} The file is at ${path}` };
  }
}

/** Rendered message content: every view that injects markdown wraps it in this. */
export const MESSAGE_CONTENT_SELECTOR = '.md-body';

/** Links the app collects from messages, such as a task's Links note: they open where the message's own would. */
export const MESSAGE_LINKS_SELECTOR = '[data-message-links]';

/** AgentRQ's own sign-in, which has to land in the profile's session, not the panel's. */
const SIGN_IN_PATH = '/api/v1/auth/';

/**
 * The web address a click on a link in a task or message asked to open beside
 * the app, or '' when the click is not one for the desktop side panel.
 *
 * Only a plain primary click: Cmd/Ctrl, Shift or Alt with it is somebody
 * asking for the page *elsewhere*, and is left to reach the shell, which opens
 * the system browser exactly as before. Only `http(s)` links inside rendered
 * content, or gathered from it — a link the app draws itself is not one a
 * person reads in a message. And never AgentRQ's own sign-in: the panel keeps
 * its own cookies, so signing in there would leave the app signed out.
 *
 * @param {MouseEvent} event
 * @returns {string}
 */
export function panelLinkFromEvent(event) {
  const url = messageLinkFromEvent(event);
  if (!url || (url.protocol !== 'http:' && url.protocol !== 'https:')) return '';
  // A relative link is the app itself, which the router already handles.
  if (url.origin === globalThis.location?.origin) return '';
  if (url.pathname.startsWith(SIGN_IN_PATH)) return '';
  return url.href;
}

/**
 * The in-app path a click on a full link to a page of this server asked for,
 * or '' when the click is not one.
 *
 * In the desktop app the page's origin is not the server's, so a link like
 * `https://app.agentrq.com/pano/…` would otherwise leave for the side panel or
 * the browser, which have no `at` cookie and show the sign-in page. The router
 * says what is a page, so an add-on's pages (a team's project) are too. A
 * `meta.signedOut` page is left out: it would take the whole app's place.
 *
 * @param {MouseEvent} event
 * @param {string|string[]} origin the server's origin, from `serverOrigin()`,
 *   or every origin of it (`ownOrigins`)
 * @param {{ resolve: (path: string) => { matched: unknown[], meta: object } }} router
 * @returns {string}
 */
export function serverLinkFromEvent(event, origin, router) {
  const url = messageLinkFromEvent(event);
  if (!url || ![].concat(origin).includes(url.origin)) return '';
  const to = url.pathname + url.search + url.hash;
  // The server's files and API are no page: only the not-found one fits them.
  const { matched, meta } = router.resolve(to);
  return matched.length && !meta.notFound && !meta.signedOut ? to : '';
}

/**
 * Moves a click on a full link to another of this server's origins onto the
 * page's own, and says whether it did. In the home region the app answers at
 * its region's host and at the one with no region, and the session cookie
 * belongs to one host alone: at the other the link would show the sign-in
 * page. Only the address changes, so a Cmd/Ctrl-click still opens a new tab.
 * Never AgentRQ's own sign-in, which works at either.
 *
 * @param {MouseEvent} event
 * @param {string[]} origins this server's (`ownOrigins`)
 * @param {string} [here] the page's origin
 * @returns {boolean}
 */
export function rehomeServerLink(event, origins, here = globalThis.location?.origin) {
  if (event?.type !== 'click' || event.defaultPrevented || event.button !== 0) return false;
  const anchor = event.target?.closest?.('a[href]');
  if (!anchor?.closest(`${MESSAGE_CONTENT_SELECTOR}, ${MESSAGE_LINKS_SELECTOR}`)) return false;
  let url;
  try {
    url = new URL(anchor.getAttribute('href'), here);
  } catch {
    return false;
  }
  if (url.origin === here || !origins.includes(url.origin) || url.pathname.startsWith(SIGN_IN_PATH)) return false;
  anchor.setAttribute('href', here + url.pathname + url.search + url.hash);
  return true;
}

/**
 * The in-app path a click on bare text an add-on linked (an issue key) asked
 * for, or '' when the click is not one. Followed by the router in both
 * builds: the browser would load the whole app again, and the desktop app has
 * nowhere else to go.
 *
 * @param {MouseEvent} event
 * @returns {string}
 */
export function appLinkFromEvent(event) {
  const anchor = messageAnchorFromEvent(event);
  return anchor?.hasAttribute(APP_LINK_ATTR) ? anchor.getAttribute('href') : '';
}

// The anchor a plain primary click on a link in rendered content was on, or null.
function messageAnchorFromEvent(event) {
  if (event?.type !== 'click' || event.defaultPrevented) return null;
  if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return null;

  const anchor = event.target?.closest?.('a[href]');
  if (!anchor || anchor.hasAttribute('download') || !anchor.closest(`${MESSAGE_CONTENT_SELECTOR}, ${MESSAGE_LINKS_SELECTOR}`)) return null;
  return anchor;
}

// The URL a plain primary click on a link in rendered content asked for, or null.
function messageLinkFromEvent(event) {
  const anchor = messageAnchorFromEvent(event);
  if (!anchor) return null;

  try {
    return new URL(anchor.getAttribute('href'), globalThis.location?.href);
  } catch {
    return null;
  }
}

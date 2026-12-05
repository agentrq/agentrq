// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

/**
 * The functions page tools run inside the page, in an isolated world of its
 * own, so the page's scripts can neither see nor patch them. Each is sent as
 * its source text, so none may use anything from outside its own body.
 */

/**
 * What the page shows: its title, the elements an agent can act on, numbered
 * from 1, and its visible text. Returns [outline, ...elements], so the worker
 * keeps a handle on element n as ref n. A password or card field's value is
 * never read.
 */
export function outline({ maxElements, maxText, maxLabel }) {
  const clean = (text, max) => {
    const s = String(text ?? '').replace(/\s+/g, ' ').trim()
    return s.length > max ? `${s.slice(0, max - 1)}…` : s
  }
  const ROLES = { A: 'link', BUTTON: 'button', SELECT: 'combobox', TEXTAREA: 'textbox', SUMMARY: 'button' }
  const INPUT_ROLES = { checkbox: 'checkbox', radio: 'radio', submit: 'button', button: 'button', reset: 'button', image: 'button', range: 'slider', file: 'file' }
  const ARIA = ['button', 'link', 'checkbox', 'radio', 'tab', 'menuitem', 'option', 'switch', 'combobox', 'textbox', 'searchbox']
  const roleOf = (el) => {
    const aria = el.getAttribute('role')
    if (ARIA.includes(aria)) return aria
    if (el.tagName === 'A') return el.hasAttribute('href') ? 'link' : null
    if (el.tagName === 'INPUT') return el.type === 'hidden' ? null : (INPUT_ROLES[el.type] ?? 'textbox')
    if (ROLES[el.tagName]) return ROLES[el.tagName]
    return el.isContentEditable && !el.parentElement?.isContentEditable ? 'textbox' : null
  }
  const shown = (el) => {
    const box = el.getBoundingClientRect()
    return box.width > 0 && box.height > 0 && getComputedStyle(el).visibility !== 'hidden'
  }
  const labelOf = (el) => {
    const by = (el.getAttribute('aria-labelledby') ?? '').split(' ').map((id) => document.getElementById(id)?.textContent ?? '')
    const labels = [...(el.labels ?? [])].map((l) => l.textContent)
    return clean(
      [el.getAttribute('aria-label'), by.join(' '), labels.join(' '), el.getAttribute('placeholder'), el.getAttribute('alt'), el.getAttribute('title'), el.textContent].find(
        (s) => clean(s, maxLabel),
      ),
      maxLabel,
    )
  }
  const stateOf = (el, role) => {
    const autocomplete = (el.getAttribute('autocomplete') ?? '').toLowerCase().split(' ')
    if (el.type === 'password' || autocomplete.some((token) => token.endsWith('-password'))) return ' (password)'
    if (autocomplete.some((token) => token.startsWith('cc-'))) return ' (payment)'
    if (role === 'checkbox' || role === 'radio') return el.checked ? ' checked' : ''
    if (el.tagName === 'SELECT') return ` value="${clean(el.selectedOptions[0]?.textContent, maxLabel)}"`
    if (role === 'textbox' && el.value) return ` value="${clean(el.value, maxLabel)}"`
    return ''
  }

  const elements = []
  const lines = [`Page: ${clean(document.title, maxLabel)} (${location.href})`]
  const walk = (root) => {
    for (const el of root.children) {
      if (elements.length >= maxElements) return
      const role = roleOf(el)
      if (role && !el.disabled && shown(el)) {
        elements.push(el)
        lines.push(`[${elements.length}] ${role} "${labelOf(el)}"${stateOf(el, role)}`)
      }
      if (el.shadowRoot) walk(el.shadowRoot)
      walk(el)
    }
  }
  walk(document.body ?? document.documentElement)
  if (elements.length >= maxElements) lines.push(`(only the first ${maxElements} elements)`)
  lines.push('', 'Text:', clean(document.body?.innerText, maxText))
  return [lines.join('\n'), ...elements]
}

/**
 * Bring `this` element into view and say where its middle is, in the
 * viewport's CSS pixels, and whether it is a password or card field. An
 * element gone from the page, or with something else on top of it, has no
 * point: clicking there would land on what is under it.
 */
export function point() {
  if (!this.isConnected) return { problem: 'is no longer on the page' }
  this.scrollIntoView({ block: 'center', inline: 'center' })
  const box = this.getBoundingClientRect()
  if (!box.width || !box.height) return { problem: 'is no longer shown' }
  const x = box.left + box.width / 2
  const y = box.top + box.height / 2
  // A label for this field counts as the field: clicking it focuses the field.
  const hit = this.getRootNode().elementFromPoint(x, y)
  if (hit && hit !== this && !this.contains(hit) && hit.closest('label')?.control !== this) return { problem: 'is covered by another element' }
  const autocomplete = (this.getAttribute('autocomplete') ?? '').toLowerCase().split(' ')
  const password = this.type === 'password' || autocomplete.some((token) => token.endsWith('-password'))
  const sensitive = password ? 'password' : autocomplete.some((token) => token.startsWith('cc-')) ? 'payment' : null
  return { x, y, sensitive }
}

/**
 * What has the focus, through open shadow roots: whether it is `this`, or in
 * it, and whether it is a password or card field. Called on the window, only
 * the second.
 */
export function focused() {
  let el = document.activeElement
  while (el?.shadowRoot?.activeElement) el = el.shadowRoot.activeElement
  const autocomplete = (el?.getAttribute?.('autocomplete') ?? '').toLowerCase().split(' ')
  const password = el?.type === 'password' || autocomplete.some((token) => token.endsWith('-password'))
  const sensitive = password ? 'password' : autocomplete.some((token) => token.startsWith('cc-')) ? 'payment' : null
  const inside = this?.nodeType !== 1 || el === this || this.contains(el) || !!this.shadowRoot?.contains(el)
  return { inside, sensitive }
}

/** Select what `this` field holds, so typing replaces it. */
export function selectAll() {
  if (typeof this.select === 'function') return this.select()
  const range = document.createRange()
  range.selectNodeContents(this)
  getSelection().removeAllRanges()
  getSelection().addRange(range)
}

/** The part of the page in view, in CSS pixels, and how dense the screen is. */
export function viewport() {
  return { x: scrollX, y: scrollY, width: innerWidth, height: innerHeight, dpr: devicePixelRatio }
}

/** Whether the page's visible text has `text`. */
export function hasText(text) {
  return (document.body?.innerText ?? '').includes(text)
}

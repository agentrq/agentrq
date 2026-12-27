// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/** How the hook and event forms behave at the keyboard. */

import { nextTick } from 'vue';

/**
 * What a keydown in a form asks for: 'submit' on Cmd+Enter or Ctrl+Enter
 * (from any field, a textarea too), 'cancel' on Escape, or ''.
 */
export function formKeyAction(event) {
  if (event.key === 'Enter' && (event.metaKey || event.ctrlKey)) return 'submit';
  if (event.key === 'Escape') return 'cancel';
  return '';
}

/**
 * Puts the cursor in the first field marked invalid, or on the first radio
 * of a group with an error, so a refused form says where to look. A group in
 * error is described by that error; one that is described by its help is not.
 */
export function focusFirstInvalid(form) {
  const field = form?.querySelector('[aria-invalid="true"], fieldset[aria-describedby$="-error"] input');
  field?.focus();
}

/**
 * Puts the cursor in a field, by its id, and the field in the middle of what
 * scrolls. What is closed around it is asked to open first, by a `reveal`
 * event that it cancels when it had to.
 */
export async function goToField(id) {
  const field = document.getElementById(id);
  if (field && !field.dispatchEvent(new Event('reveal', { bubbles: true, cancelable: true }))) await nextTick();
  field?.focus({ preventScroll: true });
  // A list of settings by its heading: its middle can be far from it.
  field?.scrollIntoView?.({ block: field.tagName === 'FIELDSET' ? 'start' : 'center' });
}

/** The keys that submit a form, as the keyboard in use names them. */
export function submitHint(mac) {
  return mac ? '⌘ Enter' : 'Ctrl Enter';
}

// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * `href` when it is plainly http(s), else ''. A `file:` URL is how a link
 * reaches the machine, and `javascript:` runs in the page.
 */
export function safeHref(href) {
  const value = String(href ?? '').trim();
  return /^https?:\/\//i.test(value) ? value : '';
}

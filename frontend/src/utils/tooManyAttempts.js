// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * How long to wait, from the 429 that root sign-in and the admin sign-in
 * answer once a client's tries are used up.
 */
export function tooManyAttempts(res) {
  const minutes = Math.ceil(Number(res.headers.get('Retry-After') || 600) / 60);
  return `Too many attempts. Try again in ${minutes} minute${minutes === 1 ? '' : 's'}.`;
}

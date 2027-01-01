// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Whether fetchAdminLicense's answer says there are more accounts than the key
 * allows. The server sends `accounts` only under a key that limits them.
 */
export const overLicense = (status) => status?.accounts > status?.key?.maxUsers;

/** "8 of 10 people", or '' under a license that sets no number. */
export function licensePeople(status) {
  if (status?.accounts === undefined) return '';
  const max = status.key.maxUsers;
  return `${status.accounts} of ${max} ${max === 1 ? 'person' : 'people'}`;
}

/**
 * Whether the server runs under a commercial license whose key is in force, as
 * an expired one is until the server locks, by fetchAdminLicense's answer.
 */
export const commercialInForce = (status) => status?.edition === 'commercial' && (status.status === 'ok' || (status.status === 'expired' && !status.locked));

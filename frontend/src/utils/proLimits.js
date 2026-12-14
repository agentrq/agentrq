// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// A limit the server set, offered as a reason to switch to AgentRQ Pro.

/** The refusal of an account already in the most teams the server allows. */
export const TEAM_LIMIT = 'teamLimit';

/** The words of the link that asks for Pro. */
export const PRO_LINK_LABEL = 'Switch to Pro for more limits';

const PRO_EMAIL = 'hi@agentrq.com';

/** Whether err is the server refusing a new team for the account's team limit. */
export function isTeamLimit(err) {
  return err?.reason === TEAM_LIMIT;
}

/** The mail link asking for Pro, for the team limit the server gave. */
export function proLimitsMailto(message = '') {
  const subject = 'AgentRQ Pro: more teams per account';
  const body = [
    'Hi AgentRQ team,',
    '',
    'Our server limits how many teams one account may be in, and we would like more. Please tell us about AgentRQ Pro.',
    '',
    message ? `What the server said: ${message}` : '',
    `Server: ${window.location.origin}`,
    '',
    'Thanks!',
  ].filter((line, i, all) => line !== '' || all[i - 1] !== '').join('\n');
  return `mailto:${PRO_EMAIL}?subject=${encodeURIComponent(subject)}&body=${encodeURIComponent(body)}`;
}

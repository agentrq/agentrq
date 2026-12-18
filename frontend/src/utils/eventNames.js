// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Event and workflow names, one rule for both: they are written as text, in
 * publishEvent and the workflow text, so a space or a colon would be
 * ambiguous there. The server holds the same rule.
 */

const NAME_RE = /^[a-z][a-z0-9_]*$/;

/** The most a name may hold. */
export const MAX_NAME = 129;

/** What was typed, as a name: lowercase, spaces as underscores, the rest dropped. */
export function identifierName(raw) {
  return raw.toLowerCase().replace(/\s/g, '_').replace(/[^a-z0-9_]/g, '');
}

/** Why a name is refused, or '' when it is not; kind is 'event' or 'workflow'. */
export function eventNameProblem(name, kind) {
  if (!name) return `Give the ${kind} a name.`;
  if (!NAME_RE.test(name)) return 'Start with a letter; then only letters, digits and underscores.';
  if (name.length > MAX_NAME) return `Use at most ${MAX_NAME} characters.`;
  return '';
}

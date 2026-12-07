// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A GitHub issue report, written in the app and finished on GitHub: the
 * dialog fills GitHub's new-issue form through its query string, so nothing
 * passes through our server. Screenshots are added in GitHub's own editor.
 */

export const ISSUE_NEW_URL = 'https://github.com/agentrq/agentrq/issues/new';

// The longest link handed to GitHub; a longer one is cut off on the way.
export const MAX_ISSUE_URL = 8000;

/**
 * The kinds of report, each one of the repository's labels, with the outline
 * its description starts from.
 */
export const ISSUE_KINDS = [
  {
    value: 'bug', label: 'Bug', placeholder: 'Short summary of what went wrong',
    template: '**What happened**\n\n\n**Steps to reproduce**\n1. \n2. \n\n**What I expected**\n\n',
  },
  {
    value: 'enhancement', label: 'Feature', placeholder: 'Short summary of the idea',
    template: '**The problem**\n\n\n**What I would like**\n\n',
  },
  {
    value: 'question', label: 'Question', placeholder: 'Your question, in one line',
    template: '',
  },
  {
    value: 'documentation', label: 'Docs', placeholder: 'Which page, and what is missing or wrong',
    template: '**Page or section**\n\n\n**What is missing or wrong**\n\n',
  },
];

/** The kind named value, or the first. */
export function issueKind(value) {
  return ISSUE_KINDS.find((k) => k.value === value) ?? ISSUE_KINDS[0];
}

/**
 * The description to show after switching from kind `from` to kind `to`:
 * the new outline while the old one is untouched, else what was written.
 */
export function switchedDescription(description, from, to) {
  const untouched = description.trim() === '' || description === issueKind(from).template;
  return untouched ? issueKind(to).template : description;
}

/**
 * The issue's body: the description, and a line saying which build it came
 * from.
 *
 * @param {{ description: string, version: string, platform: string }} report
 */
export function issueBody({ description, version, platform }) {
  const text = description.trim();
  const build = `<sub>AgentRQ v${version} · ${platform}</sub>`;
  return text ? `${text}\n\n${build}` : build;
}

/** The link that opens GitHub's new-issue form, filled in. */
export function issueUrl({ title, body, label }) {
  const query = new URLSearchParams({ title: title.trim(), body, labels: label });
  return `${ISSUE_NEW_URL}?${query}`;
}

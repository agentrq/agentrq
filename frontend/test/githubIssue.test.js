// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect } from 'vitest'
import { ISSUE_KINDS, ISSUE_NEW_URL, issueBody, issueKind, issueUrl, switchedDescription } from '../src/utils/githubIssue.js'

describe('the kinds of issue', () => {
  it('are exactly the repository labels the report may carry', () => {
    expect(ISSUE_KINDS.map((k) => k.value)).toEqual(['bug', 'enhancement', 'question', 'documentation'])
  })

  it('falls back to a bug for a kind it does not know', () => {
    expect(issueKind('question').value).toBe('question')
    expect(issueKind('nope').value).toBe('bug')
  })
})

describe('switching kind', () => {
  const bug = issueKind('bug').template
  const feature = issueKind('enhancement').template

  it('swaps an untouched outline, or an empty one, for the new kind\'s', () => {
    expect(switchedDescription(bug, 'bug', 'enhancement')).toBe(feature)
    expect(switchedDescription('  ', 'question', 'bug')).toBe(bug)
  })

  it('keeps what was written', () => {
    expect(switchedDescription('It broke', 'bug', 'enhancement')).toBe('It broke')
  })
})

describe('the issue body', () => {
  it('carries the description and the build', () => {
    expect(issueBody({ description: '  It broke  ', version: '0.22.6', platform: 'desktop' }))
      .toBe('It broke\n\n<sub>AgentRQ v0.22.6 · desktop</sub>')
  })

  it('is only the build with no description', () => {
    expect(issueBody({ description: ' ', version: '1', platform: 'web' })).toBe('<sub>AgentRQ v1 · web</sub>')
  })
})

describe('the GitHub link', () => {
  it('fills the new-issue form', () => {
    const url = new URL(issueUrl({ title: ' Crash & burn ', body: 'Steps\n1. go', label: 'bug' }))
    expect(`${url.origin}${url.pathname}`).toBe(ISSUE_NEW_URL)
    expect(url.searchParams.get('title')).toBe('Crash & burn')
    expect(url.searchParams.get('body')).toBe('Steps\n1. go')
    expect(url.searchParams.get('labels')).toBe('bug')
  })
})

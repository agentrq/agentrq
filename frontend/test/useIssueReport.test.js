// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect } from 'vitest'
import { useIssueReport } from '../src/composables/useIssueReport.js'
import { issueKind, MAX_ISSUE_URL } from '../src/utils/githubIssue.js'

const make = () => useIssueReport({ version: '0.22.6', platform: () => 'web' })

describe('the report', () => {
  it('starts as a bug, with its outline, and cannot be sent untitled', () => {
    const r = make()
    expect(r.kind.value).toBe('bug')
    expect(r.description.value).toBe(issueKind('bug').template)
    expect(r.canSubmit.value).toBe(false)
  })

  it('swaps the outline with the kind until it is written in', () => {
    const r = make()
    r.setKind('documentation')
    expect(r.kind.value).toBe('documentation')
    expect(r.description.value).toBe(issueKind('documentation').template)
    r.description.value = 'The install page'
    r.setKind('question')
    expect(r.description.value).toBe('The install page')
  })

  it('links to GitHub with the title, the label and the build', () => {
    const r = make()
    r.title.value = 'Crash'
    r.setKind('enhancement')
    const url = new URL(r.url.value)
    expect(url.searchParams.get('labels')).toBe('enhancement')
    expect(url.searchParams.get('title')).toBe('Crash')
    expect(url.searchParams.get('body')).toContain('AgentRQ v0.22.6 · web')
    expect(r.canSubmit.value).toBe(true)
  })

  it('says when the link is too long for GitHub', () => {
    const r = make()
    r.title.value = 'Long'
    r.description.value = 'x'.repeat(MAX_ISSUE_URL)
    expect(r.tooLong.value).toBe(true)
    expect(r.canSubmit.value).toBe(false)
  })

  it('starts again from nothing', () => {
    const r = make()
    r.title.value = 'Crash'
    r.setKind('question')
    r.reset()
    expect([r.kind.value, r.title.value, r.description.value]).toEqual(['bug', '', issueKind('bug').template])
  })
})

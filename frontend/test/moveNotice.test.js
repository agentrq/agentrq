// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, expect, it } from 'vitest'
import { moveNotice } from '../src/utils/moveNotice'

describe('moveNotice', () => {
  it('says so when the agent it left cannot be stopped', () => {
    expect(moveNotice({ turnGoesOn: true })).toContain('cannot be stopped')
  })

  it('says only that it moved otherwise', () => {
    expect(moveNotice({})).toBe('Task moved')
    expect(moveNotice(undefined)).toBe('Task moved')
  })
})

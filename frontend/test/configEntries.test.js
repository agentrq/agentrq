// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect } from 'vitest'
import { storedEntry } from '../src/utils/configEntries'

describe('storedEntry', () => {
  it('has nothing stored for an entry of a list the server has not saved yet', () => {
    expect(storedEntry(undefined, { id: 'eu' })).toEqual({})
  })
})

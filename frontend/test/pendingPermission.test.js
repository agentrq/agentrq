// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/** Answering a task's permission request from a list, a board or the feed. */

import { describe, it, expect, vi, beforeEach } from 'vitest'

const sendPermissionVerdict = vi.fn(async () => ({}))
vi.mock('../src/api', () => ({ sendPermissionVerdict: (...a) => sendPermissionVerdict(...a) }))
const { answerPendingPermission, pendingPermission } = await import('../src/composables/usePendingPermission')

const card = (id, status, ids = { requestId: 'r' }) => ({ id, metadata: { type: 'permission_request', status, ...ids } })
const task = (...messages) => ({ id: 't', workspaceId: 'w', messages })

describe('the permission request a list answers', () => {
  beforeEach(() => sendPermissionVerdict.mockClear())

  it('is the newest that still waits', async () => {
    const t = task({ id: 'm0' }, card('m1', 'pending'), card('m2', 'pending'), card('m3', 'cancelled'), card('m4', 'allow_always'), { id: 'm5', metadata: { status: 'pending' } })
    expect(pendingPermission(t)).toEqual({ messageId: 'm2', requestId: 'r' })
    await answerPendingPermission(t, 'deny')
    expect(sendPermissionVerdict).toHaveBeenCalledWith('w', 't', 'r', 'deny', 'm2')
  })

  it('may be one from before the API went camelCase', () => {
    expect(pendingPermission(task(card('m1', 'pending', { request_id: 'old' })))).toEqual({ messageId: 'm1', requestId: 'old' })
  })

  it('is none once every request is answered or closed', async () => {
    await expect(answerPendingPermission(task(card('m1', 'cancelled')), 'allow')).rejects.toThrow('No pending permission request found')
    expect(pendingPermission({})).toBe(null)
    expect(sendPermissionVerdict).not.toHaveBeenCalled()
  })
})

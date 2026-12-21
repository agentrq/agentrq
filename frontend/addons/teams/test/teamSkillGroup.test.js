// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Teams' skill group in the slash menu: the team skills a workspace's agents
// load, after its own, while Teams is on.

import { describe, it, expect, vi, afterEach } from 'vitest'

const user = vi.hoisted(() => ({ addons: ['teams'] }))
vi.mock('../../../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  fetchUser: vi.fn(async () => ({ id: 'me', ...user })),
  searchWorkspaceSkills: vi.fn(async () => ({ skills: [{ name: 'x', workspaceEnabled: true }] })),
}))
vi.mock('../api', async (importOriginal) => ({
  ...(await importOriginal()),
  listWorkspaceTeamSkills: vi.fn(async () => ({ skills: [{ name: 'y', on: true, clash: false }] })),
}))

import { useSkillCommands } from '../../../src/composables/useSlashCommands'
import { listWorkspaceTeamSkills } from '../api'
import teamSkillGroup, { teamSkillCommands } from '../skillGroup'
import { TEAM_ICON } from '../icons'

afterEach(() => {
  user.addons = ['teams']
  vi.clearAllMocks()
})

describe('the team skills in the slash menu', () => {
  it('offers those the workspace is opted into, not those it is out of or that clash', () => {
    const TEAM = [
      { name: 'deploy', description: 'Ship it', on: true, clash: false },
      { name: 'opted-out', on: false, clash: false },
      { name: 'clashing', on: true, clash: true },
      { name: 'bare', on: true },
      { name: '', on: true },
      null,
    ]
    expect(teamSkillCommands({ skills: TEAM })).toEqual([
      { name: 'deploy', description: 'Ship it', skill: true, icon: TEAM_ICON, iconLabel: 'Team skill' },
      { name: 'bare', description: '', skill: true, icon: TEAM_ICON, iconLabel: 'Team skill' },
    ])
    expect(teamSkillCommands(undefined)).toEqual([])
    expect(teamSkillCommands({})).toEqual([])
  })

  it('is shown once the workspace is shared into a team workspace', () => {
    expect(teamSkillGroup.shown({ teamWorkspaces: [{ id: 'tw1' }] })).toBe(true)
    expect(teamSkillGroup.shown({ teamWorkspaces: [] })).toBe(false)
    expect(teamSkillGroup.shown({})).toBe(false)
    expect(teamSkillGroup.shown(undefined)).toBe(false)
  })

  it('reads them after the workspace\'s own while Teams is on', async () => {
    const commands = useSkillCommands('ws9')
    await new Promise((r) => setTimeout(r))
    expect(listWorkspaceTeamSkills).toHaveBeenCalledWith('ws9')
    expect(commands.value.map((c) => c.name)).toEqual(['x', 'y'])
  })

  it('reads none while Teams is off', async () => {
    user.addons = []
    const commands = useSkillCommands('ws9')
    await new Promise((r) => setTimeout(r))
    expect(listWorkspaceTeamSkills).not.toHaveBeenCalled()
    expect(commands.value.map((c) => c.name)).toEqual(['x'])
  })
})

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect } from 'vitest';
import { agentTextOf, memorySources, skillGroups, workspaceTextNotices } from '../src/addons';
import teamAddOn from '../src/composables/teamAddOn';
import { teamTextInUse, teamWorkspacesOf } from '../src/composables/useTeamTexts';

// What the agent gets, read through core's team code as a built-in add-on,
// after an add-on with no text of its own.
const agentText = (ws, key, teamTexts) => agentTextOf([{ name: 'notes' }, teamAddOn], ws, key, teamTexts ? { teamTexts } : ws);

const core = { teamName: 'core', name: 'api', mission: 'Team mission.', selfLearningLoopNote: 'Team note.', missionInUse: true, selfLearningLoopNoteInUse: false };
const ops = { teamName: 'ops', name: 'api', mission: 'Ops mission.', selfLearningLoopNote: 'Ops note.', missionInUse: false, selfLearningLoopNoteInUse: true };

describe('team texts', () => {
  it('finds the team workspace whose text is in use', () => {
    expect(teamTextInUse([core, ops], 'mission')).toBe(core);
    expect(teamTextInUse([core, ops], 'selfLearningLoopNote')).toBe(ops);
    expect(teamTextInUse([core], 'selfLearningLoopNote')).toBe(null);
    expect(teamTextInUse(undefined, 'mission')).toBe(null);
  });

  it('gives the text the agent gets: the team\'s in use, else the workspace\'s own', () => {
    const ws = { description: 'Own mission.', selfLearningLoopNote: 'Own note.', teamTexts: [core] };
    expect(agentText(ws, 'mission')).toBe('Team mission.');
    expect(agentText(ws, 'selfLearningLoopNote')).toBe('Own note.');
    expect(agentText({ description: 'Own mission.' }, 'mission', [ops])).toBe('Own mission.');
    expect(agentText({}, 'selfLearningLoopNote', [ops])).toBe('Ops note.');
    expect(agentText(null, 'mission')).toBe('');
    expect(agentText({}, 'selfLearningLoopNote')).toBe('');
  });

  it('fills the add-on slots for the notices, the teammates\' memory and the team skills', () => {
    expect(workspaceTextNotices([{ name: 'notes' }, teamAddOn])).toEqual(teamAddOn.workspaceTextNotices);
    expect(memorySources([{ name: 'notes' }, teamAddOn])).toEqual(teamAddOn.memorySources);
    expect(skillGroups([{ name: 'notes' }, teamAddOn])).toEqual(teamAddOn.skillGroups);
  });

  it('groups a team\'s shared workspaces by team workspace, forks no source of their own', () => {
    expect(teamWorkspacesOf([
      { id: 'w2', name: 'web', sharedName: 'web', teamWorkspaceId: 't2', owner: { name: 'Bob' } },
      { id: 'w1', name: 'api', sharedName: 'api', teamWorkspaceId: 't1', owner: { name: 'Alice' } },
      { id: 'w3', name: 'API', teamWorkspaceId: 't1' },
      { id: 'f1', name: 'api-fork', sharedName: 'api', teamWorkspaceId: 't1', forkOfId: 'w1' },
      { id: 'w4', name: 'old' },
      { id: 'w5', name: 'docs', teamWorkspaceId: 't0' },
    ])).toEqual([
      { id: 't1', name: 'api', workspaces: [{ id: 'w1', name: 'api', ownerName: 'Alice' }, { id: 'w3', name: 'API', ownerName: '' }] },
      { id: 't0', name: 'docs', workspaces: [{ id: 'w5', name: 'docs', ownerName: '' }] },
      { id: 't2', name: 'web', workspaces: [{ id: 'w2', name: 'web', ownerName: 'Bob' }] },
    ]);
    expect(teamWorkspacesOf(undefined)).toEqual([]);
  });
});

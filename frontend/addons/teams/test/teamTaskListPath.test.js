// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// The way back from a task, and to its own page, kept in team mode.

import { describe, it, expect } from 'vitest';

// The bundle's add-ons, registered as the app registers them: team mode with them.
import '../../../src/addons';
import { taskListPath, taskPagePath } from '../../../src/composables/taskListPath';

describe('taskListPath in team mode', () => {
  it("stays in the team on a teammate's task", () => {
    const route = { path: '/teams/tm1/tasks/ongoing/ws1/t1', params: { teamId: 'tm1', filter: 'ongoing', workspaceId: 'ws1', taskId: 't1' }, query: { member: 'u1' } };
    expect(taskListPath(route)).toEqual({ path: '/teams/tm1/tasks/ongoing', query: { member: 'u1' } });
    const board = { path: '/teams/tm1/workspaces/ws1/tasks/t1', params: { teamId: 'tm1', id: 'ws1', taskId: 't1' }, query: {} };
    expect(taskListPath(board)).toEqual({ path: '/teams/tm1/workspaces/ws1', query: {} });
  });

  it("goes to the team's Kanban board from a card opened beside it", () => {
    const route = { path: '/teams/tm1/kanban/chat/ws1/t1', params: { teamId: 'tm1', workspaceId: 'ws1', taskId: 't1' }, query: {} };
    expect(taskListPath(route)).toEqual({ path: '/teams/tm1/kanban', query: {} });
  });
});

describe('taskPagePath in team mode', () => {
  it("stays in the team on a teammate's card", () => {
    const route = { path: '/teams/tm1/kanban/chat/ws1/t1', params: { teamId: 'tm1', workspaceId: 'ws1', taskId: 't1' }, query: {} };
    expect(taskPagePath(route)).toEqual({ path: '/teams/tm1/workspaces/ws1/tasks/t1', query: {} });
  });
});

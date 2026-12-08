// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

/**
 * The Team Projects calls on the wire, as the server's routes take them:
 * method, path and body. A refusal reads as every team call's does
 * (test/teamApi.test.js), since they go through the same teamCall.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import * as api from '../projectApi.js';

describe('the Team Projects API', () => {
  beforeEach(() => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: true, status: 200, json: async () => ({ id: 'x' }) }));
  });
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  // name, arguments, method, path, body
  const CASES = [
    ['setTeamIssueKey', ['tm1', 'PLT', 4], 'PATCH', '/teams/tm1', { issueKey: 'PLT', version: 4 }],
    ['searchProjects', ['tm1'], 'GET', '/teams/tm1/projects'],
    ['searchProjects', ['tm1', { q: 'git sync', status: 'ongoing,archived', limit: 50, cursor: 'c1' }], 'GET', '/teams/tm1/projects?q=git+sync&status=ongoing%2Carchived&limit=50&cursor=c1'],
    ['getProject', ['tm1', 'p1'], 'GET', '/teams/tm1/projects/p1'],
    ['createProject', ['tm1', { name: 'Ops', issueKey: 'PLT', teamVersion: 4 }], 'POST', '/teams/tm1/projects', { name: 'Ops', issueKey: 'PLT', teamVersion: 4 }],
    ['updateProject', ['tm1', 'p1', { status: 'ongoing' }, 2], 'PATCH', '/teams/tm1/projects/p1', { status: 'ongoing', version: 2 }],
    ['deleteProject', ['tm1', 'p1', 2], 'DELETE', '/teams/tm1/projects/p1?version=2'],
    ['createMilestone', ['tm1', 'p1', { name: 'Schema' }], 'POST', '/teams/tm1/projects/p1/milestones', { name: 'Schema' }],
    ['updateMilestone', ['tm1', 'p1', 'm1', { name: 'Tables' }, 3], 'PATCH', '/teams/tm1/projects/p1/milestones/m1', { name: 'Tables', version: 3 }],
    ['deleteMilestone', ['tm1', 'p1', 'm1', 3], 'DELETE', '/teams/tm1/projects/p1/milestones/m1?version=3'],
    ['addProjectLink', ['tm1', 'p1', { docId: 'd1' }], 'POST', '/teams/tm1/projects/p1/links', { docId: 'd1' }],
    ['removeProjectLink', ['tm1', 'p1', 'l1'], 'DELETE', '/teams/tm1/projects/p1/links/l1'],
    ['addProjectWorkspace', ['tm1', 'p1', 'ws1'], 'POST', '/teams/tm1/projects/p1/workspaces', { workspaceId: 'ws1' }],
    ['removeProjectWorkspace', ['tm1', 'p1', 'ws1'], 'DELETE', '/teams/tm1/projects/p1/workspaces/ws1'],
    ['searchIssues', ['tm1'], 'GET', '/teams/tm1/issues'],
    ['searchIssues', ['tm1', {
      q: 'log in', project: 'p1', milestone: 'm1', status: 'ongoing,blocked', priority: 'high', assignee: 'me',
      workedBy: 'u2', parent: 'none', limit: 50, cursor: 'c1', other: 'x', unused: '',
    }], 'GET', '/teams/tm1/issues?q=log+in&project=p1&milestone=m1&status=ongoing%2Cblocked&priority=high&assignee=me&workedBy=u2&parent=none&limit=50&cursor=c1'],
    ['searchIssues', ['tm1', { project: 'p1', cursor: '' }], 'GET', '/teams/tm1/issues?project=p1'],
    ['searchIssues', ['tm1', { project: 'p1', blocked: 'false' }], 'GET', '/teams/tm1/issues?project=p1&blocked=false'],
    ['addIssueBlocker', ['tm1', 'i1', 'PLT-3'], 'POST', '/teams/tm1/issues/i1/blockers', { blockerId: 'PLT-3' }],
    ['removeIssueBlocker', ['tm1', 'i1', 'b 3'], 'DELETE', '/teams/tm1/issues/i1/blockers/b%203'],
    ['getIssue', ['tm1', 'PLT-12'], 'GET', '/teams/tm1/issues/PLT-12'],
    ['getIssue', ['tm1', 'a/b'], 'GET', '/teams/tm1/issues/a%2Fb'],
    ['createIssue', ['tm1', { projectId: 'p1', title: 'Login' }], 'POST', '/teams/tm1/issues', { projectId: 'p1', title: 'Login' }],
    ['updateIssue', ['tm1', 'i1', { status: 'blocked', milestoneId: '' }, 3], 'PATCH', '/teams/tm1/issues/i1', { status: 'blocked', milestoneId: '', version: 3 }],
    ['deleteIssue', ['tm1', 'i1', 3], 'DELETE', '/teams/tm1/issues/i1?version=3'],
    ['workOnIssue', ['tm1', 'i1', { workspaceId: 'ws1', assignee: 'agent' }], 'POST', '/teams/tm1/issues/i1/work', { workspaceId: 'ws1', assignee: 'agent' }],
    ['unlinkIssueTask', ['tm1', 'i1', 't 1'], 'DELETE', '/teams/tm1/issues/i1/tasks/t%201'],
    ['addIssueLink', ['tm1', 'i1', { url: 'https://x.test', title: '' }], 'POST', '/teams/tm1/issues/i1/links', { url: 'https://x.test', title: '' }],
    ['removeIssueLink', ['tm1', 'i1', 'l 1'], 'DELETE', '/teams/tm1/issues/i1/links/l%201'],
    ['getIssueHistory', ['tm1', 'i1'], 'GET', '/teams/tm1/issues/i1/history'],
    ['getIssueHistory', ['tm1', 'i1', { limit: 100, cursor: 'c2' }], 'GET', '/teams/tm1/issues/i1/history?limit=100&cursor=c2'],
    ['getIssueHistory', ['tm1', 'i1', { cursor: 'c2' }], 'GET', '/teams/tm1/issues/i1/history?cursor=c2'],
  ];

  it.each(CASES)('%s(%j) is %s %s', async (name, args, method, path, body) => {
    expect(await api[name](...args)).toEqual({ id: 'x' });
    const [url, init = {}] = fetch.mock.calls[0];
    expect(url).toBe(`/api/v1${path}`);
    expect(init.method ?? 'GET').toBe(method);
    expect(init.body === undefined ? undefined : JSON.parse(init.body)).toEqual(body);
  });

  it('reads a refused loop: its message, and the path it would close', async () => {
    fetch.mockResolvedValueOnce({
      ok: false,
      status: 422,
      json: async () => ({ error: { code: 'cycle', message: "PLT-3 already waits on PLT-9, so PLT-9 can't wait on PLT-3", path: ['PLT-3', 'PLT-9'] } }),
    });
    const err = await api.addIssueBlocker('tm1', 'i9', 'PLT-3').catch((e) => e);
    expect(err.message).toBe("PLT-3 already waits on PLT-9, so PLT-9 can't wait on PLT-3");
    expect(err.status).toBe(422);
    expect(err.path).toEqual(['PLT-3', 'PLT-9']);
  });
});

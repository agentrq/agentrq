// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, vi } from 'vitest';

import { createToolCatalogue } from '../src/webmcp/tools';
import * as api from '../src/api';
import { MIN_FORK_VERSION } from '../src/composables/useMachineFormat';
import { createRouter, createMemoryHistory } from 'vue-router';
import { routes } from '../src/app';

/**
 * An input carrying every field any tool asks for, so one object can drive the
 * whole catalogue. Tools destructure what they need and ignore the rest.
 */
const EVERY_FIELD = {
  workspaceId: 'ws1',
  taskId: 't1',
  destinationWorkspaceId: 'ws2',
  eventId: 'e1',
  triggerId: 'tr1',
  workflowId: 'wf1',
  modelId: 'gemini-2.5-pro',
  effort: 'high',
  stepId: 'st1',
  requestId: 'req1',
  path: '/events',
  name: 'a name',
  content: 'some content',
  title: 'a title',
  body: 'a body',
  text: 'some text',
  description: 'a description',
  status: 'ongoing',
  assignee: 'agent',
  behavior: 'allow',
  action: 'accept',
  content: { answer: 'yes' },
  order: 3,
  allowAllCommands: true,
  cronSchedule: '0 9 * * *',
  channelId: 'C1',
  channelName: 'general',
  payloadGuidelines: 'what to send',
  startEventId: 'e0',
  emitEventId: 'e2',
  includeArchived: true,
  range: '30d',
  token: 'tok',
};

/** An API stand-in that records what the catalogue asked of it. */
function recordingApi() {
  const calls = [];
  const stub = new Proxy(
    {},
    {
      get: (_target, method) => (...args) => {
        calls.push({ method, args });
        return Promise.resolve({ ok: true });
      },
    }
  );
  return { stub, calls };
}

const build = (overrides = {}) =>
  createToolCatalogue({
    api: recordingApi().stub,
    navigate: vi.fn().mockResolvedValue(undefined),
    currentPage: () => ({ path: '/', params: {}, query: {} }),
    ...overrides,
  });

describe('the catalogue as a whole', () => {
  const catalogue = build();

  it('offers a substantial set of tools', () => {
    expect(catalogue.length).toBeGreaterThan(40);
  });

  // The machines pages show an old agentrqd in red; an agent reading the
  // same machines should be told the same thing.
  it('says which agentrqd is too old wherever a machine version comes back', () => {
    for (const name of ['listMachines', 'getMachine']) {
      const t = catalogue.find((c) => c.name === name);
      expect(t.description, name).toContain(`older than ${MIN_FORK_VERSION} should be updated`);
    }
  });

  it('names every tool exactly once', () => {
    const names = catalogue.map((t) => t.name);

    expect(new Set(names).size).toBe(names.length);
  });

  it('describes every tool well enough for an agent to choose it', () => {
    for (const t of catalogue) {
      expect(t.name, `${t.name} name`).toMatch(/^[a-zA-Z][a-zA-Z0-9_]*$/);
      expect(t.description.length, `${t.name} description`).toBeGreaterThan(20);
      expect(typeof t.execute, `${t.name} execute`).toBe('function');
    }
  });

  // The server refuses a site's whole announcement over any of these limits
  // (backend/internal/controller/sitetools/limits.go), so one long description
  // silently unshares the app from every workspace.
  it('stays within the limits the server accepts from a shared site', () => {
    expect(catalogue.length).toBeLessThanOrEqual(256);
    for (const t of catalogue) {
      expect(new TextEncoder().encode(t.description).length, `${t.name} description bytes`).toBeLessThanOrEqual(1024);
      expect(JSON.stringify(t.inputSchema).length, `${t.name} schema bytes`).toBeLessThanOrEqual(32 * 1024);
    }
  });

  // The whole list goes in one socket frame, which the server reads up to a
  // result's 256 KiB plus 64 KiB of envelope (sitetools/socket.go). Over it the
  // browser's connection is dropped, and every site it shares with it.
  it('announces the whole catalogue in one frame the server reads', () => {
    const announced = catalogue.map(({ name, description, inputSchema, annotations }) => ({ name, description, inputSchema, annotations }));
    expect(new TextEncoder().encode(JSON.stringify(announced)).length).toBeLessThanOrEqual(256 * 1024);
  });

  it('gives every tool an object schema listing its required fields', () => {
    for (const t of catalogue) {
      expect(t.inputSchema.type, t.name).toBe('object');
      for (const field of t.inputSchema.required) {
        expect(t.inputSchema.properties, `${t.name} requires ${field}`).toHaveProperty(field);
      }
    }
  });

  it('describes every property, since the description is what the agent reads', () => {
    for (const t of catalogue) {
      for (const [field, schema] of Object.entries(t.inputSchema.properties)) {
        expect(schema.description, `${t.name}.${field}`).toBeTruthy();
      }
    }
  });

  it('annotates reads as read-only and nothing else', () => {
    const readOnly = catalogue.filter((t) => t.annotations.readOnlyHint).map((t) => t.name);

    expect(readOnly).toContain('listWorkspaces');
    expect(readOnly).toContain('getTask');
    expect(readOnly).toContain('getCurrentPage');
    expect(readOnly).not.toContain('createTask');
    expect(readOnly).not.toContain('deleteWorkspace');
  });

  it('marks everything that removes data as destructive', () => {
    const destructive = catalogue.filter((t) => t.annotations.destructiveHint).map((t) => t.name);

    expect(destructive.sort()).toEqual(
      [
        'deleteEvent',
        'deleteEventTrigger',
        'deleteHook',
        'deleteHookRegistration',
        // Not a delete, but the URL a provider was given stops working.
        'rotateHookToken',
        'deleteMachine',
        'deleteTask',
        'deleteWorkflow',
        'deleteWorkflowStep',
        'deleteWorkspace',
        'deleteSkill',
        'deletePanoDoc',
        // Not a delete, but it replaces what agents wrote.
        'updatePanoDoc',
        // Not deletes, but each can take away what an agent relied on: an
        // import with overwrite replaces skills the account already had, and
        // a skill turned off, for the account or in a workspace, is hidden
        // from those agents.
        'importSkills',
        // Not deletes, but private repositories stop importing.
        'disconnectGitHub',
        'disconnectGitLab',
        'setSkillEnabled',
        'setWorkspaceSkillEnabled',
        // Not deletes either, and the most destructive things here: each
        // ends every session on a machine and starts them again empty.
        'restartDaemon',
        // Not a delete, but it ends work in progress: disabling a machine
        // closes its connection at once, and stopping a session loses whatever
        // the agent had not saved.
        'killSession',
        'setMachineEnabled',
        'replaceWorkflowFromText',
        // Archiving keeps the tasks but deletes the triggers and workflow
        // steps aimed at the workspace, and unarchiving does not restore them.
        'archiveWorkspace',
        // Not a delete: the tasks survive in the parent. But it stops the
        // fork's agent mid-work and the fork itself is gone.
        'mergeFork',
        // Not a delete either, but every agent connected with the old MCP URL
        // stops working, and every link to the workspace changes.
        'resetWorkspaceId',
        // Teams' changes, grouped in one tool: it deletes a team, removes
        // members, and unshares workspaces from teammates.
        'manageGitSync',
        'manageTeam',
        // A team's projects: it deletes a project with its milestones and links.
        'manageTeamProjects',
        // A team's issues: it deletes an issue with its history.
        'manageTeamIssues',
        // A team workspace's skills, grouped in one tool: it deletes a skill
        // or a file for every workspace in the team, and opts a workspace out.
        'manageTeamSkills',
      ].sort()
    );
  });

  it('never marks a tool both read-only and consequential', () => {
    for (const t of catalogue) {
      expect(t.annotations.consequentialHint, t.name).toBe(!t.annotations.readOnlyHint);
    }
  });

  it('uses camelCase field names, as every other AgentRQ surface does', () => {
    for (const t of catalogue) {
      for (const field of Object.keys(t.inputSchema.properties)) {
        expect(field, `${t.name}.${field}`).not.toMatch(/_/);
      }
    }
  });
});

describe('parity with the interface', () => {
  /**
   * Functions in `api.js` that deliberately have no tool. Anything else must,
   * because the promise of this feature is that whatever the UI can do, an
   * agent can do — and `api.js` is what the UI can do.
   */
  const NOT_TOOLS = {
    // Instrumentation the app records about itself, not an action a person takes.
    recordTelemetry: 'internal telemetry, not a UI capability',
    // Takes the one-time code GitHub hands the person's browser on its way
    // back from installing the app; there is nothing an agent could pass it.
    connectGitHub: 'finishes a GitHub install in the person\'s browser, with GitHub\'s one-time code',
    // Likewise GitLab's, on its way back from approving the application.
    connectGitLab: 'finishes a GitLab connect in the person\'s browser, with GitLab\'s one-time code',
    // The fetch every function here goes through, exported for the event
    // stream's sign-in check, which must renew a session the same way.
    apiFetch: 'the fetch the functions here go through, not an action',
    // Builds a URL for an <img>/<a>; the bytes are fetched by the browser with
    // the session cookie, which an agent cannot replay outside the page.
    getAttachmentUrl: 'returns a URL the page renders, not an action',
    teamFileUrl: 'returns a URL the page renders, not an action; the same as getAttachmentUrl',
    // Exempted deliberately, and this is the reason.
    //
    // Every other exemption here is "not really an action". This one is an
    // action, and a powerful one: the socket it addresses carries raw
    // keystrokes to a shell on somebody's machine. Handing a browser agent
    // that is a materially different grant from "anything the interface can
    // do" — the interface puts a person at a keyboard in front of it, and the
    // whole terminal is a person deciding what to type. It should be a
    // decision somebody makes on purpose, not something acquired as a side
    // effect of a parity rule.
    terminalSocketUrl: 'raw keystrokes into a remote shell; a deliberate non-grant',
    // The credential half of the same non-grant. A ticket opens exactly one
    // terminal socket, so a tool that minted one would be the grant above
    // wearing a different name.
    terminalTicket: 'mints the credential for that same socket; the same non-grant',
    // Where the server is, for the two callers that have to address it from
    // outside the renderer. Not an action.
    serverOrigin: 'returns an address the page uses, not an action',
    // The operator's admin session, opened with the deployment's root access
    // token, which no browser agent should hold; none of it is about the
    // signed-in user's own account.
    adminLogin: 'takes the root access token; an operator page, not a user capability',
    adminLogout: 'ends the operator session above; the same non-grant',
    fetchAdminStats: 'needs the operator session above; the same non-grant',
    fetchAdminHooks: 'needs the operator session above; the same non-grant',
    uploadAdminHook: 'needs the operator session above; the same non-grant',
    setAdminHookEnabled: 'needs the operator session above; the same non-grant',
    deleteAdminHook: 'needs the operator session above; the same non-grant',
    // updateAccountSettings answers every setting, as this does.
    fetchAccountSettings: 'what updateAccountSettings answers',
    // A file saved to the person's own disk; an agent reads the same data
    // through the tools that already list it.
    exportAccountData: 'saves a file to the person\'s disk; its data is read through other tools',
    fetchAdminConfigurations: 'needs the operator session above; the same non-grant',
    updateAdminConfiguration: 'needs the operator session above; the same non-grant',
    uploadAdminLoginIcon: 'needs the operator session above; the same non-grant',
  };

  const apiFunctions = Object.entries(api)
    .filter(([, value]) => typeof value === 'function')
    .map(([name]) => name)
    .filter((name) => !(name in NOT_TOOLS));

  /**
   * Drive every tool and collect which API functions the catalogue used.
   *
   * Twice over: some tools choose between two API calls depending on what they
   * were given — `listTasks` is per-workspace or global — so a single input
   * would leave one of the two branches unvisited and the parity claim
   * unproven. The empty run is expected to throw for tools with required
   * fields, and those throws are not what is being measured.
   */
  const used = (() => {
    const { stub, calls } = recordingApi();
    const catalogue = createToolCatalogue({
      api: stub,
      navigate: vi.fn().mockResolvedValue(undefined),
      currentPage: () => ({ path: '/', params: {}, query: {} }),
    });
    const drive = (input) =>
      Promise.all(catalogue.map((t) => Promise.resolve().then(() => t.execute(input, {})).catch(() => {})));
    // A grouped tool (readTeams, manageTeam) calls one function per action,
    // so it is driven with each action it lists, with every field and none.
    const driveActions = () =>
      Promise.all(
        catalogue.flatMap((t) =>
          (t.inputSchema.properties.action?.enum || []).flatMap((action) =>
            [{ ...EVERY_FIELD, action }, { action }].map((input) =>
              Promise.resolve().then(() => t.execute(input, {})).catch(() => {})
            )
          )
        )
      );
    return drive(EVERY_FIELD)
      .then(() => drive({}))
      .then(driveActions)
      .then(() => new Set(calls.map((c) => c.method)));
  })();

  it.each(apiFunctions)('exposes %s', async (name) => {
    expect(await used).toContain(name);
  });

  it('exempts only what it documents', () => {
    // Guards the exemption list itself: a name removed from api.js must be
    // removed from here too, or the list silently stops meaning anything.
    for (const name of Object.keys(NOT_TOOLS)) {
      expect(api, name).toHaveProperty(name);
    }
  });
});

describe('each tool calls the interface the way the UI does', () => {
  /**
   * One row per tool: the input an agent might send, and the API call it must
   * turn into. Positional arguments are the point — a misplaced one is a bug
   * no schema catches.
   */
  const CASES = [
    ['getCurrentUser', {}, 'fetchUser', []],
    ['listWorkspaces', { includeArchived: true }, 'fetchWorkspaces', [true]],
    ['listWorkspaces', {}, 'fetchWorkspaces', [false]],
    ['getWorkspace', { workspaceId: 'ws1' }, 'getWorkspace', ['ws1']],
    [
      'createWorkspace',
      { name: 'Ops', description: 'Run things' },
      'createWorkspace',
      ['Ops', 'Run things', '', '', ''],
    ],
    [
      'createWorkspace',
      { name: 'Ops', description: 'Run things', icon: '🛠', selfLearningLoopNote: 'note', workingDirectory: '/srv' },
      'createWorkspace',
      ['Ops', 'Run things', '🛠', 'note', '/srv'],
    ],
    ['updateWorkspace', { workspaceId: 'ws1', name: 'New' }, 'updateWorkspace', ['ws1', { name: 'New' }]],
    ['archiveWorkspace', { workspaceId: 'ws1' }, 'archiveWorkspace', ['ws1']],
    ['unarchiveWorkspace', { workspaceId: 'ws1' }, 'unarchiveWorkspace', ['ws1']],
    ['deleteWorkspace', { workspaceId: 'ws1' }, 'deleteWorkspace', ['ws1']],
    ['resetWorkspaceId', { workspaceId: 'ws1' }, 'resetWorkspaceId', ['ws1']],
    ['forkWorkspace', { workspaceId: 'ws1' }, 'forkWorkspace', ['ws1', { name: '' }]],
    ['forkWorkspace', { workspaceId: 'ws1', name: 'try' }, 'forkWorkspace', ['ws1', { name: 'try' }]],
    ['mergeFork', { workspaceId: 'ws2' }, 'mergeFork', ['ws2', { deleteFolder: false }]],
    ['mergeFork', { workspaceId: 'ws2', deleteFolder: true }, 'mergeFork', ['ws2', { deleteFolder: true }]],
    ['getWorkspaceToken', { workspaceId: 'ws1' }, 'getWorkspaceToken', ['ws1']],
    ['getWorkspaceStats', { workspaceId: 'ws1' }, 'fetchWorkspaceStats', ['ws1', '7d', 0, 0]],
    [
      'getWorkspaceStats',
      { workspaceId: 'ws1', range: '30d', from: 1, to: 2 },
      'fetchWorkspaceStats',
      ['ws1', '30d', 1, 2],
    ],
    ['listWorkspaceMemories', { workspaceId: 'ws1' }, 'fetchWorkspaceMemories', ['ws1']],
    ['listWorkspacePresets', { workspaceId: 'ws1' }, 'listWorkspacePresets', ['ws1']],
    [
      'createWorkspacePreset',
      { workspaceId: 'ws1', name: 'pull-n-push', body: 'pull latest main, tag and push' },
      'createWorkspacePreset',
      ['ws1', 'pull-n-push', 'pull latest main, tag and push'],
    ],
    [
      'updateWorkspacePreset',
      { workspaceId: 'ws1', name: 'pull-n-push', newName: 'ship', body: 'ship it' },
      'updateWorkspacePreset',
      ['ws1', 'pull-n-push', 'ship', 'ship it'],
    ],
    ['deleteWorkspacePreset', { workspaceId: 'ws1', name: 'pull-n-push' }, 'deleteWorkspacePreset', ['ws1', 'pull-n-push']],
    ['listWorkspacePresets', {}, 'listAccountPresets', []],
    ['createWorkspacePreset', { name: 'standup', body: 'post the standup' }, 'createAccountPreset', ['standup', 'post the standup']],
    ['updateWorkspacePreset', { name: 'standup', newName: 'daily', body: 'post it' }, 'updateAccountPreset', ['standup', 'daily', 'post it']],
    ['deleteWorkspacePreset', { name: 'standup' }, 'deleteAccountPreset', ['standup']],
    ['updateAccountSettings', { timeFormat: '12h' }, 'updateAccountSettings', [{ display: { timeFormat: '12h' } }]],
    [
      'getWorkspaceMemory',
      { workspaceId: 'ws1', name: 'MEMORY.md' },
      'getWorkspaceMemory',
      ['ws1', 'MEMORY.md'],
    ],
    ['searchSkills', { q: 'debug', limit: 5 }, 'searchSkills', [{ q: 'debug', limit: 5, offset: undefined }]],
    ['getSkill', { name: 'tdd' }, 'getSkill', ['tdd']],
    ['getSkillFile', { name: 'tdd', path: 'SKILL.md' }, 'getSkillFile', ['tdd', 'SKILL.md']],
    [
      'importSkills',
      { url: 'https://github.com/a/b', overwrite: true, skills: ['guard'], workspaceIds: ['ws1', 'ws2'] },
      'importSkills',
      ['https://github.com/a/b', true, ['guard'], ['ws1', 'ws2']],
    ],
    ['deleteSkill', { name: 'tdd' }, 'deleteSkill', ['tdd']],
    ['readGit', { action: 'github' }, 'getGitHubConnection', []],
    ['readGit', { action: 'gitlab' }, 'getGitLabConnection', []],
    ['readGit', { action: 'sync', workspaceId: 'ws1' }, 'getGitSync', ['ws1']],
    ['manageGitSync', { action: 'save', workspaceId: 'ws1', provider: 'github', repo: 'o/r' }, 'saveGitSync', ['ws1', { provider: 'github', repo: 'o/r', branch: '' }]],
    ['manageGitSync', { action: 'stop', workspaceId: 'ws1' }, 'deleteGitSync', ['ws1']],
    ['readGit', { action: 'teamSync', teamId: 'tm1', teamWorkspaceId: 'tw1' }, 'getTeamGitSync', ['tm1', 'tw1']],
    ['manageGitSync', { action: 'teamSave', teamId: 'tm1', teamWorkspaceId: 'tw1', version: 3, provider: 'gitlab', repo: 'g/p', branch: 'b' }, 'saveTeamGitSync',
      ['tm1', 'tw1', 3, { provider: 'gitlab', repo: 'g/p', branch: 'b' }]],
    ['manageGitSync', { action: 'teamSave', teamId: 'tm1', teamWorkspaceId: 'tw1', version: 3, provider: 'github', repo: 'o/r' }, 'saveTeamGitSync',
      ['tm1', 'tw1', 3, { provider: 'github', repo: 'o/r', branch: '' }]],
    ['manageGitSync', { action: 'teamStop', teamId: 'tm1', teamWorkspaceId: 'tw1', version: 3 }, 'deleteTeamGitSync', ['tm1', 'tw1', 3]],
    ['disconnectGitHub', { installationId: 99 }, 'disconnectGitHub', [99]],
    ['disconnectGitLab', {}, 'disconnectGitLab', []],
    ['setSkillEnabled', { name: 'tdd', enabled: false }, 'setSkillEnabled', ['tdd', false]],
    ['searchWorkspaceSkills', { workspaceId: 'ws1', q: 'debug' }, 'searchWorkspaceSkills', ['ws1', { q: 'debug', limit: undefined, offset: undefined }]],
    ['getWorkspaceSkill', { workspaceId: 'ws1', name: 'tdd' }, 'getWorkspaceSkill', ['ws1', 'tdd']],
    ['getWorkspaceSkillFile', { workspaceId: 'ws1', name: 'tdd', path: 'SKILL.md' }, 'getWorkspaceSkillFile', ['ws1', 'tdd', 'SKILL.md']],
    ['setWorkspaceSkillEnabled', { workspaceId: 'ws1', name: 'tdd', enabled: true }, 'setWorkspaceSkillEnabled', ['ws1', 'tdd', true]],
    ['listPanoDocs', {}, 'listPanoDocs', []],
    ['getPanoDoc', { id: 'p1' }, 'getPanoDoc', ['p1']],
    [
      'createPanoDoc',
      { title: 'Plan', markdown: '![c](c.png)', ttlDays: 7, color: 'pink', files: [{ filename: 'c.png', data: 'AA==' }] },
      'createPanoDoc',
      [{ title: 'Plan', markdown: '![c](c.png)', ttlDays: 7, color: 'pink', files: [{ filename: 'c.png', data: 'AA==' }] }],
    ],
    [
      'updatePanoDoc',
      { id: 'p1', version: 3, title: 'Plan', markdown: 'v2' },
      'updatePanoDoc',
      ['p1', { version: 3, title: 'Plan', markdown: 'v2', ttlDays: undefined, color: undefined, files: undefined }],
    ],
    ['deletePanoDoc', { id: 'p1' }, 'deletePanoDoc', ['p1']],
    ['addPanoComment', { id: 'p1', body: 'Looks good' }, 'addPanoComment', ['p1', 'Looks good']],
    ['attachPanoFiles', { id: 'p1', files: [{ filename: 'a.txt', data: 'AA==' }] }, 'attachPanoFiles', ['p1', [{ filename: 'a.txt', data: 'AA==' }]]],
    [
      'setWorkspaceSlackChannel',
      { workspaceId: 'ws1', channelId: 'C1', channelName: 'general' },
      'setWorkspaceSlackChannel',
      ['ws1', 'C1', 'general'],
    ],
    ['removeWorkspaceSlackChannel', { workspaceId: 'ws1' }, 'removeWorkspaceSlackChannel', ['ws1']],

    ['listTasks', { workspaceId: 'ws1', status: 'ongoing' }, 'fetchTasks', ['ws1', { status: 'ongoing' }]],
    ['listTasks', { status: 'ongoing' }, 'fetchGlobalTasks', [{ status: 'ongoing' }]],
    ['listTasks', {}, 'fetchGlobalTasks', [{}]],
    ['getTask', { workspaceId: 'ws1', taskId: 't1' }, 'getTask', ['ws1', 't1']],
    ['listTaskToolCalls', { workspaceId: 'ws1', taskId: 't1', before: 'c9', limit: 50 }, 'listTaskToolCalls', ['ws1', 't1', { before: 'c9', limit: 50 }]],
    ['getTaskPlan', { workspaceId: 'ws1', taskId: 't1' }, 'getTaskPlan', ['ws1', 't1']],
    [
      'createTask',
      { workspaceId: 'ws1', title: 'T', body: 'B' },
      'createTask',
      ['ws1', 'T', 'B', 'agent', [], 'notstarted', '', false, '', '', false],
    ],
    [
      'createTask',
      {
        workspaceId: 'ws1',
        title: 'T',
        body: 'B',
        assignee: 'human',
        status: 'ongoing',
        cronSchedule: '0 9 * * *',
        allowAllCommands: true,
        eventId: 'e1',
        workflowId: 'wf1',
        clearContext: true,
      },
      'createTask',
      ['ws1', 'T', 'B', 'human', [], 'ongoing', '0 9 * * *', true, 'e1', 'wf1', true],
    ],
    ['replyToTask', { workspaceId: 'ws1', taskId: 't1', text: 'hi' }, 'replyToTask', ['ws1', 't1', 'hi']],
    [
      'respondToTask',
      { workspaceId: 'ws1', taskId: 't1', action: 'accept' },
      'respondToTask',
      ['ws1', 't1', 'accept', ''],
    ],
    [
      'respondToTask',
      { workspaceId: 'ws1', taskId: 't1', action: 'reject', text: 'no' },
      'respondToTask',
      ['ws1', 't1', 'reject', 'no'],
    ],
    ['forkTask', { workspaceId: 'ws1', taskId: 't1', messageId: 'm1' }, 'forkTask', ['ws1', 't1', 'm1']],
    [
      'updateTaskStatus',
      { workspaceId: 'ws1', taskId: 't1', status: 'completed' },
      'updateTaskStatus',
      ['ws1', 't1', 'completed'],
    ],
    [
      'updateTaskAssignee',
      { workspaceId: 'ws1', taskId: 't1', assignee: 'human' },
      'updateTaskAssignee',
      ['ws1', 't1', 'human'],
    ],
    [
      'updateTaskTitle',
      { workspaceId: 'ws1', taskId: 't1', title: 'Fix the login page' },
      'updateTaskTitle',
      ['ws1', 't1', 'Fix the login page'],
    ],
    ['updateTaskOrder', { workspaceId: 'ws1', taskId: 't1', order: 4 }, 'updateTaskOrder', ['ws1', 't1', 4]],
    [
      'moveTask',
      { workspaceId: 'ws1', taskId: 't1', destinationWorkspaceId: 'ws2' },
      'moveTask',
      ['ws1', 't1', 'ws2'],
    ],
    [
      'updateTaskAllowAllCommands',
      { workspaceId: 'ws1', taskId: 't1', allowAllCommands: true },
      'updateTaskAllowAllCommands',
      ['ws1', 't1', true],
    ],
    ['stopTask', { workspaceId: 'ws1', taskId: 't1' }, 'stopTask', ['ws1', 't1']],
    ['handOffTask', { workspaceId: 'ws1', taskId: 't1', agent: 'codex-acp', text: 'go' }, 'handOffTask', ['ws1', 't1', { agent: 'codex-acp', model: undefined, effort: undefined, text: 'go' }]],
    ['deleteTask', { workspaceId: 'ws1', taskId: 't1' }, 'deleteTask', ['ws1', 't1']],
    [
      'sendPermissionVerdict',
      { workspaceId: 'ws1', taskId: 't1', requestId: 'r1', behavior: 'allow' },
      'sendPermissionVerdict',
      ['ws1', 't1', 'r1', 'allow'],
    ],
    [
      'respondToElicitation',
      { workspaceId: 'ws1', taskId: 't1', requestId: 'r1', action: 'accept', content: { a: 1 } },
      'respondToElicitation',
      ['ws1', 't1', 'r1', 'accept', { a: 1 }],
    ],
    [
      'respondToElicitation',
      { workspaceId: 'ws1', taskId: 't1', requestId: 'r1', action: 'decline' },
      'respondToElicitation',
      ['ws1', 't1', 'r1', 'decline', {}],
    ],
    [
      'sendA2uiAction',
      { workspaceId: 'ws1', taskId: 't1', messageId: 'm1', surfaceId: 's1', name: 'approve', sourceComponentId: 'ok', context: { env: 'prod' } },
      'sendA2uiAction',
      ['ws1', 't1', { messageId: 'm1', surfaceId: 's1', name: 'approve', sourceComponentId: 'ok', context: { env: 'prod' } }],
    ],
    ['getTaskCounts', { workspaceId: 'ws1' }, 'fetchTaskCounts', ['ws1']],
    ['getGlobalTaskStats', {}, 'fetchGlobalTaskStats', []],

    ['listEvents', {}, 'fetchEvents', []],
    ['getEvent', { eventId: 'e1' }, 'getEvent', ['e1']],
    ['createEvent', { name: 'built' }, 'createEvent', ['built', '']],
    ['createEvent', { name: 'built', payloadGuidelines: 'what' }, 'createEvent', ['built', 'what']],
    ['updateEvent', { eventId: 'e1', payloadGuidelines: 'what' }, 'updateEvent', ['e1', 'what']],
    ['deleteEvent', { eventId: 'e1' }, 'deleteEvent', ['e1']],
    ['listEventTriggers', { eventId: 'e1' }, 'fetchEventTriggers', ['e1']],
    [
      'createEventTrigger',
      { eventId: 'e1', workspaceId: 'ws1', title: 'T', body: 'B' },
      'createEventTrigger',
      ['e1', { workspaceId: 'ws1', title: 'T', body: 'B' }],
    ],
    [
      'updateEventTrigger',
      { eventId: 'e1', triggerId: 'tr1', workspaceId: 'ws1', title: 'T' },
      'updateEventTrigger',
      ['e1', 'tr1', { workspaceId: 'ws1', title: 'T' }],
    ],
    ['deleteEventTrigger', { eventId: 'e1', triggerId: 'tr1' }, 'deleteEventTrigger', ['e1', 'tr1']],
    ['listEventTasks', { eventId: 'e1' }, 'fetchEventTasks', ['e1']],

    ['listWorkflows', {}, 'fetchWorkflows', []],
    ['getWorkflow', { workflowId: 'wf1' }, 'getWorkflow', ['wf1']],
    [
      'createWorkflow',
      { name: 'Ship it' },
      'createWorkflow',
      [{ name: 'Ship it', description: '', startEventId: '' }],
    ],
    [
      'createWorkflow',
      { name: 'Ship it', description: 'D', startEventId: 'e0' },
      'createWorkflow',
      [{ name: 'Ship it', description: 'D', startEventId: 'e0' }],
    ],
    ['updateWorkflow', { workflowId: 'wf1', name: 'New' }, 'updateWorkflow', ['wf1', { name: 'New' }]],
    ['deleteWorkflow', { workflowId: 'wf1' }, 'deleteWorkflow', ['wf1']],
    ['listWorkflowSteps', { workflowId: 'wf1' }, 'fetchWorkflowSteps', ['wf1']],
    [
      'createWorkflowStep',
      { workflowId: 'wf1', eventId: 'e1', workspaceId: 'ws1', title: 'T' },
      'createWorkflowStep',
      ['wf1', { eventId: 'e1', workspaceId: 'ws1', title: 'T' }],
    ],
    ['deleteWorkflowStep', { workflowId: 'wf1', stepId: 'st1' }, 'deleteWorkflowStep', ['wf1', 'st1']],
    ['listWorkflowTasks', { workflowId: 'wf1' }, 'fetchWorkflowTasks', ['wf1']],
    ['getWorkflowText', { workflowId: 'wf1' }, 'fetchWorkflowText', ['wf1']],
    [
      'replaceWorkflowFromText',
      { workflowId: 'wf1', text: 'the doc' },
      'replaceWorkflowFromText',
      ['wf1', 'the doc'],
    ],
    [
      'launchAgent',
      { workspaceId: 'ws1', machineId: 'm1', kind: 'claude-code' },
      'launchAgent',
      ['ws1', { machineId: 'm1', kind: 'claude-code', model: '', effort: '', autocompact: '', agent: '', acpVersion: '', cols: 0, rows: 0 }],
    ],
    [
      'launchAgent',
      { workspaceId: 'ws1', machineId: 'm1', kind: 'acp-gateway', agent: 'codex-acp', acpVersion: '1' },
      'launchAgent',
      ['ws1', { machineId: 'm1', kind: 'acp-gateway', model: '', effort: '', autocompact: '', agent: 'codex-acp', acpVersion: '1', cols: 0, rows: 0 }],
    ],

    ['readTeams', { action: 'list' }, 'listTeams', []],
    ['readTeams', { action: 'get', teamId: 'tm1' }, 'getTeam', ['tm1']],
    ['readTeams', { action: 'members', teamId: 'tm1' }, 'listTeamMembers', ['tm1']],
    ['readTeams', { action: 'invitations', teamId: 'tm1' }, 'listTeamInvitations', ['tm1']],
    ['readTeams', { action: 'activities', teamId: 'tm1' }, 'fetchTeamActivities', ['tm1', { limit: 20, before: '' }]],
    ['readTeams', { action: 'activities', teamId: 'tm1', limit: 5, before: 'a9' }, 'fetchTeamActivities', ['tm1', { limit: 5, before: 'a9' }]],
    ['readTeams', { action: 'myInvitations' }, 'listMyInvitations', []],
    ['readTeams', { action: 'preview', token: 'tok' }, 'previewInvitation', ['tok']],
    ['readTeams', { action: 'shares', workspaceId: 'ws1' }, 'listWorkspaceShares', ['ws1']],
    ['createTeam', { name: 'Core' }, 'createTeam', ['Core']],
    ['manageTeam', { action: 'rename', teamId: 'tm1', name: 'Infra', version: 3 }, 'renameTeam', ['tm1', 'Infra', 3]],
    ['manageTeam', { action: 'delete', teamId: 'tm1', version: 3 }, 'deleteTeam', ['tm1', 3]],
    ['manageTeam', { action: 'removeMember', teamId: 'tm1', userId: 'u1', version: 3 }, 'removeTeamMember', ['tm1', 'u1', 3]],
    ['manageTeam', { action: 'leave', teamId: 'tm1', version: 3 }, 'leaveTeam', ['tm1', 3]],
    ['manageTeam', { action: 'invite', teamId: 'tm1', email: 'b@acme.com', version: 3 }, 'createTeamInvitation', ['tm1', 'b@acme.com', 3]],
    ['manageTeam', { action: 'revokeInvitation', teamId: 'tm1', invitationId: 'i1', version: 3 }, 'revokeTeamInvitation', ['tm1', 'i1', 3]],
    ['manageTeam', { action: 'accept', token: 'tok' }, 'acceptInvitation', ['tok']],
    ['manageTeam', { action: 'accept', invitationId: 'i1' }, 'acceptInvitationById', ['i1']],
    ['manageTeam', { action: 'decline', invitationId: 'i1' }, 'declineInvitation', ['i1']],
    ['manageTeam', { action: 'share', workspaceId: 'ws1', teamId: 'tm1', version: 3 }, 'shareWorkspace', ['ws1', 'tm1', 3, {}]],
    ['manageTeam', { action: 'share', workspaceId: 'ws1', teamId: 'tm1', version: 3, tasks: false, memory: false }, 'shareWorkspace', ['ws1', 'tm1', 3, { tasks: false, memory: false }]],
    ['manageTeam', { action: 'unshare', workspaceId: 'ws1', teamId: 'tm1', version: 3 }, 'unshareWorkspace', ['ws1', 'tm1', 3]],
    ['manageTeam', { action: 'share', workspaceId: 'ws1', teamId: 'tm1', version: 3, autoOptInSkills: false }, 'shareWorkspace', ['ws1', 'tm1', 3, { autoOptInSkills: false }]],
    ['readTeamSkills', { action: 'workspace', workspaceId: 'ws1' }, 'listWorkspaceTeamSkills', ['ws1', '']],
    ['readTeamSkills', { action: 'workspace', workspaceId: 'ws1', q: 'dep' }, 'listWorkspaceTeamSkills', ['ws1', 'dep']],
    ['readTeamSkills', { action: 'list', teamId: 'tm1', teamWorkspaceId: 'tw1' }, 'listTeamWorkspaceSkills', ['tm1', 'tw1']],
    ['readTeamSkills', { action: 'get', teamId: 'tm1', teamWorkspaceId: 'tw1', skillId: 's1' }, 'getTeamWorkspaceSkill', ['tm1', 'tw1', 's1']],
    ['readTeamSkills', { action: 'file', teamId: 'tm1', teamWorkspaceId: 'tw1', skillId: 's1', path: 'SKILL.md' }, 'getTeamWorkspaceSkillFile', ['tm1', 'tw1', 's1', 'SKILL.md']],
    ['manageTeamSkills', { action: 'optIn', workspaceId: 'ws1', skillId: 's1' }, 'setWorkspaceTeamSkill', ['ws1', 's1', true]],
    ['manageTeamSkills', { action: 'optIn', workspaceId: 'ws1', skillId: 's1', on: false }, 'setWorkspaceTeamSkill', ['ws1', 's1', false]],
    ['manageTeamSkills', { action: 'give', workspaceId: 'ws1', name: 'deploy', teamWorkspaceId: 'tw1' }, 'giveSkillToTeam', ['ws1', 'deploy', 'tw1']],
    ['manageTeamSkills', { action: 'create', teamId: 'tm1', teamWorkspaceId: 'tw1', content: '---' }, 'createTeamWorkspaceSkill', ['tm1', 'tw1', '---']],
    ['manageTeamSkills', { action: 'import', teamId: 'tm1', teamWorkspaceId: 'tw1', url: 'https://github.com/a/b' }, 'importTeamWorkspaceSkills', ['tm1', 'tw1', 'https://github.com/a/b', false, []]],
    ['manageTeamSkills', { action: 'import', teamId: 'tm1', teamWorkspaceId: 'tw1', url: 'u', overwrite: true, skills: ['x'] }, 'importTeamWorkspaceSkills', ['tm1', 'tw1', 'u', true, ['x']]],
    ['manageTeamSkills', { action: 'delete', teamId: 'tm1', teamWorkspaceId: 'tw1', skillId: 's1' }, 'deleteTeamWorkspaceSkill', ['tm1', 'tw1', 's1']],
    ['manageTeamSkills', { action: 'saveFile', teamId: 'tm1', teamWorkspaceId: 'tw1', skillId: 's1', path: 'a.md', content: 'x', version: 2 }, 'saveTeamWorkspaceSkillFile', ['tm1', 'tw1', 's1', 'a.md', 'x', 2]],
    ['manageTeamSkills', { action: 'deleteFile', teamId: 'tm1', teamWorkspaceId: 'tw1', skillId: 's1', path: 'a.md' }, 'deleteTeamWorkspaceSkillFile', ['tm1', 'tw1', 's1', 'a.md']],
    ['readTeams', { action: 'teammateMemories', workspaceId: 'ws1' }, 'listTeammateMemories', ['ws1']],
    ['readTeams', { action: 'teammateMemory', workspaceId: 'ws1', teammateWorkspaceId: 'ws2' }, 'listTeammateMemoryNames', ['ws1', 'ws2']],
    ['readTeams', { action: 'teammateMemory', workspaceId: 'ws1', teammateWorkspaceId: 'ws2', name: 'memory.md' }, 'getTeammateMemory', ['ws1', 'ws2', 'memory.md']],
    ['manageTeam', { action: 'teammateMemory', workspaceId: 'ws1', userId: 'u1', included: false }, 'setTeammateMemory', ['ws1', 'u1', false]],
    ['manageTeam', { action: 'teammateMemory', workspaceId: 'ws1', userId: 'u1' }, 'setTeammateMemory', ['ws1', 'u1', true]],
    ['readTeams', { action: 'workspaces', teamId: 'tm1' }, 'fetchTeamWorkspaces', ['tm1']],
    ['readTeams', { action: 'tasks', teamId: 'tm1' }, 'fetchTeamTasks', ['tm1', { status: '', workspace: '', member: '', limit: 10, offset: 0 }]],
    [
      'readTeams',
      { action: 'tasks', teamId: 'tm1', status: 'ongoing', workspace: 'backend', member: 'u1', limit: 5, offset: 5 },
      'fetchTeamTasks',
      ['tm1', { status: 'ongoing', workspace: 'backend', member: 'u1', limit: 5, offset: 5 }],
    ],
    ['readTeams', { action: 'task', teamId: 'tm1', taskId: 't1' }, 'getTeamTask', ['tm1', 't1']],
    ['readTeams', { action: 'panoShares', docId: 'd1' }, 'listPanoShares', ['d1']],
    ['readTeams', { action: 'panoDocs', teamId: 'tm1' }, 'listTeamPanoDocs', ['tm1']],
    ['readTeams', { action: 'panoDoc', teamId: 'tm1', docId: 'd1' }, 'getTeamPanoDoc', ['tm1', 'd1']],
    ['manageTeam', { action: 'sharePano', docId: 'd1', teamId: 'tm1', version: 3 }, 'sharePanoDoc', ['d1', 'tm1', 3]],
    ['manageTeam', { action: 'unsharePano', docId: 'd1', teamId: 'tm1', version: 3 }, 'unsharePanoDoc', ['d1', 'tm1', 3]],
    ['manageTeam', { action: 'setIssueKey', teamId: 'tm1', issueKey: 'PLT', version: 3 }, 'setTeamIssueKey', ['tm1', 'PLT', 3]],
    ['readTeamProjects', { action: 'search', teamId: 'tm1' }, 'searchProjects', ['tm1', { q: '', status: '', limit: 0, cursor: '' }]],
    ['readTeamProjects', { action: 'search', teamId: 'tm1', q: 'git', status: 'active', limit: 5, cursor: 'c1' }, 'searchProjects', ['tm1', { q: 'git', status: 'active', limit: 5, cursor: 'c1' }]],
    ['readTeamProjects', { action: 'get', teamId: 'tm1', projectId: 'p1' }, 'getProject', ['tm1', 'p1']],
    ['manageTeamProjects', { action: 'create', teamId: 'tm1', name: 'Ops', issueKey: 'PLT', teamVersion: 3 }, 'createProject', ['tm1', { name: 'Ops', issueKey: 'PLT', teamVersion: 3 }]],
    ['manageTeamProjects', { action: 'update', teamId: 'tm1', projectId: 'p1', status: 'ongoing', version: 2 }, 'updateProject', ['tm1', 'p1', { status: 'ongoing' }, 2]],
    ['manageTeamProjects', { action: 'delete', teamId: 'tm1', projectId: 'p1', version: 2 }, 'deleteProject', ['tm1', 'p1', 2]],
    ['manageTeamProjects', { action: 'addMilestone', teamId: 'tm1', projectId: 'p1', name: 'Schema', targetDate: '2027-01-15' }, 'createMilestone', ['tm1', 'p1', { name: 'Schema', targetDate: '2027-01-15' }]],
    ['manageTeamProjects', { action: 'updateMilestone', teamId: 'tm1', projectId: 'p1', milestoneId: 'm1', description: 'Tables', version: 4 }, 'updateMilestone', ['tm1', 'p1', 'm1', { description: 'Tables' }, 4]],
    ['manageTeamProjects', { action: 'deleteMilestone', teamId: 'tm1', projectId: 'p1', milestoneId: 'm1', version: 4 }, 'deleteMilestone', ['tm1', 'p1', 'm1', 4]],
    ['manageTeamProjects', { action: 'addLink', teamId: 'tm1', projectId: 'p1', docId: 'd1', url: 'https://ignored.test' }, 'addProjectLink', ['tm1', 'p1', { docId: 'd1' }]],
    ['manageTeamProjects', { action: 'addLink', teamId: 'tm1', projectId: 'p1', url: 'https://x.test', title: 'X' }, 'addProjectLink', ['tm1', 'p1', { url: 'https://x.test', title: 'X' }]],
    ['manageTeamProjects', { action: 'removeLink', teamId: 'tm1', projectId: 'p1', linkId: 'l1' }, 'removeProjectLink', ['tm1', 'p1', 'l1']],
    ['manageTeamProjects', { action: 'addWorkspace', teamId: 'tm1', projectId: 'p1', workspaceId: 'ws1' }, 'addProjectWorkspace', ['tm1', 'p1', 'ws1']],
    ['manageTeamProjects', { action: 'removeWorkspace', teamId: 'tm1', projectId: 'p1', workspaceId: 'ws1' }, 'removeProjectWorkspace', ['tm1', 'p1', 'ws1']],
    ['readTeamIssues', { action: 'search', teamId: 'tm1' }, 'searchIssues', ['tm1', {}]],
    ['readTeamIssues', { action: 'search', teamId: 'tm1', q: 'PLT-1', project: 'p1', assignee: 'me', workedBy: 'me', parent: 'none', limit: 5, cursor: 'c1' }, 'searchIssues',
      ['tm1', { q: 'PLT-1', project: 'p1', assignee: 'me', workedBy: 'me', parent: 'none', limit: 5, cursor: 'c1' }]],
    ['readTeamIssues', { action: 'search', teamId: 'tm1', blocked: 'true' }, 'searchIssues', ['tm1', { blocked: 'true' }]],
    ['readTeamIssues', { action: 'get', teamId: 'tm1', issueId: 'PLT-1' }, 'getIssue', ['tm1', 'PLT-1']],
    ['readTeamIssues', { action: 'history', teamId: 'tm1', issueId: 'i1' }, 'getIssueHistory', ['tm1', 'i1', { limit: 0, cursor: '' }]],
    ['readTeamIssues', { action: 'history', teamId: 'tm1', issueId: 'i1', limit: 5, cursor: 'c1' }, 'getIssueHistory', ['tm1', 'i1', { limit: 5, cursor: 'c1' }]],
    ['manageTeamIssues', { action: 'create', teamId: 'tm1', projectId: 'p1', title: 'Fix', priority: 'high' }, 'createIssue', ['tm1', { projectId: 'p1', title: 'Fix', priority: 'high' }]],
    ['manageTeamIssues', { action: 'update', teamId: 'tm1', issueId: 'i1', status: 'blocked', sortOrder: 2, version: 3 }, 'updateIssue', ['tm1', 'i1', { status: 'blocked', sortOrder: 2 }, 3]],
    ['manageTeamIssues', { action: 'delete', teamId: 'tm1', issueId: 'i1', version: 3 }, 'deleteIssue', ['tm1', 'i1', 3]],
    ['manageTeamIssues', { action: 'workOn', teamId: 'tm1', issueId: 'i1', workspaceId: 'ws1', chosenAgent: 'claude' }, 'workOnIssue', ['tm1', 'i1', { workspaceId: 'ws1', chosenAgent: 'claude' }]],
    ['manageTeamIssues', { action: 'unlinkTask', teamId: 'tm1', issueId: 'i1', taskId: 't1' }, 'unlinkIssueTask', ['tm1', 'i1', 't1']],
    ['manageTeamIssues', { action: 'addLink', teamId: 'tm1', issueId: 'i1', docId: 'd1', url: 'https://ignored.test' }, 'addIssueLink', ['tm1', 'i1', { docId: 'd1' }]],
    ['manageTeamIssues', { action: 'addLink', teamId: 'tm1', issueId: 'i1', url: 'https://x.test', title: 'X' }, 'addIssueLink', ['tm1', 'i1', { url: 'https://x.test', title: 'X' }]],
    ['manageTeamIssues', { action: 'removeLink', teamId: 'tm1', issueId: 'i1', linkId: 'l1' }, 'removeIssueLink', ['tm1', 'i1', 'l1']],
    ['manageTeamIssues', { action: 'addBlocker', teamId: 'tm1', issueId: 'i1', blockerId: 'PLT-3' }, 'addIssueBlocker', ['tm1', 'i1', 'PLT-3']],
    ['manageTeamIssues', { action: 'removeBlocker', teamId: 'tm1', issueId: 'i1', blockerId: 'i3' }, 'removeIssueBlocker', ['tm1', 'i1', 'i3']],
    ['cloneTeamTask', { teamId: 'tm1', taskId: 't1', workspaceId: 'ws1' }, 'cloneTeamTask', ['tm1', 't1', 'ws1', 'human']],
    ['cloneTeamTask', { teamId: 'tm1', taskId: 't1', workspaceId: 'ws1', assignee: 'agent' }, 'cloneTeamTask', ['tm1', 't1', 'ws1', 'agent']],
  ];

  it.each(CASES)('%s(%o) calls %s', async (toolName, input, method, args) => {
    const { stub, calls } = recordingApi();
    const catalogue = build({ api: stub });
    const found = catalogue.find((t) => t.name === toolName);

    await found.execute(input, { signal: undefined });

    expect(calls).toEqual([{ method, args }]);
  });
});

describe('updateScheduledTask', () => {
  /** A catalogue whose getTask answers task, recording every call. */
  function withTask(task) {
    const calls = [];
    const stub = {
      getTask: (...args) => { calls.push({ method: 'getTask', args }); return Promise.resolve({ task }); },
      updateScheduledTask: (...args) => { calls.push({ method: 'updateScheduledTask', args }); return Promise.resolve({ ok: true }); },
    };
    return { tool: build({ api: stub }).find((t) => t.name === 'updateScheduledTask'), calls };
  }
  const input = { workspaceId: 'ws1', taskId: 't1', title: 'T', body: 'B', assignee: 'agent', cronSchedule: '0 9 * * *' };

  // The update replaces the whole template: what the tool does not set is
  // sent as the task has it, or editing a title would wipe it.
  it('keeps the agent, model, effort and clearing the context the task has', async () => {
    const { tool, calls } = withTask({ clearContext: true, chosenAgent: 'codex-acp', chosenModel: 'gpt-5', chosenEffort: 'high' });
    await tool.execute(input, {});
    expect(calls).toEqual([
      { method: 'getTask', args: ['ws1', 't1'] },
      { method: 'updateScheduledTask', args: ['ws1', 't1', 'T', 'B', 'agent', '0 9 * * *', false, true, { agent: 'codex-acp', model: 'gpt-5', effort: 'high' }] },
    ]);
  });

  it('sends no choice for a task that has none', async () => {
    const { tool, calls } = withTask(undefined);
    await tool.execute({ ...input, allowAllCommands: true }, {});
    expect(calls[1]).toEqual({ method: 'updateScheduledTask', args: ['ws1', 't1', 'T', 'B', 'agent', '0 9 * * *', true, false, null] });
  });
});

describe('the grouped team tools', () => {
  it.each(['readTeams', 'manageTeam', 'readTeamSkills', 'manageTeamSkills', 'readTeamProjects', 'manageTeamProjects', 'readTeamIssues', 'manageTeamIssues'])('%s refuses an action it does not list, naming the ones it does', (name) => {
    const found = build().find((t) => t.name === name);

    expect(() => found.execute({ action: 'explode' }, {})).toThrow(/takes an action of .*(list|rename|optIn|search|create)/);
    expect(() => found.execute(undefined, {})).toThrow('not undefined');
  });

  it('shows each change on the page that holds it', () => {
    const page = (input) => build().find((t) => t.name === 'manageTeam').screen.before(input);

    expect(page({ action: 'share', workspaceId: 'ws1', teamId: 'tm1' })).toBe('/workspaces/ws1/settings?tab=sharing');
    expect(page({ action: 'unshare', workspaceId: 'ws1', teamId: 'tm1' })).toBe('/workspaces/ws1/settings?tab=sharing');
    expect(page({ action: 'teammateMemory', workspaceId: 'ws1', userId: 'u1' })).toBe('/workspaces/ws1/settings?tab=sharing');
    expect(page({ action: 'accept', token: 'tok' })).toBe('/invitations');
    expect(page({ action: 'decline', invitationId: 'i1' })).toBe('/invitations');
    expect(page({ action: 'invite', teamId: 't/1' })).toBe('/teams/t%2F1/settings?tab=invitations');
    expect(page({ action: 'revokeInvitation', teamId: 'tm1' })).toBe('/teams/tm1/settings?tab=invitations');
    expect(page({ action: 'removeMember', teamId: 'tm1' })).toBe('/teams/tm1/settings?tab=members');
    expect(page({ action: 'teamWorkspace', teamId: 'tm1', teamWorkspaceId: 'tw1' })).toBe('/teams/tm1/team-workspaces/tw1/settings?tab=general');
    expect(page({ action: 'sharePano', docId: 'd/1', teamId: 'tm1' })).toBe('/pano/d%2F1');
    expect(page({ action: 'unsharePano', docId: 'd1', teamId: 'tm1' })).toBe('/pano/d1');
    expect(page(undefined)).toBe('/teams//settings?tab=members');
  });

  it('shows a project change on its page, or the Projects page for one deleted', () => {
    const after = build().find((t) => t.name === 'manageTeamProjects').screen.after;

    expect(after({ action: 'update', teamId: 'tm1', projectId: 'p/1' })).toBe('/teams/tm1/projects/p%2F1');
    expect(after({ action: 'create', teamId: 'tm1' }, { project: { id: 'p2' } })).toBe('/teams/tm1/projects/p2');
    expect(after({ action: 'create', teamId: 'tm1' }, undefined)).toBe('/teams/tm1/projects');
    expect(after({ action: 'delete', teamId: 'tm1', projectId: 'p1' })).toBe('/teams/tm1/projects');
    expect(after({ action: 'get' })).toBe('/');
  });

  it('shows an issue change on its page, or the Projects page for one deleted', () => {
    const after = build().find((t) => t.name === 'manageTeamIssues').screen.after;

    expect(after({ action: 'update', teamId: 'tm1', issueId: 'i1' }, { identifier: 'PLT-1' })).toBe('/teams/tm1/issues/PLT-1');
    expect(after({ action: 'create', teamId: 'tm1' }, { issue: { identifier: 'PLT-2' } })).toBe('/teams/tm1/issues/PLT-2');
    expect(after({ action: 'workOn', teamId: 'tm1', issueId: 'i1' }, { issue: { issue: { identifier: 'PLT-3' } } })).toBe('/teams/tm1/issues/PLT-3');
    expect(after({ action: 'unlinkTask', teamId: 'tm1', issueId: 'i/1' }, null)).toBe('/teams/tm1/issues/i%2F1');
    expect(after({ action: 'create', teamId: 'tm1' }, undefined)).toBe('/teams/tm1/projects');
    expect(after({ action: 'delete', teamId: 'tm1', issueId: 'i1' })).toBe('/teams/tm1/projects');
    expect(after({ action: 'get' })).toBe('/');
  });

  it('shows a team skill change on the workspace\'s Skills tab, or the team\'s Skills page', () => {
    const page = (input) => build().find((t) => t.name === 'manageTeamSkills').screen.before(input);

    expect(page({ action: 'optIn', workspaceId: 'ws1', skillId: 's1' })).toBe('/workspaces/ws1/settings?tab=skills');
    expect(page({ action: 'give', workspaceId: 'w/1', name: 'deploy' })).toBe('/workspaces/w%2F1/settings?tab=skills');
    expect(page({ action: 'create', teamId: 'tm1', teamWorkspaceId: 'tw1' })).toBe('/teams/tm1/skills');
    expect(page({ action: 'deleteFile', teamId: 't/1' })).toBe('/teams/t%2F1/skills');
    expect(page({ action: 'delete' })).toBe('/');
  });

  it('opens a new team\'s invitations, or the create form when the answer names none', () => {
    const after = build().find((t) => t.name === 'createTeam').screen.after;

    expect(after({ name: 'Core' }, { id: 'tm8', name: 'Core' })).toBe('/teams/tm8/settings?tab=invitations');
    expect(after({ name: 'Core' }, {})).toBe('/team/new');
  });

  it('names no role or memory, and every change but accept and decline takes a version', () => {
    const tools = build();
    const reads = tools.find((t) => t.name === 'readTeams');
    const writes = tools.find((t) => t.name === 'manageTeam');

    expect(reads.inputSchema.properties.action.enum).not.toContain('memory');
    expect(writes.inputSchema.properties.action.enum).not.toContain('setRole');
    expect(writes.inputSchema.properties.role).toBeUndefined();
    expect(writes.inputSchema.properties.version.type).toBe('integer');
  });

  it('opens the clone in your workspace, or the workspace when the answer names none', () => {
    const after = build().find((t) => t.name === 'cloneTeamTask').screen.after;

    expect(after({ workspaceId: 'ws1' }, { task: { id: 't9' } })).toBe('/workspaces/ws1/tasks/t9');
    expect(after({ workspaceId: 'ws1' }, {})).toBe('/workspaces/ws1');
  });
});

describe('uploadHook', () => {
  it('sends the base64 module as a wasm file, with the hook to upgrade', async () => {
    const { stub, calls } = recordingApi();
    const upload = build({ api: stub }).find((t) => t.name === 'uploadHook');

    await upload.execute({ data: 'AGFzbQ==', hookId: 'own1' }, {});

    const [file, id] = calls[0].args;
    expect(id).toBe('own1');
    expect(file.type).toBe('application/wasm');
    expect([...new Uint8Array(await file.arrayBuffer())]).toEqual([0, 0x61, 0x73, 0x6d]);
  });
});

describe('the tools that only WebMCP can offer', () => {
  it('reports where the user is, so "this task" can be resolved', async () => {
    const page = { path: '/workspaces/ws1/tasks/t1', params: { id: 'ws1', taskId: 't1' }, query: {} };
    const catalogue = build({ currentPage: () => page });

    const result = await catalogue.find((t) => t.name === 'getCurrentPage').execute({}, {});

    expect(result).toEqual(page);
  });

  it('moves the user to a page and reports where they landed', async () => {
    const navigate = vi.fn().mockResolvedValue(undefined);
    // A guard may send them somewhere else; the answer is the page, not the ask.
    const landed = { path: '/login', params: {}, query: {} };
    const catalogue = build({ navigate, currentPage: () => landed });

    const result = await catalogue.find((t) => t.name === 'navigate').execute({ path: '/events' }, {});

    expect(navigate).toHaveBeenCalledWith('/events');
    expect(result).toEqual({ navigatedTo: '/events', page: landed });
  });

  it.each([
    ['a full URL', 'https://evil.example/'],
    ['a protocol-relative URL', '//evil.example/'],
    ['a relative path', 'events'],
    ['no path at all', undefined],
  ])('refuses %s without moving the user', async (_label, path) => {
    const navigate = vi.fn().mockResolvedValue(undefined);
    const catalogue = build({ navigate });

    await expect(catalogue.find((t) => t.name === 'navigate').execute({ path }, {})).rejects.toThrow(
      'in-app path beginning with "/"'
    );
    expect(navigate).not.toHaveBeenCalled();
  });

  it('lets an API failure reach the agent rather than swallowing it', async () => {
    // The agent has to be told the difference between "done" and "refused".
    const catalogue = build({ api: { getTask: () => Promise.reject(new Error('Failed to fetch task')) } });

    await expect(
      catalogue.find((t) => t.name === 'getTask').execute({ workspaceId: 'ws1', taskId: 't1' }, {})
    ).rejects.toThrow('Failed to fetch task');
  });
});

// A write tool declares the page it acts on, so the person sees what an agent
// did. Reads and `navigate` (the move itself) are exempt; nothing else is.
describe('the page every write tool shows', () => {
  const router = createRouter({ history: createMemoryHistory(), routes });
  const writes = build().filter((t) => !t.annotations.readOnlyHint && t.name !== 'navigate');

  it('is declared by every tool that is not read-only', () => {
    expect(writes.length).toBeGreaterThan(40);
    for (const t of writes) {
      expect(typeof (t.screen?.before ?? t.screen?.after), `${t.name} screen`).toBe('function');
    }
  });

  it('is not declared by a read, or by navigate', () => {
    for (const t of build().filter((c) => c.annotations.readOnlyHint || c.name === 'navigate')) {
      expect(t.screen, t.name).toBeUndefined();
    }
  });

  it('is a page the app has, however the tool is called', () => {
    // Results shaped as the API answers, and empty ones: a tool that only
    // knows its page from the result must still land somewhere.
    const results = [
      {},
      { workspace: { id: 'w9' }, task: { id: 't9' }, event: { id: 'e9' }, workflow: { id: 'wf9' }, parentId: 'p9' },
    ];
    for (const t of writes) {
      for (const result of results) {
        const path = t.screen.before ? t.screen.before(EVERY_FIELD) : t.screen.after(EVERY_FIELD, result);
        expect(router.resolve(path).matched.length, `${t.name} -> ${path}`).toBeGreaterThan(0);
        expect(path, t.name).not.toMatch(/undefined|\/\/|\.\./);
      }
    }
  });

  it('follows the result to the page a tool made', () => {
    const by = (name) => writes.find((t) => t.name === name).screen;

    expect(by('createTask').after({ workspaceId: 'w1' }, { task: { id: 't9' } })).toBe('/workspaces/w1/tasks/t9');
    expect(by('createWorkspace').after({}, { workspace: { id: 'w9' } })).toBe('/workspaces/w9');
    expect(by('forkWorkspace').after({ workspaceId: 'w1' }, { workspace: { id: 'w9' } })).toBe('/workspaces/w9');
    expect(by('mergeFork').after({ workspaceId: 'w1' }, { parentId: 'p9' })).toBe('/workspaces/p9');
    expect(by('resetWorkspaceId').after({ workspaceId: 'w1' }, { id: 'w9' })).toBe('/workspaces/w9');
    expect(by('forkTask').after({ workspaceId: 'w1', taskId: 't1' }, { task: { id: 't9' } })).toBe('/workspaces/w1/tasks/t9');
    expect(by('createEvent').after({}, { event: { id: 'e9' } })).toBe('/events/e9');
    expect(by('createWorkflow').after({}, { workflow: { id: 'wf9' } })).toBe('/workflows/wf9');
    expect(by('createHookRegistration').after({}, { id: 'r9' })).toBe('/events/hooks/r9');
  });

  it('falls back to where the thing lives when the result names nothing', () => {
    const by = (name) => writes.find((t) => t.name === name).screen;

    expect(by('createTask').after({ workspaceId: 'w1' }, {})).toBe('/workspaces/w1');
    expect(by('createWorkspace').after({}, {})).toBe('/');
    expect(by('forkWorkspace').after({ workspaceId: 'w1' }, {})).toBe('/workspaces/w1');
    expect(by('mergeFork').after({ workspaceId: 'w1' }, {})).toBe('/workspaces/w1');
    expect(by('resetWorkspaceId').after({ workspaceId: 'w1' }, {})).toBe('/workspaces/w1/settings?tab=danger');
    expect(by('forkTask').after({ workspaceId: 'w1', taskId: 't1' }, {})).toBe('/workspaces/w1/tasks/t1');
    expect(by('createEvent').after({}, {})).toBe('/events');
    expect(by('createWorkflow').after({}, {})).toBe('/workflows');
    expect(by('createHookRegistration').after({}, {})).toBe('/events/hooks');
  });

  it('opens the Pano doc a change is about, or the board for a delete', () => {
    const by = (name) => writes.find((t) => t.name === name).screen;

    expect(by('createPanoDoc').after({}, { doc: { id: 'p1' } })).toBe('/pano/p1');
    expect(by('updatePanoDoc').before({ id: 'p1' })).toBe('/pano/p1');
    expect(by('addPanoComment').before({ id: '../x' })).toBe('/pano/..%2Fx');
    expect(by('attachPanoFiles').before({ id: 'p1' })).toBe('/pano/p1');
    expect(by('deletePanoDoc').before({ id: 'p1' })).toBe('/pano');
  });

  it('opens the Skills tab of a workspace it names, or the workspaces, for an account-wide skill change', () => {
    const by = (name, input) => writes.find((t) => t.name === name).screen.before(input);

    expect(by('importSkills', { workspaceIds: ['w/1', 'w2'] })).toBe('/workspaces/w%2F1/settings?tab=skills');
    expect(by('importSkills', { workspaceIds: [] })).toBe('/');
    expect(by('importSkills', {})).toBe('/');
    expect(by('deleteSkill', { name: 'tdd' })).toBe('/');
    expect(by('setSkillEnabled', { name: 'a/b' })).toBe('/');
  });

  it('encodes an ID so it cannot become another page', () => {
    const { screen } = writes.find((t) => t.name === 'restartDaemon');

    expect(screen.before({ machineId: '../events' })).toBe('/machines/..%2Fevents');
  });

  it('opens the settings tab a setting lives on', () => {
    const by = (name) => writes.find((t) => t.name === name).screen.before({ workspaceId: 'w1' });

    expect(by('setWorkspaceSkillEnabled')).toBe('/workspaces/w1/settings?tab=skills');
    expect(by('setWorkspaceSlackChannel')).toBe('/workspaces/w1/settings?tab=slack');
    expect(by('updateWorkspace')).toBe('/workspaces/w1/settings');
  });

  it('opens the Git Sync tab of a workspace, or of a team workspace', () => {
    const page = (input) => writes.find((t) => t.name === 'manageGitSync').screen.before(input);

    expect(page({ action: 'save', workspaceId: 'w1' })).toBe('/workspaces/w1/settings?tab=git');
    expect(page({ action: 'teamStop', teamId: 't/1', teamWorkspaceId: 'tw1' })).toBe('/teams/t%2F1/team-workspaces/tw1/settings?tab=git');
    expect(page({})).toBe('/workspaces//settings?tab=git');
  });

  it('opens a workspace\'s presets, or the account\'s with no workspace', () => {
    const page = (name, input) => writes.find((t) => t.name === name).screen.before(input);

    expect(page('createWorkspacePreset', { workspaceId: 'w1' })).toBe('/workspaces/w1/settings?tab=presets');
    expect(page('deleteWorkspacePreset', {})).toBe('/settings?tab=presets');
    expect(page('updateAccountSettings', {})).toBe('/settings');
  });
});

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, vi } from 'vitest';

import { createToolCatalogue } from '../src/webmcp/tools';
import * as api from '../src/api';
import { MIN_FORK_VERSION } from '../src/composables/useMachineFormat';
import { createRouter, createMemoryHistory } from 'vue-router';
import { routes } from '../src/app';
import { boards } from './addOnFixture.js';
import { EVERY_FIELD, calledBy, catalogueRules, recordingApi } from './webmcpRules.js';

const build = (overrides = {}) =>
  createToolCatalogue({
    api: recordingApi().stub,
    navigate: vi.fn().mockResolvedValue(undefined),
    currentPage: () => ({ path: '/', params: {}, query: {} }),
    ...overrides,
  });

// With no add-on on, the catalogue is core's alone and speaks of no team:
// no tool's name, description or input schema does.
describe('the catalogue with no add-on on', () => {
  it('says nothing of teams', () => {
    for (const t of build()) {
      const words = JSON.stringify({ name: t.name, description: t.description, inputSchema: t.inputSchema });
      expect(words.toLowerCase(), t.name).not.toContain('team');
    }
  });
});

describe('the catalogue as a whole', () => {
  // An add-on's tools are held to the same.
  const catalogue = build({ addOns: [boards] });

  it.each(catalogueRules)('%s', (_what, check) => check(catalogue));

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

  it('gives an agent no machine\'s network address', async () => {
    const machine = { id: 'm1', connectedFrom: '192.0.2.7' };
    const tools = build({
      api: {
        fetchMachines: async () => ({ machines: [machine] }),
        getMachine: async () => ({ machine }),
        updateMachine: async () => ({ machine }),
      },
    });
    for (const name of ['listMachines', 'getMachine', 'renameMachine', 'setMachineMaxSessions', 'setMachineEnabled']) {
      const answered = JSON.stringify(await tools.find((t) => t.name === name).execute({ machineId: 'm1', name: 'pi', enabled: true }, {}));
      expect(answered, name).toContain('m1');
      expect(answered, name).not.toContain('192.0.2.7');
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

  // Core's own; an add-on's tools are its own tests'.
  it('marks everything that removes data as destructive', () => {
    const destructive = build().filter((t) => t.annotations.destructiveHint).map((t) => t.name);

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
        // Not a delete, but it cuts off what the agent was doing.
        'interruptSession',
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
        // The same loss: the agent is stopped before it is started again.
        'restartSession',
        'setMachineEnabled',
        'replaceWorkflowFromText',
        // Archiving keeps the tasks but deletes the triggers and workflow
        // steps aimed at the workspace, and unarchiving does not restore them.
        'archiveWorkspace',
        // Not a delete: the tasks survive in the parent. But it stops the
        // fork's agent mid-work and the fork itself is gone.
        'mergeFork',
        // Not a delete either, but every agent connected with an old token
        // stops working, and every link to the workspace changes.
        'resetWorkspaceId',
        // Not a delete, but the branch stops getting what the workspace has.
        'manageGitSync',
      ].sort()
    );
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
    getTerminalText: 'terminal output, shown to the person and never handed to an agent in the page',
    confirmMachine: 'whether a held machine is theirs is for the person to say, after looking at it',
    forgetUser: 'drops the page\'s own copy of who is signed in, not an action',
    changeAccount: 'which account the whole browser works on is the person\'s to choose',
    // The JSON call every add-on's call goes through, and the error it
    // throws, exported for the add-ons' calls.
    apiCall: 'the fetch the add-ons\' calls go through, not an action',
    callError: 'the error a refused call throws, not an action',
    // A path's encoding and the import call, exported for the add-ons' calls.
    encodePath: 'encodes a path for a URL, not an action',
    postImport: 'the call the imports go through, not an action',
    // Takes the one-time code GitHub hands the person's browser on its way
    // back from installing the app; there is nothing an agent could pass it.
    connectGitHub: 'finishes a GitHub install in the person\'s browser, with GitHub\'s one-time code',
    // Likewise GitLab's, on its way back from approving the application.
    connectGitLab: 'finishes a GitLab connect in the person\'s browser, with GitLab\'s one-time code',
    // Likewise Slack's, on its way back from adding the app.
    connectSlack: 'finishes a Slack connect in the person\'s browser, with Slack\'s one-time code',
    // The fetch every function here goes through, exported for the event
    // stream's sign-in check, which must renew a session the same way.
    apiFetch: 'the fetch the functions here go through, not an action',
    // Builds a URL for an <img>/<a>; the bytes are fetched by the browser with
    // the session cookie, which an agent cannot replay outside the page.
    getAttachmentUrl: 'returns a URL the page renders, not an action',
    getPanoFileUrl: 'returns a URL the page reads a file from, not an action; the same as getAttachmentUrl',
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
    // Saving a custom ACP agent names a program the machine will run, and an
    // agent that could add one could then launch it: a person decides that,
    // as they decide what to type in a terminal.
    saveMachineCustomAgent: 'names a program the machine will run; a deliberate non-grant',
    removeMachineCustomAgent: 'changes the same list as saveMachineCustomAgent; the same non-grant',
    // A sign-in is finished by a person: its link and code pass only through
    // the login's terminal, and the key is a credential, which a person
    // decides to hand to a machine.
    startAgentSignIn: 'a login only its terminal finishes; the same non-grant as terminalSocketUrl',
    saveAgentKey: 'keeps a credential on a machine; a person decides that',
    // The acp-gateway is a program the machine runs on every launch, so
    // naming it is the same grant as adding a custom agent.
    setMachineAcpGateway: 'names a program the machine will run; the same non-grant',
    // Where the server is, for the two callers that have to address it from
    // outside the renderer. Not an action.
    serverOrigin: 'returns an address the page uses, not an action',
    // The operator's admin session, opened with the deployment's root access
    // token, which no browser agent should hold; none of it is about the
    // signed-in user's own account.
    adminLogin: 'takes the root access token; an operator page, not a user capability',
    adminLogout: 'ends the operator session above; the same non-grant',
    fetchAdminSignIn: "what the operator's own sign-in page offers; the same non-grant",
    fetchAdminSession: 'needs the operator session above; the same non-grant',
    fetchAdmins: 'needs the operator session above; the same non-grant',
    createAdmin: 'needs the operator session above; the same non-grant',
    deleteAdmin: 'needs the operator session above; the same non-grant',
    fetchAdminOidc: 'needs the operator session above; the same non-grant',
    updateAdminOidc: 'needs the operator session above; the same non-grant',
    fetchMaintenance: 'the maintenance page asks it, while no other call is answered',
    fetchAdminMaintenance: 'needs the operator session above; the same non-grant',
    startAdminMaintenance: 'needs the operator session above; the same non-grant',
    updateAdminMaintenance: 'needs the operator session above; the same non-grant',
    endAdminMaintenance: 'needs the operator session above; the same non-grant',
    fetchAdminHooks: 'needs the operator session above; the same non-grant',
    uploadAdminHook: 'needs the operator session above; the same non-grant',
    setAdminHookEnabled: 'needs the operator session above; the same non-grant',
    deleteAdminHook: 'needs the operator session above; the same non-grant',
    // updateAccountSettings answers every setting, as this does.
    fetchAccountSettings: 'what updateAccountSettings answers',
    // A file saved to the person's own disk; an agent reads the same data
    // through the tools that already list it.
    exportAccountData: 'saves a file to the person\'s disk; its data is read through other tools',
    importAccountData: 'takes a file from the person\'s own disk, and their approval of what is in it',
    getAccountImport: 'how the import above went, which only a person starts',
    stopAccountImportFiles: 'ends what the person began by importing their own file; theirs to stop',
    exportDataFile: 'saves a file to the person\'s disk, as exportAccountData',
    importDataFile: 'takes a file from the person\'s own disk, as importAccountData',
    importAccountText: 'one text of the person\'s own file, for them to read before they approve it',
    importDataFileText: 'one text of the person\'s own file, as importAccountText',
    getDataFileImport: 'how the import above went, which only a person starts',
    deleteAccount: 'only the person may delete their account, by typing the sentence themselves',
    fetchAdminMailStatus: 'needs the operator session above; the same non-grant',
    sendAdminTestEmail: 'needs the operator session above; the same non-grant',
    fetchAdminMailings: 'needs the operator session above; the same non-grant',
    previewAdminMailing: 'needs the operator session above; the same non-grant',
    testAdminMailing: 'needs the operator session above; the same non-grant',
    sendAdminMailing: 'needs the operator session above; the same non-grant',
    stopAdminMailing: 'needs the operator session above; the same non-grant',
    setAdminMailingRate: 'needs the operator session above; the same non-grant',
    fetchAdminConfigurations: 'needs the operator session above; the same non-grant',
    fetchAdminCluster: 'needs the operator session above; the same non-grant',
    fetchAdminLicense: 'needs the operator session above; the same non-grant',
    fetchLicenseNotice: "the app's own lock check; the server's license is no agent's business",
    updateAdminConfiguration: 'needs the operator session above; the same non-grant',
    fetchAdminConfigurationHistories: 'needs the operator session above; the same non-grant',
    rollbackAdminConfiguration: 'needs the operator session above; the same non-grant',
    uploadAdminLoginIcon: 'needs the operator session above; the same non-grant',
  };

  const apiFunctions = Object.entries(api)
    .filter(([, value]) => typeof value === 'function')
    .map(([name]) => name)
    .filter((name) => !(name in NOT_TOOLS));

  const used = calledBy((stub) => createToolCatalogue({
    api: stub,
    navigate: vi.fn().mockResolvedValue(undefined),
    currentPage: () => ({ path: '/', params: {}, query: {} }),
  }));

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

// An add-on's REST calls (its `api`) are mirrored by its own tools, as core's
// api.js is by the catalogue.
describe('parity with an add-on\'s interface', () => {
  const used = calledBy((stub) => build({ api: stub, addOns: [boards] }));

  it.each(Object.keys(boards.api))('boards exposes %s', async (name) => {
    expect(await used).toContain(name);
  });
});

describe('an add-on\'s part of the catalogue', () => {
  const find = (catalogue, name) => catalogue.find((t) => t.name === name);

  // An add-on's own tool, and its actions on core's tools.
  const pins = {
    name: 'pins',
    api: { listPins: (workspaceId) => ({ workspaceId }), syncPins: (workspaceId) => ({ workspaceId }) },
    webmcp: (kit) => ({
      gitReads: (api) => ({ pins: ({ workspaceId }) => api.listPins(workspaceId) }),
      gitReadsText: ' pins (the pins it pushes).',
      gitWrites: (api) => ({ pinSync: ({ workspaceId }) => api.syncPins(workspaceId) }),
      gitWritePage: ({ action, workspaceId }) => (action === 'pinSync' ? `/workspaces/${workspaceId}/settings?tab=pins` : null),
      navigateTabsText: 'pins|',
      tools: (api) => [kit.tool({
        name: 'readPins',
        description: 'Read a workspace\'s pins.',
        properties: { workspaceId: kit.str('The workspace.') },
        required: ['workspaceId'],
        readOnly: true,
        run: ({ workspaceId }) => api.listPins(workspaceId),
      })],
    }),
  };

  it('is there only while the add-on is on', () => {
    const off = build();
    const on = build({ addOns: [pins] });
    expect(find(off, 'readPins')).toBeUndefined();
    expect(find(on, 'readPins').annotations.readOnlyHint).toBe(true);
    expect(on).toHaveLength(off.length + 1);
    expect(find(off, 'readGit').inputSchema.properties.action.enum).not.toContain('pins');
    expect(find(on, 'readGit').inputSchema.properties.action.enum).toContain('pins');
    expect(find(on, 'readGit').description).toContain('pins (the pins it pushes)');
    expect(find(on, 'manageGitSync').inputSchema.properties.action.enum).toContain('pinSync');
    expect(find(on, 'navigate').description).toContain('pins|');
    expect(find(off, 'navigate').description).not.toContain('pins|');
  });

  it('shows its Git Sync action on its own page, and core\'s on the workspace\'s', () => {
    const page = build({ addOns: [pins] }).find((t) => t.name === 'manageGitSync').screen.before;
    expect(page({ action: 'pinSync', workspaceId: 'w1' })).toBe('/workspaces/w1/settings?tab=pins');
    expect(page({ action: 'save', workspaceId: 'w1' })).toBe('/workspaces/w1/settings?tab=git');
  });

  it('lets a trigger name the add-on\'s target instead of a workspace', () => {
    const off = build();
    const on = build({ addOns: [boards] });
    for (const name of ['createEventTrigger', 'updateEventTrigger']) {
      expect(find(off, name).inputSchema.required, name).toContain('workspaceId');
      expect(find(on, name).inputSchema.required, name).not.toContain('workspaceId');
      expect(Object.keys(find(on, name).inputSchema.properties), name).toEqual(expect.arrayContaining(['targetKind', 'targetId']));
    }
    expect(find(off, 'createEventTrigger').description).toMatch(/^Add a trigger, so publishing this event creates a task in a workspace\. In the body/);
    expect(find(on, 'createEventTrigger').description).toContain('or a card on a team\'s board');
    expect(find(on, 'updateEventTrigger').description).toContain('or targetKind and targetId for a card.');
    expect(find(on, 'listEventTasks').description).toBe('Tasks that were spawned by an event, and the cards it made.');
  });

  it('runs the add-on\'s reads with the API it is given', async () => {
    const { stub, calls } = recordingApi();
    const on = build({ api: stub, addOns: [pins] });
    await find(on, 'readGit').execute({ action: 'pins', workspaceId: 'w1' }, {});
    await find(on, 'readPins').execute({ workspaceId: 'w2' }, {});
    expect(calls).toEqual([{ method: 'listPins', args: ['w1'] }, { method: 'listPins', args: ['w2'] }]);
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
    ['resetWorkspaceId', { workspaceId: 'ws1' }, 'resetWorkspaceId', ['ws1', { skipUncopiedFiles: false }]],
    ['resetWorkspaceId', { workspaceId: 'ws1', skipUncopiedFiles: true }, 'resetWorkspaceId', ['ws1', { skipUncopiedFiles: true }]],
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
    ['getTaskPeople', { workspaceId: 'ws1', taskId: 't1' }, 'getTaskPeople', ['ws1', 't1']],
    [
      'createTask',
      { workspaceId: 'ws1', title: 'T', body: 'B' },
      'createTask',
      ['ws1', 'T', 'B', 'agent', [], 'notstarted', '', false, '', '', false, '', null, []],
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
        blockerTaskIds: ['t2'],
      },
      'createTask',
      ['ws1', 'T', 'B', 'human', [], 'ongoing', '0 9 * * *', true, 'e1', 'wf1', true, '', null, ['t2']],
    ],
    ['updateTaskBlockers', { workspaceId: 'ws1', taskId: 't1', addTaskIds: ['t2'] }, 'updateTaskBlockers', ['ws1', 't1', { addTaskIds: ['t2'], removeTaskIds: undefined }]],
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
    ['sendHeldMessage', { workspaceId: 'ws1', taskId: 't1', messageId: 'm1' }, 'sendHeldMessage', ['ws1', 't1', 'm1']],
    ['handOffTask', { workspaceId: 'ws1', taskId: 't1', agent: 'codex-acp', text: 'go' }, 'handOffTask', ['ws1', 't1', { agent: 'codex-acp', model: undefined, effort: undefined, text: 'go' }]],
    ['deleteTask', { workspaceId: 'ws1', taskId: 't1' }, 'deleteTask', ['ws1', 't1']],
    [
      'sendPermissionVerdict',
      { workspaceId: 'ws1', taskId: 't1', messageId: 'm1', requestId: 'r1', behavior: 'allow' },
      'sendPermissionVerdict',
      ['ws1', 't1', 'r1', 'allow', 'm1'],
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
    ['getTaskCounts', { workspaceId: 'ws1' }, 'fetchTaskCounts', ['ws1', {}]],
    ['getTaskCounts', { workspaceId: 'ws1', withForks: true }, 'fetchTaskCounts', ['ws1', { withForks: true }]],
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
      ['ws1', { machineId: 'm1', kind: 'claude-code', model: '', effort: '', autocompact: '', agent: '', mode: '', acpVersion: '', cols: 0, rows: 0 }],
    ],
    [
      'launchAgent',
      { workspaceId: 'ws1', machineId: 'm1', kind: 'acp-gateway', agent: 'codex-acp', mode: 'plan', acpVersion: '1' },
      'launchAgent',
      ['ws1', { machineId: 'm1', kind: 'acp-gateway', model: '', effort: '', autocompact: '', agent: 'codex-acp', mode: 'plan', acpVersion: '1', cols: 0, rows: 0 }],
    ],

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
    const { tool, calls } = withTask({ clearContext: true, chosenAgent: 'codex-acp', chosenModel: 'gpt-5', chosenEffort: 'high', chosenMode: 'plan' });
    await tool.execute(input, {});
    expect(calls).toEqual([
      { method: 'getTask', args: ['ws1', 't1'] },
      { method: 'updateScheduledTask', args: ['ws1', 't1', 'T', 'B', 'agent', '0 9 * * *', false, true, { agent: 'codex-acp', model: 'gpt-5', effort: 'high', mode: 'plan' }] },
    ]);
  });

  it('keeps running commands unprompted as the task has it, unless told otherwise', async () => {
    const { tool, calls } = withTask({ allowAllCommands: true });
    await tool.execute(input, {});
    await tool.execute({ ...input, allowAllCommands: false }, {});
    expect(calls.filter((c) => c.method === 'updateScheduledTask').map((c) => c.args[6])).toEqual([true, false]);
  });

  it('keeps the title, the body, who it is for and the schedule when they are not given', async () => {
    const { tool, calls } = withTask({ title: 'Old', body: 'Text', assignee: 'human', cronSchedule: '0 9 * * *', allowAllCommands: true });
    await tool.execute({ workspaceId: 'ws1', taskId: 't1', title: 'New' }, {});
    await tool.execute({ workspaceId: 'ws1', taskId: 't1', body: '', cronSchedule: '' }, {});
    expect(calls.filter((c) => c.method === 'updateScheduledTask').map((c) => c.args)).toEqual([
      ['ws1', 't1', 'New', 'Text', 'human', '0 9 * * *', true, false, null],
      ['ws1', 't1', 'Old', '', 'human', '', true, false, null],
    ]);
    expect(tool.inputSchema.required).toEqual(['workspaceId', 'taskId']);
  });

  it.each([['agent', 'human'], ['human', 'agent']])('turns unprompted commands off when it goes from %s to %s, unless told otherwise', async (from, to) => {
    const { tool, calls } = withTask({ assignee: from, allowAllCommands: true });
    await tool.execute({ ...input, assignee: to }, {});
    await tool.execute({ ...input, assignee: to, allowAllCommands: true }, {});
    expect(calls.filter((c) => c.method === 'updateScheduledTask').map((c) => c.args[6])).toEqual([false, true]);
  });

  it('says that a task without a schedule is started once', () => {
    expect(withTask({}).tool.description).toContain('an empty cronSchedule makes it a one-time task, which its agent then starts');
  });

  it('sends no choice for a task that has none', async () => {
    const { tool, calls } = withTask(undefined);
    await tool.execute({ ...input, allowAllCommands: true }, {});
    expect(calls[1]).toEqual({ method: 'updateScheduledTask', args: ['ws1', 't1', 'T', 'B', 'agent', '0 9 * * *', true, false, null] });
  });
});

// The route replaces the trigger, so the tool sends what it was not given as
// the trigger has it.
describe('updateEventTrigger', () => {
  const stored = {
    id: 'tr1', eventId: 'e1', createdAt: 'then', workspaceId: 'ws1', title: 'Old', body: 'B',
    assignee: 'human', cronSchedule: '0 9 * * *', allowAllCommands: true, emitEventId: 'e2',
  };
  const agents = { ...stored, id: 'tr3', assignee: 'agent' };
  const card = { id: 'tr2', eventId: 'e1', targetKind: 'card', targetId: 'b1', title: 'Card', body: 'B', assignee: '' };

  /** Runs the tool over those two triggers and returns what it saved. */
  async function update(input) {
    const saved = [];
    const stub = {
      fetchEventTriggers: () => Promise.resolve({ eventTriggers: [stored, card, agents] }),
      updateEventTrigger: (...args) => { saved.push(args); return Promise.resolve({ ok: true }); },
    };
    await build({ api: stub }).find((t) => t.name === 'updateEventTrigger').execute({ eventId: 'e1', ...input }, {});
    return saved[0];
  }

  it('keeps what it is not given', async () => {
    expect(await update({ triggerId: 'tr1', workspaceId: 'ws1', title: 'New' })).toEqual(['e1', 'tr1', { ...stored, title: 'New' }]);
  });

  it('empties what it is given empty', async () => {
    const empty = { body: '', cronSchedule: '', allowAllCommands: false, emitEventId: '' };
    expect(await update({ triggerId: 'tr1', ...empty })).toEqual(['e1', 'tr1', { ...stored, ...empty }]);
  });

  it('keeps an add-on\'s target, and leaves it for a workspace given instead', async () => {
    expect(await update({ triggerId: 'tr2', title: 'Renamed' })).toEqual(['e1', 'tr2', { ...card, title: 'Renamed' }]);
    const [, , moved] = await update({ triggerId: 'tr2', workspaceId: 'ws2', title: 'Task' });
    expect(moved).toMatchObject({ workspaceId: 'ws2', title: 'Task', body: 'B' });
    expect(moved.targetKind).toBeUndefined();
    expect(moved.targetId).toBeUndefined();
  });

  it('saves nothing for a target named without its kind on a workspace trigger', async () => {
    await expect(update({ triggerId: 'tr1', targetId: 'b2' })).rejects.toThrow('A targetId needs its targetKind.');
    const [, , moved] = await update({ triggerId: 'tr2', targetId: 'b2' });
    expect(moved).toMatchObject({ targetKind: 'card', targetId: 'b2' });
  });

  // Whoever it goes to, nobody turned them on for that one.
  it('turns unprompted commands off when its assignee changes, unless told otherwise', async () => {
    const [, , handed] = await update({ triggerId: 'tr3', assignee: 'human' });
    expect(handed).toEqual({ ...agents, assignee: 'human', allowAllCommands: false });
    const [, , told] = await update({ triggerId: 'tr3', assignee: 'human', allowAllCommands: true });
    expect(told.allowAllCommands).toBe(true);
    const [, , back] = await update({ triggerId: 'tr1', assignee: 'agent' });
    expect(back).toEqual({ ...stored, assignee: 'agent', allowAllCommands: false });
    const [, , renamed] = await update({ triggerId: 'tr3', title: 'New' });
    expect(renamed.allowAllCommands).toBe(true);
  });

  it('saves nothing for a trigger the event does not have', async () => {
    await expect(update({ triggerId: 'other', workspaceId: 'ws1', title: 'T' })).rejects.toThrow('The event has no trigger other.');
  });
});

describe('updateEvent', () => {
  it('saves nothing without the guidelines, its only field, and empties them when given empty', async () => {
    const { stub, calls } = recordingApi();
    const tool = build({ api: stub }).find((t) => t.name === 'updateEvent');
    expect(() => tool.execute({ eventId: 'e1' }, {})).toThrow('updateEvent needs payloadGuidelines.');
    expect(calls).toEqual([]);
    await tool.execute({ eventId: 'e1', payloadGuidelines: '' }, {});
    expect(calls).toEqual([{ method: 'updateEvent', args: ['e1', ''] }]);
  });
});

// The server takes an icon only as an image, and drops anything else unsaid.
describe('a workspace\'s icon', () => {
  it.each(['createWorkspace', 'updateWorkspace'])('%s asks for an image, not an emoji', (name) => {
    expect(build().find((t) => t.name === name).inputSchema.properties.icon.description).toContain('data:image/ URL');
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
        expect(router.resolve(path).meta.notFound, `${t.name} -> ${path}`).toBeUndefined();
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

  it('opens the Git Sync tab of a workspace', () => {
    const page = (input) => writes.find((t) => t.name === 'manageGitSync').screen.before(input);

    expect(page({ action: 'save', workspaceId: 'w1' })).toBe('/workspaces/w1/settings?tab=git');
    expect(page({})).toBe('/workspaces//settings?tab=git');
    // An add-on with no Git Sync of its own leaves the page as it is.
    const withBoards = build({ addOns: [boards] }).find((t) => t.name === 'manageGitSync').screen.before;
    expect(withBoards({ action: 'save', workspaceId: 'w1' })).toBe('/workspaces/w1/settings?tab=git');
  });

  it('opens a workspace\'s presets, or the account\'s with no workspace', () => {
    const page = (name, input) => writes.find((t) => t.name === name).screen.before(input);

    expect(page('createWorkspacePreset', { workspaceId: 'w1' })).toBe('/workspaces/w1/settings?tab=presets');
    expect(page('deleteWorkspacePreset', {})).toBe('/settings?tab=presets');
    expect(page('updateAccountSettings', {})).toBe('/settings');
  });
});

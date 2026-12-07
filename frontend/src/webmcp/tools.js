// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The WebMCP tool catalogue: everything the AgentRQ interface can do, offered
 * to an agent running in the browser.
 *
 * The rule this file follows is that the catalogue mirrors `src/api.js`. That
 * module *is* the interface's capability surface — every button in the app
 * ends up calling one of its functions — so mirroring it is what makes
 * "anything you can do in the UI" a checkable claim rather than an aspiration.
 * A new API function without a tool here is a gap; that is the invariant to
 * keep.
 *
 * Two tools have no API function behind them, and they are the reason this is
 * WebMCP rather than a published HTTP API: `getCurrentPage` and `navigate` let
 * an agent see and change what the person is actually looking at. "Reply to the
 * task I have open" is answerable here and nowhere else.
 *
 * Everything is injected — the API client and the router — so the catalogue is
 * a pure function of its dependencies and can be tested without a browser, a
 * network or a Vue app.
 *
 * Naming follows the MCP server in `backend/internal/controller/mcp`: an agent
 * that can see both surfaces sees one vocabulary, and `createTask` means the
 * same thing on each. Field names are camelCase, as every other AgentRQ API
 * surface is.
 */

import { MIN_FORK_VERSION } from '../composables/useMachineFormat.js'
import { DISPLAY_SETTINGS, TIME_FORMAT, TIME_FORMATS } from '../composables/useTimeFormat.js'

/** JSON Schema fragments, named once so the catalogue reads as intent. */
const str = (description) => ({ type: 'string', description })
const bool = (description) => ({ type: 'boolean', description })
const int = (description) => ({ type: 'integer', description })

const WORKSPACE_ID = str('The workspace ID (base62), as it appears in the URL.')
const PRESET_WORKSPACE_ID = str('The workspace ID (base62), as it appears in the URL; leave it out for the account\'s own presets.')
const TASK_ID = str('The task ID (base62), as it appears in the URL.')
const MACHINE_ID = str('The machine ID (base62), as it appears in the URL.')
// What the machines pages show in red next to an old version.
const DAEMON_VERSION_NOTE = ` An agentrqd older than ${MIN_FORK_VERSION} should be updated to use new features such as workspace forks.`

/**
 * Build a WebMCP tool descriptor.
 *
 * `readOnly` and `destructive` become the annotations an agent uses to decide
 * what it may do unattended. They are set from the operation itself rather than
 * left to each entry to remember: a tool that only reads is annotated as such,
 * and anything that removes data says so.
 */
function tool({ name, description, properties = {}, required = [], readOnly = false, destructive = false, screen, run }) {
  return {
    name,
    description,
    inputSchema: { type: 'object', properties, required },
    annotations: {
      readOnlyHint: readOnly,
      // Both spellings: MCP annotates removal with `destructiveHint`, while the
      // WebMCP draft asks whether an action is consequential. Unknown members
      // are ignored, and being understood by both is worth more than guessing.
      destructiveHint: destructive,
      consequentialHint: !readOnly,
    },
    execute: run,
    // Not part of what an agent sees: `withScreen` reads it and strips it.
    ...(screen && { screen }),
  }
}

// An ID from an agent goes into a path, so it is encoded: "../x" must not
// become a different page.
const seg = (id) => encodeURIComponent(id ?? '')
const workspacePage = ({ workspaceId }) => `/workspaces/${seg(workspaceId)}`
const settingsPage = (tab) => ({ workspaceId }) => `/workspaces/${seg(workspaceId)}/settings${tab ? `?tab=${tab}` : ''}`
// A workspace's presets tab, or the account settings' one for its own.
const presetsPage = (args) => (args.workspaceId ? settingsPage('presets')(args) : '/settings?tab=presets')
const taskPage = ({ workspaceId, taskId }) => `/workspaces/${seg(workspaceId)}/tasks/${seg(taskId)}`
const machinePage = ({ machineId }) => `/machines/${seg(machineId)}`
const eventPage = ({ eventId }) => `/events/${seg(eventId)}`
const hookPage = ({ registrationId }) => `/events/hooks/${seg(registrationId)}`
const workflowPage = ({ workflowId }) => `/workflows/${seg(workflowId)}`
// An account-wide skill change has no page of its own: the Skills tab of a
// workspace it names, or the workspaces.
const accountSkillsPage = ({ workspaceIds } = {}) =>
  workspaceIds?.length ? settingsPage('skills')({ workspaceId: workspaceIds[0] }) : '/'
const panoDocPage = ({ id }) => `/pano/${seg(id)}`
const PANO_ID = str('The Pano doc\'s ID (base62), as listPanoDocs reports it.')
const PANO_FILES = (description) => ({
  type: 'array',
  description,
  items: {
    type: 'object',
    properties: { filename: str('The file\'s name.'), mimeType: str('Its MIME type.'), data: str('Its content, base64.') },
    required: ['filename', 'data'],
  },
})
const PANO_DOC = {
  title: str('The doc\'s title.'),
  markdown: str('The doc\'s full markdown, replacing what it had.'),
  ttlDays: int('Days the doc lives from this save before it is deleted. Leave it out to keep its own, the server default for a new doc.'),
  color: { type: 'string', enum: ['yellow', 'pink', 'green', 'blue', 'orange', 'purple', 'amber'], description: 'The post-it\'s color. Leave it out to keep its own, yellow for a new doc.' },
  files: PANO_FILES('Linked files: each must be linked from the markdown by its filename, as [text](name) or ![alt](name).'),
}

// ---- Teams --------------------------------------------------------------
// Grouped by action rather than a tool per call: the catalogue must stay
// under the 256 tools a shared site may announce, and teams alone are ~30
// calls. Each action is one `api.js` function; `run` picks it.
const TEAM_ID = str('The team ID, as listTeams reports it.')
const PROJECT_ID = str('A project\'s ID, as readTeamProjects search reports it.')
// A team is managed on its settings page, open on one tab.
const teamPage = ({ teamId } = {}, tab = 'members') => `/teams/${seg(teamId)}/settings?tab=${tab}`
// A team workspace's settings page, open on one tab.
const teamWorkspacePage = ({ teamId, teamWorkspaceId } = {}, tab = 'general') =>
  `/teams/${seg(teamId)}/team-workspaces/${seg(teamWorkspaceId)}/settings?tab=${tab}`
const sharingPage = ({ workspaceId }) => `/workspaces/${seg(workspaceId)}/settings?tab=sharing`
const TEAM_FIELDS = {
  teamId: TEAM_ID,
  workspaceId: WORKSPACE_ID,
  userId: str('A member\'s user ID, as the members action reports it.'),
  invitationId: str('An invitation ID, as the invitations actions report it.'),
  token: str('The token from an invitation link: what follows "#" in /invite#<token>.'),
  docId: str('A Pano doc ID: one of yours from listPanoDocs, or a teammate\'s from the panoDocs action.'),
}

// ---- Git connections and git syncs ---------------------------------------
// Grouped, as teams are, to stay under the 256 tools: the GitHub and GitLab
// connections, and where a workspace's skills and memory, or a team
// workspace's skills, are pushed.
const GIT_READS = (api) => ({
  github: () => api.getGitHubConnection(),
  gitlab: () => api.getGitLabConnection(),
  sync: ({ workspaceId }) => api.getGitSync(workspaceId),
  teamSync: ({ teamId, teamWorkspaceId }) => api.getTeamGitSync(teamId, teamWorkspaceId),
})
const GIT_WRITES = (api) => ({
  save: ({ workspaceId, provider, repo, branch = '' }) => api.saveGitSync(workspaceId, { provider, repo, branch }),
  stop: ({ workspaceId }) => api.deleteGitSync(workspaceId),
  teamSave: ({ teamId, teamWorkspaceId, version, provider, repo, branch = '' }) =>
    api.saveTeamGitSync(teamId, teamWorkspaceId, version, { provider, repo, branch }),
  teamStop: ({ teamId, teamWorkspaceId, version }) => api.deleteTeamGitSync(teamId, teamWorkspaceId, version),
})

/** One action of a grouped tool: its `api.js` call, and what it needs. */
function dispatch(actions, toolName) {
  return (input = {}) => {
    const action = actions[input.action]
    if (!action) throw new Error(`${toolName} takes an action of ${Object.keys(actions).join(', ')}, not ${JSON.stringify(input.action)}`)
    return action(input)
  }
}

const TEAM_READS = (api) => ({
  list: () => api.listTeams(),
  get: ({ teamId }) => api.getTeam(teamId),
  members: ({ teamId }) => api.listTeamMembers(teamId),
  invitations: ({ teamId }) => api.listTeamInvitations(teamId),
  activities: ({ teamId, limit = 20, before = '' }) => api.fetchTeamActivities(teamId, { limit, before }),
  myInvitations: () => api.listMyInvitations(),
  preview: ({ token }) => api.previewInvitation(token),
  shares: ({ workspaceId }) => api.listWorkspaceShares(workspaceId),
  teammateMemories: ({ workspaceId }) => api.listTeammateMemories(workspaceId),
  teammateMemory: ({ workspaceId, teammateWorkspaceId, name }) =>
    (name ? api.getTeammateMemory(workspaceId, teammateWorkspaceId, name) : api.listTeammateMemoryNames(workspaceId, teammateWorkspaceId)),
  workspaces: ({ teamId }) => api.fetchTeamWorkspaces(teamId),
  tasks: ({ teamId, status = '', workspace = '', member = '', limit = 10, offset = 0 }) =>
    api.fetchTeamTasks(teamId, { status, workspace, member, limit, offset }),
  task: ({ teamId, taskId }) => api.getTeamTask(teamId, taskId),
  analytics: ({ teamId, range = '7d', workspace = '' }) => api.fetchTeamStats(teamId, range, 0, 0, workspace),
  panoShares: ({ docId }) => api.listPanoShares(docId),
  panoDocs: ({ teamId }) => api.listTeamPanoDocs(teamId),
  panoDoc: ({ teamId, docId }) => api.getTeamPanoDoc(teamId, docId),
  teamWorkspace: ({ teamId, teamWorkspaceId }) => api.getTeamWorkspace(teamId, teamWorkspaceId),
  projects: ({ teamId, q = '', status = '', limit = 0, cursor = '' }) => api.searchProjects(teamId, { q, status, limit, cursor }),
})

// A change to a team names the version it was read at; the server refuses one
// made over someone else's (409, conflict: true, with the current version).
const TEAM_WRITES = (api) => ({
  rename: ({ teamId, name, version }) => api.renameTeam(teamId, name, version),
  setIssueKey: ({ teamId, issueKey, version }) => api.setTeamIssueKey(teamId, issueKey, version),
  delete: ({ teamId, version }) => api.deleteTeam(teamId, version),
  removeMember: ({ teamId, userId, version }) => api.removeTeamMember(teamId, userId, version),
  leave: ({ teamId, version }) => api.leaveTeam(teamId, version),
  invite: ({ teamId, email, version }) => api.createTeamInvitation(teamId, email, version),
  revokeInvitation: ({ teamId, invitationId, version }) => api.revokeTeamInvitation(teamId, invitationId, version),
  accept: ({ token, invitationId }) => (token ? api.acceptInvitation(token) : api.acceptInvitationById(invitationId)),
  decline: ({ invitationId }) => api.declineInvitation(invitationId),
  share: ({ workspaceId, teamId, version, tasks, memory, autoOptInSkills, teamMission, teamSelfLearningNote }) =>
    api.shareWorkspace(workspaceId, teamId, version, { tasks, memory, autoOptInSkills, teamMission, teamSelfLearningNote }),
  unshare: ({ workspaceId, teamId, version }) => api.unshareWorkspace(workspaceId, teamId, version),
  teammateMemory: ({ workspaceId, userId, included }) => api.setTeammateMemory(workspaceId, userId, included !== false),
  sharePano: ({ docId, teamId, version }) => api.sharePanoDoc(docId, teamId, version),
  unsharePano: ({ docId, teamId, version }) => api.unsharePanoDoc(docId, teamId, version),
  teamWorkspace: ({ teamId, teamWorkspaceId, version, mission, selfLearningLoopNote, fromWorkspaceId }) =>
    api.setTeamWorkspace(teamId, teamWorkspaceId, version, { mission, selfLearningLoopNote, fromWorkspaceId }),
})

// A team's projects: the plans its members' workspaces work on.
const TEAM_PROJECT_READS = (api) => ({
  search: ({ teamId, q = '', status = '', limit = 0, cursor = '' }) => api.searchProjects(teamId, { q, status, limit, cursor }),
  get: ({ teamId, projectId }) => api.getProject(teamId, projectId),
})

// The fields of a project a create or an update sends; one left out is left as it is.
const PROJECT_FIELDS = ['name', 'summary', 'description', 'icon', 'color', 'status', 'priority', 'leadUserId', 'startDate', 'targetDate']
const pick = (input, keys) => Object.fromEntries(keys.filter((k) => input[k] !== undefined).map((k) => [k, input[k]]))

const TEAM_PROJECT_WRITES = (api) => ({
  create: (input) => api.createProject(input.teamId, pick(input, [...PROJECT_FIELDS, 'issueKey', 'teamVersion'])),
  update: (input) => api.updateProject(input.teamId, input.projectId, pick(input, PROJECT_FIELDS), input.version),
  delete: ({ teamId, projectId, version }) => api.deleteProject(teamId, projectId, version),
  addMilestone: (input) => api.createMilestone(input.teamId, input.projectId, pick(input, ['name', 'description', 'targetDate'])),
  updateMilestone: (input) => api.updateMilestone(input.teamId, input.projectId, input.milestoneId, pick(input, ['name', 'description', 'targetDate']), input.version),
  deleteMilestone: ({ teamId, projectId, milestoneId, version }) => api.deleteMilestone(teamId, projectId, milestoneId, version),
  addLink: ({ teamId, projectId, docId, url, title }) => api.addProjectLink(teamId, projectId, docId ? { docId } : { url, title }),
  removeLink: ({ teamId, projectId, linkId }) => api.removeProjectLink(teamId, projectId, linkId),
  addWorkspace: ({ teamId, projectId, workspaceId }) => api.addProjectWorkspace(teamId, projectId, workspaceId),
  removeWorkspace: ({ teamId, projectId, workspaceId }) => api.removeProjectWorkspace(teamId, projectId, workspaceId),
})

// A team's issues, numbered in the team ("PLT-12").
const ISSUE_FILTERS = ['q', 'project', 'milestone', 'status', 'priority', 'assignee', 'workedBy', 'parent', 'blocked', 'limit', 'cursor']
const TEAM_ISSUE_READS = (api) => ({
  search: (input) => api.searchIssues(input.teamId, pick(input, ISSUE_FILTERS)),
  get: ({ teamId, issueId }) => api.getIssue(teamId, issueId),
  history: ({ teamId, issueId, limit = 0, cursor = '' }) => api.getIssueHistory(teamId, issueId, { limit, cursor }),
})

// The fields of an issue a create or an update sends; one left out is left as it is.
const ISSUE_FIELDS = ['title', 'description', 'status', 'priority', 'projectId', 'milestoneId', 'parentId', 'assigneeUserId', 'dueDate', 'sortOrder']
const WORK_FIELDS = ['workspaceId', 'assignee', 'chosenAgent', 'chosenModel', 'chosenEffort', 'allowAllCommands', 'clearContext', 'title', 'body']

const TEAM_ISSUE_WRITES = (api) => ({
  create: (input) => api.createIssue(input.teamId, pick(input, ISSUE_FIELDS)),
  update: (input) => api.updateIssue(input.teamId, input.issueId, pick(input, ISSUE_FIELDS), input.version),
  delete: ({ teamId, issueId, version }) => api.deleteIssue(teamId, issueId, version),
  workOn: (input) => api.workOnIssue(input.teamId, input.issueId, pick(input, WORK_FIELDS)),
  unlinkTask: ({ teamId, issueId, taskId }) => api.unlinkIssueTask(teamId, issueId, taskId),
  addLink: ({ teamId, issueId, docId, url, title }) => api.addIssueLink(teamId, issueId, docId ? { docId } : { url, title }),
  removeLink: ({ teamId, issueId, linkId }) => api.removeIssueLink(teamId, issueId, linkId),
  addBlocker: ({ teamId, issueId, blockerId }) => api.addIssueBlocker(teamId, issueId, blockerId),
  removeBlocker: ({ teamId, issueId, blockerId }) => api.removeIssueBlocker(teamId, issueId, blockerId),
})

/** Where a manageTeamIssues action shows: the issue's page (an update answers the issue, a create its detail,
 *  workOn the detail inside), or the Projects page once it is deleted. */
function issuePage(input = {}, result = null) {
  if (!input.teamId) return '/'
  const ident = result?.identifier || result?.issue?.identifier || result?.issue?.issue?.identifier || input.issueId
  if (input.action === 'delete' || !ident) return projectPage({ teamId: input.teamId })
  return `/teams/${seg(input.teamId)}/issues/${seg(ident)}`
}

/** A team's Projects page, or one project's. */
const projectPage = ({ teamId, projectId } = {}) => (teamId ? `/teams/${seg(teamId)}/projects${projectId ? `/${seg(projectId)}` : ''}` : '/')

/** Where a manageTeam action shows: the page that holds what it changes. */
function teamWritePage(input = {}) {
  if (['share', 'unshare', 'teammateMemory'].includes(input.action)) return sharingPage(input)
  if (input.action === 'accept' || input.action === 'decline') return '/invitations'
  if (input.action === 'sharePano' || input.action === 'unsharePano') return panoDocPage({ id: input.docId })
  if (input.action === 'invite' || input.action === 'revokeInvitation') return teamPage(input, 'invitations')
  if (input.action === 'teamWorkspace') return teamWorkspacePage(input)
  return teamPage(input)
}

// Team workspace skills: a team workspace's own skills, which belong to no
// person. Grouped like the team tools, read and write apart.
const TEAM_SKILL_READS = (api) => ({
  workspace: ({ workspaceId, q = '' }) => api.listWorkspaceTeamSkills(workspaceId, q),
  list: ({ teamId, teamWorkspaceId }) => api.listTeamWorkspaceSkills(teamId, teamWorkspaceId),
  get: ({ teamId, teamWorkspaceId, skillId }) => api.getTeamWorkspaceSkill(teamId, teamWorkspaceId, skillId),
  file: ({ teamId, teamWorkspaceId, skillId, path }) => api.getTeamWorkspaceSkillFile(teamId, teamWorkspaceId, skillId, path),
})

const TEAM_SKILL_WRITES = (api) => ({
  optIn: ({ workspaceId, skillId, on }) => api.setWorkspaceTeamSkill(workspaceId, skillId, on !== false),
  give: ({ workspaceId, name, teamWorkspaceId }) => api.giveSkillToTeam(workspaceId, name, teamWorkspaceId),
  create: ({ teamId, teamWorkspaceId, content }) => api.createTeamWorkspaceSkill(teamId, teamWorkspaceId, content),
  import: ({ teamId, teamWorkspaceId, url, overwrite = false, skills = [] }) =>
    api.importTeamWorkspaceSkills(teamId, teamWorkspaceId, url, overwrite === true, skills),
  delete: ({ teamId, teamWorkspaceId, skillId }) => api.deleteTeamWorkspaceSkill(teamId, teamWorkspaceId, skillId),
  saveFile: ({ teamId, teamWorkspaceId, skillId, path, content, version }) =>
    api.saveTeamWorkspaceSkillFile(teamId, teamWorkspaceId, skillId, path, content, version),
  deleteFile: ({ teamId, teamWorkspaceId, skillId, path }) => api.deleteTeamWorkspaceSkillFile(teamId, teamWorkspaceId, skillId, path),
})

/** Where a manageTeamSkills action shows: the workspace's Skills tab, or the team's Skills page. */
function teamSkillWritePage(input = {}) {
  if (input.action === 'optIn' || input.action === 'give') return settingsPage('skills')(input)
  return input.teamId ? `/teams/${seg(input.teamId)}/skills` : '/'
}

const TEAM_WORKSPACE_ID = str('A team workspace\'s ID: teamWorkspaces from the workspace action, or teamWorkspaceId on readTeams workspaces.')

const TEAM_SKILL_FIELDS = {
  teamId: TEAM_ID,
  workspaceId: str('One of your workspaces, shared into a team workspace.'),
  teamWorkspaceId: TEAM_WORKSPACE_ID,
  skillId: str('A team skill\'s ID, as list or workspace reports it.'),
  path: str('A file\'s path in the skill, e.g. "SKILL.md" or "scripts/run.sh".'),
}

/**
 * The page a write tool acts on, so the person sees what the agent did.
 *
 * `before` is a function of the arguments and is followed before the tool runs;
 * `after` also sees the result, for a page that exists only once the tool has
 * made it. Every tool that is not read-only declares one — a test fails when
 * one does not — except `navigate`, which is the move itself.
 */
const before = (page) => ({ before: page })
const after = (page) => ({ after: page })

/**
 * Everything the interface can do.
 *
 * @param {object} deps
 * @param {object} deps.api the `src/api.js` module, or a stand-in
 * @param {(path: string) => Promise<unknown>} deps.navigate router push; rejects a
 *        path that matches no route
 * @param {() => { path: string, params: object, query: object }} deps.currentPage
 *        where the person is right now
 * @returns {Array<object>} descriptors ready for `registerTools`
 */
export function createToolCatalogue({ api, navigate, currentPage }) {
  return [
    // ---- Where the person is, and taking them elsewhere --------------------
    tool({
      name: 'getCurrentPage',
      description:
        'Where the user is right now in the AgentRQ interface: the route path and its parameters. ' +
        'Call this first to resolve phrases like "this task" or "the workspace I am looking at" ' +
        'into the IDs the other tools need.',
      readOnly: true,
      run: () => currentPage(),
    }),
    tool({
      name: 'navigate',
      description:
        'Go to an in-app path (?query ok); IDs: getCurrentPage, lists.\n' +
        '- "/" workspaces, "/workspaces/new".\n' +
        '- "/kanban", "/tasks/<filter>" (active|notstarted|pending|ongoing|completed|scheduled) of all ' +
        'workspaces; + "/<w>/<t>[/instances]".\n' +
        '- "/workspaces/<id>" ("?filter=" as above); under it "/{board[/chat/<t>],analytics,settings}", ' +
        '"/settings/skills/<n>", "/tasks/{new,<t>}" + "/instances"|"/edit". Its ' +
        '"?tab=" general|automations|notifications|memories|presets|skills|sharing|slack|input|storage|danger.\n' +
        '- "/{events,events/hooks,workflows,pano}" each + "/<id>"; "/{pano,events/hooks}/new", ' +
        '"/{pano[/<id>],kanban}/chat/<w>/<t>".\n' +
        '- "/machines[/<id>]", "/sessions/<id>".\n' +
        '- "/extensions[/<n>/<page>]" (desktop).\n' +
        '- "/team/new","/invitations","/settings" (account; ?tab=general|presets); team "/teams/<id>"+"/{tasks/*,kanban[/chat/<w>/<t>],skills*,workspaces/<w>/tasks/<t>,team-workspaces/<w>/settings,analytics,settings,{pano,projects,issues}[/<id>]}"; ' +
        'settings "?tab=members|invitations|activity|workspaces|danger".\n' +
        'Else refused.',
      properties: { path: str('An in-app path beginning with "/", e.g. "/workspaces/<workspaceId>/board".') },
      required: ['path'],
      run: async ({ path }) => {
        // In-app only: "//host" would read as another origin, and a full URL is
        // not a route. Moving the user off the app is not this tool's to do.
        if (typeof path !== 'string' || !path.startsWith('/') || path.startsWith('//')) {
          throw new Error(`navigate takes an in-app path beginning with "/", not ${JSON.stringify(path)}`)
        }
        await navigate(path)
        // Where they landed, not what was asked: a guard may have redirected.
        return { navigatedTo: path, page: currentPage() }
      },
    }),

    tool({
      name: 'getCurrentUser',
      description: 'Who is signed in. Everything else these tools do is done as this user.',
      readOnly: true,
      run: () => api.fetchUser(),
    }),

    // ---- Workspaces --------------------------------------------------------
    tool({
      name: 'listWorkspaces',
      description: 'Every workspace the signed-in user can see.',
      properties: { includeArchived: bool('Include archived workspaces. Defaults to false.') },
      readOnly: true,
      run: ({ includeArchived = false } = {}) => api.fetchWorkspaces(includeArchived),
    }),
    tool({
      name: 'getWorkspace',
      description: 'One workspace, including its mission description and settings.',
      properties: { workspaceId: WORKSPACE_ID },
      required: ['workspaceId'],
      readOnly: true,
      run: ({ workspaceId }) => api.getWorkspace(workspaceId),
    }),
    tool({
      name: 'createWorkspace',
      description: 'Create a workspace. The description is the mission agents are given.',
      properties: {
        name: str('Display name.'),
        description: str('The mission: what agents in this workspace are for.'),
        icon: str('Optional emoji shown beside the name.'),
        selfLearningLoopNote: str('Optional standing note appended to every task in this workspace.'),
        workingDirectory: str('Optional absolute path agents run in.'),
      },
      required: ['name', 'description'],
      screen: after((_, r) => (r?.workspace?.id ? `/workspaces/${seg(r.workspace.id)}` : '/')),
      run: ({ name, description, icon = '', selfLearningLoopNote = '', workingDirectory = '' }) =>
        api.createWorkspace(name, description, icon, selfLearningLoopNote, workingDirectory),
    }),
    tool({
      name: 'updateWorkspace',
      description: 'Change a workspace. Only the fields given are altered.',
      properties: {
        workspaceId: WORKSPACE_ID,
        name: str('New display name.'),
        description: str('New mission description.'),
        icon: str('New emoji.'),
        selfLearningLoopNote: str('New standing note.'),
        workingDirectory: str('New working directory.'),
      },
      required: ['workspaceId'],
      screen: before(settingsPage()),
      run: ({ workspaceId, ...fields }) => api.updateWorkspace(workspaceId, fields),
    }),
    tool({
      name: 'ensureSupervisorWorkspace',
      description:
        'The account\'s "supervisor" workspace, the one that runs the other workspaces and answers ' +
        'the Pano\'s chat. Made again with the defaults a new account gets if it was deleted.',
      screen: after((_, r) => (r?.workspace?.id ? `/workspaces/${seg(r.workspace.id)}` : '/')),
      run: () => api.ensureSupervisorWorkspace(),
    }),
    tool({
      name: 'archiveWorkspace',
      description:
        'Archive a workspace, hiding it from the default list. Its tasks are kept, but the event ' +
        'triggers and workflow steps that create tasks in it are deleted, and unarchiving does not ' +
        'restore them.',
      properties: { workspaceId: WORKSPACE_ID },
      required: ['workspaceId'],
      destructive: true,
      screen: before(workspacePage),
      run: ({ workspaceId }) => api.archiveWorkspace(workspaceId),
    }),
    tool({
      name: 'unarchiveWorkspace',
      description: 'Restore an archived workspace to the default list.',
      properties: { workspaceId: WORKSPACE_ID },
      required: ['workspaceId'],
      screen: before(workspacePage),
      run: ({ workspaceId }) => api.unarchiveWorkspace(workspaceId),
    }),
    tool({
      name: 'deleteWorkspace',
      description:
        'Permanently delete a workspace and everything in it. This cannot be undone — prefer ' +
        'archiveWorkspace unless the user has asked for deletion in so many words.',
      properties: { workspaceId: WORKSPACE_ID },
      required: ['workspaceId'],
      destructive: true,
      screen: before(() => '/'),
      run: ({ workspaceId }) => api.deleteWorkspace(workspaceId),
    }),
    tool({
      name: 'resetWorkspaceId',
      description:
        "Give a workspace a new id, which revokes every MCP token issued for it. Only for a token " +
        'that leaked: its MCP URL and the links to it and its tasks change, and every agent connected ' +
        'with the old URL stops working until it is started again.',
      properties: { workspaceId: WORKSPACE_ID },
      required: ['workspaceId'],
      destructive: true,
      screen: after((a, r) => (r?.id ? `/workspaces/${seg(r.id)}` : settingsPage('danger')(a))),
      run: ({ workspaceId }) => api.resetWorkspaceId(workspaceId),
    }),
    tool({
      name: 'forkWorkspace',
      description:
        'Fork a workspace: a workspace of its own, with its own queue and agent, that shares the ' +
        "parent's settings, memory and skills and is merged back when its tasks are done. A fork, " +
        'the supervisor workspace and an archived workspace cannot be forked.',
      properties: {
        workspaceId: WORKSPACE_ID,
        name: str('Name for the fork, in kebab-case like other workspace names. Defaults to "<parent>-fork".'),
      },
      required: ['workspaceId'],
      screen: after((a, r) => (r?.workspace?.id ? `/workspaces/${seg(r.workspace.id)}` : workspacePage(a))),
      run: ({ workspaceId, name = '' }) => api.forkWorkspace(workspaceId, { name }),
    }),
    tool({
      name: 'mergeFork',
      description:
        "Merge a fork back into its parent: the fork's agent is stopped, every task moves to the " +
        "parent with its thread, and the fork is removed. Its folder on the machine is left unless " +
        "deleteFolder is true, which deletes it and keeps its git branch. " +
        'Refused while any task in the fork is not completed or rejected.',
      properties: {
        workspaceId: str('The fork to merge.'),
        deleteFolder: bool("Also delete the fork's folder on its machine. Defaults to false."),
      },
      required: ['workspaceId'],
      destructive: true,
      screen: after((a, r) => (r?.parentId ? `/workspaces/${seg(r.parentId)}` : workspacePage(a))),
      run: ({ workspaceId, deleteFolder = false }) => api.mergeFork(workspaceId, { deleteFolder }),
    }),
    tool({
      name: 'getWorkspaceToken',
      description:
        'The workspace token an agent uses to connect to this workspace over MCP. ' +
        'This is a credential: show it to the user, never paste it into anything else.',
      properties: { workspaceId: WORKSPACE_ID },
      required: ['workspaceId'],
      readOnly: true,
      run: ({ workspaceId }) => api.getWorkspaceToken(workspaceId),
    }),
    tool({
      name: 'getWorkspaceStats',
      description: 'Activity statistics for a workspace over a time range.',
      properties: {
        workspaceId: WORKSPACE_ID,
        range: str('Range such as "7d" or "30d". Defaults to "7d".'),
        from: int('Optional start as a Unix timestamp.'),
        to: int('Optional end as a Unix timestamp.'),
      },
      required: ['workspaceId'],
      readOnly: true,
      run: ({ workspaceId, range = '7d', from = 0, to = 0 }) =>
        api.fetchWorkspaceStats(workspaceId, range, from, to),
    }),
    tool({
      name: 'getAccountStats',
      description:
        'Activity statistics across every workspace the user owns, over a time range, with a ' +
        'per-workspace breakdown of what drove the totals.',
      properties: {
        range: str('Range such as "7d" or "30d". Defaults to "7d".'),
        from: int('Optional start as a Unix timestamp.'),
        to: int('Optional end as a Unix timestamp.'),
      },
      readOnly: true,
      run: ({ range = '7d', from = 0, to = 0 }) => api.fetchUserStats(range, from, to),
    }),
    tool({
      name: 'getWorkspaceTaskLatency',
      description:
        'How long a workspace\'s tasks closed in a time range took, in seconds: start to close, worked, ' +
        'blocked and needing input, per hour, day or month and in total, as the p50, min or max. ' +
        'A bucket with no closed task has seconds null.',
      properties: {
        workspaceId: WORKSPACE_ID,
        range: str('Range such as "7d" or "30d". Defaults to "7d".'),
        from: int('Optional start as a Unix timestamp.'),
        to: int('Optional end as a Unix timestamp.'),
        aggregate: str('"p50" (the default), "min" or "max".'),
      },
      required: ['workspaceId'],
      readOnly: true,
      run: ({ workspaceId, range = '7d', from = 0, to = 0, aggregate = 'p50' }) =>
        api.fetchWorkspaceTaskLatency(workspaceId, range, from, to, aggregate),
    }),
    tool({
      name: 'getAccountTaskLatency',
      description:
        'getWorkspaceTaskLatency across every workspace the user owns.',
      properties: {
        range: str('Range such as "7d" or "30d". Defaults to "7d".'),
        from: int('Optional start as a Unix timestamp.'),
        to: int('Optional end as a Unix timestamp.'),
        aggregate: str('"p50" (the default), "min" or "max".'),
      },
      readOnly: true,
      run: ({ range = '7d', from = 0, to = 0, aggregate = 'p50' }) =>
        api.fetchUserTaskLatency(range, from, to, aggregate),
    }),
    tool({
      name: 'listWorkspaceMemories',
      description:
        'What the agents working in a workspace have written down for each other: name, size and when ' +
        'each was last changed. The content is not included — read one by name for that. MEMORY.md is ' +
        'the index the others hang off.',
      properties: { workspaceId: WORKSPACE_ID },
      required: ['workspaceId'],
      readOnly: true,
      run: ({ workspaceId }) => api.fetchWorkspaceMemories(workspaceId),
    }),
    tool({
      name: 'getWorkspaceMemory',
      description:
        'One of a workspace\'s memories, in full. Start with MEMORY.md, which indexes the rest.',
      properties: { workspaceId: WORKSPACE_ID, name: str('The memory\'s name, as listWorkspaceMemories reports it.') },
      required: ['workspaceId', 'name'],
      readOnly: true,
      run: ({ workspaceId, name }) => api.getWorkspaceMemory(workspaceId, name),
    }),
    // A workspace's presets, and with no workspaceId the account's own, which
    // every workspace offers too: the API has a function for each.
    tool({
      name: 'listWorkspacePresets',
      description:
        'Presets: messages a person puts in the composer by typing #name, each with its name and body. A workspace\'s, ' +
        'or with no workspaceId the account\'s own, offered in every workspace; a workspace\'s preset wins over an account one of the same name.',
      properties: { workspaceId: PRESET_WORKSPACE_ID },
      readOnly: true,
      run: ({ workspaceId }) => (workspaceId ? api.listWorkspacePresets(workspaceId) : api.listAccountPresets()),
    }),
    tool({
      name: 'createWorkspacePreset',
      description:
        'Save a preset in a workspace, or with no workspaceId in the account. The name is lowercase letters and digits ' +
        'joined by single hyphens, like pull-n-push, unique where it is kept; the body is what #name puts in the composer.',
      properties: {
        workspaceId: PRESET_WORKSPACE_ID,
        name: str('The preset\'s name, typed after #.'),
        body: str('The message the preset puts in the composer.'),
      },
      required: ['name', 'body'],
      screen: before(presetsPage),
      run: ({ workspaceId, name, body }) =>
        (workspaceId ? api.createWorkspacePreset(workspaceId, name, body) : api.createAccountPreset(name, body)),
    }),
    tool({
      name: 'updateWorkspacePreset',
      description:
        'Edit a preset, a workspace\'s or with no workspaceId the account\'s: replace its body, and rename it when newName ' +
        'differs. The new name follows the createWorkspacePreset rules and must not be taken.',
      properties: {
        workspaceId: PRESET_WORKSPACE_ID,
        name: str('The preset\'s name, as listWorkspacePresets reports it.'),
        newName: str('The name it should have; its current name to keep it.'),
        body: str('The message the preset puts in the composer.'),
      },
      required: ['name', 'newName', 'body'],
      screen: before(presetsPage),
      run: ({ workspaceId, name, newName, body }) =>
        (workspaceId ? api.updateWorkspacePreset(workspaceId, name, newName, body) : api.updateAccountPreset(name, newName, body)),
    }),
    tool({
      name: 'deleteWorkspacePreset',
      description: 'Remove a preset by name, a workspace\'s or with no workspaceId the account\'s.',
      properties: { workspaceId: PRESET_WORKSPACE_ID, name: str('The preset\'s name, as listWorkspacePresets reports it.') },
      required: ['name'],
      screen: before(presetsPage),
      run: ({ workspaceId, name }) =>
        (workspaceId ? api.deleteWorkspacePreset(workspaceId, name) : api.deleteAccountPreset(name)),
    }),
    tool({
      name: 'updateAccountSettings',
      description:
        'Save the account\'s settings, which hold in every workspace, and return them: timeFormat is the clock every time ' +
        'in the app is shown with, browser (the browser\'s language decides), 12h or 24h.',
      properties: { timeFormat: { type: 'string', enum: TIME_FORMATS, description: 'The clock times are shown with.' } },
      required: ['timeFormat'],
      screen: before(() => '/settings'),
      run: ({ timeFormat }) => api.updateAccountSettings({ [DISPLAY_SETTINGS]: { [TIME_FORMAT]: timeFormat } }),
    }),
    // Skills belong to the account; a workspace turns each on or off, and its
    // agents see one only while that and the account-wide switch are both on.
    tool({
      name: 'searchSkills',
      description:
        'Find the account\'s skills, with description, size, source, the workspaces each is on in (workspaceIds), plus how ' +
        'many match in all. One with enabled false is turned off for the whole account: no agent sees it. File contents are not included.',
      properties: {
        q: str('Text to find in a skill\'s name or description, ignoring case; at least 3 characters. Leave it out to list every skill.'),
        limit: int('How many skills to return, at most 100. Leave it out to return every match.'),
        offset: int('How many matches to skip, for the next page.'),
      },
      readOnly: true,
      run: ({ q, limit, offset }) => api.searchSkills({ q, limit, offset }),
    }),
    tool({
      name: 'getSkill',
      description: 'One skill of the account, with the paths and sizes of its files but not their content.',
      properties: { name: str('The skill\'s name, as searchSkills reports it.') },
      required: ['name'],
      readOnly: true,
      run: ({ name }) => api.getSkill(name),
    }),
    tool({
      name: 'getSkillFile',
      description: 'One file of a skill, in full. Start with SKILL.md, which says which other files matter.',
      properties: {
        name: str('The skill\'s name.'),
        path: str('The file\'s path within the skill, like SKILL.md or references/guide.md.'),
      },
      required: ['name', 'path'],
      readOnly: true,
      run: ({ name, path }) => api.getSkillFile(name, path),
    }),
    tool({
      name: 'importSkills',
      description:
        'Import skills from a public GitHub repository into the account, e.g. https://github.com/obra/superpowers ' +
        'or a /tree/<ref>/<path> link to part of one, or from a project on the server\'s GitLab (readGit gitlab; a private one once the account connected GitLab), ' +
        'e.g. https://gitlab.com/group/project/-/tree/<ref>/<path>, turning them on in the workspaces named. Returns what was imported and what was skipped, with why. ' +
        'A repository too large to import whole imports nothing and returns `candidates`; import again naming the wanted ones in `skills`.',
      properties: {
        url: str('The GitHub or GitLab link.'),
        overwrite: bool('Replace skills the account already has under the same name.'),
        skills: { type: 'array', items: { type: 'string' }, description: 'Import only these skills, by the `path` a candidate gives.' },
        workspaceIds: { type: 'array', items: { type: 'string' }, description: 'The workspaces to turn the imported skills on in. Leave it out to turn them on nowhere yet.' },
      },
      required: ['url'],
      // With overwrite, it replaces skills the account already had.
      destructive: true,
      screen: before(accountSkillsPage),
      run: ({ url, overwrite, skills, workspaceIds }) => api.importSkills(url, overwrite, skills, workspaceIds),
    }),
    tool({
      name: 'readGit',
      description:
        'The account\'s GitHub and GitLab connections, and a workspace\'s git sync. action: github (whether this server can ' +
        'read private GitHub repositories, and the GitHub accounts connected; a person connects one on GitHub, from installUrl), ' +
        'gitlab (the GitLab host, whether this account can connect it, who is connected, and canWrite: whether that connection ' +
        'may push; a person connects from authorizeUrl, or writeAuthorizeUrl to push), sync (workspaceId: where its skills and ' +
        'memory are pushed, and how the last push went), teamSync (teamId, teamWorkspaceId: where its skills are pushed).',
      properties: {
        action: { type: 'string', enum: Object.keys(GIT_READS({})), description: 'What to read.' },
        workspaceId: WORKSPACE_ID,
        teamId: TEAM_ID,
        teamWorkspaceId: TEAM_WORKSPACE_ID,
      },
      required: ['action'],
      readOnly: true,
      run: dispatch(GIT_READS(api), 'readGit'),
    }),
    tool({
      name: 'manageGitSync',
      description:
        'Push a workspace\'s skills and memory to a branch of a GitHub repository or GitLab project, as one commit to its ' +
        '.agentrq folder after every change, a teammate\'s too. action: save (provider: github or gitlab, repo: owner/name, ' +
        'branch: agentrq when left out; queues the first push: read sync for lastError), ' +
        'stop (the branch keeps what it has). teamSave and teamStop do the same for a team workspace\'s skills ' +
        '(teamId, teamWorkspaceId, version: the team\'s), pushed with your own connection; 409 when the team changed first.',
      properties: {
        action: { type: 'string', enum: Object.keys(GIT_WRITES({})), description: 'What to do.' },
        workspaceId: str('For save and stop: the workspace ID.'),
        teamId: TEAM_ID,
        teamWorkspaceId: TEAM_WORKSPACE_ID,
        version: int('For teamSave and teamStop: the team\'s version, from readTeams get.'),
        provider: { type: 'string', enum: ['github', 'gitlab'], description: 'For save: where the repository is.' },
        repo: str('For save: owner/name on GitHub, the project\'s path on GitLab.'),
        branch: str('For save: the branch to push to; agentrq when left out.'),
      },
      required: ['action'],
      destructive: true,
      screen: before((input) => (input.action?.startsWith('team') ? teamWorkspacePage(input, 'git') : settingsPage('git')(input))),
      run: dispatch(GIT_WRITES(api), 'manageGitSync'),
    }),
    tool({
      name: 'disconnectGitHub',
      description:
        'Stop importing skills through one GitHub account\'s installation of the GitHub App; its private repositories can no longer be imported. ' +
        'The app stays installed on GitHub.',
      properties: { installationId: int('The installationId readGit github reports.') },
      required: ['installationId'],
      destructive: true,
      screen: before(accountSkillsPage),
      run: ({ installationId }) => api.disconnectGitHub(installationId),
    }),
    tool({
      name: 'disconnectGitLab',
      description:
        'Stop importing skills through the account\'s GitLab connection; its private projects can no longer be imported. ' +
        'AgentRQ asks GitLab to revoke its access.',
      properties: {},
      destructive: true,
      screen: before(accountSkillsPage),
      run: () => api.disconnectGitLab(),
    }),
    tool({
      name: 'deleteSkill',
      description: 'Delete a skill from the account, with all its files; every workspace loses it. Cannot be undone.',
      properties: { name: str('The skill\'s name.') },
      required: ['name'],
      destructive: true,
      screen: before(accountSkillsPage),
      run: ({ name }) => api.deleteSkill(name),
    }),
    tool({
      name: 'setSkillEnabled',
      description:
        'Turn a skill on or off for the whole account. Off, the skill is kept and still listed, but no agent finds or ' +
        'loads it, whichever workspaces it is on in. Skills are on when created.',
      properties: { name: str('The skill\'s name.'), enabled: bool('true to make it available to agents, false to hide it from them.') },
      required: ['name', 'enabled'],
      // Off takes away a skill agents may be relying on.
      destructive: true,
      screen: before(accountSkillsPage),
      run: ({ name, enabled }) => api.setSkillEnabled(name, enabled),
    }),
    tool({
      name: 'searchWorkspaceSkills',
      description:
        'Every skill of the account as a workspace sees it, with workspaceEnabled true where it is on in that workspace, ' +
        'plus how many match in all. Its agents see a skill only when workspaceEnabled and enabled are both true. File contents are not included.',
      properties: {
        workspaceId: WORKSPACE_ID,
        q: str('Text to find in a skill\'s name or description, ignoring case; at least 3 characters. Leave it out to list every skill.'),
        limit: int('How many skills to return, at most 100. Leave it out to return every match.'),
        offset: int('How many matches to skip, for the next page.'),
      },
      required: ['workspaceId'],
      readOnly: true,
      run: ({ workspaceId, q, limit, offset }) => api.searchWorkspaceSkills(workspaceId, { q, limit, offset }),
    }),
    tool({
      name: 'getWorkspaceSkill',
      description: 'One skill as a workspace sees it, with the paths and sizes of its files but not their content.',
      properties: { workspaceId: WORKSPACE_ID, name: str('The skill\'s name, as searchWorkspaceSkills reports it.') },
      required: ['workspaceId', 'name'],
      readOnly: true,
      run: ({ workspaceId, name }) => api.getWorkspaceSkill(workspaceId, name),
    }),
    tool({
      name: 'getWorkspaceSkillFile',
      description: 'One file of a skill, read through a workspace, in full. Start with SKILL.md, which says which other files matter.',
      properties: {
        workspaceId: WORKSPACE_ID,
        name: str('The skill\'s name.'),
        path: str('The file\'s path within the skill, like SKILL.md or references/guide.md.'),
      },
      required: ['workspaceId', 'name', 'path'],
      readOnly: true,
      run: ({ workspaceId, name, path }) => api.getWorkspaceSkillFile(workspaceId, name, path),
    }),
    tool({
      name: 'setWorkspaceSkillEnabled',
      description:
        'Turn one of the account\'s skills on or off in a workspace. On, its agents find and load it while the skill is also on ' +
        'for the account; off, they do not. A fork uses its parent\'s.',
      properties: { workspaceId: WORKSPACE_ID, name: str('The skill\'s name.'), enabled: bool('true to turn it on in this workspace, false to turn it off.') },
      required: ['workspaceId', 'name', 'enabled'],
      // Off takes away a skill this workspace's agents may be relying on.
      destructive: true,
      screen: before(settingsPage('skills')),
      run: ({ workspaceId, name, enabled }) => api.setWorkspaceSkillEnabled(workspaceId, name, enabled),
    }),
    // The Pano: markdown docs every workspace of the account shares. What the
    // user writes is recorded as theirs.
    tool({
      name: 'listPanoDocs',
      description: 'Every doc on the account\'s Pano, most recently updated first: title, opening excerpt, color, who wrote it (a workspace id, or none for the user) and when it expires.',
      readOnly: true,
      run: () => api.listPanoDocs(),
    }),
    tool({
      name: 'getPanoDoc',
      description: 'One Pano doc in full: its markdown, linked files, attachments and comments.',
      properties: { id: PANO_ID },
      required: ['id'],
      readOnly: true,
      run: ({ id }) => api.getPanoDoc(id),
    }),
    tool({
      name: 'createPanoDoc',
      description: 'Post a new doc to the Pano, as the user. Returns it with its id.',
      properties: PANO_DOC,
      required: ['title', 'markdown'],
      screen: after((_, result) => panoDocPage({ id: result?.doc?.id })),
      run: ({ title, markdown, ttlDays, color, files }) => api.createPanoDoc({ title, markdown, ttlDays, color, files }),
    }),
    tool({
      name: 'updatePanoDoc',
      description: 'Replace a Pano doc\'s title and markdown, as the user. A linked file the markdown no longer links is dropped. Needs the version from getPanoDoc; refused if the doc changed since, so read it again and redo the change.',
      properties: { id: PANO_ID, version: int('The doc\'s version, as getPanoDoc returned it.'), ...PANO_DOC },
      required: ['id', 'version', 'title', 'markdown'],
      // It replaces what agents may have written.
      destructive: true,
      screen: before(panoDocPage),
      run: ({ id, version, title, markdown, ttlDays, color, files }) => api.updatePanoDoc(id, { version, title, markdown, ttlDays, color, files }),
    }),
    tool({
      name: 'deletePanoDoc',
      description: 'Delete a Pano doc with its files and comments; every workspace loses it. Cannot be undone.',
      properties: { id: PANO_ID },
      required: ['id'],
      destructive: true,
      screen: before(() => '/pano'),
      run: ({ id }) => api.deletePanoDoc(id),
    }),
    tool({
      name: 'addPanoComment',
      description: 'Comment on a Pano doc, as the user.',
      properties: { id: PANO_ID, body: str('The comment, markdown.') },
      required: ['id', 'body'],
      screen: before(panoDocPage),
      run: ({ id, body }) => api.addPanoComment(id, body),
    }),
    tool({
      name: 'attachPanoFiles',
      description: 'Attach files to a Pano doc, as the user. Attachments are listed with the doc and need no link from its markdown.',
      properties: { id: PANO_ID, files: PANO_FILES('The files to attach.') },
      required: ['id', 'files'],
      screen: before(panoDocPage),
      run: ({ id, files }) => api.attachPanoFiles(id, files),
    }),
    tool({
      name: 'setWorkspaceSlackChannel',
      description: 'Connect a workspace to a Slack channel so its activity is posted there.',
      properties: {
        workspaceId: WORKSPACE_ID,
        channelId: str('Slack channel ID.'),
        channelName: str('Slack channel name, for display.'),
      },
      required: ['workspaceId', 'channelId', 'channelName'],
      screen: before(settingsPage('slack')),
      run: ({ workspaceId, channelId, channelName }) =>
        api.setWorkspaceSlackChannel(workspaceId, channelId, channelName),
    }),
    tool({
      name: 'removeWorkspaceSlackChannel',
      description: 'Disconnect a workspace from its Slack channel.',
      properties: { workspaceId: WORKSPACE_ID },
      required: ['workspaceId'],
      screen: before(settingsPage('slack')),
      run: ({ workspaceId }) => api.removeWorkspaceSlackChannel(workspaceId),
    }),

    // ---- Tasks -------------------------------------------------------------
    tool({
      name: 'listTasks',
      description:
        'Tasks in one workspace, or across every workspace when workspaceId is omitted. ' +
        'Statuses are notstarted, ongoing, completed, rejected, cron and blocked.',
      properties: {
        workspaceId: str('Restrict to one workspace. Omit for all workspaces.'),
        status: str('Filter by status.'),
        filter: str('Named filter, as used by the /tasks/<filter> pages.'),
        limit: int('How many to return. Defaults to 10.'),
        offset: int('How many to skip, for paging.'),
      },
      readOnly: true,
      run: ({ workspaceId, ...options } = {}) =>
        workspaceId ? api.fetchTasks(workspaceId, options) : api.fetchGlobalTasks(options),
    }),
    tool({
      name: 'getTask',
      description:
        'One task in full, including its conversation. It carries only its latest tool calls; ' +
        'toolCallCount counts them all, and listTaskToolCalls pages in the rest.',
      properties: { workspaceId: WORKSPACE_ID, taskId: TASK_ID },
      required: ['workspaceId', 'taskId'],
      readOnly: true,
      run: ({ workspaceId, taskId }) => api.getTask(workspaceId, taskId),
    }),
    tool({
      name: 'listTaskToolCalls',
      description:
        "A page of a task's tool calls, oldest first: those made before the call `before`, or " +
        'the latest when it is omitted.',
      properties: {
        workspaceId: WORKSPACE_ID,
        taskId: TASK_ID,
        before: str('The id of a tool call; only calls made before it are returned.'),
        limit: int('How many to return, at most 500. Defaults to 200.'),
      },
      required: ['workspaceId', 'taskId'],
      readOnly: true,
      run: ({ workspaceId, taskId, before, limit }) => api.listTaskToolCalls(workspaceId, taskId, { before, limit }),
    }),
    tool({
      name: 'getTaskPlan',
      description:
        "The plan a task's agent is working to, as markdown, or null when it has none. Its " +
        'task-list items are the steps; the first one not ticked is the one being worked on.',
      properties: { workspaceId: WORKSPACE_ID, taskId: TASK_ID },
      required: ['workspaceId', 'taskId'],
      readOnly: true,
      run: ({ workspaceId, taskId }) => api.getTaskPlan(workspaceId, taskId),
    }),
    tool({
      name: 'createTask',
      description:
        'Create a task in a workspace. Assign it to an agent to have it worked on, or to a human ' +
        'to make it a to-do. A cronSchedule makes it recurring, and must be hourly at coarsest: ' +
        'the minute field is a single fixed number.',
      properties: {
        workspaceId: WORKSPACE_ID,
        title: str('Short title.'),
        body: str('The task itself, in markdown.'),
        assignee: str('"agent" or "human". Defaults to "agent".'),
        status: str('Initial status. Defaults to "notstarted".'),
        cronSchedule: str('Optional cron expression, making this a recurring task.'),
        allowAllCommands: bool('Let the agent run commands without asking each time.'),
        eventId: str('Optional event this task publishes when it completes.'),
        workflowId: str('Optional workflow this task belongs to.'),
        clearContext: bool(
          'Send /clear to the agent before it picks this task up, so it starts on a clean ' +
          'context. Ignored when the workspace has no running Claude Code session.'
        ),
      },
      required: ['workspaceId', 'title', 'body'],
      screen: after((a, r) => (r?.task?.id ? taskPage({ ...a, taskId: r.task.id }) : workspacePage(a))),
      run: ({
        workspaceId,
        title,
        body,
        assignee = 'agent',
        status = 'notstarted',
        cronSchedule = '',
        allowAllCommands = false,
        eventId = '',
        workflowId = '',
        clearContext = false,
      }) =>
        api.createTask(
          workspaceId,
          title,
          body,
          assignee,
          [],
          status,
          cronSchedule,
          allowAllCommands,
          eventId,
          workflowId,
          clearContext
        ),
    }),
    tool({
      name: 'replyToTask',
      description: 'Send a message in a task conversation, as the signed-in user.',
      properties: { workspaceId: WORKSPACE_ID, taskId: TASK_ID, text: str('The message.') },
      required: ['workspaceId', 'taskId', 'text'],
      screen: before(taskPage),
      run: ({ workspaceId, taskId, text }) => api.replyToTask(workspaceId, taskId, text),
    }),
    tool({
      name: 'respondToTask',
      description:
        'Answer a task that is waiting on the user — accepting or rejecting what was proposed.',
      properties: {
        workspaceId: WORKSPACE_ID,
        taskId: TASK_ID,
        action: str('The response action, such as "accept" or "reject".'),
        text: str('Optional message to send with it.'),
      },
      required: ['workspaceId', 'taskId', 'action'],
      screen: before(taskPage),
      run: ({ workspaceId, taskId, action, text = '' }) =>
        api.respondToTask(workspaceId, taskId, action, text),
    }),
    tool({
      name: 'forkTask',
      description:
        'Fork a task: copy its conversation, up to and including one message, into a new task for the agent.',
      properties: {
        workspaceId: WORKSPACE_ID,
        taskId: TASK_ID,
        messageId: str('The last message to copy into the new task.'),
      },
      required: ['workspaceId', 'taskId', 'messageId'],
      screen: after((a, r) => (r?.task?.id ? taskPage({ ...a, taskId: r.task.id }) : taskPage(a))),
      run: ({ workspaceId, taskId, messageId }) => api.forkTask(workspaceId, taskId, messageId),
    }),
    tool({
      name: 'updateTaskStatus',
      description:
        'Set a task\'s status: notstarted, ongoing, completed, rejected, cron or blocked.',
      properties: { workspaceId: WORKSPACE_ID, taskId: TASK_ID, status: str('The new status.') },
      required: ['workspaceId', 'taskId', 'status'],
      screen: before(taskPage),
      run: ({ workspaceId, taskId, status }) => api.updateTaskStatus(workspaceId, taskId, status),
    }),
    tool({
      name: 'updateTaskAssignee',
      description: 'Hand a task to the agent or back to a human.',
      properties: { workspaceId: WORKSPACE_ID, taskId: TASK_ID, assignee: str('"agent" or "human".') },
      required: ['workspaceId', 'taskId', 'assignee'],
      screen: before(taskPage),
      run: ({ workspaceId, taskId, assignee }) => api.updateTaskAssignee(workspaceId, taskId, assignee),
    }),
    tool({
      name: 'updateTaskTitle',
      description: 'Rename a task. Only possible in the first 7 days after it was created.',
      properties: { workspaceId: WORKSPACE_ID, taskId: TASK_ID, title: str('The new title.') },
      required: ['workspaceId', 'taskId', 'title'],
      screen: before(taskPage),
      run: ({ workspaceId, taskId, title }) => api.updateTaskTitle(workspaceId, taskId, title),
    }),
    tool({
      name: 'updateTaskOrder',
      description: 'Reorder a task on the board.',
      properties: { workspaceId: WORKSPACE_ID, taskId: TASK_ID, order: int('The new position.') },
      required: ['workspaceId', 'taskId', 'order'],
      screen: before(workspacePage),
      run: ({ workspaceId, taskId, order }) => api.updateTaskOrder(workspaceId, taskId, order),
    }),
    tool({
      name: 'moveTask',
      description: 'Move a task to a different workspace.',
      properties: {
        workspaceId: WORKSPACE_ID,
        taskId: TASK_ID,
        destinationWorkspaceId: str('The workspace to move it into.'),
      },
      required: ['workspaceId', 'taskId', 'destinationWorkspaceId'],
      screen: before((a) => taskPage({ workspaceId: a.destinationWorkspaceId, taskId: a.taskId })),
      run: ({ workspaceId, taskId, destinationWorkspaceId }) =>
        api.moveTask(workspaceId, taskId, destinationWorkspaceId),
    }),
    tool({
      name: 'handOffTask',
      description:
        'Hand a task to another agent of the workspace: it starts the task over, reading the ' +
        'thread, and the agent that had it stops. Handing it back later starts afresh too.',
      properties: {
        workspaceId: WORKSPACE_ID,
        taskId: TASK_ID,
        agent: str('The agent to hand it to, by the id it is started as (e.g. codex-acp, claude-code).'),
        model: str('The model it is to run on; omit for its default.'),
        effort: str('The reasoning level it is to run at; omit for its default.'),
        text: str('What the new agent reads first, if anything.'),
      },
      required: ['workspaceId', 'taskId', 'agent'],
      screen: before(taskPage),
      run: ({ workspaceId, taskId, agent, model, effort, text }) =>
        api.handOffTask(workspaceId, taskId, { agent, model, effort, text }),
    }),
    tool({
      name: 'updateTaskAllowAllCommands',
      description:
        'Turn off (or back on) the per-command permission prompts for one task. Turning it on ' +
        'lets the agent run anything in that task without asking, so confirm with the user first.',
      properties: {
        workspaceId: WORKSPACE_ID,
        taskId: TASK_ID,
        allowAllCommands: bool('Whether the agent may run commands unprompted.'),
      },
      required: ['workspaceId', 'taskId', 'allowAllCommands'],
      screen: before(taskPage),
      run: ({ workspaceId, taskId, allowAllCommands }) =>
        api.updateTaskAllowAllCommands(workspaceId, taskId, allowAllCommands),
    }),
    tool({
      name: 'stopTask',
      description: 'Interrupt a running task. Refuses when whatever is connected has no stop.',
      properties: { workspaceId: WORKSPACE_ID, taskId: TASK_ID },
      required: ['workspaceId', 'taskId'],
      screen: before(taskPage),
      run: ({ workspaceId, taskId }) => api.stopTask(workspaceId, taskId),
    }),
    tool({
      name: 'setAgentModel',
      description:
        'Ask the workspace\'s connected agent to switch to a different model. Only offered where ' +
        'the agent reported models and said it can change them; asking is not the same as it ' +
        'having changed, which the workspace reports separately.',
      properties: {
        workspaceId: WORKSPACE_ID,
        modelId: str('The id of a model the agent listed as available.'),
        agent: str('With several agents attached, the `agent` id of the one to switch, from the workspace\'s agents.'),
      },
      required: ['workspaceId', 'modelId'],
      screen: before(settingsPage()),
      run: ({ workspaceId, modelId, agent }) => api.setAgentModel(workspaceId, modelId, agent),
    }),
    tool({
      name: 'setAgentEffort',
      description:
        'Ask the workspace\'s connected agent to switch reasoning level. Only offered where the ' +
        'agent reported levels for its current model and said it can change them; asking is not ' +
        'the same as it having changed, which the workspace reports separately.',
      properties: {
        workspaceId: WORKSPACE_ID,
        effort: str('The id of a reasoning level the agent listed as available.'),
        agent: str('With several agents attached, the `agent` id of the one to switch, from the workspace\'s agents.'),
      },
      required: ['workspaceId', 'effort'],
      screen: before(settingsPage()),
      run: ({ workspaceId, effort, agent }) => api.setAgentEffort(workspaceId, effort, agent),
    }),
    tool({
      name: 'deleteTask',
      description: 'Permanently delete a task and its conversation. This cannot be undone.',
      properties: { workspaceId: WORKSPACE_ID, taskId: TASK_ID },
      required: ['workspaceId', 'taskId'],
      destructive: true,
      screen: before(workspacePage),
      run: ({ workspaceId, taskId }) => api.deleteTask(workspaceId, taskId),
    }),
    tool({
      name: 'sendPermissionVerdict',
      description:
        'Answer an agent asking permission to run something. This is the prompt the user sees in ' +
        'the task; only answer it on their instruction.',
      properties: {
        workspaceId: WORKSPACE_ID,
        taskId: TASK_ID,
        requestId: str('The permission request being answered.'),
        behavior: str('The verdict, such as "allow" or "deny".'),
      },
      required: ['workspaceId', 'taskId', 'requestId', 'behavior'],
      screen: before(taskPage),
      run: ({ workspaceId, taskId, requestId, behavior }) =>
        api.sendPermissionVerdict(workspaceId, taskId, requestId, behavior),
    }),
    tool({
      name: 'respondToElicitation',
      description: 'Answer a question an agent asked the user inside a task.',
      properties: {
        workspaceId: WORKSPACE_ID,
        taskId: TASK_ID,
        requestId: str('The question being answered.'),
        action: str('"accept", "decline" or "cancel".'),
        content: { type: 'object', description: 'The answer, shaped by the question that was asked.' },
      },
      required: ['workspaceId', 'taskId', 'requestId', 'action'],
      screen: before(taskPage),
      run: ({ workspaceId, taskId, requestId, action, content = {} }) =>
        api.respondToElicitation(workspaceId, taskId, requestId, action, content),
    }),
    tool({
      name: 'sendA2uiAction',
      description:
        "Click a Button on a card an agent drew in a task: posts the click as the user's reply. " +
        'A card is answered once.',
      properties: {
        workspaceId: WORKSPACE_ID,
        taskId: TASK_ID,
        messageId: str('The agent message that carries the card.'),
        surfaceId: str("The card's surfaceId."),
        name: str("The Button's action.event.name."),
        sourceComponentId: str("The Button's component id."),
        context: { type: 'object', description: "The Button's action.event.context, if it has one." },
        userMessage: str("The reply's text; leave it out for the Button's own."),
      },
      required: ['workspaceId', 'taskId', 'messageId', 'surfaceId', 'name', 'sourceComponentId'],
      screen: before(taskPage),
      run: ({ workspaceId, taskId, ...action }) => api.sendA2uiAction(workspaceId, taskId, action),
    }),
    tool({
      name: 'updateScheduledTask',
      description:
        'Change the template of a recurring task — what each future run will be given. ' +
        'The cron schedule must stay hourly at coarsest.',
      properties: {
        workspaceId: WORKSPACE_ID,
        taskId: TASK_ID,
        title: str('New title.'),
        body: str('New body.'),
        assignee: str('"agent" or "human".'),
        cronSchedule: str('New cron expression.'),
        allowAllCommands: bool('Whether runs may execute commands unprompted.'),
      },
      required: ['workspaceId', 'taskId', 'title', 'body', 'assignee', 'cronSchedule'],
      screen: before(taskPage),
      // What the tool does not set, clearing the context and the agent, model
      // and effort the runs are on, is kept as the task has it: the update
      // replaces them all, and left out they would be wiped.
      run: async ({ workspaceId, taskId, title, body, assignee, cronSchedule, allowAllCommands = false }) => {
        const { task = {} } = await api.getTask(workspaceId, taskId);
        const choice = task.chosenAgent ? { agent: task.chosenAgent, model: task.chosenModel, effort: task.chosenEffort } : null;
        return api.updateScheduledTask(workspaceId, taskId, title, body, assignee, cronSchedule, allowAllCommands, task.clearContext === true, choice);
      },
    }),
    tool({
      name: 'getTaskCounts',
      description: 'How many tasks a workspace has in each status.',
      properties: { workspaceId: WORKSPACE_ID },
      required: ['workspaceId'],
      readOnly: true,
      run: ({ workspaceId }) => api.fetchTaskCounts(workspaceId),
    }),
    tool({
      name: 'getGlobalTaskStats',
      description: 'Task statistics across every workspace the user can see.',
      readOnly: true,
      run: () => api.fetchGlobalTaskStats(),
    }),
    tool({
      name: 'getTaskOverview',
      description:
        "Every workspace's task counts and its first few active tasks (ongoing, then not started, scheduled and recently finished), as the workspaces page shows them.",
      readOnly: true,
      run: () => api.fetchTaskOverview(),
    }),

    // ---- Machines ----------------------------------------------------------
    //
    // A machine is a computer running agentrqd. These mirror what the machines
    // pages can do, with one deliberate omission: there is no tool that types
    // into a terminal. That is a materially different grant from "anything the
    // interface can do" and is exempted on purpose — see
    // `test/webmcpTools.test.js`.
    tool({
      name: 'listMachines',
      description:
        'Computers enrolled against this account that can host agents, with whether each is online and what it has left.' +
        DAEMON_VERSION_NOTE,
      readOnly: true,
      run: () => api.fetchMachines(),
    }),
    tool({
      name: 'getMachine',
      description: 'One machine: its state, and its memory, CPU and disk.' + DAEMON_VERSION_NOTE,
      properties: { machineId: MACHINE_ID },
      required: ['machineId'],
      readOnly: true,
      run: ({ machineId }) => api.getMachine(machineId),
    }),
    tool({
      name: 'getSession',
      description: 'One agent session: which machine and workspace it belongs to, and whether it is still running.',
      properties: { sessionId: str('The session ID (base62), as it appears in the URL.') },
      required: ['sessionId'],
      readOnly: true,
      run: ({ sessionId }) => api.getSession(sessionId),
    }),
    tool({
      name: 'listMachineSessions',
      description: 'The agent sessions that have run on a machine, newest first.',
      properties: { machineId: MACHINE_ID },
      required: ['machineId'],
      readOnly: true,
      run: ({ machineId }) => api.fetchMachineSessions(machineId),
    }),
    tool({
      name: 'getWorkspaceSession',
      description:
        'The agent session running for a workspace, or null if none is. Answers "which agent is working here, and can I watch it" in one call, rather than asking every machine in turn.',
      properties: { workspaceId: WORKSPACE_ID },
      required: ['workspaceId'],
      readOnly: true,
      run: ({ workspaceId }) => api.fetchWorkspaceSession(workspaceId),
    }),
    tool({
      name: 'listWorkspaceSessions',
      description: 'Every agent session live for a workspace, one per agent, newest first: which agents run here, and on which machines.',
      properties: { workspaceId: WORKSPACE_ID },
      required: ['workspaceId'],
      readOnly: true,
      run: ({ workspaceId }) => api.fetchWorkspaceSessions(workspaceId),
    }),
    tool({
      name: 'renameMachine',
      description: 'Rename a machine. The name is what the machines list and the launcher show.',
      properties: { machineId: MACHINE_ID, name: str('The new name.') },
      required: ['machineId', 'name'],
      screen: before(machinePage),
      run: ({ machineId, name }) => api.updateMachine(machineId, { name }),
    }),
    tool({
      name: 'setMachineMaxSessions',
      description:
        "Cap how many agents this account may run on a machine at once. The machine's sessionCeiling, when not 0, is the server's limit and the highest allowed. Leave maxSessions out to use the server's limit; 0 is no cap, only where the server sets none.",
      properties: {
        machineId: MACHINE_ID,
        maxSessions: { ...int("The most agents at once, at most the server's limit; left out, the server's limit."), minimum: 0 },
      },
      required: ['machineId'],
      screen: before(machinePage),
      run: ({ machineId, maxSessions }) => api.updateMachine(machineId, { maxSessions: maxSessions ?? null }),
    }),
    tool({
      name: 'setMachineEnabled',
      description:
        'Turn a machine on or off. Disabling is the kill switch: its connection is closed immediately and the next one is refused.',
      properties: {
        machineId: MACHINE_ID,
        enabled: bool('False to disable the machine, true to allow it back.'),
      },
      required: ['machineId', 'enabled'],
      destructive: true,
      screen: before(machinePage),
      run: ({ machineId, enabled }) => api.updateMachine(machineId, { enabled }),
    }),
    tool({
      name: 'deleteMachine',
      description:
        'Remove a machine. Its token stops working, so enrolling it again means running the enrolment command on the machine itself.',
      properties: { machineId: MACHINE_ID },
      required: ['machineId'],
      destructive: true,
      screen: before(() => '/machines'),
      run: ({ machineId }) => api.deleteMachine(machineId),
    }),
    tool({
      name: 'createEnrolmentCode',
      description:
        'Mint a single-use code for enrolling a new machine. It is shown once and is useless without access to the machine being enrolled.',
      screen: before(() => '/machines'),
      run: () => api.createEnrolmentCode(),
    }),
    tool({
      name: 'listAcpAgents',
      description:
        'The acp-gateway agents a machine can run, for choosing an agent before launchAgent. Comes back empty ' +
        'rather than failing when the machine is offline or cannot be asked in time — free text still works either way.',
      properties: { machineId: MACHINE_ID },
      required: ['machineId'],
      readOnly: true,
      run: ({ machineId }) => api.fetchAcpAgents(machineId),
    }),
    tool({
      name: 'listAcpRegistryAgents',
      description:
        'Every agent in the official ACP registry: the ids acp-gateway accepts as launchAgent\'s agent, with a ' +
        'description and how each runs (npx, uvx, binary). Empty when the registry cannot be reached.',
      readOnly: true,
      run: () => api.fetchAcpRegistryAgents(),
    }),
    tool({
      name: 'listAcpModels',
      description:
        'The models one acp-gateway agent supports, once an agent is chosen. Needs the workspace: the gateway has ' +
        'to find a real .mcp.json in its folder to answer this at all, so a workspace with no folder set, or one ' +
        'nothing has launched from yet, comes back with an empty list rather than an error.',
      properties: {
        workspaceId: WORKSPACE_ID,
        machineId: MACHINE_ID,
        agent: str('The acp-gateway agent id, from listAcpAgents.'),
      },
      required: ['workspaceId', 'machineId', 'agent'],
      readOnly: true,
      run: ({ workspaceId, machineId, agent }) => api.fetchAcpModels(workspaceId, machineId, agent),
    }),
    tool({
      name: 'launchAgent',
      description:
        'Start an agent for a workspace on a chosen machine. Answers before it has started: the session reports its own state.',
      properties: {
        workspaceId: WORKSPACE_ID,
        machineId: MACHINE_ID,
        kind: str('Which agent to run: claude-code or acp-gateway.'),
        model: str('The model, blank for the default: an alias such as opus or sonnet for claude-code, or the gateway agent\'s own.'),
        effort: str('The effort level for claude-code: low, medium, high, xhigh or max; blank for its default.'),
        autocompact: str('The auto-compact window for claude-code, 100k to 900k in whole hundreds such as 600k; blank for the default, 400k.'),
        agent: str('The agent, for acp-gateway.'),
        acpVersion: str('For acp-gateway: the ACP version AgentRQ speaks with the agent, 1, the only one; blank for 1.'),
        cols: int('Terminal width in columns.'),
        rows: int('Terminal height in rows.'),
      },
      required: ['workspaceId', 'machineId', 'kind'],
      screen: before(workspacePage),
      run: ({ workspaceId, machineId, kind, model = '', effort = '', autocompact = '', agent = '', acpVersion = '', cols = 0, rows = 0 }) =>
        api.launchAgent(workspaceId, { machineId, kind, model, effort, autocompact, agent, acpVersion, cols, rows }),
    }),
    tool({
      name: 'restartDaemon',
      description:
        "Restart a machine's agentrqd (0.9.3 or newer), updating it first when given the version it offered (getMachine's availableVersion). This stops every session on that machine and starts them again in new terminals: scrollback and in-flight work are lost.",
      properties: {
        machineId: MACHINE_ID,
        version: str('The offered version to update to, exactly as the machine reported it. Leave it out to restart only.'),
      },
      required: ['machineId'],
      destructive: true,
      screen: before(machinePage),
      run: ({ machineId, version = '' }) => api.restartDaemon(machineId, version),
    }),
    tool({
      name: 'killSession',
      description: 'Ask a machine to end an agent session. Anything the agent has not saved is lost.',
      properties: { sessionId: str('The session ID (base62), as it appears in the URL.') },
      required: ['sessionId'],
      destructive: true,
      screen: before(() => '/machines'),
      run: ({ sessionId }) => api.killSession(sessionId),
    }),

    // ---- Events ------------------------------------------------------------
    tool({
      name: 'listEvents',
      description:
        'Named signals that let a task in one workspace start tasks in another.',
      readOnly: true,
      run: () => api.fetchEvents(),
    }),
    tool({
      name: 'getEvent',
      description: 'One event, with its payload guidelines.',
      properties: { eventId: str('The event ID.') },
      required: ['eventId'],
      readOnly: true,
      run: ({ eventId }) => api.getEvent(eventId),
    }),
    tool({
      name: 'createEvent',
      description: 'Create a named event that tasks can publish.',
      properties: {
        name: str('Event name, as agents will publish it.'),
        payloadGuidelines: str('What a publisher should put in the payload.'),
      },
      required: ['name'],
      screen: after((_, r) => (r?.event?.id ? `/events/${seg(r.event.id)}` : '/events')),
      run: ({ name, payloadGuidelines = '' }) => api.createEvent(name, payloadGuidelines),
    }),
    tool({
      name: 'updateEvent',
      description: 'Change an event\'s payload guidelines.',
      properties: { eventId: str('The event ID.'), payloadGuidelines: str('New guidelines.') },
      required: ['eventId', 'payloadGuidelines'],
      screen: before(eventPage),
      run: ({ eventId, payloadGuidelines }) => api.updateEvent(eventId, payloadGuidelines),
    }),
    tool({
      name: 'deleteEvent',
      description: 'Permanently delete an event and its triggers.',
      properties: { eventId: str('The event ID.') },
      required: ['eventId'],
      destructive: true,
      screen: before(() => '/events'),
      run: ({ eventId }) => api.deleteEvent(eventId),
    }),
    tool({
      name: 'listEventTriggers',
      description: 'The triggers on an event: what each publish creates, and where.',
      properties: { eventId: str('The event ID.') },
      required: ['eventId'],
      readOnly: true,
      run: ({ eventId }) => api.fetchEventTriggers(eventId),
    }),
    tool({
      name: 'createEventTrigger',
      description:
        'Add a trigger, so publishing this event creates a task in a workspace, or an issue in a team\'s project: ' +
        'name workspaceId or projectId, never both. An issue takes no assignee, cronSchedule, allowAllCommands or emitEventId. ' +
        'In the body, {{EVENT_PAYLOAD}} ' +
        'and {{EVENT_FAQ}} are replaced with what the publisher sent; in the title, only {{EVENT_SUBJECT}}, ' +
        "the event's one-line subject that a hook sets, such as Jira issue ABC-1234.",
      properties: {
        eventId: str('The event to trigger on.'),
        workspaceId: str('Where the task is created.'),
        projectId: str('A team\'s project, from readTeams projects, where an issue is created instead.'),
        title: str('Task or issue title, which may use {{EVENT_SUBJECT}}; nothing else is substituted.'),
        body: str('Task body or issue description, which may use {{EVENT_PAYLOAD}} and {{EVENT_FAQ}}.'),
        assignee: str('"agent" or "human". Defaults to "agent".'),
        cronSchedule: str('Optional cron expression.'),
        allowAllCommands: bool('Let the created task run commands unprompted.'),
        emitEventId: str('Optional second event published when the created task completes.'),
      },
      required: ['eventId', 'title'],
      screen: before(eventPage),
      run: ({ eventId, ...trigger }) => api.createEventTrigger(eventId, trigger),
    }),
    tool({
      name: 'updateEventTrigger',
      description: 'Change what a trigger creates, and where: workspaceId for a task or projectId for an issue, never both.',
      properties: {
        eventId: str('The event the trigger belongs to.'),
        triggerId: str('The trigger being changed.'),
        workspaceId: str('Where the task is created.'),
        projectId: str('A team\'s project, from readTeams projects, where an issue is created instead.'),
        title: str('Task title.'),
        body: str('Task body.'),
        assignee: str('"agent" or "human".'),
        cronSchedule: str('Optional cron expression.'),
        allowAllCommands: bool('Let the created task run commands unprompted.'),
        emitEventId: str('Optional second event published on completion.'),
      },
      required: ['eventId', 'triggerId', 'title'],
      screen: before(eventPage),
      run: ({ eventId, triggerId, ...trigger }) => api.updateEventTrigger(eventId, triggerId, trigger),
    }),
    tool({
      name: 'deleteEventTrigger',
      description: 'Remove a trigger, so this event stops creating that task.',
      properties: { eventId: str('The event ID.'), triggerId: str('The trigger ID.') },
      required: ['eventId', 'triggerId'],
      destructive: true,
      screen: before(eventPage),
      run: ({ eventId, triggerId }) => api.deleteEventTrigger(eventId, triggerId),
    }),
    tool({
      name: 'listEventTasks',
      description: 'Tasks that were spawned by an event, and the issues it created in projects.',
      properties: { eventId: str('The event ID.') },
      required: ['eventId'],
      readOnly: true,
      run: ({ eventId }) => api.fetchEventTasks(eventId),
    }),

    // ---- Hooks -------------------------------------------------------------
    tool({
      name: 'listHooks',
      description:
        'The hooks this account may register. A hook is a WebAssembly module that checks a request from an ' +
        'outside service (GitHub, a CI job) and turns it into events; its manifest lists the inputs a ' +
        'registration fills and the events it writes. Also says whether the account may upload its own.',
      readOnly: true,
      run: () => api.fetchAvailableHooks(),
    }),
    tool({
      name: 'uploadHook',
      description:
        'Upload one of the account\'s own hooks, a .wasm module, or with hookId upgrade it. Only when listHooks ' +
        'says allowUserHooks. The module must declare a required secret input.',
      properties: { data: str('The .wasm file, base64.'), hookId: str('One of the account\'s own hooks, to upgrade it.') },
      required: ['data'],
      screen: before(() => '/events/hooks'),
      run: ({ data, hookId = '' }) =>
        api.uploadHook(new Blob([Uint8Array.from(atob(data || ''), (c) => c.charCodeAt(0))], { type: 'application/wasm' }), hookId),
    }),
    tool({
      name: 'deleteHook',
      description: 'Delete one of the account\'s own hooks. Refused while a registration uses it.',
      properties: { hookId: str('The hook ID.') },
      required: ['hookId'],
      destructive: true,
      screen: before(() => '/events/hooks'),
      run: ({ hookId }) => api.deleteHook(hookId),
    }),
    tool({
      name: 'listHookRegistrations',
      description: 'The account\'s hook registrations: each is a hook with its own URL, inputs and routes.',
      readOnly: true,
      run: () => api.fetchHookRegistrations(),
    }),
    tool({
      name: 'getHookRegistration',
      description: 'One hook registration. Secret inputs are never returned, only named in secretsSet.',
      properties: { registrationId: str('The registration ID.') },
      required: ['registrationId'],
      readOnly: true,
      run: ({ registrationId }) => api.getHookRegistration(registrationId),
    }),
    tool({
      name: 'createHookRegistration',
      description:
        'Register a hook, giving it a URL to paste into the outside service. The answer\'s urlWithToken is ' +
        'the only time the token is shown. Fill the hook\'s inputs (every required one, secrets included) and ' +
        'route each of its events you want to one of the account\'s events, by id.',
      properties: {
        hookId: str('The hook to register, from listHooks.'),
        name: str('A name for this registration, such as the repository it is for.'),
        inputs: { type: 'object', description: 'The hook\'s inputs by name: strings, numbers, booleans or lists.' },
        routes: { type: 'object', description: 'Hook event name to the account\'s event id, e.g. {"ci.failed": "<eventId>"}.' },
      },
      required: ['hookId', 'name'],
      screen: after((_, r) => (r?.id ? `/events/hooks/${seg(r.id)}` : '/events/hooks')),
      run: ({ hookId, name, inputs = {}, routes = {} }) => api.createHookRegistration({ hookId, name, inputs, routes }),
    }),
    tool({
      name: 'updateHookRegistration',
      description:
        'Change a hook registration. A field left out is kept, and so is a secret input left out of inputs; ' +
        'routes, when given, replace them all.',
      properties: {
        registrationId: str('The registration ID.'),
        name: str('A new name.'),
        enabled: bool('Turn its URL on or off.'),
        inputs: { type: 'object', description: 'The hook\'s inputs by name.' },
        routes: { type: 'object', description: 'Hook event name to the account\'s event id.' },
      },
      required: ['registrationId'],
      screen: before(hookPage),
      run: ({ registrationId, ...changes }) => api.updateHookRegistration(registrationId, changes),
    }),
    tool({
      name: 'rotateHookToken',
      description:
        'Give a registration a new token. The old URL stops working at once, so the outside service must be ' +
        'given the new urlWithToken, shown only in this answer.',
      properties: { registrationId: str('The registration ID.') },
      required: ['registrationId'],
      destructive: true,
      screen: before(hookPage),
      run: ({ registrationId }) => api.rotateHookToken(registrationId),
    }),
    tool({
      name: 'deleteHookRegistration',
      description: 'Delete a hook registration and its deliveries; its URL stops working. Cannot be undone.',
      properties: { registrationId: str('The registration ID.') },
      required: ['registrationId'],
      destructive: true,
      screen: before(() => '/events/hooks'),
      run: ({ registrationId }) => api.deleteHookRegistration(registrationId),
    }),
    tool({
      name: 'listHookDeliveries',
      description:
        'A registration\'s deliveries, newest first: the requests its URL received and what became of each ' +
        '(queued, processing, routed, published, rejected, ignored, duplicate, failed).',
      properties: {
        registrationId: str('The registration ID.'),
        before: str('The last delivery ID of the page already read.'),
        limit: int('At most this many, 1 to 200; 50 by default.'),
      },
      required: ['registrationId'],
      readOnly: true,
      run: ({ registrationId, before = '', limit = 50 }) => api.fetchHookDeliveries(registrationId, { before, limit }),
    }),
    tool({
      name: 'replayHookDelivery',
      description: 'Queue a failed delivery again; only failed ones keep their request.',
      properties: { registrationId: str('The registration ID.'), deliveryId: str('The delivery ID.') },
      required: ['registrationId', 'deliveryId'],
      screen: before(hookPage),
      run: ({ registrationId, deliveryId }) => api.replayHookDelivery(registrationId, deliveryId),
    }),

    // ---- Workflows ---------------------------------------------------------
    tool({
      name: 'listWorkflows',
      description: 'Workflows: chains of events and the tasks they create.',
      readOnly: true,
      run: () => api.fetchWorkflows(),
    }),
    tool({
      name: 'getWorkflow',
      description: 'One workflow, with its layout and starting event.',
      properties: { workflowId: str('The workflow ID.') },
      required: ['workflowId'],
      readOnly: true,
      run: ({ workflowId }) => api.getWorkflow(workflowId),
    }),
    tool({
      name: 'createWorkflow',
      description:
        'Create a workflow: a named chain in which one event\'s task publishes the next event. ' +
        'Add its steps with createWorkflowStep, or write the whole thing with replaceWorkflowFromText.',
      properties: {
        name: str('Workflow name.'),
        description: str('What the workflow is for.'),
        startEventId: str('Optional event that starts it.'),
      },
      required: ['name'],
      screen: after((_, r) => (r?.workflow?.id ? `/workflows/${seg(r.workflow.id)}` : '/workflows')),
      run: ({ name, description = '', startEventId = '' }) =>
        api.createWorkflow({ name, description, startEventId }),
    }),
    tool({
      name: 'updateWorkflow',
      description: 'Change a workflow. Only the fields given are altered.',
      properties: {
        workflowId: str('The workflow ID.'),
        name: str('New name.'),
        description: str('New description.'),
        startEventId: str('New starting event.'),
      },
      required: ['workflowId'],
      screen: before(workflowPage),
      run: ({ workflowId, ...fields }) => api.updateWorkflow(workflowId, fields),
    }),
    tool({
      name: 'deleteWorkflow',
      description: 'Permanently delete a workflow and its steps.',
      properties: { workflowId: str('The workflow ID.') },
      required: ['workflowId'],
      destructive: true,
      screen: before(() => '/workflows'),
      run: ({ workflowId }) => api.deleteWorkflow(workflowId),
    }),
    tool({
      name: 'listWorkflowSteps',
      description: 'The steps of a workflow: which event creates which task, where.',
      properties: { workflowId: str('The workflow ID.') },
      required: ['workflowId'],
      readOnly: true,
      run: ({ workflowId }) => api.fetchWorkflowSteps(workflowId),
    }),
    tool({
      name: 'createWorkflowStep',
      description:
        'Add a step: when the given event fires, create this task. Refused when it would ' +
        'introduce a cycle, and the refusal says which connection was rejected.',
      properties: {
        workflowId: str('The workflow ID.'),
        eventId: str('The event this step listens for.'),
        workspaceId: str('Where the task is created.'),
        title: str('Task title.'),
        body: str('Task body.'),
        assignee: str('"agent" or "human". Defaults to "agent".'),
        allowAllCommands: bool('Let the created task run commands unprompted.'),
        emitEventId: str('Optional event published when the created task completes.'),
      },
      required: ['workflowId', 'eventId', 'workspaceId', 'title'],
      screen: before(workflowPage),
      run: ({ workflowId, ...step }) => api.createWorkflowStep(workflowId, step),
    }),
    tool({
      name: 'deleteWorkflowStep',
      description: 'Remove one step from a workflow.',
      properties: { workflowId: str('The workflow ID.'), stepId: str('The step ID.') },
      required: ['workflowId', 'stepId'],
      destructive: true,
      screen: before(workflowPage),
      run: ({ workflowId, stepId }) => api.deleteWorkflowStep(workflowId, stepId),
    }),
    tool({
      name: 'listWorkflowTasks',
      description: 'Tasks a workflow has created.',
      properties: { workflowId: str('The workflow ID.') },
      required: ['workflowId'],
      readOnly: true,
      run: ({ workflowId }) => api.fetchWorkflowTasks(workflowId),
    }),
    tool({
      name: 'getWorkflowText',
      description:
        'A workflow as editable text — the whole thing in one document, which is usually easier ' +
        'to reason about than the steps one at a time.',
      properties: { workflowId: str('The workflow ID.') },
      required: ['workflowId'],
      readOnly: true,
      run: ({ workflowId }) => api.fetchWorkflowText(workflowId),
    }),
    tool({
      name: 'replaceWorkflowFromText',
      description:
        'Replace a workflow with the one described by this text. Everything not in the text is ' +
        'removed, so read it with getWorkflowText and edit that rather than composing from scratch.',
      properties: { workflowId: str('The workflow ID.'), text: str('The full workflow document.') },
      required: ['workflowId', 'text'],
      destructive: true,
      screen: before(workflowPage),
      run: ({ workflowId, text }) => api.replaceWorkflowFromText(workflowId, text),
    }),
    // ---- Teams -------------------------------------------------------------
    tool({
      name: 'readTeams',
      description:
        'Read teams. action: list (your teams), get (with its version), members, invitations (a team\'s pending ones), ' +
        'activities (the team\'s log, newest first; limit, before: the last id of the page before), ' +
        'myInvitations (addressed to you), preview (a link\'s invitation, by token), shares (the teams a workspace is shared with), ' +
        'teammateMemories (workspaceId: the teammates whose memory that workspace\'s agent reads, each with included), ' +
        'teammateMemory (workspaceId, teammateWorkspaceId from teammateMemories: their memories; with name, one). ' +
        'A team\'s shared work, read-only: workspaces (each with the sharedName it shows under), ' +
        'tasks (status, workspace, member), task (taskId), analytics (range; workspace: one team workspace), ' +
        'panoDocs (docs members shared), panoDoc (docId). panoShares (docId: the teams a doc of yours is shared with). ' +
        'teamWorkspace (teamWorkspaceId: its mission and self-learning note). ' +
        'projects (a page of them; q, status, limit, cursor): an event trigger\'s projectId.',
      properties: {
        action: { type: 'string', enum: Object.keys(TEAM_READS({})), description: 'What to read.' },
        ...TEAM_FIELDS,
        teamWorkspaceId: TEAM_WORKSPACE_ID,
        taskId: TASK_ID,
        status: str('Comma-separated task statuses to keep, e.g. "ongoing,blocked". For projects: statuses, "active" or "all"; archived ones only when named.'),
        q: str('For projects: words in the name.'),
        cursor: str('For projects: nextCursor of the page before.'),
        workspace: str('A team workspace\'s sharedName, as the workspaces action reports it: only its tasks or analytics.'),
        range: str('For analytics: a range such as "7d" or "30d". Defaults to "7d".'),
        member: str('A member\'s user ID: only their tasks.'),
        limit: int('Page size. Defaults to 10, and 20 for activities.'),
        offset: int('How many to skip. Defaults to 0.'),
        before: str('For activities: the id of the last one already read, to read older ones.'),
        name: str('For teammateMemory: a memory name.'),
        teammateWorkspaceId: str('For teammateMemory: a teammate\'s workspaceId, as teammateMemories reports it.'),
      },
      required: ['action'],
      readOnly: true,
      run: dispatch(TEAM_READS(api), 'readTeams'),
    }),
    tool({
      name: 'createTeam',
      description: 'Create a team, with you in it. Then invite members with manageTeam.',
      properties: { name: str('The team\'s name.') },
      required: ['name'],
      screen: after((_input, result) => (result?.id ? teamPage({ teamId: result.id }, 'invitations') : '/team/new')),
      run: ({ name }) => api.createTeam(name),
    }),
    tool({
      name: 'manageTeam',
      description:
        'Change a team; any member may. action: rename (name), setIssueKey (issueKey: 3 capital letters, once), delete, removeMember (userId), leave, ' +
        'invite (email; at most a few per team per day, 429 past it), revokeInvitation (invitationId), ' +
        'share/unshare (workspaceId: one of yours; share takes tasks, memory, false to hold that back, and sets them on a shared one), accept (token or invitationId), decline (invitationId), ' +
        'teammateMemory (workspaceId: one of yours, userId, included: whether its agent\'s memory index lists that teammate\'s memory), ' +
        'sharePano/unsharePano (docId: a Pano doc of yours), teamWorkspace (teamWorkspaceId: sets mission and selfLearningLoopNote, or copies both from fromWorkspaceId). ' +
        'Every change but accept, decline and teammateMemory takes the team\'s version, from get, members or invitations; ' +
        'one made after someone else\'s is refused with 409, conflict: true and the current version: read again, then retry.',
      properties: {
        action: { type: 'string', enum: Object.keys(TEAM_WRITES({})), description: 'What to change.' },
        ...TEAM_FIELDS,
        version: int('The team\'s version, as get, members or invitations last reported it.'),
        name: str('The team\'s new name, for rename.'),
        issueKey: str('For setIssueKey: 3 capital letters, like ENG; it can never be changed.'),
        email: str('The email to invite.'),
        included: bool('For teammateMemory: true to include the teammate\'s memory, false to leave it out. Defaults to true.'),
        tasks: bool('For share: false holds the workspace\'s tasks back from the team. Defaults to true.'),
        memory: bool('For share: false holds its memory back from teammates\' agents. Defaults to true.'),
        autoOptInSkills: bool('For share: false stops opting the workspace in to new team skills. Defaults to true.'),
        teamMission: bool('For share: false keeps its own mission rather than the team workspace\'s. Defaults to true.'),
        teamSelfLearningNote: bool('For share: false keeps its own self-learning note. Defaults to true.'),
        teamWorkspaceId: TEAM_WORKSPACE_ID,
        mission: str('For teamWorkspace: the team workspace\'s mission.'),
        selfLearningLoopNote: str('For teamWorkspace: its self-learning note.'),
        fromWorkspaceId: str('For teamWorkspace: a workspace shared into it to copy both from.'),
      },
      required: ['action'],
      destructive: true,
      screen: before(teamWritePage),
      run: dispatch(TEAM_WRITES(api), 'manageTeam'),
    }),
    tool({
      name: 'readTeamSkills',
      description:
        'Read the skills a team workspace owns, which belong to no person. action: workspace (workspaceId: one of yours; the team ' +
        'skills it reaches, each with on, whether it is opted in, and clash, whether your own skill of that name wins there; ' +
        'and teamWorkspaces, those it is shared into; q filters), list (teamId, teamWorkspaceId), get (skillId: with its files), ' +
        'file (skillId, path: its content and version).',
      properties: {
        action: { type: 'string', enum: Object.keys(TEAM_SKILL_READS({})), description: 'What to read.' },
        ...TEAM_SKILL_FIELDS,
        q: str('For workspace: matches a skill\'s name or description.'),
      },
      required: ['action'],
      readOnly: true,
      run: dispatch(TEAM_SKILL_READS(api), 'readTeamSkills'),
    }),
    tool({
      name: 'readTeamProjects',
      description:
        'Read a team\'s projects. action: search (q: a name; status: comma-separated statuses, "active" or "all", archived only ' +
        'when named; limit, cursor: the nextCursor of the page before; with the team\'s caps and counts), get (projectId: with its ' +
        'description, milestones, links, workspaces and caps).',
      properties: {
        action: { type: 'string', enum: Object.keys(TEAM_PROJECT_READS({})), description: 'What to read.' },
        teamId: TEAM_ID,
        projectId: PROJECT_ID,
        q: str('For search: matches a project\'s name, ignoring case.'),
        status: str('For search: e.g. "active", "all", "archived" or "ongoing,blocked".'),
        limit: int('For search: page size, at most 50. Defaults to 20.'),
        cursor: str('For search: the nextCursor of the page before.'),
      },
      required: ['action', 'teamId'],
      readOnly: true,
      run: dispatch(TEAM_PROJECT_READS(api), 'readTeamProjects'),
    }),
    tool({
      name: 'manageTeamProjects',
      description:
        'Change a team\'s projects; any member may. action: create (name; summary, description, icon, color, status, priority, ' +
        'leadUserId, startDate, targetDate; issueKey and teamVersion when the team has no issue key yet), update (projectId, ' +
        'version, the fields to change; "" clears leadUserId or a date), delete (projectId, version), addMilestone (name, ' +
        'description, targetDate), updateMilestone/deleteMilestone (milestoneId, version), addLink (docId: a Pano doc, one of yours ' +
        'is shared with the team; or url and title), removeLink (linkId), addWorkspace/removeWorkspace (workspaceId: one of yours ' +
        'shared with the team, tasks visible). A change from an old version is refused with 409, conflict: true: read again, then ' +
        'retry. A reached cap is 429.',
      properties: {
        action: { type: 'string', enum: Object.keys(TEAM_PROJECT_WRITES({})), description: 'What to change.' },
        teamId: TEAM_ID,
        projectId: PROJECT_ID,
        version: int('The project\'s version, or the milestone\'s for a milestone, as get last reported it.'),
        name: str('The project\'s or the milestone\'s name.'),
        summary: str('One line on what the project delivers.'),
        description: str('Markdown.'),
        icon: str('stack, desktop, exchange, book, sync, machine, bolt, globe, target, flask, bug, spark, terminal or chat.'),
        color: str('gray, blue, purple, pink, red or sky.'),
        status: str('backlog, notstarted, ongoing, blocked, completed, rejected or archived.'),
        priority: str('none, urgent, high, medium or low.'),
        leadUserId: str('A member\'s user ID; "" for no lead.'),
        startDate: str('A day, "2027-01-15"; "" for none.'),
        targetDate: str('A day, "2027-01-15"; "" for none.'),
        issueKey: str('For create, when the team has none: 3 capital letters, set for good.'),
        teamVersion: int('For create with issueKey: the team\'s version, from readTeams get.'),
        milestoneId: str('A milestone\'s ID, as get reports it.'),
        docId: str('For addLink: a Pano doc\'s ID.'),
        url: str('For addLink: an http or https URL.'),
        title: str('For addLink: the URL\'s name.'),
        linkId: str('For removeLink: a link\'s ID, as get reports it.'),
        workspaceId: WORKSPACE_ID,
      },
      required: ['action', 'teamId'],
      destructive: true,
      screen: after((input, result) => projectPage({ teamId: input.teamId,
        projectId: input.action === 'delete' ? '' : input.projectId || result?.project?.id })),
      run: dispatch(TEAM_PROJECT_WRITES(api), 'manageTeamProjects'),
    }),
    tool({
      name: 'readTeamIssues',
      description:
        'Read a team\'s issues. action: search (q: words of a title or an identifier like PLT-12; project, milestone: IDs; status, ' +
        'priority: comma-separated; assignee: "me", "unassigned" or a user ID; workedBy: "me" or a user ID; parent: an issue ID or ' +
        '"none"; blocked: "true" or "false", has an open blocker; limit, cursor), get (issueId: an ID or PLT-12; with its parent, ' +
        'sub-issues, tasks, blockedBy and blocks), history ' +
        '(issueId; oldest first; limit, cursor).',
      properties: {
        action: { type: 'string', enum: Object.keys(TEAM_ISSUE_READS({})), description: 'What to read.' },
        teamId: TEAM_ID,
        issueId: str('An issue\'s ID, or its identifier such as PLT-12.'),
        q: str('For search: words of a title, or an identifier.'),
        project: str('For search: a project\'s ID.'),
        milestone: str('For search: a milestone\'s ID.'),
        status: str('For search: e.g. "ongoing,blocked".'),
        priority: str('For search: e.g. "urgent,high".'),
        assignee: str('For search: "me", "unassigned" or a user ID.'),
        workedBy: str('For search: "me" or a user ID: one of their tasks worked on it.'),
        parent: str('For search: an issue ID, or "none" for top-level issues.'),
        blocked: str('For search: "true", waiting on an open issue, or "false".'),
        limit: int('Page size, at most 50.'),
        cursor: str('The nextCursor of the page before.'),
      },
      required: ['action', 'teamId'],
      readOnly: true,
      run: dispatch(TEAM_ISSUE_READS(api), 'readTeamIssues'),
    }),
    tool({
      name: 'manageTeamIssues',
      description:
        'Change a team\'s issues; any member may. action: create (projectId, title; description, status, priority, milestoneId, ' +
        'parentId, assigneeUserId, dueDate), update (issueId, version, the fields to change; "" clears an ID or the due date; the ' +
        'status is refused while a task is open on it), delete (issueId, version), workOn (issueId, workspaceId: one of yours; ' +
        'assignee, chosenAgent, chosenModel, chosenEffort, allowAllCommands, clearContext, title, body: starts a task on it there, one ' +
        'open task at a time), unlinkTask (issueId, taskId), addLink (issueId; docId: a Pano doc, or url and an optional title), ' +
        'removeLink (issueId, linkId: it stays removed when its tasks mention it again), addBlocker (issueId, blockerId: an ID ' +
        'or PLT-3 it waits on; 422 naming the path if it closes a loop), removeBlocker (issueId, blockerId). An old version is 409, ' +
        'conflict: true: read again. Creating, and an issue\'s links or blockers past a cap, are refused with 429.',
      properties: {
        action: { type: 'string', enum: Object.keys(TEAM_ISSUE_WRITES({})), description: 'What to change.' },
        teamId: TEAM_ID,
        issueId: str('An issue\'s ID, as search or get reports it.'),
        version: int('The issue\'s version, as get last reported it.'),
        projectId: PROJECT_ID,
        title: str('The issue\'s title, one line; for workOn, the task\'s.'),
        description: str('Markdown.'),
        status: str('backlog, notstarted, ongoing, blocked, completed or rejected.'),
        priority: str('none, urgent, high, medium or low.'),
        milestoneId: str('A milestone of its project; "" for none.'),
        parentId: str('A top-level issue of the same project; "" for none.'),
        assigneeUserId: str('A member\'s user ID; "" for none.'),
        dueDate: str('A day, "2027-01-15"; "" for none.'),
        sortOrder: { type: 'number', description: 'Its place in its status\'s column, lowest first.' },
        workspaceId: WORKSPACE_ID,
        assignee: str('For workOn: "agent" (the default) or "human".'),
        chosenAgent: str('For workOn: the agent to run it.'),
        chosenModel: str('For workOn: its model.'),
        chosenEffort: str('For workOn: its reasoning level.'),
        allowAllCommands: { type: 'boolean', description: 'For workOn.' },
        clearContext: { type: 'boolean', description: 'For workOn.' },
        body: str('For workOn: the task\'s body.'),
        taskId: str('For unlinkTask: a task worked on it.'),
        docId: str('For addLink: a Pano doc\'s ID.'),
        url: str('For addLink: an http or https URL.'),
        linkId: str('For removeLink: a link\'s ID, as get reports it.'),
        blockerId: str('For addBlocker, removeBlocker: the issue it waits on, an ID or PLT-3.'),
      },
      required: ['action', 'teamId'],
      destructive: true,
      screen: after((input, result) => issuePage(input, result)),
      run: dispatch(TEAM_ISSUE_WRITES(api), 'manageTeamIssues'),
    }),
    tool({
      name: 'manageTeamSkills',
      description:
        'Change a team workspace\'s skills. Of one of your workspaces (workspaceId): optIn (skillId, on: false opts it out, and it ' +
        'stays out), give (name: one of your own skills, moved into teamWorkspaceId; 409 when it has that name). On the team ' +
        '(teamId, teamWorkspaceId), any member: create (content: a SKILL.md with name and description frontmatter), import ' +
        '(url, overwrite, skills: from a repository too large to import whole, the candidates to take), delete (skillId: for every ' +
        'workspace in the team), saveFile (skillId, path, content, version: the one read, to replace a file; leave it out to add ' +
        'one; 409 when someone saved since), deleteFile (skillId, path; not SKILL.md).',
      properties: {
        action: { type: 'string', enum: Object.keys(TEAM_SKILL_WRITES({})), description: 'What to change.' },
        ...TEAM_SKILL_FIELDS,
        on: bool('For optIn: true opts the workspace in, false out. Defaults to true.'),
        name: str('For give: the name of one of your own skills.'),
        content: str('For create: the SKILL.md. For saveFile: the file\'s full content.'),
        version: int('For saveFile: the file\'s version as file read it. Leave it out to add a new file.'),
        url: str('For import: https://github.com/owner/repo, optionally /tree/<ref>/<path>.'),
        overwrite: bool('For import: replace the team skills of the same name. Defaults to false.'),
        skills: { type: 'array', items: { type: 'string' }, description: 'For import: the candidates\' paths to import.' },
      },
      required: ['action'],
      destructive: true,
      screen: before(teamSkillWritePage),
      run: dispatch(TEAM_SKILL_WRITES(api), 'manageTeamSkills'),
    }),
    tool({
      name: 'cloneTeamTask',
      description:
        'Copy a teammate\'s task, from a team you are in, into one of your own workspaces, with a note linking back to it.',
      properties: {
        teamId: TEAM_ID,
        taskId: TASK_ID,
        workspaceId: str('Your workspace to clone it into.'),
        assignee: { type: 'string', enum: ['human', 'agent'], description: 'Who the clone is assigned to. Defaults to human.' },
      },
      required: ['teamId', 'taskId', 'workspaceId'],
      screen: after(({ workspaceId }, result) => (result?.task?.id ? taskPage({ workspaceId, taskId: result.task.id }) : workspacePage({ workspaceId }))),
      run: ({ teamId, taskId, workspaceId, assignee = 'human' }) => api.cloneTeamTask(teamId, taskId, workspaceId, assignee),
    }),
  ]
}

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Teams' part of the WebMCP catalogue (src/webmcp/tools.js), its `webmcp(kit)`
 * (src/addons.js): the team tools, the team workspace actions of readGit and
 * manageGitSync, and the team pages that navigate names. It imports nothing
 * of tools.js: `kit` brings its building blocks, and `kit.addOns` the add-ons
 * that are on, whose `teams.webmcp` add to readTeams and manageTeam, to the
 * team pages, and tools of their own (registry.js), each given the kit with
 * TEAM_ID.
 *
 * Grouped by action rather than a tool per call: the catalogue must stay
 * under the 256 tools a shared site may announce, and teams alone are ~30
 * calls. Each action is one `api.js` function; `run` picks it.
 */
import { addOnTeamWebMCP } from './registry'

/** The team ID field, which Teams gives the kit of every add-on's `teams.webmcp`. */
export const TEAM_ID = { type: 'string', description: 'The team ID, as listTeams reports it.' }

export function teamWebMCP(kit) {
  const { str, int, bool, tool, seg, dispatch, before, after, WORKSPACE_ID, TASK_ID, pages, addOns = [] } = kit
  // What the add-ons that are on add to the team tools.
  const ADD_ONS = addOnTeamWebMCP(addOns, { ...kit, TEAM_ID })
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
    ...ADD_ONS.reads(api),
  })

  // A change to a team names the version it was read at; the server refuses one
  // made over someone else's (409, conflict: true, with the current version).
  const TEAM_WRITES = (api) => ({
    rename: ({ teamId, name, version }) => api.renameTeam(teamId, name, version),
    ...ADD_ONS.writes(api),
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

  /** Where a manageTeam action shows: the page that holds what it changes. */
  function teamWritePage(input = {}) {
    if (['share', 'unshare', 'teammateMemory'].includes(input.action)) return sharingPage(input)
    if (input.action === 'accept' || input.action === 'decline') return '/invitations'
    if (input.action === 'sharePano' || input.action === 'unsharePano') return pages.panoDoc({ id: input.docId })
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
    if (input.action === 'optIn' || input.action === 'give') return pages.settings('skills')(input)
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

  // A team's pages with an id after them, as the navigate tool names them.
  const TEAM_DOC_PAGES = ((list) => (list.length > 1 ? `{${list.join(',')}}` : list[0]))(['pano', ...ADD_ONS.pages])

  return {
    // A team workspace's git sync, beside a workspace's.
    gitReads: (api) => ({
      teamSync: ({ teamId, teamWorkspaceId }) => api.getTeamGitSync(teamId, teamWorkspaceId),
    }),
    gitReadsText: ', teamSync (teamId, teamWorkspaceId: where its skills are pushed)',
    gitReadFields: { teamId: TEAM_ID, teamWorkspaceId: TEAM_WORKSPACE_ID },
    gitWrites: (api) => ({
      teamSave: ({ teamId, teamWorkspaceId, version, provider, repo, branch = '' }) =>
        api.saveTeamGitSync(teamId, teamWorkspaceId, version, { provider, repo, branch }),
      teamStop: ({ teamId, teamWorkspaceId, version }) => api.deleteTeamGitSync(teamId, teamWorkspaceId, version),
    }),
    gitWritesText: ' teamSave and teamStop do the same for a team workspace\'s skills ' +
      '(teamId, teamWorkspaceId, version: the team\'s), pushed with your own connection; 409 when the team changed first.',
    gitWriteFields: {
      teamId: TEAM_ID,
      teamWorkspaceId: TEAM_WORKSPACE_ID,
      version: int('For teamSave and teamStop: the team\'s version, from readTeams get.'),
    },
    gitWritePage: (input) => (input.action?.startsWith('team') ? teamWorkspacePage(input, 'git') : null),
    // A teammate's change to a workspace's skills or memory is pushed too.
    gitPushesText: ', a teammate\'s too',
    // The workspace settings tab, and the pages, navigate names.
    navigateTabsText: 'sharing|',
    navigatePagesText: '"/team/new","/invitations",',
    navigateText: '; team "/teams/<id>"+"/{tasks/*,kanban[/chat/<w>/<t>],skills*,workspaces/<w>/tasks/<t>,team-workspaces/<w>/settings,analytics,settings,' + TEAM_DOC_PAGES + '[/<id>]}"; ' +
      'settings "?tab=members|invitations|activity|workspaces|danger"',
    tools: (api) => [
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
            'teamWorkspace (teamWorkspaceId: its mission and self-learning note).' + ADD_ONS.readsText,
          properties: {
            action: { type: 'string', enum: Object.keys(TEAM_READS({})), description: 'What to read.' },
            ...TEAM_FIELDS,
            teamWorkspaceId: TEAM_WORKSPACE_ID,
            taskId: TASK_ID,
            status: str('Comma-separated task statuses to keep, e.g. "ongoing,blocked".'),
            ...ADD_ONS.readFields,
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
            'Change a team; any member may. action: rename (name), ' + ADD_ONS.writesText + 'delete, removeMember (userId), leave, ' +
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
            ...ADD_ONS.writeFields,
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
          screen: after(({ workspaceId }, result) => (result?.task?.id ? pages.task({ workspaceId, taskId: result.task.id }) : pages.workspace({ workspaceId }))),
          run: ({ teamId, taskId, workspaceId, assignee = 'human' }) => api.cloneTeamTask(teamId, taskId, workspaceId, assignee),
        }),
        // The add-ons' own tools of a team.
        ...ADD_ONS.tools(api),
    ],
  }
}

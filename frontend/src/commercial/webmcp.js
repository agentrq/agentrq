// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

/**
 * Team Projects' WebMCP tools, and what they add to the core ones: the core
 * catalogue (src/webmcp/tools.js) asks for these through src/edition.js and
 * hands over its own building blocks, `kit`, so this module imports none of it.
 * As in the core catalogue, each action is one function of the API client the
 * app passes in: here, `src/commercial/projectApi.js`'s.
 */
export function projectTools(kit) {
  const { str, int, tool, seg, dispatch, after, WORKSPACE_ID, TEAM_ID } = kit
  const PROJECT_ID = str('A project\'s ID, as readTeamProjects search reports it.')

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

  return {
    // The team pages the navigate tool names, after the Pano.
    teamPages: ['projects', 'issues'],

    // readTeams: a page of projects, for an event trigger's projectId.
    teamReads: (api) => ({
      projects: ({ teamId, q = '', status = '', limit = 0, cursor = '' }) => api.searchProjects(teamId, { q, status, limit, cursor }),
    }),
    teamReadsText: ' projects (a page of them; q, status, limit, cursor): an event trigger\'s projectId.',
    teamReadFields: {
      status: str('Comma-separated task statuses to keep, e.g. "ongoing,blocked". For projects: statuses, "active" or "all"; archived ones only when named.'),
      q: str('For projects: words in the name.'),
      cursor: str('For projects: nextCursor of the page before.'),
    },

    // manageTeam: the team's issue key, set once.
    teamWrites: (api) => ({
      setIssueKey: ({ teamId, issueKey, version }) => api.setTeamIssueKey(teamId, issueKey, version),
    }),
    teamWritesText: 'setIssueKey (issueKey: 3 capital letters, once), ',
    teamWriteFields: {
      issueKey: str('For setIssueKey: 3 capital letters, like ENG; it can never be changed.'),
    },

    // An event's trigger may create an issue in a project instead of a task.
    triggerCreateText: ', or an issue in a team\'s project: name workspaceId or projectId, never both. ' +
      'An issue takes no assignee, cronSchedule, allowAllCommands or emitEventId.',
    triggerUpdateText: ' or projectId for an issue, never both',
    triggerTasksText: ', and the issues it created in projects',
    triggerFields: {
      projectId: str('A team\'s project, from readTeams projects, where an issue is created instead.'),
    },
    triggerCreateFields: {
      title: str('Task or issue title, which may use {{EVENT_SUBJECT}}; nothing else is substituted.'),
      body: str('Task body or issue description, which may use {{EVENT_PAYLOAD}} and {{EVENT_FAQ}}.'),
    },

    tools: (api) => [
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
    ],
  }
}

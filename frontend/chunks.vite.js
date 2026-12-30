// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * How the build groups the app into files. Left alone it writes one per page
 * and per shared component: over a hundred requests on a first visit, which
 * the server's DDoS guard counts. A single file would make the sign-in page
 * wait for the whole app, and is past the size the service worker keeps. So
 * pages opened together share a file.
 *
 * A group also takes everything its modules import that no group above it
 * took, so the order decides what a page downloads: put a lighter page first.
 */
const views = (names) => new RegExp(`[\\\\/]src[\\\\/]views[\\\\/](?:${names})\\.vue`)

// Everything but libraries, and the terminal's page: a file holding that one
// would bring xterm to each page it holds. An add-on's code from another
// repository is in none of our folders, so this names what is left out.
const ours = /^(?!.*[\\/](?:node_modules[\\/]|SessionTerminal))/

const groups = [
  { name: 'terminal', test: /[\\/]node_modules[\\/]@xterm[\\/]/ },
  { name: 'app', tags: ['$initial'] },
  { name: 'login', test: views('LoginView|LicenseLockedView') },
  { name: 'home', test: views('WorkspaceView|TaskListView') },
  { name: 'common', test: ours, minShareCount: 3 },
  { name: 'task', test: views('WorkspaceDetailView|TaskDetailView') },
  { name: 'settings', test: views('WorkspaceSettingsView|AccountSettingsView|WorkspaceFormView|WorkspaceAnalyticsView') },
  { name: 'admin', test: views('Admin\\w+') },
  { name: 'machines', test: views('MachinesView|MachineDetailView') },
  { name: 'boards', test: views('Pano\\w*|Kanban\\w*|TaskFormView') },
  { name: 'automation', test: views('(?:Event|Hook|Workflow)\\w*') },
  { name: 'pages', test: ours },
]

export const chunkGroups = groups.map((group, i) => ({ ...group, priority: groups.length - i }))

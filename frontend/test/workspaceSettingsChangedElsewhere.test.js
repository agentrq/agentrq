// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A settings page left open, while the workspace is changed somewhere else.
 *
 * Save sends only what was changed on the page. A field changed in both places
 * is shown at the field with both values, and nothing is written until one is
 * chosen. A server that does not say it keeps what is left out is sent the
 * whole form, made from what it holds now.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, nextTick, reactive } from 'vue'
import { createPinia } from 'pinia'

const route = vi.hoisted(() => ({ value: null }))
vi.mock('vue-router', () => ({
  useRoute: () => route.value,
  useRouter: () => ({ push: vi.fn(), replace: vi.fn(), back: vi.fn() }),
}))

const events = vi.hoisted(() => ({ handlers: new Set(), connected: 0, isConnected: null }))
vi.mock('../src/useEventBus', async () => {
  const { ref, onUnmounted } = await import('vue')
  return {
    useEventBus: () => ({
      events: ref([]),
      isConnected: (events.isConnected = ref(true)),
      connect: () => { events.connected++ },
      disconnect: () => { events.connected-- },
      onEvent: (fn) => {
        events.handlers.add(fn)
        onUnmounted(() => events.handlers.delete(fn))
        return () => events.handlers.delete(fn)
      },
    }),
  }
})

const server = vi.hoisted(() => ({ workspace: null, keeps: true }))
const getWorkspace = vi.hoisted(() => vi.fn())
const updateWorkspace = vi.hoisted(() => vi.fn())
vi.mock('../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  getWorkspace,
  updateWorkspace,
  getWorkspaceToken: () => Promise.resolve({ token: 't' }),
  fetchWorkspaces: () => Promise.resolve({ workspaces: [] }),
  fetchMachines: () => Promise.resolve({ machines: [] }),
}))

const { default: WorkspaceSettingsView } = await import('../src/views/WorkspaceSettingsView.vue')
const { toasts } = (await import('../src/composables/useToasts')).useToasts()
const { useWorkspaceStore } = await import('../src/stores/workspaceStore')

const WORKSPACE = () => ({
  id: 'w1',
  name: 'ops',
  description: 'keep the lights on',
  notificationSettings: { taskCreated: true, taskStatusUpdated: false, taskReceivedMessage: false, workspaceArchived: false, workspaceUnarchived: false, agentNeedsInput: false, channels: ['email'] },
  autoAllowedTools: ['Read', 'Bash:ls *'],
  allowAllCommands: false,
  clearContextDefault: false,
  selfLearningLoopNote: 'take notes',
  inputSendDelaySeconds: 0,
  workingDirectory: '/srv/ops',
})

let app
let el
let listed = []
const settle = () => new Promise((r) => setTimeout(r, 30))
const text = (n) => (n?.textContent ?? '').replace(/\s+/g, ' ').trim()

beforeEach(() => {
  route.value = reactive({ params: { id: 'w1' }, query: {} })
  server.workspace = WORKSPACE()
  server.keeps = true
  listed = []
  getWorkspace.mockReset().mockImplementation(async () => ({
    workspace: structuredClone(server.workspace),
    ...(server.keeps && { updatesKeepOmitted: true }),
  }))
  updateWorkspace.mockReset().mockImplementation(async (_id, changes) => {
    const { notificationSettings, ...rest } = structuredClone(changes)
    Object.assign(server.workspace, rest)
    if (notificationSettings) Object.assign(server.workspace.notificationSettings, notificationSettings)
    return { workspace: structuredClone(server.workspace) }
  })
  toasts.value.splice(0)
})
afterEach(() => {
  app?.unmount()
  app = null
  el?.remove()
})

async function open() {
  el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(WorkspaceSettingsView) })
  const pinia = createPinia()
  app.use(pinia)
  useWorkspaceStore(pinia).workspaces = structuredClone(listed)
  app.component('RouterLink', { setup: (_, { slots }) => () => h('a', slots.default?.()) })
  app.directive('click-outside', {})
  app.mount(el)
  await settle()
}

async function tab(label) {
  ;[...el.querySelectorAll('nav button')].find((b) => text(b) === label).click()
  await nextTick()
}

async function type(selector, value) {
  const input = el.querySelector(selector)
  input.value = value
  input.dispatchEvent(new Event('input'))
  await nextTick()
}

async function toggle(labelText) {
  const label = [...el.querySelectorAll('label')].find((l) => text(l).includes(labelText))
  label.querySelector('button[role="switch"]').click()
  await nextTick()
}

async function save() {
  el.querySelector('form').dispatchEvent(new Event('submit', { cancelable: true }))
  await settle()
}

async function changedElsewhere(change, id = 'w1') {
  Object.assign(server.workspace, change)
  for (const fn of events.handlers) fn({ type: 'workspaces.changed', payload: { workspaceId: id } })
  await settle()
}

const sent = () => updateWorkspace.mock.calls.at(-1)[1]
const conflict = (field) => el.querySelector(`[data-test="conflict-${field}"]`)
const click = async (root, label) => {
  ;[...root.querySelectorAll('button')].find((b) => text(b) === label).click()
  await nextTick()
}

describe('a settings page left open', () => {
  it('sends only what was changed on the page', async () => {
    await open()
    // Changed elsewhere, and no word of it reached the page.
    Object.assign(server.workspace, { allowAllCommands: true, selfLearningLoopNote: 'newer note', autoAllowedTools: ['Read', 'Bash:ls *', 'Write'] })

    await type('#workspaceMission', 'ship it')
    await save()

    expect(sent()).toEqual({ description: 'ship it' })
    expect(server.workspace.allowAllCommands).toBe(true)
    expect(server.workspace.selfLearningLoopNote).toBe('newer note')
    // What was not touched shows the new value.
    expect(el.querySelector('#selfLearningNote').value).toBe('newer note')
  })

  it('writes nothing when nothing was changed', async () => {
    await open()
    await save()
    expect(updateWorkspace).not.toHaveBeenCalled()
    expect(toasts.value.at(-1).message).toBe('No changes to save')
  })

  it('sends one notification switch alone, and a tool taken off the list as the list stands', async () => {
    await open()
    await tab('Notifications')
    await toggle('New Message')
    await tab('Automations')
    server.workspace.autoAllowedTools.push('Write')
    el.querySelectorAll('[data-test="automations"] button[type="button"]')[0].click()
    await nextTick()
    await save()

    expect(sent()).toEqual({ notificationSettings: { taskReceivedMessage: true }, autoAllowedTools: ['Bash:ls *', 'Write'] })
  })

  // A switch not turned stays out, or it would turn off one saved elsewhere at
  // the same moment; the channels shown go, or nothing would be sent to any.
  it('sends the channels shown with the first switch where nothing is stored', async () => {
    delete server.workspace.notificationSettings
    updateWorkspace.mockImplementation(async (_id, changes) => ({ workspace: { ...server.workspace, ...changes } }))
    await open()
    await tab('Notifications')
    await toggle('Task Created')
    await save()

    expect(sent().notificationSettings).toEqual({ taskCreated: true, channels: ['email'], channelSwitches: {} })
  })

  it('shows what changed elsewhere as it happens, and leaves what is being edited', async () => {
    await open()
    await type('#workspaceMission', 'half typed')

    await changedElsewhere({ workingDirectory: '/srv/other' })

    expect(el.querySelector('#workingDirectory').value).toBe('/srv/other')
    expect(el.querySelector('#workspaceMission').value).toBe('half typed')
    expect(conflict('description')).toBeNull()
  })

  it('says at the field when both changed it, and writes nothing until one is chosen', async () => {
    await open()
    await type('#workspaceMission', 'mine')
    server.workspace.description = 'theirs'

    await save()

    expect(updateWorkspace).not.toHaveBeenCalled()
    expect(text(conflict('description'))).toContain('theirs')
    expect(text(conflict('description'))).toContain('mine')
    expect(el.querySelector('#workspaceMission').value).toBe('mine')

    await click(conflict('description'), 'Keep mine')
    expect(conflict('description')).toBeNull()
    await save()
    expect(sent()).toEqual({ description: 'mine' })
  })

  it('takes the saved value when told to', async () => {
    await open()
    await type('#workspaceName', 'mine')
    await changedElsewhere({ name: 'theirs' })

    await click(conflict('name'), 'Use the saved one')

    expect(el.querySelector('#workspaceName').value).toBe('theirs')
    await save()
    expect(updateWorkspace).not.toHaveBeenCalled()
  })

  it('goes to the tab that holds the field in question', async () => {
    await open()
    await tab('Input')
    el.querySelectorAll('input[name="inputSendDelaySeconds"]')[1].click()
    await nextTick()
    server.workspace.inputSendDelaySeconds = 10
    await tab('General')
    await type('#workspaceMission', 'mine')

    await save()

    expect(updateWorkspace).not.toHaveBeenCalled()
    const note = conflict('inputSendDelaySeconds')
    expect(text(note)).toContain('10s')
    expect(text(note)).toContain('3s')
  })

  it('does not take a change back with a change that returns', async () => {
    await open()
    await type('#workspaceMission', 'mine')
    await changedElsewhere({ description: 'theirs' })
    expect(conflict('description')).not.toBeNull()

    await changedElsewhere({ description: 'keep the lights on' })

    expect(conflict('description')).toBeNull()
  })

  it('changes allow all by the person\'s own click alone', async () => {
    await open()
    await changedElsewhere({ allowAllCommands: true })
    await type('#workspaceMission', 'ship it')
    await save()
    expect(sent()).not.toHaveProperty('allowAllCommands')

    await tab('Automations')
    await toggle('YOLO Mode')
    await save()
    expect(sent()).toEqual({ allowAllCommands: false })
  })

  it('keeps what is typed while a save is on its way', async () => {
    await open()
    await type('#workspaceMission', 'first')
    let done
    updateWorkspace.mockImplementation((_id, changes) => new Promise((resolve) => {
      done = () => resolve({ workspace: { ...server.workspace, ...changes } })
    }))
    el.querySelector('form').dispatchEvent(new Event('submit', { cancelable: true }))
    await settle()
    await type('#workspaceMission', 'first and more')
    done()
    await settle()

    expect(el.querySelector('#workspaceMission').value).toBe('first and more')
  })

  it('does not rename a workspace whose name was never touched', async () => {
    server.workspace.name = 'My Workspace'
    await open()
    const name = el.querySelector('#workspaceName')
    name.dispatchEvent(new Event('blur'))
    await type('#workspaceMission', 'ship it')
    await save()

    expect(name.value).toBe('My Workspace')
    expect(sent()).toEqual({ description: 'ship it' })
  })

  it('reads the workspace it is moved to, and keeps nothing typed for the last one', async () => {
    await open()
    await type('#workspaceMission', 'for w1')
    server.workspace = { ...WORKSPACE(), id: 'w2', description: 'the other one' }
    route.value.params = { id: 'w2' }
    await settle()

    expect(el.querySelector('#workspaceMission').value).toBe('the other one')
  })

  it('listens for changes while open, and stops when left', async () => {
    const before = events.connected
    await open()
    expect(events.connected).toBe(before + 1)
    app.unmount()
    app = null
    expect(events.connected).toBe(before)
  })

  it('reads again only for a change to this workspace', async () => {
    await open()
    const reads = getWorkspace.mock.calls.length
    await changedElsewhere({}, 'w9')
    for (const fn of events.handlers) fn({ type: 'task.updated', payload: { workspaceId: 'w1' } })
    await settle()
    expect(getWorkspace.mock.calls.length).toBe(reads)
  })
})

describe('against a server that does not keep what is left out', () => {
  beforeEach(() => { server.keeps = false })

  it('sends every setting, as the server holds it now with the page\'s changes', async () => {
    await open()
    Object.assign(server.workspace, { allowAllCommands: true, selfLearningLoopNote: 'newer note' })
    await type('#workspaceMission', 'ship it')
    await save()

    const { id, ...settings } = WORKSPACE()
    expect(sent()).toEqual({
      ...settings,
      icon: '',
      description: 'ship it',
      allowAllCommands: true,
      selfLearningLoopNote: 'newer note',
    })
  })
})

describe('reads that overlap', () => {
  // Answers in the order asked for, or not.
  function held() {
    const answers = []
    getWorkspace.mockImplementation(() => new Promise((resolve) => {
      const workspace = structuredClone(server.workspace)
      answers.push(() => resolve({ workspace, ...(server.keeps && { updatesKeepOmitted: true }) }))
    }))
    return answers
  }

  it('drops an answer older than what is shown', async () => {
    await open()
    const answers = held()
    await changedElsewhere({ workingDirectory: '/srv/first' })
    await changedElsewhere({ workingDirectory: '/srv/second' })
    answers[1]()
    answers[0]()
    await settle()

    expect(el.querySelector('#workingDirectory').value).toBe('/srv/second')
  })

  it('saves from its own read when a later one is still on its way', async () => {
    server.keeps = false
    await open()
    await type('#workspaceMission', 'ship it')
    const answers = held()
    server.workspace.selfLearningLoopNote = 'newer note'
    el.querySelector('form').dispatchEvent(new Event('submit', { cancelable: true }))
    await settle()
    await changedElsewhere({})
    answers[0]()
    await settle()

    expect(sent().selfLearningLoopNote).toBe('newer note')
  })

  it('says nothing when a read asked for by a change fails', async () => {
    await open()
    getWorkspace.mockRejectedValue(new Error('gone'))
    await changedElsewhere({})

    expect(toasts.value).toEqual([])
  })

  it('says why when the read before a save fails, and writes nothing', async () => {
    await open()
    await type('#workspaceMission', 'ship it')
    getWorkspace.mockRejectedValue(new Error('gone'))
    await save()

    expect(updateWorkspace).not.toHaveBeenCalled()
    expect(toasts.value.at(-1).message).toBe('Failed to save settings: gone')
  })
})

describe('left right after Save', () => {
  // The read before the write is still on its way when the person leaves.
  async function saveAndLeave(leave) {
    await open()
    await type('#workspaceMission', 'ship it')
    let answer
    getWorkspace.mockImplementationOnce(() => new Promise((resolve) => {
      answer = () => resolve({ workspace: structuredClone(server.workspace), updatesKeepOmitted: true })
    }))
    el.querySelector('form').dispatchEvent(new Event('submit', { cancelable: true }))
    await leave()
    answer()
    await settle()
  }

  it('still saves when the page is closed', async () => {
    await saveAndLeave(async () => {
      app.unmount()
      app = null
    })

    expect(updateWorkspace).toHaveBeenCalledWith('w1', { description: 'ship it' })
    expect(toasts.value.at(-1).message).toBe('Workspace settings updated')
  })

  it('still saves to the workspace it was on when another is opened', async () => {
    await saveAndLeave(async () => {
      route.value.params.id = 'w2'
      await settle()
    })

    expect(updateWorkspace).toHaveBeenCalledWith('w1', { description: 'ship it' })
  })

  it('saves what was typed after going away and coming back', async () => {
    await saveAndLeave(async () => {
      route.value.params.id = 'w2'
      await settle()
      route.value.params.id = 'w1'
      await settle()
    })

    expect(updateWorkspace).toHaveBeenCalledWith('w1', { description: 'ship it' })
  })

  it('says so, and writes nothing, when the same field was changed elsewhere', async () => {
    await saveAndLeave(async () => {
      server.workspace.description = 'theirs'
      app.unmount()
      app = null
    })

    expect(updateWorkspace).not.toHaveBeenCalled()
    expect(toasts.value.at(-1).message).toBe('Settings not saved: Mission Description also changed somewhere else')
  })
})

describe('the same change made in both places', () => {
  it('is not made again after it is undone elsewhere', async () => {
    await open()
    await tab('Notifications')
    await toggle('Status Update')
    await changedElsewhere({ notificationSettings: { ...server.workspace.notificationSettings, taskStatusUpdated: true } })
    await changedElsewhere({ notificationSettings: { ...server.workspace.notificationSettings, taskStatusUpdated: false } })
    await save()

    expect(updateWorkspace).not.toHaveBeenCalled()
  })
})

describe('notification channels', () => {
  const email = () => [...el.querySelectorAll('label')].find((l) => text(l).includes('Email')).querySelector('input, button[role="switch"]')
  const on = (node) => node.checked ?? node.getAttribute('aria-checked') === 'true'

  it('are not shown as chosen when events are on and none is stored', async () => {
    server.workspace.notificationSettings.channels = null
    await open()
    await tab('Notifications')

    expect(on(email())).toBe(false)
  })

  it('offer email where nothing is turned on yet', async () => {
    server.workspace.notificationSettings = { channels: null }
    await open()
    await tab('Notifications')

    expect(on(email())).toBe(true)
  })

  // The list goes as ever, for a server that reads it alone; the switches are
  // what keeps a channel turned elsewhere at the same moment.
  it.each([
    { from: ['email', 'sms'], channels: ['sms'], channelSwitches: { email: false } },
    { from: ['sms'], channels: ['sms', 'email'], channelSwitches: { email: true } },
  ])('are named one by one as they are turned, from $from', async ({ from, channels, channelSwitches }) => {
    server.workspace.notificationSettings.channels = from
    await open()
    await tab('Notifications')
    email().click()
    await nextTick()
    await save()

    expect(sent()).toEqual({ notificationSettings: { channels, channelSwitches } })
  })
})

describe('a stream that was down', () => {
  it('is read again when it opens again', async () => {
    await open()
    server.workspace.workingDirectory = '/srv/new'
    events.isConnected.value = false
    await settle()
    events.isConnected.value = true
    await settle()
    events.isConnected.value = false
    await settle()
    events.isConnected.value = true
    await settle()

    expect(el.querySelector('#workingDirectory').value).toBe('/srv/new')
  })

  it('reads again after the first read for a change that came during it', async () => {
    let answer
    getWorkspace.mockImplementationOnce(() => new Promise((resolve) => {
      const workspace = structuredClone(server.workspace)
      answer = () => resolve({ workspace, updatesKeepOmitted: true })
    }))
    await open()
    await changedElsewhere({ workingDirectory: '/srv/new' })
    answer()
    await settle()

    expect(el.querySelector('#workingDirectory').value).toBe('/srv/new')
  })
})

describe('a change made elsewhere while a save is on its way', () => {
  // The server writes at once; its answer is slow to arrive.
  async function slowSave({ fails = false } = {}) {
    await open()
    await type('#workspaceMission', 'ship it')
    let done
    updateWorkspace.mockImplementationOnce((_id, changes) => new Promise((resolve, reject) => {
      if (!fails) Object.assign(server.workspace, changes)
      const workspace = structuredClone(server.workspace)
      done = () => (fails ? reject(new Error('gone')) : resolve({ workspace }))
    }))
    el.querySelector('form').dispatchEvent(new Event('submit', { cancelable: true }))
    await settle()
    return async () => {
      done()
      await settle()
    }
  }

  const directory = () => el.querySelector('#workingDirectory').value

  it('is shown once the save is answered, and is not the page\'s own', async () => {
    const answer = await slowSave()
    await changedElsewhere({ workingDirectory: '/srv/new', allowAllCommands: true, autoAllowedTools: ['Read', 'Bash:ls *', 'Write'] })
    await answer()

    expect(directory()).toBe('/srv/new')

    // Turned off again elsewhere: the next save must not turn it back on.
    Object.assign(server.workspace, { allowAllCommands: false, autoAllowedTools: ['Read'], workingDirectory: '/srv/last' })
    await type('#workspaceMission', 'ship it twice')
    await save()

    expect(sent()).toEqual({ description: 'ship it twice' })
    expect(directory()).toBe('/srv/last')
  })

  it('is not covered by the answer when its read is slower than the save', async () => {
    const answer = await slowSave()
    let read
    getWorkspace.mockImplementationOnce(() => new Promise((resolve) => {
      read = () => resolve({ workspace: structuredClone(server.workspace), updatesKeepOmitted: true })
    }))
    await changedElsewhere({ workingDirectory: '/srv/new' })
    await answer()
    read()
    await settle()

    expect(directory()).toBe('/srv/new')
  })

  it('is left alone by a read that was already on its way', async () => {
    await open()
    let read
    getWorkspace.mockImplementationOnce(() => new Promise((resolve) => {
      read = () => resolve({ workspace: structuredClone(server.workspace), updatesKeepOmitted: true })
    }))
    await type('#workspaceMission', 'ship it')
    // The read before the save is answered; the one the change asks for is held
    // until the save is being written.
    let fresh
    getWorkspace.mockReset().mockImplementationOnce(() => new Promise((resolve) => {
      fresh = () => resolve({ workspace: structuredClone(server.workspace), updatesKeepOmitted: true })
    })).mockImplementationOnce(() => new Promise((resolve) => {
      read = () => resolve({ workspace: structuredClone(server.workspace), updatesKeepOmitted: true })
    })).mockImplementation(async () => ({ workspace: structuredClone(server.workspace), updatesKeepOmitted: true }))
    let done
    updateWorkspace.mockImplementationOnce((_id, changes) => new Promise((resolve) => {
      Object.assign(server.workspace, changes)
      const workspace = structuredClone(server.workspace)
      done = () => resolve({ workspace })
    }))
    el.querySelector('form').dispatchEvent(new Event('submit', { cancelable: true }))
    await settle()
    await changedElsewhere({})
    fresh()
    await settle()
    server.workspace.workingDirectory = '/srv/new'
    read()
    await settle()
    done()
    await settle()

    expect(directory()).toBe('/srv/new')
    await save()
    expect(updateWorkspace).toHaveBeenCalledTimes(1)
  })

  it('is shown when the save fails', async () => {
    const answer = await slowSave({ fails: true })
    await changedElsewhere({ workingDirectory: '/srv/new' })
    await answer()

    expect(directory()).toBe('/srv/new')
    expect(el.querySelector('#workspaceMission').value).toBe('ship it')
    expect(toasts.value.at(-1).message).toBe('Failed to save settings: gone')
  })

  it('reads again after a save that fails, which may have been written', async () => {
    await open()
    await type('#workspaceMission', 'ship it')
    updateWorkspace.mockImplementationOnce(async (_id, changes) => {
      Object.assign(server.workspace, changes)
      throw new Error('gone')
    })
    await save()
    await save()

    expect(updateWorkspace).toHaveBeenCalledTimes(1)
    expect(toasts.value.at(-1).message).toBe('No changes to save')
  })

  it('does not hold back the reads of a workspace opened meanwhile', async () => {
    const answer = await slowSave()
    server.workspace = { ...WORKSPACE(), id: 'w2' }
    route.value.params = { id: 'w2' }
    await settle()
    await changedElsewhere({ workingDirectory: '/srv/new' }, 'w2')

    expect(directory()).toBe('/srv/new')
    const reads = getWorkspace.mock.calls.length
    await answer()
    expect(getWorkspace.mock.calls.length).toBe(reads)
  })
})

describe('a change that names another workspace', () => {
  const directory = () => el.querySelector('#workingDirectory').value

  it('is read when it names a fork of this one', async () => {
    listed = [{ id: 'f1', forkOfId: 'w1' }]
    await open()
    await changedElsewhere({ workingDirectory: '/srv/new' }, 'f1')

    expect(directory()).toBe('/srv/new')
  })

  it('is read when it names another fork of this fork\'s parent', async () => {
    server.workspace.forkOfId = 'p1'
    listed = [{ id: 'f2', forkOfId: 'p1' }]
    await open()
    await changedElsewhere({ workingDirectory: '/srv/new' }, 'f2')

    expect(directory()).toBe('/srv/new')
  })

  it('is read after the first read, before which a fork has no parent', async () => {
    server.workspace.forkOfId = 'p1'
    let answer
    getWorkspace.mockImplementationOnce(() => new Promise((resolve) => {
      const workspace = structuredClone(server.workspace)
      answer = () => resolve({ workspace, updatesKeepOmitted: true })
    }))
    await open()
    await changedElsewhere({ workingDirectory: '/srv/new' }, 'p1')
    answer()
    await settle()

    expect(directory()).toBe('/srv/new')
  })
})

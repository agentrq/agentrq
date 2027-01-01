// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { setActivePinia, createPinia } from 'pinia'
import { forgetPersonState } from '../src/utils/personState'

const fetchWorkspaces = vi.fn()
const getWorkspace = vi.fn()
vi.mock('../src/api', () => ({
  fetchWorkspaces: (...args) => fetchWorkspaces(...args),
  getWorkspace: (...args) => getWorkspace(...args),
}))

const { useWorkspaceStore } = await import('../src/stores/workspaceStore')

const ws = (id, name, extra = {}) => ({ id, name, agentConnected: false, ...extra })

describe('workspaceStore', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    fetchWorkspaces.mockReset()
    getWorkspace.mockReset().mockResolvedValue({ workspace: {} })
  })

  describe('fetchWorkspaces', () => {
    it('sorts the list by name, so the sidebar order never depends on the server', async () => {
      fetchWorkspaces.mockResolvedValue({ workspaces: [ws('b', 'zeta'), ws('a', 'alpha')] })
      const store = useWorkspaceStore()

      await store.fetchWorkspaces()

      expect(store.workspaces.map(w => w.name)).toEqual(['alpha', 'zeta'])
      expect(store.loading).toBe(false)
    })

    it('sorts numerically, so agent-10 comes after agent-2', async () => {
      fetchWorkspaces.mockResolvedValue({ workspaces: [ws('a', 'agent-10'), ws('b', 'agent-2')] })
      const store = useWorkspaceStore()

      await store.fetchWorkspaces()

      expect(store.workspaces.map(w => w.name)).toEqual(['agent-2', 'agent-10'])
    })

    it('puts the supervisor workspace first, ahead of names that sort before it', async () => {
      fetchWorkspaces.mockResolvedValue({ workspaces: [ws('c', 'zeta'), ws('s', 'supervisor'), ws('a', 'alpha'), ws('b', 'Supervisor-2')] })
      const store = useWorkspaceStore()

      await store.fetchWorkspaces()

      expect(store.workspaces.map(w => w.name)).toEqual(['supervisor', 'alpha', 'Supervisor-2', 'zeta'])
    })

    it('does not lead with a fork that took the supervisor\'s name', async () => {
      fetchWorkspaces.mockResolvedValue({ workspaces: [{ ...ws('f', 'supervisor'), forkOfId: 'a' }, ws('a', 'alpha'), ws('s', 'supervisor')] })
      const store = useWorkspaceStore()

      await store.fetchWorkspaces()

      expect(store.workspaces.map(w => w.id)).toEqual(['s', 'a', 'f'])
    })

    it('treats a response with no list as an empty one', async () => {
      fetchWorkspaces.mockResolvedValue({})
      const store = useWorkspaceStore()

      await store.fetchWorkspaces()

      expect(store.workspaces).toEqual([])
    })

    it('keeps the latest read when an older one answers last', async () => {
      let answerOld, answerNew
      fetchWorkspaces
        .mockReturnValueOnce(new Promise(r => { answerOld = r }))
        .mockReturnValueOnce(new Promise(r => { answerNew = r }))
      const store = useWorkspaceStore()

      const older = store.fetchWorkspaces()
      const newer = store.fetchWorkspaces()
      answerNew({ workspaces: [ws('a', 'alpha'), ws('f', 'alpha-fork')] })
      await newer
      expect(store.loading).toBe(false)
      answerOld({ workspaces: [ws('a', 'alpha')] })
      await older

      expect(store.workspaces.map(w => w.id)).toEqual(['a', 'f'])
    })

    it('stands or falls with a newer read, for a page that tries again', async () => {
      vi.spyOn(console, 'error').mockImplementation(() => {})
      const answers = []
      fetchWorkspaces.mockImplementation(() => new Promise((resolve, reject) => { answers.push({ resolve, reject }) }))
      const store = useWorkspaceStore()

      const page = store.fetchWorkspaces({ rethrow: true })
      const shell = store.fetchWorkspaces()
      answers[0].resolve({ workspaces: [ws('a', 'alpha')] })
      answers[1].reject(new TypeError('Failed to fetch'))
      await expect(page).rejects.toThrow('Failed to fetch')
      await shell

      const again = store.fetchWorkspaces({ rethrow: true })
      const newer = store.fetchWorkspaces()
      answers[2].resolve({ workspaces: [ws('a', 'alpha')] })
      answers[3].resolve({ workspaces: [ws('b', 'beta')] })
      await Promise.all([again, newer])
      expect(store.workspaces.map(w => w.id)).toEqual(['b'])
    })

    it('takes the newer read\'s answer for a page whose own one fails', async () => {
      const answers = []
      fetchWorkspaces.mockImplementation(() => new Promise((resolve, reject) => { answers.push({ resolve, reject }) }))
      const store = useWorkspaceStore()
      const page = store.fetchWorkspaces({ rethrow: true })
      const shell = store.fetchWorkspaces()
      answers[0].reject(new Error('one failed'))
      answers[1].resolve({ workspaces: [ws('a', 'alpha')] })
      await expect(page).resolves.toBeUndefined()
      await shell
      expect(store.workspaces.map(w => w.id)).toEqual(['a'])
    })

    it('hands a failure to a page that asks for it, and still ends loading', async () => {
      const away = new TypeError('Failed to fetch')
      fetchWorkspaces.mockRejectedValueOnce(away)
      const store = useWorkspaceStore()

      await expect(store.fetchWorkspaces({ rethrow: true })).rejects.toBe(away)
      expect(store.loading).toBe(false)
    })

    it('neither reports nor stops loading for an older read that fails', async () => {
      let failOld, answerNew
      fetchWorkspaces
        .mockReturnValueOnce(new Promise((_, reject) => { failOld = reject }))
        .mockReturnValueOnce(new Promise(r => { answerNew = r }))
      const err = vi.spyOn(console, 'error').mockImplementation(() => {})
      const store = useWorkspaceStore()

      const older = store.fetchWorkspaces()
      const newer = store.fetchWorkspaces()
      failOld(new Error('offline'))
      await older
      expect(store.loading).toBe(true)
      answerNew({ workspaces: [ws('a', 'alpha')] })
      await newer
      err.mockRestore()

      expect(err).not.toHaveBeenCalled()
      expect(store.workspaces.map(w => w.id)).toEqual(['a'])
      expect(store.loading).toBe(false)
    })

    it('keeps what it had when the request fails, and stops loading', async () => {
      fetchWorkspaces.mockResolvedValueOnce({ workspaces: [ws('a', 'alpha')] })
      const store = useWorkspaceStore()
      await store.fetchWorkspaces()

      const err = vi.spyOn(console, 'error').mockImplementation(() => {})
      fetchWorkspaces.mockRejectedValueOnce(new Error('offline'))
      await store.fetchWorkspaces()
      err.mockRestore()

      expect(store.workspaces.map(w => w.id)).toEqual(['a'])
      expect(store.loading).toBe(false)
    })
  })

  describe('updateAgentStatus', () => {
    beforeEach(async () => {
      fetchWorkspaces.mockResolvedValue({ workspaces: [ws('0ZzhYQG2qtl', 'alpha'), ws('0iAx25vra8v', 'beta')] })
      await useWorkspaceStore().fetchWorkspaces()
    })

    it('marks the named workspace connected and leaves the others alone', () => {
      const store = useWorkspaceStore()

      store.updateAgentStatus('0ZzhYQG2qtl', true)

      expect(store.isAgentConnected('0ZzhYQG2qtl')).toBe(true)
      expect(store.isAgentConnected('0iAx25vra8v')).toBe(false)
    })

    it('marks it disconnected again', () => {
      const store = useWorkspaceStore()
      store.updateAgentStatus('0ZzhYQG2qtl', true)

      store.updateAgentStatus('0ZzhYQG2qtl', false)

      expect(store.isAgentConnected('0ZzhYQG2qtl')).toBe(false)
    })

    // The bug this store exists to prevent: the backend used to publish the
    // workspace ID as a raw int64 while the API names workspaces in base62, so
    // no lookup ever matched and the indicator never moved.
    it('ignores an ID that names no workspace it holds', () => {
      const store = useWorkspaceStore()

      store.updateAgentStatus(1234567890123, true)

      expect(store.workspaces.some(w => w.agentConnected)).toBe(false)
    })

    it('matches an ID that arrives as a number rather than a string', () => {
      fetchWorkspaces.mockResolvedValue({ workspaces: [ws(42, 'numeric')] })
      const store = useWorkspaceStore()
      store.workspaces = [ws(42, 'numeric')]

      store.updateAgentStatus('42', true)

      expect(store.isAgentConnected(42)).toBe(true)
    })

    it('ignores a missing ID rather than matching the first row', () => {
      const store = useWorkspaceStore()

      store.updateAgentStatus(undefined, true)
      store.updateAgentStatus(null, true)

      expect(store.workspaces.some(w => w.agentConnected)).toBe(false)
    })
  })

  describe('updateAgentCommands', () => {
    beforeEach(async () => {
      fetchWorkspaces.mockResolvedValue({ workspaces: [ws('0ZzhYQG2qtl', 'alpha'), ws('0iAx25vra8v', 'beta')] })
      await useWorkspaceStore().fetchWorkspaces()
    })

    const commandsOf = (store, id) => store.getWorkspace(id)?.agentCommands

    it('records the commands against the named workspace only', () => {
      const store = useWorkspaceStore()

      store.updateAgentCommands('0ZzhYQG2qtl', [{ name: 'compact' }])

      expect(commandsOf(store, '0ZzhYQG2qtl')).toEqual({ commands: [{ name: 'compact' }] })
      expect(commandsOf(store, '0iAx25vra8v')).toBeUndefined()
    })

    it('takes the menu away when the agent withdraws its commands', () => {
      // An empty list is how an agent says it has stopped accepting them, and
      // the field's absence is what every surface reads as "no menu".
      const store = useWorkspaceStore()
      store.updateAgentCommands('0ZzhYQG2qtl', [{ name: 'compact' }])

      store.updateAgentCommands('0ZzhYQG2qtl', [])

      expect(commandsOf(store, '0ZzhYQG2qtl')).toBeUndefined()
    })

    it('takes the menu away when handed nothing at all', () => {
      const store = useWorkspaceStore()
      store.updateAgentCommands('0ZzhYQG2qtl', [{ name: 'compact' }])

      store.updateAgentCommands('0ZzhYQG2qtl', undefined)

      expect(commandsOf(store, '0ZzhYQG2qtl')).toBeUndefined()
    })

    // The same trap updateAgentStatus documents: the ID has to be compared as a
    // string, because a route parameter and a payload field are not the same
    // type.
    it('matches an ID that arrives as a number rather than a string', () => {
      const store = useWorkspaceStore()
      store.workspaces = [ws(42, 'numeric')]

      store.updateAgentCommands('42', [{ name: 'init' }])

      expect(commandsOf(store, 42)).toEqual({ commands: [{ name: 'init' }] })
    })

    it('ignores an ID that names no workspace it holds', () => {
      const store = useWorkspaceStore()

      store.updateAgentCommands(1234567890123, [{ name: 'init' }])
      store.updateAgentCommands(undefined, [{ name: 'init' }])

      expect(store.workspaces.some((w) => w.agentCommands)).toBe(false)
    })
  })

  describe('updateAgents', () => {
    beforeEach(async () => {
      fetchWorkspaces.mockResolvedValue({ workspaces: [ws('0ZzhYQG2qtl', 'alpha'), ws('0iAx25vra8v', 'beta')] })
      await useWorkspaceStore().fetchWorkspaces()
    })

    const agents = [{ agent: 'codex-acp', name: 'codex', models: { currentModel: 'gpt' } }, { agent: 'gemini', name: 'gemini-cli' }]

    it('records every attached agent against the named workspace only', () => {
      const store = useWorkspaceStore()
      store.updateAgents('0ZzhYQG2qtl', agents)
      expect(store.getWorkspace('0ZzhYQG2qtl').agents).toEqual(agents)
      expect(store.getWorkspace('0iAx25vra8v').agents).toBeUndefined()
    })

    it('clears the field when the last agent leaves, as the payload omits it', () => {
      const store = useWorkspaceStore()
      store.updateAgents('0ZzhYQG2qtl', agents)
      store.updateAgents('0ZzhYQG2qtl', [])
      expect(store.getWorkspace('0ZzhYQG2qtl').agents).toBeUndefined()
      store.updateAgents('0ZzhYQG2qtl', null)
      expect(store.getWorkspace('0ZzhYQG2qtl').agents).toBeUndefined()
    })

    it('ignores a workspace it does not hold', () => {
      const store = useWorkspaceStore()
      store.updateAgents('nope', agents)
      expect(store.workspaces.some((w) => w.agents)).toBe(false)
    })
  })

  describe('updateAgentTurns', () => {
    beforeEach(async () => {
      fetchWorkspaces.mockResolvedValue({ workspaces: [ws('0ZzhYQG2qtl', 'alpha'), ws('0iAx25vra8v', 'beta')] })
      await useWorkspaceStore().fetchWorkspaces()
    })

    it('records whether Stop works and how turns end, on the named workspace only', () => {
      const store = useWorkspaceStore()
      store.updateAgentTurns('0ZzhYQG2qtl', { supportsStop: true, endsTurns: true })
      expect(store.getWorkspace('0ZzhYQG2qtl')).toMatchObject({ agentSupportsStop: true, agentEndsTurns: true })
      expect(store.getWorkspace('0iAx25vra8v').agentEndsTurns).toBeUndefined()
      store.updateAgentTurns('0ZzhYQG2qtl', { supportsStop: true, endsTurns: false })
      expect(store.getWorkspace('0ZzhYQG2qtl')).toMatchObject({ agentSupportsStop: true, agentEndsTurns: false })
    })

    it('reads anything but true as false', () => {
      const store = useWorkspaceStore()
      store.updateAgentTurns('0ZzhYQG2qtl', {})
      expect(store.getWorkspace('0ZzhYQG2qtl')).toMatchObject({ agentSupportsStop: false, agentEndsTurns: false })
    })

    it('ignores a workspace it does not hold', () => {
      const store = useWorkspaceStore()
      store.updateAgentTurns('nope', { supportsStop: true, endsTurns: true })
      expect(store.workspaces.some((w) => 'agentEndsTurns' in w)).toBe(false)
    })
  })

  describe('updateAgentEffort', () => {
    beforeEach(async () => {
      fetchWorkspaces.mockResolvedValue({ workspaces: [ws('0ZzhYQG2qtl', 'alpha'), ws('0iAx25vra8v', 'beta')] })
      await useWorkspaceStore().fetchWorkspaces()
    })

    const levels = { configId: 'effort', currentEffort: 'high', canSet: true, efforts: [{ id: 'low' }, { id: 'high' }] }

    it('records the levels against the named workspace only', () => {
      const store = useWorkspaceStore()
      store.updateAgentEffort('0ZzhYQG2qtl', levels)
      expect(store.getWorkspace('0ZzhYQG2qtl').agentEffort).toEqual(levels)
      expect(store.getWorkspace('0iAx25vra8v').agentEffort).toBeUndefined()
    })

    it('clears the field when the levels go, and reads a missing canSet as false', () => {
      const store = useWorkspaceStore()
      store.updateAgentEffort('0ZzhYQG2qtl', { ...levels, canSet: undefined })
      expect(store.getWorkspace('0ZzhYQG2qtl').agentEffort.canSet).toBe(false)
      store.updateAgentEffort('0ZzhYQG2qtl', { ...levels, efforts: [] })
      expect(store.getWorkspace('0ZzhYQG2qtl').agentEffort).toBeUndefined()
      store.updateAgentEffort('0ZzhYQG2qtl', null)
      expect(store.getWorkspace('0ZzhYQG2qtl').agentEffort).toBeUndefined()
    })

    it('ignores a workspace it does not hold', () => {
      const store = useWorkspaceStore()
      store.updateAgentEffort('nope', levels)
      expect(store.workspaces.some((w) => w.agentEffort)).toBe(false)
    })
  })

  describe('updateAgentSession', () => {
    it('holds a task as resuming until its session says it is ready', () => {
      const store = useWorkspaceStore()
      expect(store.isResuming('0n0SiTNzM6O')).toBe(false)
      store.updateAgentSession('0n0SiTNzM6O', 'resuming')
      store.updateAgentSession('0mz1wgvc5q0', 'resuming')
      expect(store.isResuming('0n0SiTNzM6O')).toBe(true)
      store.updateAgentSession('0n0SiTNzM6O', 'ready')
      expect(store.isResuming('0n0SiTNzM6O')).toBe(false)
      expect(store.isResuming('0mz1wgvc5q0')).toBe(true)
    })

    it('forgets every resuming task when told the stream dropped', () => {
      const store = useWorkspaceStore()
      store.clearAgentSessions()
      expect(store.isResuming('0n0SiTNzM6O')).toBe(false)
      store.updateAgentSession('0n0SiTNzM6O', 'resuming')
      store.updateAgentSession('0mz1wgvc5q0', 'resuming')
      store.clearAgentSessions()
      expect(store.isResuming('0n0SiTNzM6O')).toBe(false)
      expect(store.isResuming('0mz1wgvc5q0')).toBe(false)
    })
  })

  describe('updateAgentModels', () => {
    beforeEach(async () => {
      fetchWorkspaces.mockResolvedValue({ workspaces: [ws('0ZzhYQG2qtl', 'alpha'), ws('0iAx25vra8v', 'beta')] })
      await useWorkspaceStore().fetchWorkspaces()
    })

    const modelsOf = (store, id) => store.getWorkspace(id)?.agentModels
    const twoModels = {
      configId: 'model',
      currentModel: 'gemini-2.5-pro',
      canSet: true,
      models: [{ id: 'gemini-2.5-pro', name: 'Gemini 2.5 Pro' }, { id: 'gpt-5-codex', name: 'GPT-5 Codex' }],
    }

    it('records the models against the named workspace only', () => {
      const store = useWorkspaceStore()

      store.updateAgentModels('0ZzhYQG2qtl', twoModels)

      expect(modelsOf(store, '0ZzhYQG2qtl')).toEqual(twoModels)
      expect(modelsOf(store, '0iAx25vra8v')).toBeUndefined()
    })

    it('carries the new current model through a switch', () => {
      // The whole point of the event: the agent switched, and every surface
      // reading this store has to say so without a reload.
      const store = useWorkspaceStore()
      store.updateAgentModels('0ZzhYQG2qtl', twoModels)

      store.updateAgentModels('0ZzhYQG2qtl', { ...twoModels, currentModel: 'gpt-5-codex' })

      expect(modelsOf(store, '0ZzhYQG2qtl').currentModel).toBe('gpt-5-codex')
    })

    it('keeps a read-only agent read-only', () => {
      // An agent that reports what it is running but cannot be told to change
      // it. The field has to survive as false rather than vanish, because its
      // absence is what a picker would read as "no opinion".
      const store = useWorkspaceStore()

      store.updateAgentModels('0ZzhYQG2qtl', { ...twoModels, canSet: false })

      expect(modelsOf(store, '0ZzhYQG2qtl').canSet).toBe(false)
    })

    it('treats a missing canSet as no', () => {
      // Every gateway older than this feature sends no such field, and reading
      // silence as consent would offer a picker that does nothing.
      const store = useWorkspaceStore()
      const { canSet, ...withoutCanSet } = twoModels

      store.updateAgentModels('0ZzhYQG2qtl', withoutCanSet)

      expect(modelsOf(store, '0ZzhYQG2qtl').canSet).toBe(false)
    })

    it('takes the choice away when the agent withdraws its models', () => {
      // An empty list is how an agent says it has stopped offering a choice,
      // and the field's absence is what every surface reads as "no choice".
      const store = useWorkspaceStore()
      store.updateAgentModels('0ZzhYQG2qtl', twoModels)

      store.updateAgentModels('0ZzhYQG2qtl', { configId: 'model', currentModel: '', models: [] })

      expect(modelsOf(store, '0ZzhYQG2qtl')).toBeUndefined()
    })

    it('takes the choice away when handed nothing at all', () => {
      const store = useWorkspaceStore()
      store.updateAgentModels('0ZzhYQG2qtl', twoModels)

      store.updateAgentModels('0ZzhYQG2qtl', undefined)

      expect(modelsOf(store, '0ZzhYQG2qtl')).toBeUndefined()
    })

    // The same trap updateAgentStatus documents: the ID has to be compared as a
    // string, because a route parameter and a payload field are not the same
    // type.
    it('matches an ID that arrives as a number rather than a string', () => {
      const store = useWorkspaceStore()
      store.workspaces = [ws(42, 'numeric')]

      store.updateAgentModels('42', twoModels)

      expect(modelsOf(store, 42)).toEqual(twoModels)
    })

    it('ignores an ID that names no workspace it holds', () => {
      const store = useWorkspaceStore()

      store.updateAgentModels(1234567890123, twoModels)
      store.updateAgentModels(undefined, twoModels)

      expect(store.workspaces.some((w) => w.agentModels)).toBe(false)
    })
  })

  describe('the agent\'s name, read once it reports what it offers', () => {
    const settle = () => new Promise((resolve) => setTimeout(resolve, 0))
    const models = { configId: 'model', currentModel: 'a', canSet: true, models: [{ id: 'a' }] }
    const levels = { configId: 'effort', currentEffort: 'high', canSet: true, efforts: [{ id: 'high' }] }
    const client = { name: 'antigravity-acp', title: 'Google Antigravity' }

    beforeEach(async () => {
      fetchWorkspaces.mockResolvedValue({ workspaces: [ws('0ZzhYQG2qtl', 'alpha'), ws('0iAx25vra8v', 'beta', { agentClient: { name: 'codex-acp' } })] })
      await useWorkspaceStore().fetchWorkspaces()
    })

    it('reads it once for models and effort arriving together, for that workspace only', async () => {
      getWorkspace.mockResolvedValue({ workspace: { id: '0ZzhYQG2qtl', agentClient: client } })
      const store = useWorkspaceStore()

      store.updateAgentModels('0ZzhYQG2qtl', models)
      store.updateAgentEffort('0ZzhYQG2qtl', levels)
      await settle()

      expect(getWorkspace).toHaveBeenCalledTimes(1)
      expect(getWorkspace).toHaveBeenCalledWith('0ZzhYQG2qtl')
      expect(store.getWorkspace('0ZzhYQG2qtl').agentClient).toEqual(client)
      expect(store.getWorkspace('0ZzhYQG2qtl').agentModels.currentModel).toBe('a')
    })

    it('does not read a name it already has, nor for a report that offers nothing', async () => {
      const store = useWorkspaceStore()

      store.updateAgentModels('0iAx25vra8v', models)
      store.updateAgentModels('0ZzhYQG2qtl', { models: [] })
      store.updateAgentEffort('0ZzhYQG2qtl', { efforts: [] })
      await settle()

      expect(getWorkspace).not.toHaveBeenCalled()
    })

    it('reads again on the next report when the last read found no name or failed', async () => {
      const store = useWorkspaceStore()
      getWorkspace.mockResolvedValueOnce({ workspace: {} }).mockRejectedValueOnce(new Error('database unavailable'))

      store.updateAgentModels('0ZzhYQG2qtl', models)
      await settle()
      store.updateAgentModels('0ZzhYQG2qtl', models)
      await settle()

      expect(getWorkspace).toHaveBeenCalledTimes(2)
      expect(store.getWorkspace('0ZzhYQG2qtl').agentClient).toBeUndefined()
    })

    it('drops a name that arrives after its workspace has gone', async () => {
      let answer
      getWorkspace.mockReturnValue(new Promise((resolve) => { answer = resolve }))
      const store = useWorkspaceStore()

      store.updateAgentModels('0ZzhYQG2qtl', models)
      await settle()
      fetchWorkspaces.mockResolvedValue({ workspaces: [ws('0iAx25vra8v', 'beta')] })
      await store.fetchWorkspaces()
      answer({ workspace: { agentClient: client } })
      await settle()

      expect(store.workspaces.map((w) => w.id)).toEqual(['0iAx25vra8v'])
    })
  })

  describe('updateWorkspaceMetadata', () => {
    beforeEach(async () => {
      fetchWorkspaces.mockResolvedValue({ workspaces: [ws('a', 'alpha'), ws('b', 'beta')] })
      await useWorkspaceStore().fetchWorkspaces()
    })

    it('merges the new fields over the old ones', () => {
      const store = useWorkspaceStore()

      store.updateWorkspaceMetadata({ id: 'a', description: 'now described' })

      expect(store.getWorkspace('a')).toMatchObject({ name: 'alpha', description: 'now described' })
    })

    it('re-sorts, because a rename can change the order', () => {
      const store = useWorkspaceStore()

      store.updateWorkspaceMetadata({ id: 'a', name: 'zulu' })

      expect(store.workspaces.map(w => w.name)).toEqual(['beta', 'zulu'])
    })

    it('keeps the supervisor first after a rename', () => {
      const store = useWorkspaceStore()
      store.workspaces.push({ id: 's', name: 'supervisor' })

      store.updateWorkspaceMetadata({ id: 'a', name: 'aardvark' })

      expect(store.workspaces.map(w => w.name)).toEqual(['supervisor', 'aardvark', 'beta'])
    })

    it('ignores a workspace it does not hold', () => {
      const store = useWorkspaceStore()

      store.updateWorkspaceMetadata({ id: 'never-seen', name: 'ghost' })

      expect(store.workspaces).toHaveLength(2)
    })

    it('ignores an update with no workspace in it', () => {
      const store = useWorkspaceStore()

      store.updateWorkspaceMetadata(undefined)

      expect(store.workspaces).toHaveLength(2)
    })
  })

  describe('reads', () => {
    it('returns undefined for a workspace it does not hold', () => {
      expect(useWorkspaceStore().getWorkspace('nope')).toBeUndefined()
    })

    // False, not undefined: every caller renders this as a boolean, and an
    // unknown workspace has to read the same as an offline one.
    it('reports an unknown workspace as offline', () => {
      expect(useWorkspaceStore().isAgentConnected('nope')).toBe(false)
    })

    it('reports a workspace with no connection field yet as offline', () => {
      const store = useWorkspaceStore()
      store.workspaces = [{ id: 'a', name: 'alpha' }]

      expect(store.isAgentConnected('a')).toBe(false)
    })
  })
})

describe('workspaceStore and an agent that is not said quiet again', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    fetchWorkspaces.mockReset()
    vi.useFakeTimers()
  })
  afterEach(() => vi.useRealTimers())

  const since = '2026-01-01T10:00:00Z'
  const read = async (store, ws) => {
    fetchWorkspaces.mockResolvedValue({ workspaces: [{ id: 'w1', name: 'Ops', ...ws }] })
    await store.fetchWorkspaces()
  }

  it('drops it after a while, unless a heartbeat says it again', async () => {
    const store = useWorkspaceStore()
    await read(store, {})
    store.updateNoAnswer('w1', since, 's1', ['t1'])
    await vi.advanceTimersByTimeAsync(60_000)
    store.updateNoAnswer('w1', since, 's1', ['t1'])
    await vi.advanceTimersByTimeAsync(60_000)
    expect(store.getWorkspace('w1').noAnswerSince).toBe(since)
    await vi.advanceTimersByTimeAsync(15_000)
    expect(store.getWorkspace('w1').noAnswerSince).toBeUndefined()
    expect(store.getWorkspace('w1').noAnswerTaskIds).toBeUndefined()
  })

  it.each([
    ['the list', (store) => read(store, { noAnswerSince: since })],
    ['one workspace', (store) => store.updateWorkspaceMetadata({ id: 'w1', name: 'Ops', noAnswerSince: since })],
  ])('drops one a read of %s said', async (_, say) => {
    const store = useWorkspaceStore()
    await read(store, {})
    await say(store)
    expect(store.getWorkspace('w1').noAnswerSince).toBe(since)
    await vi.advanceTimersByTimeAsync(75_000)
    expect(store.getWorkspace('w1').noAnswerSince).toBeUndefined()
  })

  it('drops all of it once the agent is gone', async () => {
    const store = useWorkspaceStore()
    await read(store, {})
    store.updateNoAnswer('w1', since, 's1', ['t1'])
    store.updateAgentStatus('w1', false)
    const gone = store.getWorkspace('w1')
    expect([gone.noAnswerSince, gone.noAnswerSessionId, gone.noAnswerTaskIds]).toEqual([undefined, undefined, undefined])
  })

  it('keeps no clock for the person who left', async () => {
    const store = useWorkspaceStore()
    await read(store, { noAnswerSince: since })
    forgetPersonState()
    expect(vi.getTimerCount()).toBe(0)
  })
})

describe('workspaceStore.forksOf', () => {
  beforeEach(() => setActivePinia(createPinia()))

  it('lists a workspace\'s forks, comparing ids as strings', () => {
    const store = useWorkspaceStore()
    store.workspaces = [
      { id: 'p1', name: 'ops' },
      { id: 'f1', name: 'ops fork', forkOfId: 'p1' },
      { id: 'f2', name: 'web fork', forkOfId: 'w1' },
      { id: 12, name: 'n fork', forkOfId: 3 },
    ]
    expect(store.forksOf('p1').map((w) => w.id)).toEqual(['f1'])
    expect(store.forksOf(3).map((w) => w.id)).toEqual([12])
    expect(store.forksOf('3').map((w) => w.id)).toEqual([12])
    expect(store.forksOf('f1')).toEqual([])
    expect(store.forksOf(undefined)).toEqual([])
    expect(store.forksOf(null)).toEqual([])
  })
})

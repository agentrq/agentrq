// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, expect, it } from 'vitest'

import { agentrq, members, payloadOf } from '../src/contract.js'

const all = members()
const of = (kind) => all.filter(([, member]) => member.kind === kind)

describe('the window.agentrq contract', () => {
  it('lists every member by its path, in the order it is declared', () => {
    expect(all.slice(0, 4).map(([path]) => path)).toEqual([
      'attachments.forgetWorkspace',
      'attachments.forgetTask',
      'attachments.forgetAll',
      'isDesktop',
    ])
    expect(all.at(-1)).toEqual(['theme.set', agentrq.theme.set])
    for (const [, member] of all) expect(['call', 'event', 'value']).toContain(member.kind)
  })

  it('names each call a command of its own, as the shell spells one', () => {
    const commands = of('call').map(([, member]) => member.command)
    for (const command of commands) expect(command).toMatch(/^[a-z]+(?:_[a-z]+)*$/)
    expect(new Set(commands).size).toBe(commands.length)
  })

  it('keys every payload in camelCase, once', () => {
    for (const [path, member] of of('call')) {
      const keys = Object.keys(payloadOf(member, []))
      for (const key of keys) expect(key, path).toMatch(/^[a-z][a-zA-Z]*$/)
      expect(new Set(keys).size, path).toBe(keys.length)
    }
  })

  it('names each event once, and an initial call only by a command that exists', () => {
    const events = of('event').map(([, member]) => member.event)
    for (const event of events) expect(event).toMatch(/^agentrq:[a-z-]+(?::[a-z-]+)*$/)
    expect(new Set(events).size).toBe(events.length)
    const commands = of('call').map(([, member]) => member.command)
    const initial = of('event').filter(([, member]) => member.initial)
    expect(initial.map(([path]) => path)).toEqual(['updates.onStatus'])
    for (const [, member] of initial) expect(commands).toContain(member.initial)
  })

  it('types every value', () => {
    expect(of('value').map(([path, member]) => `${path}:${member.type}`)).toEqual([
      'isDesktop:boolean',
      'platform:string',
      'versions:object',
      'sidePanel.guest:string',
    ])
  })

  it('cannot be changed by whoever reads it', () => {
    expect(Object.isFrozen(agentrq)).toBe(true)
    expect(Object.isFrozen(agentrq.extensions)).toBe(true)
    expect(Object.isFrozen(agentrq.profiles.rename)).toBe(true)
    expect(Object.isFrozen(agentrq.profiles.rename.params)).toBe(true)
    expect(Object.isFrozen(agentrq.extensions.entries.optional)).toBe(true)
    expect(Object.isFrozen(agentrq.extensions.installLocal.options)).toBe(true)
  })
})

describe('payloadOf', () => {
  it('keys positional arguments by their names, and sends nothing for none', () => {
    expect(payloadOf(agentrq.profiles.rename, ['p1', 'Work'])).toEqual({ id: 'p1', label: 'Work' })
    expect(payloadOf(agentrq.connection.get, [])).toEqual({})
  })

  it('fills an optional argument that was not given, and keeps one that was, null included', () => {
    expect(payloadOf(agentrq.extensions.entries, ['task-menu'])).toEqual({ surface: 'task-menu', context: {} })
    expect(payloadOf(agentrq.extensions.entries, ['page', { id: 't1' }])).toEqual({ surface: 'page', context: { id: 't1' } })
    expect(payloadOf(agentrq.extensions.invoke, ['x', null])).toEqual({ target: 'x', context: null })
  })

  it('hands out a fresh default each time', () => {
    const first = payloadOf(agentrq.extensions.entries, ['page'])
    first.context.mutated = true
    expect(payloadOf(agentrq.extensions.entries, ['page']).context).toEqual({})
  })

  it('spreads an options object into the payload, defaulting what it leaves out', () => {
    expect(payloadOf(agentrq.extensions.installLocal, ['/x'])).toEqual({ path: '/x', grant: null, config: null })
    expect(payloadOf(agentrq.extensions.installFromCatalogue, ['a/b', { grant: { tools: true } }])).toEqual({
      fullName: 'a/b',
      grant: { tools: true },
      config: null,
    })
  })
})

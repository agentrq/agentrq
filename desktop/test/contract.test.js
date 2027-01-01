// Copyright 2027 Contextual, Inc. https://agentrq.com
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
    expect(Object.isFrozen(agentrq.profiles.rename)).toBe(true)
    expect(Object.isFrozen(agentrq.profiles.rename.params)).toBe(true)
  })
})

describe('payloadOf', () => {
  it('keys positional arguments by their names, and sends nothing for none', () => {
    expect(payloadOf(agentrq.profiles.rename, ['p1', 'Work'])).toEqual({ id: 'p1', label: 'Work' })
    expect(payloadOf(agentrq.connection.get, [])).toEqual({})
  })
})

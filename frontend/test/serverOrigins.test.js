// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The server's own origins: a region's app answers at its region's host and,
 * in the home region, at the one with no region too. A link at either is one
 * of its pages; another region's is not.
 */
import { afterEach, describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'
import { enrolOrigin, ownOrigins } from '../src/utils/regions'
import { serverOrigins, useServerOrigins } from '../src/composables/useServerOrigins'
import { classifyLink, taskLinks } from '../src/composables/useTaskLinks'
import { rehomeServerLink, serverLinkFromEvent } from '../src/composables/useMarkdownLinks'

const HOME = { appOrigins: ['https://us.app.example.com', 'https://app.example.com'], region: { id: 'us', name: 'United States', appUrl: 'https://us.app.example.com' } }
const BOTH = ['https://us.app.example.com', 'https://app.example.com']

describe('ownOrigins', () => {
  it('puts the one the app talks to first, then the server\'s, once each', () => {
    expect(ownOrigins('https://app.example.com', HOME)).toEqual(['https://app.example.com', 'https://us.app.example.com'])
    expect(ownOrigins('app://p1', HOME)).toEqual(['app://p1', ...BOTH])
  })

  it('is the one the app talks to for a server that names none, or no user', () => {
    expect(ownOrigins('https://agentrq.example', {})).toEqual(['https://agentrq.example'])
    expect(ownOrigins('https://agentrq.example', null)).toEqual(['https://agentrq.example'])
    expect(ownOrigins('', { appOrigins: ['https://a.example'] })).toEqual(['https://a.example'])
  })
})

describe('enrolOrigin', () => {
  it('is the region\'s own app origin, without a path', () => {
    expect(enrolOrigin('https://app.example.com', { region: { appUrl: 'https://us.app.example.com/team' } })).toBe('https://us.app.example.com')
  })

  it('is the server the app talks to without a region, or one with no address', () => {
    expect(enrolOrigin('https://agentrq.example', { id: 'u1' })).toBe('https://agentrq.example')
    expect(enrolOrigin('https://agentrq.example', null)).toBe('https://agentrq.example')
    expect(enrolOrigin('https://agentrq.example', { region: { id: 'us', appUrl: '' } })).toBe('https://agentrq.example')
  })
})

describe('serverOrigins', () => {
  it('reads the server and the user', async () => {
    const got = await serverOrigins({ serverOrigin: async () => 'https://app.example.com', fetchUser: async () => HOME })
    expect(got).toEqual(['https://app.example.com', 'https://us.app.example.com'])
  })

  it('is the server alone when the user can\'t be read', async () => {
    expect(await serverOrigins({ serverOrigin: async () => 'https://a.example', fetchUser: async () => { throw new Error('offline') } })).toEqual(['https://a.example'])
  })

  it('reaches for the real API when nothing is injected', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response('{}', { status: 401 })))
    try {
      expect(await serverOrigins()).toEqual([window.location.origin])
    } finally {
      vi.unstubAllGlobals()
    }
  })
})

describe('useServerOrigins', () => {
  it('is the page\'s own until read, then every one', async () => {
    const origins = useServerOrigins({ serverOrigin: async () => 'https://app.example.com', fetchUser: async () => HOME })
    expect(origins.value).toEqual([window.location.origin])
    await new Promise((r) => setTimeout(r, 0))
    expect(origins.value).toEqual(['https://app.example.com', 'https://us.app.example.com'])
  })

  it('stays the page\'s own when the server can\'t be asked', async () => {
    const origins = useServerOrigins({ serverOrigin: async () => { throw new Error('no shell') } })
    await new Promise((r) => setTimeout(r, 0))
    await nextTick()
    expect(origins.value).toEqual([window.location.origin])
  })
})

describe('own links at every origin', () => {
  it('classifies a task or Pano link at either origin as the server\'s, and another region\'s as external', () => {
    expect(classifyLink({ href: 'https://app.example.com/pano/d1' }, BOTH)).toMatchObject({ kind: 'pano', to: '/pano/d1' })
    expect(classifyLink({ href: 'https://us.app.example.com/workspaces/w1/tasks/t1' }, BOTH)).toMatchObject({ kind: 'task', taskId: 't1' })
    expect(classifyLink({ href: 'https://eu.app.example.com/pano/d1' }, BOTH)).toMatchObject({ kind: 'external' })
    // A relative link is resolved against the first.
    expect(classifyLink({ href: '/pano/d2' }, BOTH)).toMatchObject({ kind: 'pano', to: '/pano/d2' })
  })

  it('lists the same doc linked at both origins once', () => {
    const task = { body: 'https://app.example.com/pano/d1 and [plan](https://us.app.example.com/pano/d1)', messages: [] }
    const { groups } = taskLinks(task, { origin: BOTH })
    expect(groups).toEqual([{ kind: 'pano', label: 'Pano', links: [expect.objectContaining({ key: 'd1', label: 'plan' })] }])
  })
})

/** A link in rendered message content, and a click on it. */
function link(href) {
  const holder = document.createElement('div')
  holder.className = 'md-body'
  holder.innerHTML = `<a href="${href}">x</a>`
  document.body.append(holder)
  return holder.querySelector('a')
}
function click(target, init = {}) {
  const event = new MouseEvent('click', { bubbles: true, cancelable: true, button: 0, ...init })
  Object.defineProperty(event, 'target', { value: target })
  return event
}

afterEach(() => { document.body.innerHTML = '' })

describe('serverLinkFromEvent at every origin', () => {
  it('opens a doc at the origin with no region in the app', () => {
    const router = { resolve: () => ({ matched: [{}], meta: {} }) }
    expect(serverLinkFromEvent(click(link('https://app.example.com/pano/d1')), BOTH, router)).toBe('/pano/d1')
    expect(serverLinkFromEvent(click(link('https://app.example.com/pano/d1')), [], router)).toBe('')
  })
})

describe('rehomeServerLink', () => {
  const HERE = 'https://us.app.example.com'

  it('moves a link at the other origin onto the page\'s own, keeping the rest', () => {
    const a = link('https://app.example.com/workspaces/w1/tasks/t1?m=2#end')
    expect(rehomeServerLink(click(a), BOTH, HERE)).toBe(true)
    expect(a.getAttribute('href')).toBe('https://us.app.example.com/workspaces/w1/tasks/t1?m=2#end')
  })

  it('moves a Cmd-click too, which then opens a tab where the session is', () => {
    const a = link('https://app.example.com/pano/d1')
    expect(rehomeServerLink(click(a, { metaKey: true }), BOTH, HERE)).toBe(true)
    expect(a.getAttribute('href')).toBe('https://us.app.example.com/pano/d1')
  })

  it('leaves the page\'s own, another region\'s, other sites, sign-in and bad links alone', () => {
    for (const href of ['https://us.app.example.com/pano/d1', '/pano/d1', 'https://eu.app.example.com/pano/d1', 'https://example.org/x', 'https://app.example.com/api/v1/auth/google/login', 'http://[bad']) {
      const a = link(href)
      expect(rehomeServerLink(click(a), BOTH, HERE), href).toBe(false)
      expect(a.getAttribute('href')).toBe(href)
    }
  })

  it('leaves clicks that are not on a message\'s link alone', () => {
    const a = link('https://app.example.com/pano/d1')
    expect(rehomeServerLink(click(a, { button: 1 }), BOTH, HERE)).toBe(false)
    expect(rehomeServerLink(new KeyboardEvent('keydown'), BOTH, HERE)).toBe(false)
    const prevented = click(a)
    prevented.preventDefault()
    expect(rehomeServerLink(prevented, BOTH, HERE)).toBe(false)
    const outside = document.createElement('a')
    outside.href = 'https://app.example.com/pano/d1'
    document.body.append(outside)
    expect(rehomeServerLink(click(outside), BOTH, HERE)).toBe(false)
    expect(rehomeServerLink(click(document.body), BOTH, HERE)).toBe(false)
    expect(rehomeServerLink(undefined, BOTH, HERE)).toBe(false)
  })

  it('reads the page\'s own origin by default', () => {
    const a = link('https://other.example.com/pano/d1')
    expect(rehomeServerLink(click(a), [window.location.origin, 'https://other.example.com'])).toBe(true)
    expect(a.getAttribute('href')).toBe(`${window.location.origin}/pano/d1`)
  })
})

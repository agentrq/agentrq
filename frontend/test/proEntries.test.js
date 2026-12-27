// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The Pro entries (src/proEntries.js): shown only on a server whose
 * `linkedAddons` lacks the add-on, each a note opened as a menu is, with the
 * mail link that asks about AgentRQ Pro.
 */

import { describe, it, expect, afterEach } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { createPinia, setActivePinia } from 'pinia'

import { PROJECTS_ENTRY, PRO_ASK_LABEL, TEAMS_ENTRY, proEntryShown, proMailto } from '../src/proEntries'
import ProTeamSwitch from '../src/components/ProTeamSwitch.vue'
import ProProjectsRow from '../src/components/ProProjectsRow.vue'
import { useTooltipStore } from '../src/stores/tooltipStore'

describe('whether an entry shows', () => {
  it('shows only while the server has no such add-on, on or off', () => {
    expect(proEntryShown({ linkedAddons: [] }, TEAMS_ENTRY)).toBe(true)
    expect(proEntryShown({ linkedAddons: ['webhook'] }, PROJECTS_ENTRY)).toBe(true)
    expect(proEntryShown({ linkedAddons: ['teams'], addons: [] }, TEAMS_ENTRY)).toBe(false)
    expect(proEntryShown({ linkedAddons: ['teams'], addons: ['teams'] }, TEAMS_ENTRY)).toBe(false)
    expect(proEntryShown({ linkedAddons: ['projects'] }, PROJECTS_ENTRY)).toBe(false)
  })

  it('shows nothing to an older server, which sends no linkedAddons, nor before the user is read', () => {
    expect(proEntryShown({ addons: [] }, TEAMS_ENTRY)).toBe(false)
    expect(proEntryShown(null, PROJECTS_ENTRY)).toBe(false)
  })
})

describe('the mail link', () => {
  it('asks license@agentrq.com about Pro, for the entry\'s feature', () => {
    const url = new URL(proMailto(PROJECTS_ENTRY))
    expect(url.protocol).toBe('mailto:')
    expect(url.pathname).toBe('license@agentrq.com')
    expect(url.searchParams.get('subject')).toBe('AgentRQ Pro: projects')
    expect(url.searchParams.get('body')).toContain('Please tell us about AgentRQ Pro.')
    expect(new URL(proMailto(TEAMS_ENTRY)).searchParams.get('subject')).toBe('AgentRQ Pro: teams and projects')
  })
})

let app, el
afterEach(() => {
  app?.unmount()
  el?.remove()
  app = null
})

async function mount(component, props = {}) {
  el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(component, props) })
  app.mount(el)
  await nextTick()
}

const $ = (test) => document.querySelector(`[data-test="${test}"]`)
const text = (n) => (n?.textContent ?? '').replace(/\s+/g, ' ').trim()
const settle = async () => { await nextTick(); await nextTick() }
const key = (k, target = document.activeElement) => target.dispatchEvent(new KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true }))

describe('the Me | Team switch without teams', () => {
  it('has Me, and a Team side that opens the note in its menu, and closes it again', async () => {
    await mount(ProTeamSwitch)
    expect(text($('pro-switch-me'))).toBe('Me')
    const team = $('pro-switch-team')
    expect(team.getAttribute('aria-expanded')).toBe('false')
    team.click()
    await settle()
    const note = $('pro-team-note')
    expect(note.getAttribute('role')).toBe('dialog')
    expect(team.getAttribute('aria-expanded')).toBe('true')
    expect(note.className).toContain('top-full')
    expect(text($('pro-note-text'))).toBe('Teams and Projects are part of AgentRQ Pro: share workspaces, Pano docs and skills with your team, and plan its work in projects and issues.')
    expect(note.getAttribute('aria-describedby')).toBe($('pro-note-text').id)
    const ask = $('pro-ask')
    expect(text(ask)).toBe(PRO_ASK_LABEL)
    expect(ask.getAttribute('href')).toBe(proMailto(TEAMS_ENTRY))
    // Focus moves into the note, on its link.
    expect(document.activeElement).toBe(ask)
    team.click()
    await settle()
    expect($('pro-team-note')).toBeNull()
  })

  it('closes on Escape, handing focus back to the Team side', async () => {
    await mount(ProTeamSwitch)
    const team = $('pro-switch-team')
    team.focus()
    team.click()
    await settle()
    expect(document.activeElement).toBe($('pro-ask'))
    key('Escape')
    await settle()
    expect($('pro-team-note')).toBeNull()
    expect(document.activeElement).toBe(team)
  })

  it('closes on a click elsewhere, but not on one inside it', async () => {
    await mount(ProTeamSwitch)
    $('pro-switch-team').click()
    await settle()
    $('pro-note-text').click()
    await settle()
    expect($('pro-team-note')).not.toBeNull()
    document.body.click()
    await settle()
    expect($('pro-team-note')).toBeNull()
  })

  it('closes once its link is followed', async () => {
    await mount(ProTeamSwitch)
    $('pro-switch-team').click()
    await settle()
    const ask = $('pro-ask')
    // jsdom does not follow a mailto link.
    ask.addEventListener('click', (e) => e.preventDefault())
    ask.click()
    await settle()
    expect($('pro-team-note')).toBeNull()
  })

  it('is the team icon in the folded sidebar, the note beside it', async () => {
    await mount(ProTeamSwitch, { collapsed: true })
    expect($('pro-switch-team')).toBeNull()
    const icon = $('pro-team-icon')
    expect(icon.getAttribute('aria-label')).toBe('Team')
    icon.click()
    await settle()
    expect($('pro-team-note').className).toContain('left-full')
    expect(icon.className).toContain('bg-gray-200')
    expect(document.activeElement).toBe($('pro-ask'))
    key('Escape')
    await settle()
    expect($('pro-team-note')).toBeNull()
    expect(document.activeElement).toBe(icon)
  })
})

describe('the lock on the Team side', () => {
  const point = (type, pointerType = 'mouse') => Object.assign(new MouseEvent(type), { pointerType })

  for (const [where, trigger, collapsed] of [['open', 'pro-switch-team', false], ['folded', 'pro-team-icon', true]]) {
    it(`in the ${where} sidebar, says on hover that Teams is only in AgentRQ Pro`, async () => {
      setActivePinia(createPinia())
      const tooltip = useTooltipStore()
      await mount(ProTeamSwitch, { collapsed })
      const team = $(trigger)
      expect(team.contains($('pro-team-lock'))).toBe(true)
      expect(team.getAttribute('aria-description')).toBe('Teams is only available in the AgentRQ Pro edition')

      team.dispatchEvent(point('pointerenter'))
      expect(tooltip.visible).toBe(true)
      expect(tooltip.text).toBe('Teams is only available in the AgentRQ Pro edition')
      team.dispatchEvent(point('pointerleave'))
      expect(tooltip.visible).toBe(false)

      // The click that opens the note puts the tip away, and none shows over it.
      team.dispatchEvent(point('pointerenter'))
      team.click()
      await settle()
      expect(tooltip.visible).toBe(false)
      expect($('pro-team-note')).not.toBeNull()
      team.dispatchEvent(point('pointerenter'))
      expect(tooltip.visible).toBe(false)
    })
  }

  it('shows no tip for a tap, which opens the note', async () => {
    setActivePinia(createPinia())
    await mount(ProTeamSwitch)
    $('pro-switch-team').dispatchEvent(point('pointerenter', 'touch'))
    expect(useTooltipStore().visible).toBe(false)
  })
})

describe('the Projects row without projects', () => {
  it('draws the icon of the projects add-on\'s own row, on its 16 grid', async () => {
    await mount(ProProjectsRow)
    const svg = $('pro-projects').querySelector('svg')
    expect(svg.getAttribute('viewBox')).toBe('0 0 16 16')
    expect(svg.getAttribute('stroke-width')).toBe('1')
    expect(svg.querySelector('path').getAttribute('d')).toBe('M3 1.5H8A1.5 1.5 0 0 1 8 4.5H3A1.5 1.5 0 0 1 3 1.5Z M7 6.5H13A1.5 1.5 0 0 1 13 9.5H7A1.5 1.5 0 0 1 7 6.5Z M5 11.5H9A1.5 1.5 0 0 1 9 14.5H5A1.5 1.5 0 0 1 5 11.5Z')
  })

  it('is tagged Pro, and opens its note beside it', async () => {
    await mount(ProProjectsRow)
    const row = $('pro-projects')
    expect(text(row)).toBe('ProjectsPro')
    expect(text($('pro-tag'))).toBe('Pro')
    row.getBoundingClientRect = () => ({ top: 100, bottom: 128, left: 8, right: 248, width: 240, height: 28 })
    row.click()
    await settle()
    const note = $('pro-projects-note')
    expect(note.parentElement).toBe(document.body)
    expect(note.style.top).toBe('100px')
    expect(note.style.left).toBe('256px')
    expect(note.style.width).toBe('240px')
    expect(text($('pro-note-text'))).toBe('Projects is part of AgentRQ Pro: plan your team\'s work in projects and issues.')
    expect($('pro-ask').getAttribute('href')).toBe(proMailto(PROJECTS_ENTRY))
    expect(document.activeElement).toBe($('pro-ask'))
    row.click()
    await settle()
    expect($('pro-projects-note')).toBeNull()
  })

  it('opens it under the row where there is no room beside, as in the phone\'s drawer', async () => {
    const width = window.innerWidth
    Object.defineProperty(window, 'innerWidth', { configurable: true, value: 375 })
    try {
      await mount(ProProjectsRow)
      const row = $('pro-projects')
      row.getBoundingClientRect = () => ({ top: 100, bottom: 128, left: 8, right: 272, width: 264, height: 28 })
      row.click()
      await settle()
      const note = $('pro-projects-note')
      expect(note.style.top).toBe('132px')
      expect(note.style.left).toBe('8px')
      expect(note.style.width).toBe('264px')
    } finally {
      Object.defineProperty(window, 'innerWidth', { configurable: true, value: width })
    }
  })

  it('opens and closes from the keyboard: Enter or Space on the row, Escape in the note', async () => {
    await mount(ProProjectsRow)
    const row = $('pro-projects')
    row.focus()
    key('Enter')
    await settle()
    expect(document.activeElement).toBe($('pro-ask'))
    key('Escape')
    await settle()
    expect($('pro-projects-note')).toBeNull()
    expect(document.activeElement).toBe(row)
    key(' ')
    await settle()
    expect($('pro-projects-note')).not.toBeNull()
    row.focus()
    key(' ')
    await settle()
    expect($('pro-projects-note')).toBeNull()
  })

  it('opens the switch\'s note from the keyboard too', async () => {
    await mount(ProTeamSwitch)
    const team = $('pro-switch-team')
    team.focus()
    key('Enter')
    await settle()
    expect(document.activeElement).toBe($('pro-ask'))
    key('Escape')
    await settle()
    expect(document.activeElement).toBe(team)
    key(' ')
    await settle()
    expect($('pro-team-note')).not.toBeNull()
  })

  it('opens the folded switch\'s note from the keyboard too', async () => {
    await mount(ProTeamSwitch, { collapsed: true })
    const icon = $('pro-team-icon')
    icon.focus()
    key('Enter')
    await settle()
    expect($('pro-team-note')).not.toBeNull()
    key('Escape')
    await settle()
    key(' ')
    await settle()
    expect($('pro-team-note')).not.toBeNull()
  })

  it('closes when focus moves out of it, but not when it moves to its row', async () => {
    await mount(ProProjectsRow)
    const row = $('pro-projects')
    row.click()
    await settle()
    const ask = $('pro-ask')
    ask.dispatchEvent(new FocusEvent('focusout', { bubbles: true, relatedTarget: row }))
    ask.dispatchEvent(new FocusEvent('focusout', { bubbles: true, relatedTarget: null }))
    await settle()
    expect($('pro-projects-note')).not.toBeNull()
    ask.dispatchEvent(new FocusEvent('focusout', { bubbles: true, relatedTarget: document.body }))
    await settle()
    expect($('pro-projects-note')).toBeNull()
  })

  it('closes on a scroll outside it or a resize, not on one inside it', async () => {
    await mount(ProProjectsRow)
    $('pro-projects').click()
    await settle()
    $('pro-projects-note').dispatchEvent(new Event('scroll'))
    window.dispatchEvent(new Event('scroll'))
    await settle()
    // The window's scroll is not a node's: it closes.
    expect($('pro-projects-note')).toBeNull()
    $('pro-projects').click()
    await settle()
    $('pro-projects-note').dispatchEvent(new Event('scroll', { bubbles: false }))
    await settle()
    expect($('pro-projects-note')).not.toBeNull()
    window.dispatchEvent(new Event('resize'))
    await settle()
    expect($('pro-projects-note')).toBeNull()
  })

  it('is its icon alone in the folded sidebar, with its tooltip, and the note beside it', async () => {
    const shown = []
    await mount(ProProjectsRow, { expanded: false, showTooltip: (e, t) => shown.push(t), hideTooltip: () => shown.push('hidden') })
    const row = $('pro-projects')
    expect(text(row)).toBe('')
    expect(row.getAttribute('aria-label')).toBe('Projects')
    expect(row.className).toContain('justify-center')
    row.dispatchEvent(new MouseEvent('mouseenter'))
    row.dispatchEvent(new MouseEvent('mouseleave'))
    expect(shown).toEqual(['Projects', 'hidden'])
    row.click()
    await settle()
    expect($('pro-projects-note')).not.toBeNull()
  })

  it('has no-op tooltips by default', async () => {
    await mount(ProProjectsRow)
    const row = $('pro-projects')
    row.dispatchEvent(new MouseEvent('mouseenter'))
    row.dispatchEvent(new MouseEvent('mouseleave'))
    expect(row.getAttribute('aria-label')).toBeNull()
  })

  it('closes once its link is followed', async () => {
    await mount(ProProjectsRow)
    $('pro-projects').click()
    await settle()
    const ask = $('pro-ask')
    ask.addEventListener('click', (e) => e.preventDefault())
    ask.click()
    await settle()
    expect($('pro-projects-note')).toBeNull()
  })
})

// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The row of a new task's controls, mounted on its own: every button says what
 * it does when pointed at, the menus open and edit the options they were given,
 * and voice input writes into the text the row was given. The wiring into the
 * Pano's chat box is in `PanoViews.test.js`, and into the New Task form in
 * `taskFormUntitled.test.js`.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'
import { createPinia } from 'pinia'

const stt = vi.hoisted(() => ({}))
vi.mock('../src/composables/useSpeechToText', async () => {
  const { ref } = await import('vue')
  return {
    useSpeechToText: (target) => {
      stt.target = target
      stt.recording = ref(false)
      stt.transcribing = ref(false)
      stt.loading = ref(false)
      stt.progress = ref(0)
      stt.supported = ref(true)
      stt.toggle = vi.fn(() => { target.value = `${target.value} dictated` })
      return {
        isRecording: stt.recording,
        isTranscribing: stt.transcribing,
        isModelLoading: stt.loading,
        modelProgress: stt.progress,
        isSupported: stt.supported,
        toggleRecording: stt.toggle,
      }
    },
  }
})

vi.mock('../src/components/BlockerPicker.vue', async () => {
  const { h } = await import('vue')
  return {
    default: {
      props: ['exclude'],
      emits: ['pick'],
      setup: (p, { emit }) => () => h('button', { 'data-test': 'pick', 'data-exclude': p.exclude.join(), onClick: () => emit('pick', { id: `b${p.exclude.length}`, title: `Task ${p.exclude.length}`, status: 'notstarted' }) }),
    },
  }
})

const { default: TaskOptionsTools } = await import('../src/components/TaskOptionsTools.vue')
const { default: TaskAttachmentChips } = await import('../src/components/TaskAttachmentChips.vue')
const { useTaskOptions } = await import('../src/composables/useTaskOptions')
const { useTooltipStore } = await import('../src/stores/tooltipStore')
const { clickOutside } = await import('../src/app')

const settle = () => new Promise((r) => setTimeout(r, 0))
const $ = (el, test) => el.querySelector(`[data-test="${test}"]`)
const click = async (node) => {
  node.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true }))
  await settle()
}
const hover = async (node) => {
  node.dispatchEvent(new MouseEvent('mouseenter'))
  node.dispatchEvent(new MouseEvent('mouseleave'))
  await settle()
}

let app
let host

/** Mounts the row over `opts`, with `text` as the text a parent would own. */
async function mount(props = {}, opts = useTaskOptions(), outside = {}) {
  host = document.createElement('div')
  document.body.append(host)
  const text = ref('hello')
  app = createApp({
    render: () => h(TaskOptionsTools, {
      opts, workspaceId: 'ws1', text: text.value, 'onUpdate:text': (v) => { text.value = v }, ...props,
    }),
  })
  app.use(createPinia())
  app.directive('click-outside', outside)
  app.mount(host)
  await settle()
  return { el: host, opts, text }
}

beforeEach(() => vi.spyOn(console, 'warn').mockImplementation(() => {}))
afterEach(() => {
  app?.unmount()
  host?.remove()
  vi.restoreAllMocks()
})

describe('pointing at a button', () => {
  it('says what each one does, in each state it can be in', async () => {
    const { el, opts } = await mount({ clearContextOffered: true })
    const tooltip = useTooltipStore()
    const shown = vi.spyOn(tooltip, 'show')
    const said = () => shown.mock.calls.map((c) => c[1])

    // Voice input: idle, recording, then waiting on the model, then transcribing.
    const mic = [...el.querySelectorAll('button')].find((b) => b.className.includes('relative') && b.querySelector('svg path[d^="M19 11"]'))
    await hover(mic)
    stt.recording.value = true
    await nextTick()
    await hover(mic)
    stt.recording.value = false
    stt.transcribing.value = true
    stt.loading.value = true
    stt.progress.value = 40
    await nextTick()
    await hover(mic)
    stt.loading.value = false
    await nextTick()
    await hover(mic)
    expect(said()).toEqual(['Voice input', 'Stop recording', 'Loading STT model… 40%', 'Transcribing...'])
    shown.mockClear()

    await hover($(el, 'task-assignee-agent'))
    await hover($(el, 'task-assignee-human'))
    await click($(el, 'task-assignee-human'))
    await click($(el, 'task-assignee-agent'))
    await hover($(el, 'task-clear-context'))
    opts.clearContext.value = true
    await nextTick()
    await hover($(el, 'task-clear-context'))
    await hover($(el, 'task-yolo'))
    opts.allowAllCommands.value = true
    await nextTick()
    await hover($(el, 'task-yolo'))
    await hover($(el, 'task-schedule'))
    opts.cronSchedule.value = '0 * * * *'
    await nextTick()
    await hover($(el, 'task-schedule'))
    expect(said()).toEqual([
      'Assign to Agent',
      'Assign to Human',
      expect.stringContaining('Start this task on a clean context'),
      expect.stringContaining('Clear context: the agent will be sent /clear'),
      'YOLO Mode: Skip approval for sensitive commands',
      'YOLO Active: Agent will execute all commands without approval',
      'Set Schedule',
      'Set Schedule',
    ])
  })

  it('names the schedule and the completion trigger once they are set', async () => {
    const { el, opts } = await mount()
    opts.events.value = [{ id: 'e1', name: 'shipped' }]
    await nextTick()
    const tooltip = useTooltipStore()
    const shown = vi.spyOn(tooltip, 'show')
    await click($(el, 'task-schedule'))
    await click($(el, 'task-schedule-onetime'))
    await hover($(el, 'task-schedule'))
    await click($(el, 'task-schedule-repeated'))
    await hover($(el, 'task-schedule'))
    await hover($(el, 'task-completion'))
    opts.selectedEventId.value = 'e1'
    await nextTick()
    await hover($(el, 'task-completion'))
    expect(shown.mock.calls.map((c) => c[1])).toEqual([
      'Schedule Active',
      opts.cronSchedule.value,
      'Emit Event or Run Workflow on Completion',
      'Event Emitted on Completion',
    ])
  })
})

describe('the one button a phone picks the assignee with', () => {
  it('shows a robot for the agent and a person for a human, lit for neither', async () => {
    const { el, opts } = await mount()
    const shown = vi.spyOn(useTooltipStore(), 'show')
    const button = $(el, 'task-assignee-toggle')
    const robot = () => button.querySelector('svg rect') !== null
    const look = button.className
    expect(robot()).toBe(true)
    await hover(button)
    await click(button)
    expect(opts.assignee.value).toBe('human')
    expect(robot()).toBe(false)
    expect(button.className).toBe(look)
    expect($(el, 'task-yolo')).toBeNull()
    await hover(button)
    await click(button)
    expect(opts.assignee.value).toBe('agent')
    expect(robot()).toBe(true)
    expect($(el, 'task-yolo')).not.toBeNull()
    expect(shown.mock.calls.map((c) => c[1])).toEqual(['For the agent: switch to human', 'For a human: switch to agent'])
  })
})

describe('Escape in the menu of tasks to wait for', () => {
  it('closes the menu alone, never the page with the form in it', async () => {
    const { el } = await mount()
    const page = vi.fn()
    window.addEventListener('keydown', page)
    const escape = async (node, over = {}) => {
      node.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true, ...over }))
      await settle()
    }
    await click($(el, 'task-wait-for'))
    await escape($(el, 'pick'), { isComposing: true })
    expect($(el, 'pick')).not.toBeNull()
    page.mockClear()
    await escape($(el, 'pick'))
    expect($(el, 'pick')).toBeNull()
    expect(page).not.toHaveBeenCalled()
    expect(document.activeElement).toBe($(el, 'task-wait-for'))
    // Shut, it leaves the key to the page.
    await escape($(el, 'task-wait-for'))
    expect(page).toHaveBeenCalledTimes(1)
    window.removeEventListener('keydown', page)
  })
})

describe('voice input', () => {
  it('is drawn in each of its states, and writes into the text it was given', async () => {
    const { el, text } = await mount({ clearContextOffered: false })
    const mic = [...el.querySelectorAll('button')].find((b) => b.querySelector('svg path[d^="M19 11"]'))
    expect(mic.className).toContain('text-gray-500')
    await click(mic)
    expect(stt.toggle).toHaveBeenCalledTimes(1)
    expect(text.value).toBe('hello dictated')

    stt.recording.value = true
    await nextTick()
    expect(el.querySelector('.animate-pulse')).not.toBeNull()
    stt.recording.value = false
    stt.transcribing.value = true
    await nextTick()
    expect(el.querySelector('svg.animate-spin')).not.toBeNull()
    expect([...el.querySelectorAll('button')].some((b) => b.disabled)).toBe(true)
  })

  it('is left out where the browser has none', async () => {
    await mount()
    app.unmount()
    host.remove()
    const { el } = await mount()
    stt.supported.value = false
    await nextTick()
    expect([...el.querySelectorAll('button')].some((b) => b.querySelector('svg path[d^="M19 11"]'))).toBe(false)
  })
})

describe('the schedule menu', () => {
  it('shows a schedule the frequencies cannot say as saved, with no time to pick', async () => {
    const opts = useTaskOptions()
    opts.parseCronToUI('0 9 1 */3 *')
    const { el } = await mount({}, opts)
    await click($(el, 'task-schedule'))

    const preset = $(el, 'task-repeat-preset')
    expect(preset.value).toBe('saved')
    expect(preset.selectedOptions[0].textContent).toBe('As saved')
    expect($(el, 'task-repeat-time')).toBeNull()
    expect(el.textContent).toContain('0 9 1 */3 *')
  })

  it('offers no "As saved" frequency for a saved one-time schedule', async () => {
    const opts = useTaskOptions()
    opts.parseCronToUI('5 9 1 1 *')
    const { el } = await mount({}, opts)
    await click($(el, 'task-schedule'))
    await click($(el, 'task-schedule-repeated'))
    expect([...$(el, 'task-repeat-preset').options].map((o) => o.value)).not.toContain('saved')
  })

  it('edits the options it was given, from one-time to a custom set of days', async () => {
    const { el, opts } = await mount()
    await click($(el, 'task-schedule'))
    await click($(el, 'task-schedule-onetime'))
    expect($(el, 'task-onetime-date')).not.toBeNull()
    await click($(el, 'task-schedule-repeated'))
    await click($(el, 'task-schedule-none'))
    expect(opts.scheduleType.value).toBe('none')
    await click($(el, 'task-schedule-repeated'))
    const preset = $(el, 'task-repeat-preset')
    preset.value = 'custom'
    preset.dispatchEvent(new Event('change'))
    await settle()
    const days = [...el.querySelectorAll('button')].filter((b) => /^(Sun|Mon|Tue|Wed|Thu|Fri|Sat)$/.test(b.textContent.trim()))
    expect(days.length).toBe(7)
    await click(days[6])
    expect(opts.selectedDays.value).toContain(opts.daysOptions[6].value)
    expect(opts.scheduleType.value).toBe('repeated')
    await click(days[6])
    expect(opts.selectedDays.value).not.toContain(opts.daysOptions[6].value)
    expect(el.querySelector('input[type=time], input[type=datetime-local]')).toBeNull()
    const minute = $(el, 'task-repeat-time').querySelector('[data-test="clock-minute"]')
    minute.value = '30'
    minute.dispatchEvent(new Event('change'))
    await settle()
    expect(opts.repeatTime.value).toBe('09:30')
    await click($(el, 'task-schedule'))
    expect($(el, 'task-repeat-time')).toBeNull()
  })
})

describe('the completion menu', () => {
  it('is absent with nothing to run, and for a task being edited', async () => {
    const { el } = await mount()
    expect($(el, 'task-completion')).toBeNull()
    app.unmount()
    host.remove()
    const opts = useTaskOptions()
    opts.events.value = [{ id: 'e1', name: 'shipped' }]
    const edited = await mount({ isEditMode: true }, opts)
    expect($(edited.el, 'task-completion')).toBeNull()
  })

  it('offers a workflow with no start event as disabled, and picks one kind at a time', async () => {
    const opts = useTaskOptions()
    opts.workflows.value = [{ id: 'w1', name: 'release', startEventId: 'e1' }, { id: 'w2', name: 'draft' }]
    const { el } = await mount({}, opts)
    await click($(el, 'task-completion'))
    expect($(el, 'task-event')).not.toBeNull()
    await click($(el, 'task-completion-workflow'))
    const options = [...$(el, 'task-workflow').querySelectorAll('option')]
    expect(options.map((o) => [o.textContent.trim(), o.disabled])).toEqual([['None', false], ['release', false], ['draft (no start event)', true]])
    opts.selectedEventId.value = 'e1'
    await click($(el, 'task-completion-event'))
    expect(opts.selectedWorkflowId.value).toBe('')
    await click($(el, 'task-completion-workflow'))
    expect(opts.selectedEventId.value).toBe('')
    await click($(el, 'task-completion'))
    expect($(el, 'task-workflow')).toBeNull()
  })
})

describe('the files', () => {
  it('read what was chosen, and let the same file be chosen again', async () => {
    const { el, opts } = await mount()
    const input = $(el, 'task-file-input')
    Object.defineProperty(input, 'files', { value: [new File(['x'], 'x.txt', { type: 'text/plain' })], configurable: true })
    input.dispatchEvent(new Event('change'))
    await new Promise((r) => setTimeout(r, 30))
    expect(opts.attachments.value.map((a) => a.filename)).toEqual(['x.txt'])
    expect(input.value).toBe('')
    const open = vi.spyOn(input, 'click').mockImplementation(() => {})
    await click($(el, 'task-attach'))
    expect(open).toHaveBeenCalled()
  })
})

describe('the attachment chips', () => {
  it('draw nothing for no files, and name the one to take back', async () => {
    host = document.createElement('div')
    document.body.append(host)
    const removed = vi.fn()
    const files = ref([])
    app = createApp({ render: () => h(TaskAttachmentChips, { attachments: files.value, onRemove: removed }) })
    app.mount(host)
    expect(host.querySelector('[data-test="attachment-chip"]')).toBeNull()
    files.value = [{ filename: 'a' }, { filename: 'b' }]
    app.unmount()
    app = createApp({ render: () => h(TaskAttachmentChips, { attachments: files.value, onRemove: removed }) })
    app.mount(host)
    await click(host.querySelectorAll('[data-test="attachment-remove"]')[1])
    expect(removed).toHaveBeenCalledWith(1)
  })
})

describe('the tasks it waits for', () => {
  it('are picked, counted and taken away, and sent by id', async () => {
    const { el, opts } = await mount()
    const shown = vi.spyOn(useTooltipStore(), 'show')
    await hover($(el, 'task-wait-for'))
    await click($(el, 'task-wait-for'))
    expect(opts.blockerTaskIds()).toEqual([])
    await click($(el, 'pick'))
    await hover($(el, 'task-wait-for'))
    await click($(el, 'pick'))
    await hover($(el, 'task-wait-for'))
    expect(shown.mock.calls.map((c) => c[1])).toEqual(['Wait for other tasks', 'Waits for 1 task', 'Waits for 2 tasks'])
    expect($(el, 'pick').dataset.exclude).toBe('b0,b1')
    expect($(el, 'task-wait-count').textContent).toBe('2')
    expect(opts.blockerTaskIds()).toEqual(['b0', 'b1'])
    await click($(el, 'task-wait-remove'))
    expect(opts.blockerTaskIds()).toEqual(['b1'])
  })

  // At the foot of a phone's screen it lay under the keyboard and the Menu pill.
  it('are picked in a menu above their button, placed again as one is picked', async () => {
    const { el } = await mount()
    const rect = vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function () {
      const [left, top, width, height] = this.dataset.test === 'task-wait-for' ? [189, buttonTop, 28, 28] : [0, 0, 340, 300]
      return { left, top, width, height, right: left + width, bottom: top + height }
    })
    let buttonTop = 400
    await click($(el, 'task-wait-for'))
    const menu = $(el, 'task-wait-menu')
    expect(menu.style.position).toBe('fixed')
    expect(menu.style.top).toBe('auto')
    expect(menu.className).not.toMatch(/bottom-/)
    const before = menu.style.maxHeight
    buttonTop = 380
    await click($(el, 'pick'))
    expect(parseFloat(menu.style.maxHeight)).toBe(parseFloat(before) - 20)
    // Its button scrolled away takes the menu with it.
    buttonTop = -400
    document.body.dispatchEvent(new Event('scroll'))
    await settle()
    expect($(el, 'task-wait-menu')).toBeNull()
    rect.mockRestore()
  })

  it('stop at what the server takes, and are forgotten once sent', async () => {
    const { el, opts } = await mount()
    await click($(el, 'task-wait-for'))
    for (let i = 0; i < 20; i++) await click($(el, 'pick'))
    expect($(el, 'pick')).toBeNull()
    opts.addBlocker({ id: 'more' })
    expect(opts.blockerTaskIds()).toHaveLength(20)
    opts.reset()
    expect(opts.blockerTaskIds()).toEqual([])
  })

  it('are not offered for a repeating schedule or an edit, nor sent with one', async () => {
    const { el, opts } = await mount()
    opts.addBlocker({ id: 'b', title: 'B', status: 'ongoing' })
    opts.scheduleType.value = 'repeated'
    await settle()
    expect($(el, 'task-wait-for')).toBeNull()
    expect(opts.blockerTaskIds()).toEqual([])
    app.unmount()
    expect($((await mount({ isEditMode: true })).el, 'task-wait-for')).toBeNull()
  })

  it('close with a click outside, and as another menu opens', async () => {
    const { el } = await mount({}, undefined, clickOutside)
    await click($(el, 'task-wait-for'))
    await click($(el, 'task-schedule'))
    expect($(el, 'pick')).toBeNull()
    await click($(el, 'task-wait-for'))
    await click(document.body)
    expect($(el, 'pick')).toBeNull()
  })
})

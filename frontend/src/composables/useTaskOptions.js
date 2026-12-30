// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { computed, ref, watch } from 'vue'
import { isOneTime, nextRun, useCron } from './useCron'
import { MAX_BLOCKERS } from './useTaskBlockers'

/**
 * What a new task carries besides its words: who it is for, whether the agent
 * may run every command, whether it starts on a clean context, when it runs,
 * what it fires on completion, the agent's model and effort it runs on, and its
 * attachments. The New Task form and the
 * Pano's chat box both draw these as `TaskOptionsTools` and send them to
 * `createTask`, so a control means the same thing in both.
 */
export function useTaskOptions() {
  const { getNextRunLabel, daysOptions } = useCron()

  const assignee = ref('agent')
  const allowAllCommands = ref(false)
  const clearContext = ref(false)
  const cronSchedule = ref('')
  const attachments = ref([])
  // The { agent, model, effort } picked for this task alone, null until one
  // is: the running agent's own then apply. Never sent to the live agent.
  const agentChoice = ref(null)

  /** The pick the task is sent with: an agent's task's only. */
  const chosen = () => (assignee.value === 'agent' ? agentChoice.value : null)

  // What fires when the task completes: a single event, or a whole workflow.
  // Mutually exclusive by construction — picking one clears the other.
  const events = ref([])
  const workflows = ref([])
  const selectedEventId = ref('')
  const selectedWorkflowId = ref('')
  const completionKind = ref('event')

  const completionTriggerLabel = computed(() => {
    if (selectedWorkflowId.value) {
      const wf = workflows.value.find((w) => w.id === selectedWorkflowId.value)
      return `Runs workflow ${wf?.name ?? ''} on completion`
    }
    if (selectedEventId.value) return 'Event Emitted on Completion'
    return 'Emit Event or Run Workflow on Completion'
  })

  // The tasks it waits on: no agent is given it until they are completed.
  const blockers = ref([])

  function addBlocker(task) {
    if (blockers.value.length < MAX_BLOCKERS) blockers.value.push(task)
  }

  /** Their ids: none for a repeating schedule, which waits on nothing. */
  const blockerTaskIds = () => (scheduleType.value === 'repeated' ? [] : blockers.value.map((t) => t.id))

  // Scheduling state
  const scheduleType = ref('none')
  const oneTimeDate = ref('')
  const repeatPreset = ref('daily')
  const repeatTime = ref('09:00')
  const selectedDays = ref([1, 2, 3, 4, 5]) // Mon-Fri

  // The schedule of the task being edited, sent back as it was unless it is
  // changed: the pickers cannot say every schedule, and one written again is
  // a new schedule to the server, which re-arms a missed task.
  const saved = ref('')
  let savedDate = null
  let savedMissedAt = ''

  /** Whether "As saved" is a frequency to offer: a one-time line is not one. */
  const savedRepeats = computed(() => !!saved.value && !isOneTime(saved.value))

  const nextRunPreview = computed(() => {
    if (scheduleType.value === 'none' || !cronSchedule.value) return ''
    return getNextRunLabel(cronSchedule.value, cronSchedule.value === saved.value ? savedMissedAt : '')
  })

  function toggleDay(day) {
    const idx = selectedDays.value.indexOf(day)
    if (idx === -1) selectedDays.value.push(day)
    else if (selectedDays.value.length > 1) selectedDays.value.splice(idx, 1)
  }

  /** The workspace's own defaults, for a task that has not been touched yet. */
  function applyWorkspaceDefaults(workspace) {
    allowAllCommands.value = workspace?.allowAllCommands || false
    clearContext.value = workspace?.clearContextDefault || false
  }

  /** A stored time of day as the pickers hold it, or null when it is none. */
  function localTime(hour, min) {
    const now = new Date()
    const d = new Date(Date.UTC(now.getFullYear(), now.getMonth(), now.getDate(), hour, min))
    return Number.isNaN(d.getTime()) ? null : `${pad(d.getHours())}:${pad(d.getMinutes())}`
  }

  /**
   * Reads a saved task's schedule into the pickers, with when it was missed if
   * it was. One they cannot say is shown "As saved".
   */
  function parseCronToUI(cron, missedAt = '') {
    if (!cron) {
      scheduleType.value = 'none'
      saved.value = savedMissedAt = cronSchedule.value = ''
      savedDate = null
      return
    }
    const parts = cron.split(' ')
    saved.value = cron
    savedDate = null
    savedMissedAt = missedAt
    if (isOneTime(cron)) {
      scheduleType.value = 'onetime'
      // The run it missed, or else its next: the year is not in the line.
      const d = missedAt ? new Date(missedAt) : nextRun(cron)
      oneTimeDate.value = d
        ? `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`
        : ''
      savedDate = oneTimeDate.value
    } else {
      scheduleType.value = 'repeated'
      const [min, hour, dom, month, dow] = parts
      const presets = { '*/15 * * * *': '15min', '*/30 * * * *': '30min', '0 * * * *': 'hourly', '0 */2 * * *': '2hour' }
      if (presets[cron]) {
        repeatPreset.value = presets[cron]
      } else if (parts.length !== 5) {
        // One with a time zone, or that cannot be read.
        repeatPreset.value = 'saved'
      } else {
        const firstHour = Number(hour.split(',')[0])
        repeatTime.value = localTime(firstHour, Number(min)) || repeatTime.value

        if (dom === '*' && month === '*' && dow === '*') {
          const hoursArr = hour.split(',').map(Number)
          repeatPreset.value = hoursArr.length === 2 && Math.abs(hoursArr[1] - hoursArr[0]) === 12 ? '12hour' : 'daily'
        } else if (dom === '*' && month === '*') {
          const now = new Date()
          const days = dow.split(',').map(Number)
          // A range, step or day name is no list of buttons: they keep theirs.
          if (days.every(Number.isInteger)) {
            selectedDays.value = days.map((ud) => {
              const offset = ud - now.getUTCDay()
              return new Date(Date.UTC(now.getFullYear(), now.getMonth(), now.getDate() + offset, firstHour, Number(min))).getDay()
            })
          }
          repeatPreset.value = 'custom'
        } else {
          repeatPreset.value = 'monthly'
        }
        // What the preset would write is not what is saved.
        if (fromPreset() !== cron) repeatPreset.value = 'saved'
      }
    }
    cronSchedule.value = cron
  }

  const pad = (n) => String(n).padStart(2, '0')

  /** The cron line the frequency pickers say. */
  function fromPreset() {
    const [localHours, localMinutes] = repeatTime.value.split(':').map(Number)
    const d = new Date()
    d.setHours(localHours, localMinutes, 0, 0)
    const minutes = d.getUTCMinutes()
    const hours = d.getUTCHours()

    if (repeatPreset.value === 'saved') {
      return saved.value
    } else if (repeatPreset.value === '15min') {
      return '*/15 * * * *'
    } else if (repeatPreset.value === '30min') {
      return '*/30 * * * *'
    } else if (repeatPreset.value === 'hourly') {
      return '0 * * * *'
    } else if (repeatPreset.value === '2hour') {
      return '0 */2 * * *'
    } else if (repeatPreset.value === '12hour') {
      const h1 = d.getUTCHours()
      const tempD = new Date(d)
      tempD.setHours(tempD.getHours() + 12)
      const h2 = tempD.getUTCHours()
      const hoursStr = [h1, h2].sort((a, b) => a - b).join(',')
      return `${minutes} ${hoursStr} * * *`
    } else if (repeatPreset.value === 'daily') {
      return `${minutes} ${hours} * * *`
    } else if (repeatPreset.value === 'weekly') {
      return `${minutes} ${hours} * * ${d.getUTCDay()}`
    } else if (repeatPreset.value === 'monthly') {
      const dd = new Date()
      dd.setHours(localHours, localMinutes, 0, 0)
      dd.setDate(1)
      return `${minutes} ${hours} ${dd.getUTCDate()} * *`
    }
    // Custom: the chosen weekdays.
    const utcDays = new Set()
    selectedDays.value.forEach((day) => {
      const dd = new Date()
      dd.setHours(localHours, localMinutes, 0, 0)
      const currentDay = dd.getDay()
      dd.setDate(dd.getDate() + (day - currentDay))
      utcDays.add(dd.getUTCDay())
    })
    const days = [...utcDays].sort().join(',')
    return `${minutes} ${hours} * * ${days}`
  }

  watch([scheduleType, oneTimeDate, repeatPreset, repeatTime, selectedDays], () => {
    if (scheduleType.value === 'none') { cronSchedule.value = ''; return }

    if (scheduleType.value === 'onetime') {
      // Before the empty date: one that never comes, 31 February, has none to show.
      if (oneTimeDate.value === savedDate) { cronSchedule.value = saved.value; return }
      if (!oneTimeDate.value) { cronSchedule.value = ''; return }
      const d = new Date(oneTimeDate.value)
      const cron = `${d.getUTCMinutes()} ${d.getUTCHours()} ${d.getUTCDate()} ${d.getUTCMonth() + 1} *`
      // A missed task moved a year on writes the line it has, which the server
      // would keep as missed. `?` means the same and is a new schedule.
      cronSchedule.value = savedMissedAt && cron === saved.value ? cron.replace(/\*$/, '?') : cron
      return
    }

    cronSchedule.value = fromPreset()
  }, { deep: true })

  function processFiles(files) {
    for (let i = 0; i < files.length; i++) {
      const fn = files[i]
      const reader = new FileReader()
      reader.onload = (e) => {
        attachments.value.push({
          filename: fn.name,
          mimeType: fn.type || 'application/octet-stream',
          data: e.target.result.split(',')[1],
        })
      }
      reader.readAsDataURL(fn)
    }
  }

  /** Back to a task nobody has touched, as after one is sent. */
  function reset(workspace) {
    assignee.value = 'agent'
    attachments.value = []
    scheduleType.value = 'none'
    saved.value = savedMissedAt = ''
    savedDate = null
    selectedEventId.value = ''
    selectedWorkflowId.value = ''
    completionKind.value = 'event'
    agentChoice.value = null
    blockers.value = []
    applyWorkspaceDefaults(workspace)
  }

  return {
    assignee, allowAllCommands, clearContext, cronSchedule, attachments, agentChoice, chosen,
    events, workflows, selectedEventId, selectedWorkflowId, completionKind, completionTriggerLabel,
    blockers, addBlocker, blockerTaskIds,
    scheduleType, oneTimeDate, repeatPreset, repeatTime, selectedDays, daysOptions, nextRunPreview,
    saved, savedRepeats, toggleDay, parseCronToUI, applyWorkspaceDefaults, processFiles, reset,
  }
}

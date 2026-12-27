// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, beforeAll, afterAll, vi } from 'vitest'
import { isOneTime, useCron } from '../src/composables/useCron.js'
import { timeFormat } from '../src/composables/useTimeFormat.js'

const { formatCron } = useCron()

// Labels show the next run in the reader's zone, so the clock is pinned to the
// day `local` converts on, or a DST change between the two moves the hour.
const TODAY = Date.UTC(2026, 0, 15)
// On a 24-hour clock, the account's choice; a 12-hour one is tested below.
beforeAll(() => {
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(TODAY)
  timeFormat.value = '24h'
})
afterAll(() => {
  vi.useRealTimers()
  timeFormat.value = 'browser'
})

// The reader's own clock time of a UTC hour on TODAY, as the labels show it.
const local = (utcHour, utcMin = 0) => {
  const d = new Date(TODAY + (utcHour * 60 + utcMin) * 60000)
  return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`
}

// The task form's "Repeat" dropdown writes these crons (TaskFormView.vue),
// and the schedule page shows formatCron's label for them.
describe('formatCron labels every schedule the task form can create', () => {
  it('labels the presets it already knows', () => {
    expect(formatCron('*/15 * * * *')).toBe('Every 15m')
    expect(formatCron('*/30 * * * *')).toBe('Every 30m')
    expect(formatCron('0 * * * *')).toBe('Hourly')
    expect(formatCron('30 9 * * *')).toBe(`Daily at ${local(9, 30)}`)
  })

  it('labels "Bi-hourly" as every two hours, not daily', () => {
    expect(formatCron('0 */2 * * *')).toBe('Every 2h')
  })

  it('labels "Twice a day" as twice daily, not daily', () => {
    expect(formatCron('0 9,21 * * *')).toBe('Twice daily')
  })

  it('counts the runs of a schedule that runs more than twice a day', () => {
    expect(formatCron('0 0,8,16 * * *')).toBe('3× daily')
  })

  it('shows the cron itself rather than call anything else daily', () => {
    expect(formatCron('*/5 * * * *')).toBe('*/5 * * * *')
    expect(formatCron('30 * * * *')).toBe('30 * * * *')
    expect(formatCron('0 9-17 * * *')).toBe('0 9-17 * * *')
  })
})

describe('formatCron on a 12-hour clock', () => {
  it('shows the time with AM or PM', () => {
    timeFormat.value = '12h'
    const d = new Date(TODAY + 9.5 * 3600000)
    const want = `${String(d.getHours() % 12 || 12).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')} ${d.getHours() < 12 ? 'AM' : 'PM'}`
    expect(formatCron('30 9 * * *')).toBe(`Daily at ${want}`)
    timeFormat.value = '24h'
  })
})

// The server's rule (backend service/schedule's test holds the same list): a
// schedule runs once only when it names one minute of one date.
describe('one-time and repeating', () => {
  it.each([
    '30 14 25 4 *', '5 9 1 JAN *', '5 9 1 jan *', '05 09 01 04 *', '0 9 1 1 ?', '0 9 29 2 *',
  ])('%s runs once', (cron) => {
    expect(isOneTime(cron)).toBe(true)
    expect(formatCron(cron)).toBe('ONE-TIME')
  })

  it.each([
    '0 9 * 6 *', '0 9 1 * *', '0 9 * * MON', '0 9 1 */3 *', '0 9 1 1/3 *', '0 9 1 1,4,7,10 *', '0 9 1 1-3 *',
    '0 9 1 JAN-MAR *', '0 9 1 JAN,APR *', '0 9 */5 1 *', '0 9 1,15 1 *', '0 9 1-7 1 *', '0 9 ? 1 *',
    '0 9 1 1 MON', '0 9 1 1 1', '0 */2 1 1 *', '0 9,17 1 1 *', '*/15 9 1 1 *', '* 9 1 1 *', '0 * 1 1 *',
    'CRON_TZ=Europe/Paris 0 9 1 1 *', '0 9 1 1', '',
  ])('%s is not one-time', (cron) => {
    expect(isOneTime(cron)).toBe(false)
    expect(formatCron(cron)).not.toBe('ONE-TIME')
  })

  it.each([
    '0 9 1,15 * *', '0 9 */5 * *', '0 */2 1 * *', '0 9 * * */2', '0 9,17 * * 1',
  ])('%s is not said to be monthly or weekly', (cron) => {
    expect(formatCron(cron)).toBe(cron)
  })

  it('still says monthly and weekly of one time on one day', () => {
    expect(formatCron('0 9 1 * *')).toContain('Monthly (Day')
    expect(formatCron('0 9 * * 1')).toContain('Weekly (')
    expect(formatCron('0 9 * * MON')).toContain('Weekly (')
    expect(formatCron('0 9 * * 1-5')).toContain('Weekly at')
  })
})

describe('the next run of a schedule', () => {
  const { getNextRunLabel, getNextRunDateTime } = useCron()

  it('is when it was due, once a one-time task missed it', () => {
    for (const label of [getNextRunLabel, getNextRunDateTime]) {
      expect(label('0 9 1 3 *', '2025-03-01T09:00:00Z')).toMatch(/^Missed .*Mar/)
    }
  })

  it('sorts a missed task by when it was due, ahead of those still to run', () => {
    const { getNextRunDate } = useCron()
    const missed = getNextRunDate('0 9 1 3 *', '2025-03-01T09:00:00Z')

    expect(missed.toISOString()).toBe('2025-03-01T09:00:00.000Z')
    expect(missed.getTime()).toBeLessThan(getNextRunDate('0 * * * *').getTime())
  })

  it('says nothing for a schedule that cannot be read', () => {
    for (const label of [getNextRunLabel, getNextRunDateTime]) {
      expect(label('not a schedule')).toBe('')
      expect(label('')).toBe('')
    }
  })
})

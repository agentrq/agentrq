// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { CronExpressionParser } from 'cron-parser';
import { withClock } from './useTimeFormat';

const daysOptions = [
  { label: 'Sun', value: 0 }, { label: 'Mon', value: 1 }, { label: 'Tue', value: 2 },
  { label: 'Wed', value: 3 }, { label: 'Thu', value: 4 }, { label: 'Fri', value: 5 },
  { label: 'Sat', value: 6 }
];

const MONTHS = ['jan', 'feb', 'mar', 'apr', 'may', 'jun', 'jul', 'aug', 'sep', 'oct', 'nov', 'dec'];
const isNumber = (field) => /^\+?\d+$/.test(field);

/**
 * Whether a schedule runs once: it names one minute of one date, that is a
 * single minute, hour, day and month and any day of the week. The server's
 * rule, `schedule.OneTime`: the page must not call a schedule one-time that
 * the server repeats.
 */
export function isOneTime(cron) {
  const parts = (cron || '').trim().split(/\s+/);
  return parts.length === 5 && parts.slice(0, 3).every(isNumber)
    && (isNumber(parts[3]) || MONTHS.includes(parts[3].toLowerCase()))
    && (parts[4] === '*' || parts[4] === '?');
}

/** The schedule's next run, or null when it cannot be read. */
export function nextRun(cron) {
  try {
    return CronExpressionParser.parse(cron, { tz: 'UTC' }).next().toDate();
  } catch {
    return null;
  }
}

const dateAndTime = (date) => date.toLocaleString(undefined, withClock({ month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' }));

export function useCron() {
  function formatCron(cron) {
    if (!cron) return '';
    
    if (isOneTime(cron)) {
      return `ONE-TIME`;
    }
    const parts = cron.split(' ');

    const presets = {
      '0 * * * *': 'Hourly',
      '*/15 * * * *': 'Every 15m',
      '*/30 * * * *': 'Every 30m',
    };
    if (presets[cron]) return presets[cron];

    try {
      // To show the schedule in the user's local time, we parse the UTC cron 
      // and take the next execution's local day/time components.
      let interval;
      try {
        interval = CronExpressionParser.parse(cron, { tz: 'UTC' });
      } catch (e) {
        interval = CronExpressionParser.parse(cron);
      }
      const next = interval.next().toDate();
      const timeStr = next.toLocaleTimeString('en-US', withClock({ hour: '2-digit', minute: '2-digit' }));

      const [cMin, cHour, cDom, cMonth, cDow] = parts;
      // One time of day: "Weekly at" and "Monthly at" say no more.
      const once = isNumber(cMin) && isNumber(cHour);

      if (once && cDow !== '*' && !cDow.includes('/') && cDom === '*' && cMonth === '*') {
        // Weekly - tricky because 'next' only shows the VERY next one.
        // For a simple summary, we can still use the localized day of the week if it's a single day.
        if (!cDow.includes(',') && !cDow.includes('-')) {
          const localDay = daysOptions.find(o => o.value == next.getDay())?.label || '';
          return `Weekly (${localDay}) at ${timeStr}`;
        }
        return `Weekly at ${timeStr}`;
      }
      if (once && isNumber(cDom) && cMonth === '*' && cDow === '*') {
        return `Monthly (Day ${next.getDate()}) at ${timeStr}`;
      }
      if (cDom === '*' && cMonth === '*' && cDow === '*') {
        // Only a single hour is daily: the form's "Bi-hourly" is */2 and its
        // "Twice a day" is a pair like 9,21, and neither may read as daily.
        const plain = (f) => /^\d{1,2}$/.test(f);
        if (!plain(cMin)) return cron;
        const step = /^\*\/(\d+)$/.exec(cHour);
        if (step) return `Every ${step[1]}h`;
        const hours = cHour.split(',');
        if (!hours.every(plain)) return cron;
        if (hours.length === 1) return `Daily at ${timeStr}`;
        // The next-run line already shows the time, so this stays short
        // enough to sit beside the title on a phone.
        if (hours.length === 2) return 'Twice daily';
        return `${hours.length}× daily`;
      }
    } catch (e) {}

    return cron;
  }

  /** The next run's date and time, or when a missed task was due. */
  function getNextRunDateTime(cron, missedAt) {
    if (missedAt) return `Missed ${dateAndTime(new Date(missedAt))}`;
    if (!cron) return '';
    const next = nextRun(cron);
    // Localized, on the account's clock.
    return next ? dateAndTime(next) : '';
  }

  /** How long until the next run, or when a missed task was due. */
  function getNextRunLabel(cron, missedAt) {
    if (missedAt) return `Missed ${dateAndTime(new Date(missedAt))}`;
    if (!cron) return '';
    const next = nextRun(cron);
    return next ? formatRelativeTime(next) : '';
  }

  function formatRelativeTime(date) {
    const now = new Date();
    const diffMs = date.getTime() - now.getTime();
    const diffSec = Math.floor(diffMs / 1000);
    const diffMin = Math.floor(diffSec / 60);
    const diffHour = Math.floor(diffMin / 60);
    const diffDay = Math.floor(diffHour / 24);

    if (diffDay > 0) return `In ${diffDay} ${diffDay === 1 ? 'day' : 'days'}`;
    if (diffHour > 0) {
      const remainingMins = diffMin % 60;
      if (remainingMins > 0) return `In ${diffHour}h ${remainingMins}m`;
      return `In ${diffHour} ${diffHour === 1 ? 'hour' : 'hours'}`;
    }
    if (diffMin > 0) return `In ${diffMin} ${diffMin === 1 ? 'min' : 'mins'}`;
    return 'Soon'; 
  }

  /** What a schedule sorts by: its next run, or the run it missed. */
  function getNextRunDate(cron, missedAt) {
    if (missedAt) return new Date(missedAt);
    if (!cron) return new Date(8640000000000000); // Far future
    try {
      let interval;
      try {
        interval = CronExpressionParser.parse(cron, { tz: 'UTC' });
      } catch (e) {
        interval = CronExpressionParser.parse(cron);
      }
      return interval.next().toDate();
    } catch (e) {
      return new Date(8640000000000000); // Far future
    }
  }

  return {
    formatCron,
    getNextRunDate,
    getNextRunDateTime,
    getNextRunLabel,
    daysOptions
  };
}

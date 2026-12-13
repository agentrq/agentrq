// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

/**
 * Draw docker-pulls.csv (date,total,pulls) as SVG bar charts of pulls a day,
 * one for GitHub's light theme and one for its dark theme, which the README
 * picks between with <picture>. An image's own prefers-color-scheme follows
 * the OS, not GitHub's theme, so one SVG cannot do both. No dependencies: it
 * runs on a bare Actions runner.
 *
 *   node docker-pull-chart.mjs <csv> <out-prefix>   # writes <prefix>-light.svg, <prefix>-dark.svg
 */
import { readFileSync, writeFileSync } from 'node:fs'
import { pathToFileURL } from 'node:url'

const W = 800
const H = 260
const PAD = { top: 56, right: 16, bottom: 32, left: 56 }
const DAYS = 90

/** Rows of the CSV that carry a day's pulls, oldest first. */
export function parse(csv) {
  return csv
    .trim()
    .split('\n')
    .slice(1)
    .map((line) => line.split(','))
    .filter(([date, total]) => date && /^\d+$/.test(total))
    .map(([date, total, pulls]) => ({ date, total: Number(total), pulls: /^-?\d+$/.test(pulls ?? '') ? Number(pulls) : null }))
}

/** A round step giving about four gridlines up to max. */
export function niceStep(max) {
  const raw = Math.max(max, 1) / 4
  const pow = 10 ** Math.floor(Math.log10(raw))
  return [1, 2, 2.5, 5, 10].map((m) => m * pow).find((s) => s >= raw)
}

export const THEMES = {
  light: { bg: '#ffffff', t1: '#191919', t2: '#666666', grid: '#e7e7e7', base: '#c2c2c2', bar: '#257de0' },
  dark: { bg: '#0d1117', t1: '#efefef', t2: '#9c9c9c', grid: '#303030', base: '#474747', bar: '#338ced' },
}

const fmt = (n) => n.toLocaleString('en-US')
const esc = (s) => String(s).replace(/&/g, '&amp;').replace(/</g, '&lt;')

export function render(rows, theme = 'light') {
  const c = THEMES[theme]
  const days = rows.filter((r) => r.pulls !== null).slice(-DAYS)
  const last = rows.at(-1)
  const subtitle = last ? `agentrq/agentrq · ${fmt(last.total)} pulls in total by ${last.date}` : 'agentrq/agentrq'

  const style = `.bg{fill:${c.bg}}.t1{fill:${c.t1}}.t2{fill:${c.t2}}.grid{stroke:${c.grid}}.base{stroke:${c.base}}.bar{fill:${c.bar}}
    text{font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",Helvetica,Arial,sans-serif}`

  const out = [
    `<svg xmlns="http://www.w3.org/2000/svg" width="${W}" height="${H}" viewBox="0 0 ${W} ${H}" role="img" aria-label="Docker pulls per day">`,
    `<style>${style}</style>`,
    `<rect class="bg" width="${W}" height="${H}" rx="8"/>`,
    `<text class="t1" x="${PAD.left}" y="24" font-size="15" font-weight="600">Docker pulls per day</text>`,
    `<text class="t2" x="${PAD.left}" y="42" font-size="12">${esc(subtitle)}</text>`,
  ]

  const plotW = W - PAD.left - PAD.right
  const plotH = H - PAD.top - PAD.bottom
  const baseY = PAD.top + plotH

  if (days.length === 0) {
    const since = last ? `since ${last.date}` : 'from the first daily run'
    out.push(
      `<line class="base" x1="${PAD.left}" x2="${W - PAD.right}" y1="${baseY}" y2="${baseY}"/>`,
      `<text class="t2" x="${W / 2}" y="${PAD.top + plotH / 2}" font-size="13" text-anchor="middle">Collecting ${since}: the first day's count arrives with the next daily run.</text>`,
      '</svg>',
    )
    return out.join('\n') + '\n'
  }

  const max = Math.max(...days.map((d) => d.pulls), 1)
  const step = niceStep(max)
  const top = Math.ceil(max / step) * step
  const y = (v) => baseY - (Math.max(v, 0) / top) * plotH

  for (let v = step; v <= top; v += step) {
    out.push(
      `<line class="grid" x1="${PAD.left}" x2="${W - PAD.right}" y1="${y(v)}" y2="${y(v)}"/>`,
      `<text class="t2" x="${PAD.left - 8}" y="${y(v) + 4}" font-size="11" text-anchor="end">${fmt(v)}</text>`,
    )
  }

  const slot = plotW / Math.max(days.length, 14)
  const barW = Math.max(Math.min(slot - 2, 24), 1)
  const r = Math.min(4, barW / 2)
  days.forEach((d, i) => {
    const x = PAD.left + i * slot + (slot - barW) / 2
    const h = baseY - y(d.pulls)
    // Rounded at the data end, square on the baseline.
    const path = h > r
      ? `M${x},${baseY}V${baseY - h + r}a${r},${r} 0 0 1 ${r},${-r}h${barW - 2 * r}a${r},${r} 0 0 1 ${r},${r}V${baseY}Z`
      : `M${x},${baseY}v${-h}h${barW}v${h}Z`
    out.push(`<path class="bar" d="${path}"><title>${d.date}: ${fmt(d.pulls)} pulls</title></path>`)
  })

  out.push(`<line class="base" x1="${PAD.left}" x2="${W - PAD.right}" y1="${baseY}" y2="${baseY}"/>`)
  const first = days[0]
  const latest = days.at(-1)
  out.push(`<text class="t2" x="${PAD.left}" y="${baseY + 18}" font-size="11">${first.date}</text>`)
  if (days.length > 1) {
    const lx = PAD.left + (days.length - 1) * slot + slot / 2
    out.push(`<text class="t2" x="${Math.min(lx, W - PAD.right)}" y="${baseY + 18}" font-size="11" text-anchor="end">${latest.date}</text>`)
  }
  out.push(`<text class="t1" x="${W - PAD.right}" y="42" font-size="12" font-weight="600" text-anchor="end">${fmt(latest.pulls)} on ${latest.date}</text>`)
  out.push('</svg>')
  return out.join('\n') + '\n'
}

if (import.meta.url === pathToFileURL(process.argv[1] ?? '').href) {
  const [csv, prefix] = process.argv.slice(2)
  const rows = parse(readFileSync(csv, 'utf8'))
  for (const theme of Object.keys(THEMES)) writeFileSync(`${prefix}-${theme}.svg`, render(rows, theme))
}

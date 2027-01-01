// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { ref, unref, watch } from 'vue'

import { footerReportedAt } from './useAgentTurn'

/**
 * The answer a native agent is still writing, shown as it writes it.
 *
 * The server sends `agent.draft` frames for a task, at most every 150 ms: the
 * whole draft on a turn's first frame and every twentieth after, else what was
 * added from a byte offset. A frame that does not follow the draft held is
 * dropped, and the next whole one heals it. A task read mid-turn carries the
 * draft so far as `agentDraft`. The draft is never the reply: the stored
 * message is, and it takes the draft's place once it arrives.
 */

const encoder = new TextEncoder()

/** The UTF-8 length of some text: what the server's offsets count. */
export function draftBytes(text) {
  return encoder.encode(text).length
}

/** A draft from a whole snapshot: the task read's, or a whole frame's. */
function wholeDraft({ turn, text, thought }) {
  return { turn, text, bytes: draftBytes(text), thought: thought || '' }
}

/** The draft after one frame; null once the turn is done. */
export function applyDraftFrame(draft, frame) {
  if (frame.done) return null
  if (frame.full) return wholeDraft(frame)
  if (!draft || draft.turn !== frame.turn) return draft
  if (frame.offset !== draft.bytes) return { ...draft, thought: frame.thought || '' }
  return {
    turn: draft.turn,
    text: draft.text + frame.text,
    bytes: draft.bytes + draftBytes(frame.text),
    thought: frame.thought || '',
  }
}

const FENCE = /^ {0,3}(`{3,}|~{3,})/
// A line that may still belong to the block before a blank line: indented, a
// list item (a loose list is one list) or a link definition.
const CONTINUES = /^(\s|[-*+]\s|\d{1,9}[.)]\s|\[[^\]]+\]:)/

/**
 * Markdown cut into blocks where a blank line ends one for certain, keeping a
 * fenced block, a list and an indented continuation whole, so a draft
 * re-renders only its last block and still reads as the stored message will.
 */
export function draftBlocks(text) {
  const blocks = []
  let block = []
  let blank = 0
  let fence = ''
  for (const line of text.split('\n')) {
    if (!fence && line.trim() === '') {
      blank += 1
      continue
    }
    if (blank && block.length) {
      if (fence || CONTINUES.test(line)) block.push(...Array(blank).fill(''))
      else {
        blocks.push(block.join('\n'))
        block = []
      }
    }
    blank = 0
    const marker = line.match(FENCE)
    if (marker && !fence) fence = marker[1]
    else if (fence && line.trim().startsWith(fence) && /^[`~]+$/.test(line.trim())) fence = ''
    block.push(line)
  }
  if (block.length) blocks.push(block.join('\n'))
  return blocks
}

/**
 * The agent's message that stands for the draft: one written since the draft
 * began whose text starts with the draft's. The turn's reply always does, as
 * does the agent's own reply carrying the same text. Null when none has come,
 * and for a draft of no text yet, which any message would start with.
 */
export function draftReplacedBy(draft, messages) {
  const want = draft.text.trim()
  if (!want) return null
  // A second of slack: a time stored to the second still counts.
  const since = draft.turn - 1000
  const found = messages.findLast((m) => m.sender === 'agent'
    && new Date(m.createdAt).getTime() >= since
    && (m.text || '').trim().startsWith(want))
  return found ? found.id : null
}

/**
 * Whether the draft's turn has ended: a usage footer reported since its first
 * frame. Not the task's status, which an agent may set to completed before it
 * writes its answer: the draft is shown while it writes that answer too.
 */
export function draftEnded(draft, messages) {
  return messages.some((m) => (footerReportedAt(m) ?? -Infinity) >= draft.turn)
}

/** The id the draft is drawn under in the thread. */
export const DRAFT_ID = '__agent-draft__'

/**
 * The thread with the draft where its reply will land: after what was said,
 * before what is still waiting to be sent.
 */
export function withDraft(thread, draft) {
  if (!draft) return thread
  const at = thread.findIndex((m) => m._pending || m._queued)
  const end = at < 0 ? thread.length : at
  return [...thread.slice(0, end), { id: DRAFT_ID, sender: 'agent', _draft: true, text: draft.text }, ...thread.slice(end)]
}

/**
 * The draft of the task on screen, kept current from its frames.
 *
 * @param {import('vue').Ref<string>} taskId
 * @param {(fn: (event: object) => void) => void} onEvent  the event stream's, so no frame is collapsed into another
 */
export function useAgentDraft(taskId, onEvent) {
  const draft = ref(null)
  // Whether a frame has moved the draft on since the read was sent.
  let moved = false

  /** A task read is sent: from here on, a frame is newer than its answer. */
  function asked() {
    moved = false
  }

  /** Starts from a task read: its draft so far, or none. `kept`: not over a newer one. */
  function seed(snapshot, { kept = false } = {}) {
    if (kept && moved) return
    draft.value = snapshot ? wholeDraft(snapshot) : null
  }

  onEvent((event) => {
    if (event.type !== 'agent.draft' || event.payload.taskId !== unref(taskId)) return
    const next = applyDraftFrame(draft.value, event.payload)
    if (event.payload.done || next?.text !== draft.value?.text) moved = true
    draft.value = next
  })
  watch(() => unref(taskId), () => { draft.value = null })

  return { draft, seed, asked }
}

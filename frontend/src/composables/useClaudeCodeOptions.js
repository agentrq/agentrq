// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { computed, ref, watch } from 'vue'

import * as api from '../api'
import { CLAUDE_ACP_AGENT, CLAUDE_CODE_EFFORTS, claudeModelSteps } from './useAgentLaunch'

/**
 * The model and effort of Claude Code running in a workspace's terminal, for a
 * task's chip.
 *
 * Claude Code reports neither, so they are what its session was launched on or
 * last switched to, and a switch is typed into its terminal as /model or
 * /effort by the server: done once typed, with nothing to wait for. The models
 * are the launch picker's for Claude Code, its Default typed as `default`.
 */

/** What Claude Code's /model calls its default. */
export const CLAUDE_DEFAULT_MODEL = 'default'

/** Claude Code as the picker draws it here: in a terminal. */
export const CLAUDE_CODE_TERMINAL = Object.freeze({ id: 'claude-code', kind: 'terminal', name: 'Claude Code' })

/** A call's answer, or null for one that failed, however it failed. */
async function attempt(call) {
  try {
    return await call()
  } catch {
    return null
  }
}

/**
 * @param {object} deps
 * @param {() => object|null} deps.workspace the workspace, read live
 */
export function useClaudeCodeOptions({
  workspace,
  fetchSession = (...a) => api.fetchWorkspaceSession(...a),
  fetchModels = (...a) => api.fetchAcpModels(...a),
  selectModel = (...a) => api.setAgentModel(...a),
  selectEffort = (...a) => api.setAgentEffort(...a),
}) {
  // The running Claude Code's session, null for none.
  const session = ref(null)
  const reported = ref([])

  // Asked again when the workspace's agent connects or goes, which is when
  // its session changes; the answer to an older ask is dropped.
  let asked = 0
  watch(
    () => `${workspace()?.id ?? ''}\n${workspace()?.agentConnected === true}`,
    async () => {
      const ask = ++asked
      session.value = null
      reported.value = []
      const ws = workspace()
      if (!ws?.id || ws.agentConnected !== true) return
      const found = await attempt(() => fetchSession(ws.id))
      if (ask !== asked || found?.kind !== 'claude-code' || found.status !== 'running') return
      session.value = found
      const listed = await attempt(() => fetchModels(ws.id, found.machineId, CLAUDE_ACP_AGENT))
      if (ask === asked) reported.value = listed?.models ?? []
    },
    { immediate: true }
  )

  const available = computed(() => session.value !== null)
  const modelList = computed(() => claudeModelSteps(reported.value).map((m) => (m.id ? m : { ...m, id: CLAUDE_DEFAULT_MODEL })))
  // Only a level can be typed: Default is what a session launched on none shows.
  const effortList = computed(() => CLAUDE_CODE_EFFORTS.filter((e) => e.id))

  function option(field, list, fallback, send, failed) {
    const sending = ref(false)
    const error = ref('')
    const selectedId = computed(() => session.value?.[field] || fallback)
    const selectedName = computed(() => list.value.find((x) => x.id === selectedId.value)?.name || selectedId.value || 'Default')
    async function choose(id) {
      if (!session.value || sending.value || id === selectedId.value) return
      error.value = ''
      sending.value = true
      try {
        await send(workspace().id, id)
        session.value = { ...session.value, [field]: id }
      } catch (err) {
        error.value = err?.message || failed
      } finally {
        sending.value = false
      }
    }
    // Typed is done: Claude Code says nothing back to wait for.
    return { available, selectedId, selectedName, isPending: computed(() => false), sending, error, choose, expirePending() {} }
  }

  const models = option('model', modelList, CLAUDE_DEFAULT_MODEL, selectModel, 'Could not change the model')
  const efforts = { ...option('effort', effortList, '', selectEffort, 'Could not change the effort'), efforts: effortList }
  return { available, session, modelList, models, efforts }
}

/**
 * One of two pickers with the same shape, chosen live: `first` while
 * `useFirst` holds, else `second`. A chip's models or efforts, read from the
 * agent's own reports or from Claude Code's terminal.
 */
export function eitherOption(useFirst, first, second) {
  const pick = () => (useFirst.value ? first : second)
  const live = (key) => computed(() => pick()[key].value)
  return {
    available: live('available'),
    selectedId: live('selectedId'),
    selectedName: live('selectedName'),
    isPending: live('isPending'),
    sending: live('sending'),
    error: live('error'),
    choose: (id) => pick().choose(id),
    expirePending: () => pick().expirePending(),
  }
}

<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * An agent message's A2UI card, drawn from its root component. A card that
 * fails the check (an old or hand-edited row) shows the message's text,
 * which every A2UI reply carries for that reason.
 *
 * What the person enters stays in the card's own data model; a Button's
 * click is emitted as `action`, for the page to send. Once the card is
 * answered it is read-only, its chosen Button marked.
 *
 * A reply's card the agent updates in place is patched, never drawn again:
 * a value the agent left alone keeps what the person entered there, and
 * what it changed is marked for a moment.
 *
 * With `withText`, the message's text is drawn above the card unless the card
 * already shows it: a reply's text may hold what its card only asks about.
 */
import { computed, reactive, shallowRef, toRaw, watch, watchEffect } from 'vue'

import A2uiNode from './A2uiNode.vue'
import MarkdownBody from '../MarkdownBody.vue'
import { cardAnswer } from '../../a2ui/interact.js'
import { patchSurface } from '../../a2ui/live.js'
import { answerDataModel, cardShowsText, loadSurface, surfaceContext } from '../../a2ui/surface.js'

const props = defineProps({
  metadata: { type: Object, default: null },
  text: { type: String, default: '' },
  /** The message's attachments: a bucket link is drawn only when it is one of them. */
  attachments: { type: Array, default: () => [] },
  workspaceId: { type: String, default: '' },
  /** Nothing may be answered here: a closed workspace, a teammate's task, a question nobody waits for. */
  readOnly: Boolean,
  /** A click is on its way. */
  busy: Boolean,
  /** Draw the text above the card too, unless the card shows it. */
  withText: Boolean,
  /** The message's id, which tells its card from one alike. */
  cardId: { type: [String, Number], default: '' },
})
const emit = defineEmits(['action'])

const ui = reactive({ revision: 0, answered: null, readOnly: false, busy: false, pressed: null, changes: null, send: (action) => emit('action', action) })

// Loaded again only when the card itself changes: a task refreshed while the
// person types must not wipe what they entered.
const surface = shallowRef(null)
// The data model as the agent last left it, apart from the person's edits.
let agentModel = null
watch(
  () => JSON.stringify([props.metadata?.messages, answerDataModel(props.metadata), props.metadata?.type]),
  () => {
    const next = loadSurface(props.metadata, { interactive: true })
    // Only a reply's card is updated in place, until answered; an answered
    // card is drawn from what its answer sent.
    const changes = props.metadata?.type === 'a2ui' && !props.metadata.answered ? patchSurface(surface.value, agentModel, next) : null
    const changed = !changes || changes.paths.length || changes.ids.length
    if (!changes) surface.value = next
    else if (changed) ui.changes = changes
    if (changed) ui.revision++
    agentModel = next && structuredClone(toRaw(next.dataModel))
  },
  { immediate: true },
)

watchEffect(() => {
  ui.answered = cardAnswer(props.metadata)
  ui.readOnly = props.readOnly || !!ui.answered
  ui.busy = props.busy
  ui.cardId = props.cardId
})

const showText = computed(() => props.withText && !cardShowsText(surface.value, props.text))

const ctx = computed(() => surface.value && surfaceContext(surface.value, {
  locale: globalThis.navigator?.language,
  attachments: props.attachments,
  ui,
}))
</script>

<template>
  <div v-if="surface" class="a2ui-surface @container/a2ui min-w-0 max-w-full" data-test="a2ui-surface" :data-surface-id="surface.surfaceId"
       :data-answered="ui.answered ? 'true' : undefined">
    <MarkdownBody v-if="showText" :text="text" :workspace-id="workspaceId" class="mb-3" data-test="card-message-text" />
    <A2uiNode :id="surface.rootId" :ctx="ctx" />
  </div>
  <MarkdownBody v-else :text="text" :workspace-id="workspaceId" />
</template>

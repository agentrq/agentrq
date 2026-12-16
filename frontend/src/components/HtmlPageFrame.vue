<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * An HTML file, drawn in a sandbox it cannot reach out of (see
 * `drawers/htmlPage.js`). Its bytes are read here, from the signed-in route,
 * and posted in: the frame has no cookie to read them with.
 */
import { onBeforeUnmount, ref } from 'vue'
import { builtInFrameUrl, FRAME_SANDBOX, readFrameMessage } from '../composables/useDrawerFrame'
import { framedHtml } from '../drawers/htmlPage'

const props = defineProps({
  // The signed-in route to the file's bytes.
  src: { type: String, required: true },
})

const frame = ref(null)
const error = ref('')
const frameUrl = builtInFrameUrl('html')

const html = fetch(props.src).then((res) => {
  if (!res.ok) throw new Error(`HTML file fetch failed: ${res.status}`)
  return res.text()
})
html.catch(() => { error.value = 'Could not load this file.' })

async function onMessage(event) {
  if (readFrameMessage(event, frame.value?.contentWindow)?.type !== 'ready') return
  const target = event.source
  try {
    // The frame's origin is opaque, so no target origin can name it.
    target.postMessage({ type: 'draw', html: framedHtml(await html) }, '*')
  } catch {
    // Said above, in the frame's place.
  }
}

window.addEventListener('message', onMessage)
onBeforeUnmount(() => window.removeEventListener('message', onMessage))
</script>

<template>
  <p v-if="error" role="alert" class="flex items-center justify-center p-8 text-sm font-bold text-white">{{ error }}</p>
  <iframe v-else ref="frame" :sandbox="FRAME_SANDBOX" :src="frameUrl" referrerpolicy="no-referrer" title="HTML preview"
          class="block border-0 bg-white [color-scheme:light]"></iframe>
</template>

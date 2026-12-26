<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/** A short line of help, the rest of it behind "More". What it is of is described by `id`, the words alone. */
import { ref } from 'vue'

defineProps({
  help: { type: String, required: true },
  more: { type: String, default: '' },
  // What it is about, for "More about Port".
  label: { type: String, required: true },
  id: { type: String, default: undefined },
})
const open = ref(false)
</script>

<template>
  <p class="text-quiet text-pretty">
    <span :id="id">{{ help }}<template v-if="open"> {{ more }}</template></span>
    <!-- Taller under a finger than it looks. -->
    <template v-if="more">{{ ' ' }}<button type="button" data-test="help-more" :aria-expanded="open" :aria-label="`${open ? 'Less' : 'More'} about ${label}`" @click="open = !open"
      class="relative after:absolute after:-inset-x-3 after:-inset-y-3 font-medium text-ink underline underline-offset-2 rounded-sm outline-none focus-visible:ring-2 focus-visible:ring-gray-900/20 dark:focus-visible:ring-white/25">{{ open ? 'Less' : 'More' }}</button></template>
  </p>
</template>

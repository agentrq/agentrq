<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- The attachments and Pano files of an import, which the server fetches once
     the import is done: what it will do with them (`found`), and once that has
     begun, how far it is (`now`), with a button that stops it. Names and hosts
     come from the file, so they are shown as text. -->
<template>
  <div v-if="found.fetch || found.left.length || started" data-test="import-files" class="text-xs text-gray-600 dark:text-zinc-300 space-y-1.5 break-words">
    <p class="font-bold">Attachments and files of Pano docs:</p>
    <p v-if="!now && found.fetch" data-test="import-files-fetch">
      {{ plural(found.fetch) }} {{ found.fetch === 1 ? 'follows' : 'follow' }} once the import is done. This server fetches {{ found.fetch === 1 ? 'it' : 'them' }} from {{ inWords.format(found.from) }}.
    </p>
    <template v-if="started">
      <div :class="ACTION_ROW">
        <p data-test="import-files-now" class="min-w-0 flex-1" role="status">
          {{ now.in.toLocaleString('en-US') }} of {{ plural(all) }} {{ all === 1 ? 'is' : 'are' }} here{{ now.waiting ? '. The rest is being fetched, which may take hours. You can leave this page.' : '.' }}
        </p>
        <button v-if="now.waiting" type="button" data-test="import-files-stop" :disabled="stopping" :class="[CANCEL_BUTTON, ACTION_ROW_BUTTON]" @click="$emit('stop')">
          {{ stopping ? 'Stopping…' : 'Stop fetching' }}
        </button>
      </div>
      <div v-for="miss in now.missing" :key="`${miss.host} ${miss.why}`" data-test="import-files-missing">
        <p>{{ plural(miss.files) }} at {{ miss.host }} did not come, as {{ miss.why }}:</p>
        <ul class="list-disc pl-4 space-y-0.5 max-h-40 overflow-y-auto">
          <li v-for="(name, i) in miss.names" :key="i">{{ name }}</li>
          <li v-if="miss.files > miss.names.length">and {{ (miss.files - miss.names.length).toLocaleString('en-US') }} more</li>
        </ul>
      </div>
      <p v-if="now.missing.length && !now.waiting" data-test="import-files-again">
        To try these again, import the same file once more: only what is missing comes in.
      </p>
    </template>
    <div v-if="found.left.length" data-test="import-files-left">
      <p>These do not come along:</p>
      <ul class="list-disc pl-4 space-y-0.5">
        <li v-for="why in found.left" :key="why">{{ why }}</li>
      </ul>
    </div>
  </div>
</template>

<script setup>
import { computed } from 'vue'
import { ACTION_ROW, ACTION_ROW_BUTTON, CANCEL_BUTTON } from '../utils/formStyles'

const props = defineProps({
  found: { type: Object, default: () => ({ fetch: 0, from: [], left: [] }) },
  now: { type: Object, default: null },
  stopping: Boolean,
})
defineEmits(['stop'])

const all = computed(() => props.now.waiting + props.now.in + props.now.missing.reduce((n, m) => n + m.files, 0))
const started = computed(() => Boolean(props.now) && all.value > 0)

const inWords = new Intl.ListFormat('en', { type: 'conjunction' })
const plural = (n) => `${n.toLocaleString('en-US')} ${n === 1 ? 'file' : 'files'}`
</script>

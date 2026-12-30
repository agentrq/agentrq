<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- The texts of an import that agents may read by themselves, under what they
     are, each opening to the whole of it. As in ImportedWork, none is rendered,
     and characters nobody would see are written out. -->
<template>
  <div class="space-y-0.5">
    <details v-for="g in groups" :key="g.kind" data-test="import-texts" @toggle="shown[g.kind] ||= PAGE">
      <summary class="cursor-pointer">{{ g.kind }} ({{ g.items.length.toLocaleString('en-US') }})</summary>
      <div v-if="shown[g.kind]" class="pl-4 my-1">
        <ImportedWork :titles="g.items.slice(0, shown[g.kind]).map((t) => t.title)" :texts="g.items.map((t) => t.text ?? TOO_LONG)" />
        <button v-if="g.items.length > shown[g.kind]" type="button" class="underline" data-test="import-texts-more" @click="shown[g.kind] += PAGE">Show more</button>
      </div>
    </details>
  </div>
</template>

<script setup>
import { computed, reactive } from 'vue'
import ImportedWork from './ImportedWork.vue'

const props = defineProps({
  // { kind, title, text }, text null for one too long to come with the rest.
  texts: { type: Array, required: true },
})

// A file may name tens of thousands.
const PAGE = 100
const TOO_LONG = 'It is too long to be shown here. Import the file only if you trust whoever gave it to you.'

const groups = computed(() => {
  const by = new Map()
  for (const t of props.texts) {
    if (!by.has(t.kind)) by.set(t.kind, { kind: t.kind, items: [] })
    by.get(t.kind).items.push(t)
  }
  return [...by.values()]
})

const shown = reactive({})
</script>

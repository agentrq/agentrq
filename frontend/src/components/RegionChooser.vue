<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * A choice of one region, by id, with what choosing means: an account and its
 * data stay in the region they are made in. Picks none itself, so a hint is
 * passed in as the model rather than shown as the person's choice.
 */
import { computed } from 'vue'
import ChoiceCards from './ChoiceCards.vue'
import { HELP } from '../utils/formStyles'

const picked = defineModel({ type: String, default: '' })
const props = defineProps({
  // Region objects ({ id, name }) from readRegions in utils/regions.js.
  regions: { type: Array, required: true },
  legend: { type: String, default: 'Choose your region' },
  error: { type: String, default: '' },
  // What choosing means here; the sign-up's, unless another is given.
  help: { type: String, default: "Your account and its data stay in the region you choose. You can't move them to another one later." },
})

const options = computed(() => props.regions.map((r) => ({ value: r.id, label: r.name, test: `region-${r.id}` })))
</script>

<template>
  <div class="space-y-4">
    <ChoiceCards v-model="picked" :legend="legend" :options="options" :error="error" columns="" />
    <p :class="HELP">{{ help }}</p>
  </div>
</template>

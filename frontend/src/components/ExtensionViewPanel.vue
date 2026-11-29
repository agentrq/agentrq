<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <ModalShell show :title="view.title || view.owner" data-test="extension-view" @close="$emit('close')">
    <!-- Named, always. A panel that appeared from a right-click and does not
         say which extension drew it is one nobody can attribute or remove. -->
    <p data-test="extension-view-owner" class="-mt-2 text-[10px] font-bold uppercase tracking-wider text-gray-400 dark:text-zinc-500">
      {{ view.owner }} extension
    </p>
    <div class="flex flex-col gap-3">
      <ExtensionNode v-for="(node, i) in view.nodes" :key="i" :node="node" :values="values"
                     @action="$emit('action', $event)" @input="$emit('input', $event)"
                     @submit="$emit('submit', $event)" />
    </div>
    <template #footer>
      <button type="button" @click="$emit('close')" :class="SECONDARY_BUTTON">Close</button>
    </template>
  </ModalShell>
</template>

<script setup>
/**
 * What an extension drew.
 *
 * The spec reaching this component has already been through `normaliseView`:
 * every node type is known, every string is clamped, every tone is one of ours
 * and every href is either http(s) or absent. So this draws without checking,
 * and there is exactly one place where a spec can be refused.
 *
 * There is no `v-html` here and there will never be one. Extension text often
 * did not originate in the extension — it came from an issue title, a commit
 * message, a webhook payload — and interpolation is what keeps that from being
 * anybody's problem to remember.
 */
import ExtensionNode from './ExtensionNode.vue';
import ModalShell from './ModalShell.vue';
import { SECONDARY_BUTTON } from '../utils/formStyles';

defineProps({
  view: { type: Object, required: true },
  /** What the inputs in this view are holding — owned above, never per node. */
  values: { type: Object, default: () => ({}) },
});
defineEmits(['close', 'action', 'input', 'submit']);
</script>

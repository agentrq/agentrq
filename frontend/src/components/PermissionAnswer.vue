<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->
<template>
  <!-- A task's permission request on a board or a list: what will run beside the
       button that allows it. One that does not fit has no Allow here. -->
  <div class="flex flex-col gap-1.5 min-w-0 text-[10px] text-gray-500 dark:text-zinc-400">
    <p class="font-semibold break-words text-gray-700 dark:text-zinc-200" :data-test="`${name}-tool`">{{ input.tool }}</p>
    <pre v-if="main.text" :data-test="`${name}-input`" :class="CODE"><CodeText :text="main.text" /></pre>
    <pre v-if="args.text" :data-test="`${name}-args`" :class="CODE"><CodeText :text="args.text" /></pre>
    <p v-if="!whole" class="text-amber-700 dark:text-amber-500">{{ main.text || args.text ? 'This is not all of it. Open the task to read the rest.' : 'The agent did not send what it will do. Open the task to decide.' }}</p>
    <p v-if="input.agent" class="break-words">The agent's own words: {{ input.agent }}</p>
    <div v-settled="card?.id" class="flex flex-wrap gap-2 mt-1">
      <button v-if="whole" type="button" @click="$emit('allow')" :data-test="`${name}-allow`" :class="CHAT_PRIMARY_BUTTON">Allow</button>
      <button type="button" @click="$emit('deny')" :data-test="`${name}-deny`" :class="CHAT_DANGER_BUTTON">Deny</button>
      <slot>
        <button v-if="!whole" type="button" @click="$emit('open')" :data-test="`${name}-open`" data-not-an-answer :class="CHAT_SECONDARY_BUTTON">Open to review</button>
      </slot>
    </div>
  </div>
</template>

<script setup>
import { computed } from 'vue';
import CodeText from './CodeText';
import { pendingCard } from '../composables/usePendingPermission';
import { vSettled } from '../composables/useSettledAnswer';
import { cutInput, readToolInput } from '../composables/useToolInput';
import { CHAT_DANGER_BUTTON, CHAT_PRIMARY_BUTTON, CHAT_SECONDARY_BUTTON } from '../utils/formStyles';

// Lines of an input a card in a column has room for.
const ROWS = 4;
const CODE = 'font-mono bg-gray-50 text-gray-800 border border-gray-200 dark:bg-zinc-950 dark:text-zinc-300 dark:border-transparent p-2 rounded-sm whitespace-pre-wrap break-all';

const props = defineProps({
  task: { type: Object, required: true },
  // The place it is in, for its data-test names.
  name: { type: String, required: true },
});
defineEmits(['allow', 'deny', 'open']);

// The very card that answerPendingPermission answers.
const card = computed(() => pendingCard(props.task));
const input = computed(() => readToolInput(card.value?.metadata));
const main = computed(() => cutInput(input.value.main, ROWS));
const args = computed(() => cutInput(input.value.args, ROWS));
const whole = computed(() => input.value.whole && main.value.whole && args.value.whole);
</script>

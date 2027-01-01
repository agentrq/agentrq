<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->
<template>
  <!-- A task's permission request on a board or a list: what will run beside the
       button that allows it. One that does not fit has no Allow here. -->
  <!-- In a list, whose row names a tool with a short name: the answers at the end of its first line. -->
  <div v-if="named" class="min-w-0 flex flex-col gap-1.5 text-[11px] leading-4 text-gray-500 dark:text-zinc-400">
    <div class="flex items-start gap-2 min-w-0 pl-2 pr-1 rounded-md bg-gray-50 dark:bg-zinc-950 border border-gray-200 dark:border-zinc-800">
      <!-- Apart, so no line of a command reads as a setting beside it. -->
      <div class="flex-1 min-w-0 self-center flex flex-col gap-1 py-1 pointer-coarse:py-2.5 supports-[text-box:trim-both_cap_alphabetic]:gap-2.5 supports-[text-box:trim-both_cap_alphabetic]:py-2 pointer-coarse:supports-[text-box:trim-both_cap_alphabetic]:py-3.5">
        <p v-if="(main.text || args.text) && !fitsInRow(input.tool)" class="font-semibold break-words text-gray-700 dark:text-zinc-200 [text-box:trim-both_cap_alphabetic]" :data-test="`${name}-tool`">{{ input.tool }}</p>
        <pre v-if="main.text || !args.text" :class="LINES" class="text-gray-800 dark:text-zinc-300" :data-test="`${name}-input`"><CodeText v-if="main.text" :text="main.text" /><template v-else>{{ input.tool }}</template></pre>
        <pre v-if="args.text" :class="LINES" :data-test="`${name}-args`"><CodeText :text="args.text" /></pre>
      </div>
      <AnswerIcons :card="card?.id" :name="name" :allow="whole ? 'Allow' : ''" deny @allow="$emit('allow')" @deny="$emit('deny')" @open="$emit('open')" />
    </div>
    <p v-if="!whole" class="text-amber-700 dark:text-amber-500">{{ main.text || args.text ? 'This is not all of it. Open the task to read the rest.' : 'The agent did not send what it will do. Open the task to decide.' }}</p>
    <p v-if="input.agent" class="break-words">The agent's own words: {{ input.agent }}</p>
  </div>
  <div v-else class="flex flex-col gap-1.5 min-w-0 text-[10px] text-gray-500 dark:text-zinc-400">
    <p class="font-semibold break-words text-gray-700 dark:text-zinc-200" :data-test="`${name}-tool`">{{ input.tool }}</p>
    <pre v-if="main.text" :data-test="`${name}-input`" :class="CODE"><CodeText :text="main.text" /></pre>
    <pre v-if="args.text" :data-test="`${name}-args`" :class="CODE"><CodeText :text="args.text" /></pre>
    <p v-if="!whole" class="text-amber-700 dark:text-amber-500">{{ main.text || args.text ? 'This is not all of it. Open the task to read the rest.' : 'The agent did not send what it will do. Open the task to decide.' }}</p>
    <p v-if="input.agent" class="break-words">The agent's own words: {{ input.agent }}</p>
    <div v-settled="card?.id" class="flex flex-wrap gap-2 mt-1">
      <button v-if="whole" type="button" @click="$emit('allow')" :data-test="`${name}-allow`" :class="CHAT_PRIMARY_BUTTON">Allow</button>
      <button type="button" @click="$emit('deny')" :data-test="`${name}-deny`" :class="CHAT_DANGER_BUTTON">Deny</button>
      <button v-if="!whole" type="button" @click="$emit('open')" :data-test="`${name}-open`" data-not-an-answer :class="CHAT_SECONDARY_BUTTON">Open to review</button>
    </div>
  </div>
</template>

<script setup>
import { computed } from 'vue';
import AnswerIcons from './AnswerIcons.vue';
import CodeText from './CodeText';
import { pendingCard } from '../composables/usePendingPermission';
import { vSettled } from '../composables/useSettledAnswer';
import { cutInput, fitsInRow, readToolInput } from '../composables/useToolInput';
import { CHAT_DANGER_BUTTON, CHAT_PRIMARY_BUTTON, CHAT_SECONDARY_BUTTON } from '../utils/formStyles';

// Lines of an input a card in a column has room for.
const ROWS = 4;
const LINES = 'font-mono whitespace-pre-wrap break-all [text-box:trim-both_cap_alphabetic]';
const CODE = 'font-mono bg-gray-50 text-gray-800 border border-gray-200 dark:bg-zinc-950 dark:text-zinc-300 dark:border-transparent p-2 rounded-sm whitespace-pre-wrap break-all';

const props = defineProps({
  task: { type: Object, required: true },
  // In a list: the row above names the tool, unless its name is long.
  named: { type: Boolean, default: false },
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

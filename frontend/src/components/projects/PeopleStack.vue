<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- People on something at once, such as those working on a project's
     issues right now: overlapping 16px pictures, three at most, then "+N".
     Every one of them, with their workspace and agent when known, is in the
     tooltip and the label. Pointing or focusing shows the tooltip; on a
     phone a tap does, and the tap goes no further, so it never opens the
     row it sits on. Nothing is drawn for nobody. -->
<template>
  <span v-if="people.length" ref="root" tabindex="0" :aria-label="tip" data-test="people-stack"
        class="inline-flex items-center shrink-0 h-4 rounded-full outline-none focus-visible:ring-2 focus-visible:ring-gray-900/20 dark:focus-visible:ring-white/25"
        @mouseenter="show" @mouseleave="hide" @focus="show" @blur="hide"
        @pointerdown="pointer = $event.pointerType" @click="onClick">
    <span class="flex -space-x-1" aria-hidden="true">
      <OwnerAvatar v-for="(p, i) in shown" :key="p.owner?.userId || i" :owner="p.owner" size="sm" title="" />
    </span>
    <span v-if="more" class="pl-1 text-[10px] font-medium tabular-nums text-gray-500 dark:text-zinc-400 [text-box:trim-both_cap_alphabetic]"
          aria-hidden="true" data-test="people-more">+{{ more }}</span>
  </span>
</template>

<script setup>
import { computed, ref } from 'vue';
import OwnerAvatar from '../OwnerAvatar.vue';
import { useTooltipStore } from '../../stores/tooltipStore';

const MAX = 3;

const props = defineProps({
  // [{ owner, workspace?, agent? }]
  people: { type: Array, default: () => [] },
  // What they are doing, before their names in the tooltip.
  title: { type: String, default: 'Working on it now' },
  position: { type: String, default: 'top' },
});

const tooltip = useTooltipStore();
const root = ref(null);
const pointer = ref('');
const shown = computed(() => props.people.slice(0, MAX));
const more = computed(() => Math.max(0, props.people.length - MAX));
const nameOf = (p) => [p.owner?.name || p.owner?.email || 'Someone', p.workspace, p.agent].filter(Boolean).join(' · ');
const tip = computed(() => `${props.title}: ${props.people.map(nameOf).join(', ')}`);

const show = (e) => tooltip.show(e, tip.value, props.position);
const hide = () => tooltip.hide();
function onClick(e) {
  if (pointer.value !== 'touch') return;
  e.preventDefault();
  e.stopPropagation();
  if (tooltip.visible && tooltip.text === tip.value) hide();
  else show({ currentTarget: root.value });
}
</script>

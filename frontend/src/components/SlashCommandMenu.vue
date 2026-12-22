<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * The `/` menu's list, for a `useSlashCommands` menu: the agent's commands and
 * the workspace's skills. Keyboard-first — the caller hands its keydown to the
 * menu — and the pointer is a convenience. It keeps the highlighted row in
 * view as the arrow keys move it.
 */
import { nextTick, ref, watch } from 'vue'
import { ACCOUNT_ICON, WORKSPACE_ICON } from '../utils/icons'

const props = defineProps({
  menu: { type: Object, required: true },
  // What each entry is typed after: `/` for commands, `#` for presets.
  prefix: { type: String, default: '/' },
  label: { type: String, default: 'Commands and skills' },
})
const emit = defineEmits(['accept'])

const list = ref(null)

watch(() => props.menu.selected.value, (i) => {
  nextTick(() => list.value?.children?.[i]?.scrollIntoView?.({ block: 'nearest' }))
})
</script>

<template>
  <div v-if="menu.open.value" data-test="slash-menu"
       class="max-h-52 overflow-y-auto rounded-sm border border-gray-200 dark:border-zinc-700 bg-white dark:bg-zinc-800 shadow-sm custom-scrollbar">
    <ul ref="list" role="listbox" :aria-label="label">
      <li v-for="(command, i) in menu.matches.value" :key="command.name"
          role="option" :aria-selected="i === menu.selected.value"
          @mouseenter="menu.highlight(i)"
          @mousedown.prevent="emit('accept', command)"
          :class="i === menu.selected.value ? 'bg-gray-100 dark:bg-zinc-700/60' : ''"
          class="flex items-baseline gap-2 px-3 py-1.5 cursor-pointer transition-colors">
        <span class="text-[12px] font-bold text-gray-900 dark:text-zinc-100 shrink-0">{{ prefix }}{{ command.name }}</span>
        <span v-if="command.description"
              class="text-[11px] font-medium text-gray-500 dark:text-zinc-400 truncate">{{ command.description }}</span>
        <!-- The argument it expects, or that it is a skill, kept to the right
             so the name and what it does read as one line. -->
        <!-- A skill group's skill carries its group's icon, such as a team
             skill the team icon; a preset, where it is kept. -->
        <span v-if="command.input?.hint || command.hint || command.skill || command.scope"
              class="ml-auto pl-3 flex items-center gap-1 self-center text-[10px] font-medium text-gray-400 dark:text-zinc-500 shrink-0">
          <svg v-if="command.icon" data-test="skill-group-icon" role="img" :aria-label="command.iconLabel"
               class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5">
            <path stroke-linecap="round" stroke-linejoin="round" :d="command.icon" />
          </svg>
          <svg v-if="command.scope" :data-test="`preset-${command.scope}-icon`" role="img"
               :aria-label="command.scope === 'account' ? 'Account preset' : 'Workspace preset'"
               class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5">
            <title>{{ command.scope === 'account' ? 'Account preset' : 'Workspace preset' }}</title>
            <path stroke-linecap="round" stroke-linejoin="round" :d="command.scope === 'account' ? ACCOUNT_ICON : WORKSPACE_ICON" />
          </svg>{{ command.input?.hint || command.hint || (command.skill ? 'skill' : '') }}</span>
      </li>
    </ul>
  </div>
</template>

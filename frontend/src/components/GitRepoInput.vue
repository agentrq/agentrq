<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- A repository typed, or picked from those the account's connections can
     push to as it is typed, each with its host's mark. Picking one names its
     host too; a repository not listed can still be typed. -->
<template>
  <div ref="root" class="relative" @focusout="onFocusOut">
    <svg class="absolute left-3 top-1/2 -translate-y-1/2 w-4 h-4 text-gray-500 dark:text-zinc-400 pointer-events-none" data-test="git-sync-repo-host"
         :data-host="provider" fill="currentColor" viewBox="0 0 24 24" aria-hidden="true"><path :d="mark(provider)" /></svg>
    <input :id="id" :value="modelValue" :aria-describedby="describedBy" data-test="git-sync-repo" :class="[FIELD, 'pl-9']"
           role="combobox" aria-autocomplete="list" :aria-expanded="open" :aria-controls="listId"
           :aria-activedescendant="active >= 0 ? `${listId}-${active}` : undefined"
           :placeholder="placeholder" autocomplete="off" spellcheck="false"
           @input="onInput" @focus="open = true" @click="open = true" @keydown="onKeydown" />

    <div v-if="open" data-test="git-sync-repo-menu"
         class="absolute top-full left-0 right-0 mt-1 z-[130] bg-white dark:bg-zinc-900 border border-gray-200/80 dark:border-zinc-700/70 rounded-xl shadow-[0_12px_32px_-8px_rgba(0,0,0,0.18)] dark:shadow-[0_12px_32px_-8px_rgba(0,0,0,0.6)] p-1">
      <ul :id="listId" role="listbox" aria-label="Repositories" class="max-h-64 overflow-y-auto custom-scrollbar">
        <li v-for="(r, i) in shown" :id="`${listId}-${i}`" :key="`${r.provider}:${r.repo}`" role="option" :aria-selected="i === active"
            data-test="git-sync-repo-option" :data-provider="r.provider" :data-active="i === active"
            :class="i === active ? 'bg-gray-100 dark:bg-zinc-800' : ''"
            class="flex items-center gap-2 px-2 py-1.5 rounded-md text-xs font-medium text-gray-800 dark:text-zinc-100 cursor-pointer select-none"
            @mousedown.prevent="pick(r)" @mousemove="active = i">
          <svg class="w-3.5 h-3.5 shrink-0 text-gray-600 dark:text-zinc-300" fill="currentColor" viewBox="0 0 24 24" :aria-label="HOST_NAMES[r.provider]" role="img"><path :d="mark(r.provider)" /></svg>
          <span class="flex-1 min-w-0 truncate font-mono">{{ r.repo }}</span>
        </li>
      </ul>
      <p v-if="!shown.length" data-test="git-sync-repo-empty" class="px-2 py-1.5 text-[11px] text-gray-500 dark:text-zinc-400">{{ emptyText }}</p>
      <p v-else-if="more" data-test="git-sync-repo-more" class="px-2 pt-1.5 pb-1 text-[11px] text-gray-400 dark:text-zinc-500">
        {{ more }} more. Keep typing to narrow the list.
      </p>
    </div>
  </div>
</template>

<script setup>
import { computed, ref, useId, watch } from 'vue';

import { FIELD } from '../utils/formStyles';
import { GITHUB_MARK } from '../utils/githubConnect';
import { GITLAB_MARK } from '../utils/gitlabConnect';
import { stepIndex } from '../composables/usePicker';

const props = defineProps({
  modelValue: { type: String, default: '' },
  // The host the repository is on: 'github' or 'gitlab'.
  provider: { type: String, default: 'github' },
  // [{ provider, repo }] the account can push to; null while they load.
  repositories: { type: Array, default: null },
  // What the list says when none is listed, or none matches.
  hint: { type: String, default: '' },
  placeholder: { type: String, default: '' },
  id: { type: String, default: '' },
  describedBy: { type: String, default: '' },
});
const emit = defineEmits(['update:modelValue', 'pick']);

// A long list shows this many at a time, the closest first.
const SHOWN = 50;
const HOST_NAMES = { github: 'GitHub', gitlab: 'GitLab' };
const mark = (p) => (p === 'gitlab' ? GITLAB_MARK : GITHUB_MARK);

const root = ref(null);
const open = ref(false);
const active = ref(-1);
const listId = `${useId()}-repos`;

// Those holding what was typed, ignoring case; those starting with it first.
const matches = computed(() => {
  const q = props.modelValue.trim().toLowerCase();
  const all = props.repositories || [];
  if (!q) return all;
  const hits = all.filter((r) => r.repo.toLowerCase().includes(q));
  return [...hits.filter((r) => r.repo.toLowerCase().startsWith(q)), ...hits.filter((r) => !r.repo.toLowerCase().startsWith(q))];
});
const shown = computed(() => matches.value.slice(0, SHOWN));
const more = computed(() => matches.value.length - shown.value.length);

const emptyText = computed(() => {
  if (props.repositories === null) return 'Loading your repositories…';
  if (props.repositories.length && props.modelValue.trim()) return 'None of your repositories matches. A repository typed in full as owner/name works too.';
  return props.hint;
});

watch(shown, () => { active.value = -1; });

function onInput(e) {
  emit('update:modelValue', e.target.value.trim());
  open.value = true;
}

function pick(r) {
  emit('pick', r);
  open.value = false;
}

function onKeydown(e) {
  if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
    e.preventDefault();
    open.value = true;
    active.value = stepIndex(active.value, e.key === 'ArrowDown' ? 1 : -1, shown.value.length);
  } else if (e.key === 'Enter' && open.value && active.value >= 0) {
    e.preventDefault();
    pick(shown.value[active.value]);
  } else if (e.key === 'Escape' && open.value) {
    e.preventDefault();
    e.stopPropagation();
    open.value = false;
  }
}

// Focus leaving the field and its list closes the list.
function onFocusOut(e) {
  if (!root.value?.contains(e.relatedTarget)) open.value = false;
}
</script>

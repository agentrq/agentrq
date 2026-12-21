<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- The controls at the right of a team page's title, in a workspace's own
     order: the find-task hint, the task lists by status and the board, then
     analytics, skills and settings, the current one pressed. All for the team
     workspace in ?workspace=, or the whole team. Skills and settings only with
     a workspace: a team has none of its own. The slot is the row's end, where
     a workspace has New Task. -->
<template>
  <div class="flex items-center gap-2 shrink-0">
    <span class="hidden @min-[64rem]:flex items-center gap-1.5 mr-1 text-gray-400 dark:text-zinc-500 select-none">
      <kbd class="font-sans text-[9px] font-black uppercase tracking-widest border border-gray-200 dark:border-zinc-700 rounded px-1.5 py-[5px] [text-box:trim-both_cap_alphabetic] bg-white dark:bg-zinc-900">{{ findTaskHint.keys }}</kbd>
      <span class="text-[10px] font-medium">{{ findTaskHint.label }}</span>
    </span>

    <div class="relative flex items-center">
      <ToolbarIconButton data-test="team-actions-search" icon="search" label="Search Tasks" @click="openSearch" class="@min-[48rem]:hidden mr-1" />
      <ToolbarIconButton data-test="team-actions-filters" icon="filters" label="Filters" :pressed="showFilters" @click="showFilters = !showFilters" class="@min-[48rem]:hidden" />
      <TaskViewSwitcher data-test="team-actions-statuses" @navigate="showFilters = false"
           :class="showFilters ? 'absolute top-10 right-0 z-50 flex shadow-2xl border-gray-900 dark:border-white w-max' : 'hidden @min-[48rem]:flex items-center'" />
    </div>

    <ToolbarIconButton v-for="b in buttons" :key="b.id" :data-test="b.test" :icon="b.id" :label="b.title"
                       :pressed="b.id === current" @click="go(b.path)" />
    <ToolbarIconButton v-if="settingsTo" data-test="team-workspace-settings-link" icon="settings" label="Workspace Settings"
                       @click="router.push(settingsTo)" />
    <slot />
  </div>
</template>

<script setup>
import { computed, ref } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { teamWorkspaceList, teamWorkspaceSettings, useTeamMode } from '../useTeamMode';
import { useTeamStore } from '../teamStore';
import { shortcutHint, usesCommandKey } from '../../../src/composables/useKeyboardShortcuts';
import { usePlatformStore } from '../../../src/stores/platformStore';
import TaskViewSwitcher from '../../../src/components/TaskViewSwitcher.vue';
import ToolbarIconButton from '../../../src/components/ToolbarIconButton.vue';

defineProps({ current: { type: String, default: '' } });

const route = useRoute();
const router = useRouter();
const { link, teamId } = useTeamMode();
const store = useTeamStore();
const platformStore = usePlatformStore();
const findTaskHint = computed(() => shortcutHint('find-task', { mac: usesCommandKey(platformStore.$state) }));
const workspace = computed(() => (typeof route.query.workspace === 'string' ? route.query.workspace : ''));
const showFilters = ref(false);

const ALL = [
  { id: 'analytics', test: 'team-analytics', title: 'Analytics', path: '/analytics' },
  { id: 'skills', test: 'team-skills-link', title: 'Skills', path: '/skills' },
];
const buttons = computed(() => ALL.filter((b) => b.id !== 'skills' || workspace.value));
// The team workspace's settings, once one of its shares has made it one.
const settingsTo = computed(() => {
  const id = workspace.value && teamWorkspaceList(store.workspacesOf(teamId.value)).find((g) => g.name === workspace.value)?.teamWorkspaceId;
  return id ? teamWorkspaceSettings(teamId.value, id) : null;
});

function go(path) {
  router.push(link({ path, query: workspace.value ? { workspace: workspace.value } : {} }));
}

function openSearch() {
  window.dispatchEvent(new CustomEvent('open-command-palette'));
}
</script>

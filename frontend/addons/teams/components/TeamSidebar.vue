<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- The sidebar in team mode: the team's pages, then its workspaces.
     Members' shared workspaces of the same name are one team workspace, shown
     with each owner's avatar. The same rows and classes as the Me sidebar, so
     the two read as one app. -->
<template>
  <div class="space-y-0.5" data-test="team-sidebar">
    <div v-if="expanded" class="p-2">
      <span class="text-[11px] font-medium text-gray-500 dark:text-zinc-400">Team</span>
    </div>

    <router-link v-for="item in shownItems" :key="item.label" :to="link(item.to)"
                 @mouseenter="showTooltip($event, item.label)" @mouseleave="hideTooltip"
                 class="items-center gap-2.5 px-2 py-1.5 text-xs transition-all duration-150 rounded-md"
                 :class="['flex', expanded ? '' : 'justify-center', rowClass(item.active())]">
      <svg class="w-4 h-4 shrink-0" fill="none" :viewBox="item.grid ? `0 0 ${item.grid} ${item.grid}` : '0 0 24 24'" stroke="currentColor" :stroke-width="item.grid ? 1 : 1.5">
        <path :transform="item.transform" stroke-linecap="round" stroke-linejoin="round" :d="item.icon" />
      </svg>
      <span v-if="expanded">{{ item.label }}</span>
    </router-link>

    <template v-if="expanded">
      <div class="p-2">
        <span class="text-[11px] font-medium text-gray-500 dark:text-zinc-400">Workspaces</span>
      </div>
      <p v-if="loaded && workspaces.length === 0" data-test="team-sidebar-empty" class="px-2 py-1 text-[11px] text-gray-400 dark:text-zinc-500">
        Nothing shared yet.
      </p>
      <div v-for="g in workspaces" :key="g.name" class="relative group/row">
        <router-link :to="link({ path: tasksPage, query: { workspace: g.name } })"
                     data-test="team-workspace"
                     @mouseenter="showTooltip($event, g.name)" @mouseleave="hideTooltip"
                     class="flex items-center gap-2.5 pl-2 py-1.5 text-xs transition-all duration-150 rounded-md"
                     :class="[rowClass(route.query.workspace === g.name || settingsOf(g)), g.teamWorkspaceId ? 'pr-7' : 'pr-2']">
          <span class="truncate flex-1">{{ g.name }}</span>
          <span class="flex -space-x-1 shrink-0">
            <OwnerAvatar v-for="o in g.owners.slice(0, 3)" :key="o.userId ?? o.id" :owner="o" />
            <span v-if="g.owners.length > 3" class="text-[9px] text-gray-400 dark:text-zinc-500 pl-1.5">+{{ g.owners.length - 3 }}</span>
          </span>
        </router-link>
        <!-- Its settings. Always there on a touch screen; on a pointer, on
             hover or focus, as a Me workspace's actions are. -->
        <router-link v-if="g.teamWorkspaceId" :to="teamWorkspaceSettings(teamId, g.teamWorkspaceId)"
                     data-test="team-workspace-settings" :aria-label="`${g.name} settings`" title="Settings"
                     class="absolute right-1 top-1/2 -translate-y-1/2 p-0.5 rounded text-gray-400 dark:text-zinc-500 hover:text-gray-900 dark:hover:text-zinc-50 hover:bg-gray-300/60 dark:hover:bg-zinc-600 opacity-100 md:opacity-0 md:group-hover/row:opacity-100 focus:opacity-100">
          <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.75" aria-hidden="true">
            <path stroke-linecap="round" stroke-linejoin="round" :d="COG" />
          </svg>
        </router-link>
      </div>
    </template>
  </div>
</template>

<script setup>
import { computed, watch } from 'vue';
import { useRoute } from 'vue-router';
import { useTeamStore } from '../teamStore';
import { lostTeam, mePath, teamWorkspaceList, teamWorkspaceSettings, useTeamMode } from '../useTeamMode';
import { useTasksPage } from '../../../src/composables/useTaskView';
import OwnerAvatar from '../../../src/components/OwnerAvatar.vue';
import { useAddOns } from '../../../src/addOnRegistry';
import { teamSections } from '../registry';

defineProps({
  expanded: { type: Boolean, default: true },
  showTooltip: { type: Function, default: () => {} },
  hideTooltip: { type: Function, default: () => {} },
});

const route = useRoute();
const store = useTeamStore();
const { teamId, link, leaveTeam } = useTeamMode();
const addOns = useAddOns();
const { tasksPage } = useTasksPage();

const rowClass = (active) => (active
  ? 'bg-gray-200 dark:bg-zinc-800 text-black dark:text-white'
  : 'text-gray-500 dark:text-zinc-400 hover:bg-gray-200 dark:hover:bg-zinc-700 hover:text-gray-900 dark:hover:text-zinc-50');

// The page on screen, as its path reads without the team.
const page = () => mePath(route.path);
// Whether the page on screen is the team workspace's settings.
const settingsOf = (g) => !!g.teamWorkspaceId && page().startsWith(`/team-workspaces/${encodeURIComponent(g.teamWorkspaceId)}/`);
const COG = 'M10.325 4.317c.426-1.756 2.924-1.756 3.35 0a1.724 1.724 0 002.573 1.066c1.543-.94 3.31.826 2.37 2.37a1.724 1.724 0 001.065 2.572c1.756.426 1.756 2.924 0 3.35a1.724 1.724 0 00-1.066 2.573c.94 1.543-.826 3.31-2.37 2.37a1.724 1.724 0 00-2.572 1.065c-.426 1.756-2.924 1.756-3.35 0a1.724 1.724 0 00-2.573-1.066c-1.543.94-3.31-.826-2.37-2.37a1.724 1.724 0 00-1.065-2.572c-1.756-.426-1.756-2.924 0-3.35a1.724 1.724 0 001.066-2.573c-.94-1.543.826-3.31 2.37-2.37.996.608 2.296.07 2.572-1.065z M15 12a3 3 0 11-6 0 3 3 0 016 0z';

const items = [
  // The board is the tasks page's other view, reached from its header.
  { label: 'Tasks', to: '/tasks/active', icon: 'M4 5a1 1 0 011-1h3a1 1 0 011 1v14a1 1 0 01-1 1H5a1 1 0 01-1-1V5zM15 5a1 1 0 011-1h3a1 1 0 011 1v9a1 1 0 01-1 1h-3a1 1 0 01-1-1V5z', active: () => (page().startsWith('/tasks/') || page().startsWith('/kanban')) && !route.query.workspace },
  { label: 'Pano', to: '/pano', transform: 'rotate(-5 12 12)', icon: 'M5 4h14a1 1 0 0 1 1 1v10l-5 5H5a1 1 0 0 1-1-1V5a1 1 0 0 1 1-1zM20 15h-4a1 1 0 0 0-1 1v4', active: () => page().startsWith('/pano') },
];

// Pano, then Tasks, in the Me sidebar's order (its Workspaces has no team
// page); the add-ons' sections that are on after Tasks, each lit on any of its pages.
const shownItems = computed(() => [
  items[1],
  { ...items[0], to: tasksPage.value },
  ...teamSections(addOns.value).filter((s) => s.nav).map((s) => ({ ...s.nav, active: () => s.pattern.test(page()) })),
]);

const loaded = computed(() => teamId.value in store.workspacesByTeam);
const workspaces = computed(() => teamWorkspaceList(store.workspacesOf(teamId.value)));

watch(teamId, async (id) => {
  if (!id) return;
  try {
    await store.loadWorkspaces(id);
  } catch (err) {
    // Removed from the team, or it is gone: back to Me, saying so (§9).
    if (lostTeam(err)) leaveTeam();
  }
}, { immediate: true });
</script>

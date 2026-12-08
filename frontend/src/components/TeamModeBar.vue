<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- A sticky footer under every page in team mode: whose work this is, so
     nobody mistakes a teammate's workspace for their own. The team's name
     renames it in place. Right after joining (?joined=1), once, the offer to
     share yours. On a phone it stays at the top: the bottom is the Menu pill's. -->
<template>
  <div data-test="team-mode-bar" class="shrink-0 z-10 flex flex-col order-first md:order-none md:sticky md:bottom-0 page-surface">
    <div class="flex items-center gap-2 px-4 py-1.5 text-[11px] text-gray-600 dark:text-zinc-300 border-b md:border-b-0 md:border-t md:order-last border-gray-100 dark:border-zinc-800">
      <span class="flex items-center gap-1 min-w-0">
        <span class="shrink-0">Viewing</span>
        <span class="min-w-0 flex font-semibold text-gray-900 dark:text-white"><TeamNameEditor :team="team" :fallback="name" input-class="text-[11px] h-5" /></span>
        <!-- An edition's editable team section is its members' to change. -->
        <span v-if="!editable" class="shrink-0" data-test="team-bar-read-only">(read-only)</span>
      </span>
      <router-link :to="teamSettings(teamId)" data-test="team-bar-manage" class="ml-auto shrink-0 font-semibold text-gray-500 dark:text-zinc-400 hover:text-gray-900 dark:hover:text-white">Manage</router-link>
      <router-link :to="backToMe" @click="rememberTeam('')" class="shrink-0 font-semibold text-gray-500 dark:text-zinc-400 hover:text-gray-900 dark:hover:text-white">Back to Me</router-link>
    </div>
    <div v-if="joined" data-test="joined-banner" class="flex items-center gap-3 px-4 py-2 text-[12px] bg-gray-50 dark:bg-zinc-900 text-gray-800 dark:text-zinc-100 border-b md:border-b-0 md:border-t border-gray-100 dark:border-zinc-800">
      <span class="flex-1 min-w-0">You joined <span class="font-semibold">{{ team?.name || name }}</span>. Share your workspaces?</span>
      <router-link :to="shareLink" class="shrink-0 font-bold underline">Share</router-link>
      <button type="button" @click="dismiss" aria-label="Dismiss" class="shrink-0 text-gray-500 hover:text-gray-900 dark:hover:text-white">
        <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5"><path stroke-linecap="round" stroke-linejoin="round" d="M6 18L18 6M6 6l12 12" /></svg>
      </button>
    </div>
  </div>
</template>

<script setup>
import { computed } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { rememberTeam } from '../stores/teamStore';
import { mePath, switchTarget, teamSettings, useTeamMode } from '../composables/useTeamMode';
import { useWorkspaceStore } from '../stores/workspaceStore';
import TeamNameEditor from './TeamNameEditor.vue';
import { teamSectionAt } from '../edition';

defineProps({ name: { type: String, default: 'Team' } });

const route = useRoute();
const router = useRouter();
const { team, teamId } = useTeamMode();
const joined = computed(() => route.query.joined === '1');
// The pages of an editable team section, which are not read-only.
const editable = computed(() => !!teamSectionAt(mePath(route.path))?.editable);
const workspaces = useWorkspaceStore();

// Me, on the page matching this one, as the switch's Me does.
const backToMe = computed(() => switchTarget(route, '', { mine: workspaces.workspaces }));

// The welcome's offer: the team's settings on your workspaces, which leaves
// the welcome behind.
const shareLink = computed(() => teamSettings(teamId.value, 'workspaces'));

function dismiss() {
  const { joined: _shown, ...query } = route.query;
  return router.replace({ path: route.path, query });
}
</script>

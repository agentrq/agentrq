<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- A team workspace's settings, laid out like a workspace's: General, its
     mission and self-learning strategy; Skills, the ones it owns; and Git
     Sync, where they are pushed, offered once an admin has set up GitHub or
     GitLab. Any member
     changes them. The tab is the route's ?tab=, so a link opens one. -->
<template>
  <div class="flex flex-col h-full w-full min-w-0 bg-transparent overflow-y-auto custom-scrollbar" data-test="team-workspace-settings">
    <div class="w-full px-4 py-2 mb-6 shrink-0 flex flex-col min-w-0">
      <h1 data-test="tw-settings-name" class="text-lg md:text-2xl font-black text-gray-800 dark:text-zinc-200 leading-tight truncate">{{ current?.name || 'Team workspace' }}</h1>
      <p class="text-xs text-gray-500 dark:text-zinc-400 mt-0.5">Team workspace settings{{ team?.name ? ` · ${team.name}` : '' }}</p>
    </div>

    <div class="flex-1 px-4 pb-20 min-w-0">
      <div class="w-full min-w-0 flex flex-col md:flex-row gap-8">
        <div class="w-full md:w-48 shrink-0">
          <SettingsTabs :model-value="tab" :tabs="tabs" label="Team workspace settings" @update:model-value="select" />
        </div>

        <div class="flex-1 min-w-0">
          <div role="tabpanel" :aria-labelledby="`settings-tab-${tab}`" class="bg-white dark:bg-zinc-900 border border-gray-100 dark:border-zinc-800 rounded-sm shadow-sm overflow-hidden min-h-[500px] p-4 sm:p-8">
            <section v-if="tab === 'general'" class="space-y-5">
              <div class="space-y-1">
                <h3 class="text-[10px] font-bold text-gray-400 dark:text-zinc-500 uppercase tracking-widest ml-1">General</h3>
                <p class="text-[11px] text-gray-500 dark:text-zinc-400 font-medium ml-1">The mission and self-learning strategy this team workspace gives the agents of the workspaces shared into it.</p>
              </div>
              <TeamWorkspaceTexts :team-id="teamId" :team-workspace-id="teamWorkspaceId" />
            </section>
            <section v-else-if="tab === 'skills'" class="space-y-5">
              <div class="space-y-1">
                <h3 class="text-[10px] font-bold text-gray-400 dark:text-zinc-500 uppercase tracking-widest ml-1">Skills</h3>
                <p class="text-[11px] text-gray-500 dark:text-zinc-400 font-medium ml-1">The skills this team workspace owns. Any member changes them, and every workspace shared into it gets them unless its owner opts it out.</p>
              </div>
              <TeamWorkspaceSkills :team-workspace-id="teamWorkspaceId" />
            </section>
            <TeamWorkspaceGitSync v-else-if="tab === 'git'" :team-id="teamId" :team-workspace-id="teamWorkspaceId" />
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { computed, ref, watch } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { useTeamStore } from '../stores/teamStore';
import { lostTeam, teamWorkspaceSettings, useTeamMode } from '../composables/useTeamMode';
import { teamWorkspacesOf } from '../composables/useTeamTexts';
import { gitHosts } from '../composables/useGitHosts';
import SettingsTabs from '../components/SettingsTabs.vue';
import TeamWorkspaceSkills from '../components/TeamWorkspaceSkills.vue';
import TeamWorkspaceTexts from '../components/TeamWorkspaceTexts.vue';
import TeamWorkspaceGitSync from '../components/TeamWorkspaceGitSync.vue';

const GENERAL = { id: 'general', label: 'General', icon: 'M10.325 4.317c.426-1.756 2.924-1.756 3.35 0a1.724 1.724 0 002.573 1.066c1.543-.94 3.31.826 2.37 2.37a1.724 1.724 0 001.065 2.572c1.756.426 1.756 2.924 0 3.35a1.724 1.724 0 00-1.066 2.573c.94 1.543-.826 3.31-2.37 2.37a1.724 1.724 0 00-2.572 1.065c-.426 1.756-2.924 1.756-3.35 0a1.724 1.724 0 00-2.573-1.066c-1.543.94-3.31-.826-2.37-2.37a1.724 1.724 0 00-1.065-2.572c-1.756-.426-1.756-2.924 0-3.35a1.724 1.724 0 001.066-2.573c-.94-1.543.826-3.31 2.37-2.37.996.608 2.296.07 2.572-1.065z M15 12a3 3 0 11-6 0 3 3 0 016 0z' };
const SKILLS = { id: 'skills', label: 'Skills', icon: 'M12 11.5v9M12 11.5c-2-1.3-4.5-2-7.5-2V19c3 0 5.5.7 7.5 2M12 11.5c2-1.3 4.5-2 7.5-2V19c-3 0-5.5.7-7.5 2M15.5 1.5c.3 1.6 1.4 2.7 3 3-1.6.3-2.7 1.4-3 3-.3-1.6-1.4-2.7-3-3 1.6-.3 2.7-1.4 3-3zM8 3.5c.2.9.6 1.3 1.5 1.5-.9.2-1.3.6-1.5 1.5-.2-.9-.6-1.3-1.5-1.5.9-.2 1.3-.6 1.5-1.5z' };
const GIT = { id: 'git', label: 'Git Sync', icon: 'M6 3v12M18 9a3 3 0 100-6 3 3 0 000 6zM6 21a3 3 0 100-6 3 3 0 000 6zM18 9a9 9 0 01-9 9' };

const route = useRoute();
const router = useRouter();
const store = useTeamStore();
const { teamId, team, leaveTeam } = useTeamMode();

const teamWorkspaceId = computed(() => String(route.params.teamWorkspaceId));
const current = computed(() => teamWorkspacesOf(store.workspacesOf(teamId.value)).find((tw) => String(tw.id) === teamWorkspaceId.value));

// Git Sync is offered only once an admin has set up GitHub or GitLab.
const canGitSync = ref(false);
gitHosts().then((h) => { canGitSync.value = h.github || h.gitlab; });
const tabs = computed(() => (canGitSync.value ? [GENERAL, SKILLS, GIT] : [GENERAL, SKILLS]));
const tab = computed(() => tabs.value.find((t) => t.id === route.query.tab)?.id || 'general');
const select = (id) => router.replace(teamWorkspaceSettings(teamId.value, teamWorkspaceId.value, id));

watch(teamId, async (id) => {
  try {
    await store.loadWorkspaces(id);
  } catch (err) {
    // Removed from the team, or it is gone: back to Me.
    if (lostTeam(err)) leaveTeam();
  }
}, { immediate: true });
</script>

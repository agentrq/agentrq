<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->
<!-- A team workspace's Git Sync: its skills, set by any member from the
     team's version, pushed with their own connection. Core's team code's
     target for the Git Sync tab, as an add-on's would be. -->
<template>
  <WorkspaceGitSync :target="target">
    <template #intro>
      <p class="text-[11px] text-gray-500 dark:text-zinc-400 font-medium ml-1">
        Push this team workspace's skills to a branch of a repository, with your own connection. Any member can change it, and it
        stops pushing if the member who set it leaves the team. Every change to the skills is committed to its
        <code class="bg-gray-100 dark:bg-zinc-800 px-1 py-0.5 rounded text-gray-900 dark:text-white">.agentrq/</code>
        folder within seconds, with a <code class="bg-gray-100 dark:bg-zinc-800 px-1 py-0.5 rounded text-gray-900 dark:text-white">plugin.json</code>
        that skill import reads.
      </p>
    </template>
  </WorkspaceGitSync>
</template>

<script setup>
import { computed } from 'vue';
import { deleteTeamGitSync, getTeamGitSync, saveTeamGitSync } from '../api';
import { useTeamMode } from '../composables/useTeamMode';
import { useTeamStore } from '../stores/teamStore';
import WorkspaceGitSync from './WorkspaceGitSync.vue';

const props = defineProps({
  teamId: { type: String, required: true },
  teamWorkspaceId: { type: String, required: true },
});
const teamStore = useTeamStore();
const { changeFailed } = useTeamMode();

// A change sends the team's version and keeps the one it answers; one made
// over someone else's reads the sync again.
const target = computed(() => {
  const { teamId, teamWorkspaceId } = props;
  const version = () => teamStore.getTeam(teamId)?.version;
  const kept = (res) => {
    teamStore.setVersion(teamId, res?.version);
    return res;
  };
  return {
    read: (...opts) => getTeamGitSync(teamId, teamWorkspaceId, ...opts),
    save: async (form) => kept(await saveTeamGitSync(teamId, teamWorkspaceId, version(), form)),
    stop: async () => kept(await deleteTeamGitSync(teamId, teamWorkspaceId, version())),
    saved: "Saved. The team's skills are pushed within seconds.",
    failed: async (e) => (await changeFailed(e, teamId)) === 'conflict',
  };
});
</script>

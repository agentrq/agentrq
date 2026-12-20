<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->
<!-- "Give to team" on one of your skills, in a workspace shared into a team
     workspace: moves it into one. Core's team code's action on a skill card
     (teamSkillGroup.js). -->
<template>
  <button type="button" data-test="skill-card-give" :aria-label="`Give ${skill.name} to the team`"
          @click="start"
          class="block px-2 py-1 rounded-lg border border-gray-300 dark:border-zinc-600 text-[8px] font-black uppercase tracking-widest text-gray-600 dark:text-zinc-300 hover:bg-gray-100 dark:hover:bg-zinc-800">
    Give to team
  </button>
  <GiveSkillModal :show="open" :name="skill.name" :team-workspaces="group.teamWorkspaces"
                  :busy="busy" :error="error" @close="open = false" @confirm="give" />
</template>

<script setup>
import { ref } from 'vue';
import { giveSkillToTeam } from '../api';
import { useToasts } from '../composables/useToasts';
import GiveSkillModal from './GiveSkillModal.vue';

const props = defineProps({
  workspaceId: { type: String, required: true },
  // The skill to give: { name }.
  skill: { type: Object, required: true },
  // The team skill group: its teamWorkspaces are where it may go.
  group: { type: Object, required: true },
});
// Given: your skills and the team's both changed.
const emit = defineEmits(['changed']);
const { notifySuccess } = useToasts();

const open = ref(false);
const busy = ref(false);
const error = ref('');

function start() {
  error.value = '';
  open.value = true;
}

async function give(teamWorkspaceId) {
  busy.value = true;
  error.value = '';
  try {
    await giveSkillToTeam(props.workspaceId, props.skill.name, teamWorkspaceId);
    const to = props.group.teamWorkspaces.find((t) => t.id === teamWorkspaceId);
    notifySuccess(`Gave ${props.skill.name} to ${to?.name || 'the team'}`);
    open.value = false;
    emit('changed');
  } catch (err) {
    error.value = err.message;
  } finally {
    busy.value = false;
  }
}
</script>

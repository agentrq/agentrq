<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- A team's team workspaces, each with the mission and self-learning note the
     agents of the workspaces shared into it get in place of their own (unless
     a share keeps its own). Any member edits them, or copies both from a
     member's workspace shared into it. Team settings › Workspaces. -->
<template>
  <div data-test="team-workspace-texts" class="space-y-3">
    <p v-if="teamWorkspaces.length === 0" data-test="texts-empty" :class="HELP">No workspace is shared with the team yet.</p>
    <details v-for="tw in teamWorkspaces" :key="tw.id" data-test="team-workspace" class="border border-gray-100 dark:border-zinc-800 rounded-sm"
             @toggle="(e) => e.target.open && !forms[tw.id] && open(tw)">
      <summary class="px-4 py-3 cursor-pointer text-sm font-bold text-gray-900 dark:text-zinc-100">{{ tw.name }}</summary>
      <div v-if="forms[tw.id]" class="px-4 pb-4 space-y-4">
        <div class="space-y-2">
          <label :for="`tw-mission-${tw.id}`" :class="LABEL">Mission</label>
          <textarea :id="`tw-mission-${tw.id}`" v-model="forms[tw.id].mission" data-test="tw-mission" rows="6" :class="['resize-none', FIELD]"></textarea>
        </div>
        <div class="space-y-2">
          <label :for="`tw-note-${tw.id}`" :class="LABEL">Self-Learning Strategy</label>
          <textarea :id="`tw-note-${tw.id}`" v-model="forms[tw.id].selfLearningLoopNote" data-test="tw-note" rows="6" :class="['resize-none', FIELD]"></textarea>
          <p :class="HELP">Every workspace shared into {{ tw.name }} gives its agent these in place of its own, unless its share keeps its own.</p>
        </div>
        <div class="flex flex-wrap items-center gap-2">
          <button type="button" data-test="tw-save" :disabled="busy" :class="PRIMARY_BUTTON" @click="save(tw)">Save</button>
          <template v-if="tw.workspaces.length">
            <select v-model="forms[tw.id].from" data-test="tw-from" :aria-label="`Copy into ${tw.name} from`" :class="['max-w-xs', FIELD]">
              <option value="">Copy from a workspace…</option>
              <option v-for="w in tw.workspaces" :key="w.id" :value="w.id">{{ w.ownerName ? `${w.ownerName}'s ${w.name}` : w.name }}</option>
            </select>
            <button type="button" data-test="tw-copy" :disabled="busy || !forms[tw.id].from" :class="SECONDARY_BUTTON" @click="save(tw, forms[tw.id].from)">Copy</button>
          </template>
        </div>
      </div>
    </details>
  </div>
</template>

<script setup>
import { computed, onMounted, ref, watch } from 'vue';
import { getTeamWorkspace, setTeamWorkspace } from '../api';
import { useTeamStore } from '../stores/teamStore';
import { useToasts } from '../composables/useToasts';
import { useTeamMode } from '../composables/useTeamMode';
import { teamWorkspacesOf } from '../composables/useTeamTexts';
import { FIELD, HELP, LABEL, PRIMARY_BUTTON, SECONDARY_BUTTON } from '../utils/formStyles';

const props = defineProps({ teamId: { type: String, required: true } });

const teamStore = useTeamStore();
const { notifySuccess, notifyError } = useToasts();
const { changeFailed } = useTeamMode();

const teamWorkspaces = computed(() => teamWorkspacesOf(teamStore.workspacesOf(props.teamId)));
// Each opened team workspace's texts as edited, and the workspace to copy from.
const forms = ref({});
const busy = ref(false);

async function open(tw) {
  try {
    const res = await getTeamWorkspace(props.teamId, tw.id);
    forms.value = { ...forms.value, [tw.id]: { mission: res.mission || '', selfLearningLoopNote: res.selfLearningLoopNote || '', from: '' } };
  } catch (err) {
    notifyError(err.message);
  }
}

// Saves the texts as edited, or copies both from a workspace: against the
// team's version, which the answer moves on. One made over someone else's
// change reads the team workspace again.
async function save(tw, fromWorkspaceId = '') {
  const form = forms.value[tw.id];
  busy.value = true;
  try {
    const res = await setTeamWorkspace(props.teamId, tw.id, teamStore.getTeam(props.teamId)?.version, {
      mission: form.mission, selfLearningLoopNote: form.selfLearningLoopNote, fromWorkspaceId,
    });
    teamStore.setVersion(props.teamId, res?.version);
    forms.value = { ...forms.value, [tw.id]: { mission: res.mission || '', selfLearningLoopNote: res.selfLearningLoopNote || '', from: '' } };
    notifySuccess(fromWorkspaceId ? `Copied into ${tw.name}` : `Saved ${tw.name}`);
  } catch (err) {
    if (await changeFailed(err, props.teamId) === 'conflict') await open(tw);
  } finally {
    busy.value = false;
  }
}

async function load() {
  try {
    await teamStore.loadWorkspaces(props.teamId);
  } catch (err) {
    notifyError(err.message);
  }
}

onMounted(load);
watch(() => props.teamId, () => { forms.value = {}; load(); });
</script>

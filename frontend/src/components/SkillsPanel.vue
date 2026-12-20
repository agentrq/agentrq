<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- The account's skills: on the Skills page, or in a workspace's settings
     with that workspace's switch on each. The skills themselves, never their
     other files, which are listed on each skill's own page. -->
<template>
  <div class="space-y-6 animate-in fade-in slide-in-from-bottom-2 duration-300">
    <!-- The Skills page says this in its own header. -->
    <div v-if="workspaceId" class="space-y-1">
      <h3 class="text-[10px] font-bold text-gray-400 dark:text-zinc-500 uppercase tracking-widest ml-1">Workspace Skills</h3>
      <p class="text-[11px] text-gray-500 dark:text-zinc-400 font-medium ml-1">
        Playbooks agents load when a task matches one: a
        <code class="bg-gray-100 dark:bg-zinc-800 px-1 py-0.5 rounded text-gray-900 dark:text-white">{{ SKILL_FILE }}</code>
        and the files it points to. Agents find them with
        <code class="bg-gray-100 dark:bg-zinc-800 px-1 py-0.5 rounded text-gray-900 dark:text-white">searchSkills</code>
        and read them with
        <code class="bg-gray-100 dark:bg-zinc-800 px-1 py-0.5 rounded text-gray-900 dark:text-white">loadSkill</code>.
        Skills belong to your account: turn one on here for this workspace's agents to see it.
      </p>
    </div>

    <!-- Import from GitHub or GitLab, as a team workspace's skills do. -->
    <SkillImportForm :run="runImport" @imported="loadSkills()">
      <!-- Where the imported skills are turned on: chosen on the Skills page;
           in a workspace, that workspace alone. -->
      <template #options>
        <SkillWorkspaceChoices v-if="!workspaceId" v-model="importWorkspaceIds" :workspaces="workspaceChoices"
                               data-test="skill-import-workspaces" item-test="skill-import-workspace" />
      </template>
    </SkillImportForm>

    <!-- The skill groups the workspace reaches besides its own skills, an
         add-on's or core's team code's, such as a team workspace's once the
         workspace is shared into one. -->
    <component :is="g.component" v-for="g in shownGroups" :key="g.name" :workspace-id="workspaceId" :group="groups[g.name]"
               @update="groups = { ...groups, [g.name]: $event }" @changed="reloadAll" />
    <h3 v-if="shownGroups.length" class="text-[10px] font-bold text-gray-400 dark:text-zinc-500 uppercase tracking-widest ml-1">Your skills</h3>

    <p v-if="view === SkillsState.Loading" class="text-[11px] text-gray-400 dark:text-zinc-500 ml-1">Loading skills…</p>

    <div v-else-if="view === SkillsState.Failed" class="p-4 bg-red-50 dark:bg-red-500/10 border border-red-100 dark:border-red-500/20 rounded-sm">
      <p class="text-[11px] font-bold text-red-600 dark:text-red-400">{{ workspaceId ? "Could not load this workspace's skills." : 'Could not load your skills.' }}</p>
      <button type="button" @click="loadSkills()" class="mt-2 text-[10px] font-black uppercase tracking-widest text-red-600 dark:text-red-400 hover:underline">Try again</button>
    </div>

    <div v-else-if="view === SkillsState.Empty" class="p-6 bg-gray-50 dark:bg-zinc-800/50 rounded-sm border border-gray-100 dark:border-zinc-800 text-center">
      <p class="text-[11px] font-bold text-gray-700 dark:text-zinc-200">No skills yet.</p>
      <p class="mt-1 text-[11px] text-gray-500 dark:text-zinc-400">
        Import some from GitHub or GitLab above, or let an agent write one with <code>saveSkill</code>.
      </p>
    </div>

    <!-- Compact cards, three to a row where there is room. A card opens the
         skill's own page, which reads it and holds the workspaces it is on in
         and deleting. The switch sits beside the link, not in it, so a toggle
         never navigates. In a workspace it is that workspace's switch. -->
    <div v-else data-test="skill-grid" class="grid grid-cols-1 sm:grid-cols-2 xl:grid-cols-3 sm:gap-2 divide-y sm:divide-y-0 divide-gray-100 dark:divide-zinc-800 border-y sm:border-y-0 border-gray-100 dark:border-zinc-800">
      <SkillCard v-for="s in orderedSkills" :key="s.name" :to="skillPagePath(workspaceId, s.name)"
                 :name="s.name" :description="s.description" :muted="!skillSeenByAgents(s, workspaceId)"
                 :enabled="skillSwitchOn(s, workspaceId)" :action-width="cardActions.length ? 'pr-28' : 'pr-12'">
        <template #meta>
          <span class="shrink-0">{{ formatSkillSize(s.totalBytes) }}</span>
          <!-- In a workspace the switch is its own, so the account-wide one
               being off, which hides it all the same, is said here. -->
          <span v-if="s.enabled === false" data-test="skill-card-off"
                :title="workspaceId ? 'Turned off for the whole account, so no agent sees it' : 'Hidden from agents in every workspace'"
                class="shrink-0 text-[8px] font-black uppercase tracking-widest text-gray-500 dark:text-zinc-400 border border-gray-300 dark:border-zinc-600 rounded px-1 py-px">
            {{ workspaceId ? 'Off for all workspaces' : 'Off' }}
          </span>
          <span v-if="s.locallyModified"
                class="shrink-0 text-[8px] font-black uppercase tracking-widest text-amber-600 dark:text-amber-300 border border-amber-200 dark:border-amber-500/40 rounded px-1 py-px">
            Modified
          </span>
          <span v-if="!workspaceId" data-test="skill-card-workspaces" class="shrink-0">· {{ skillWorkspaceCount(s) }}</span>
          <span v-if="!s.locallyModified" class="min-w-0 truncate" :title="skillSource(s)">· {{ skillSource(s) }}</span>
        </template>
        <template #action>
          <span class="flex items-center gap-2">
          <!-- A skill group's action on your skill, such as giving it to a
               team workspace this one is shared into. -->
          <component :is="g.cardAction" v-for="g in cardActions" :key="g.name" :workspace-id="workspaceId" :skill="s"
                     :group="groups[g.name]" @changed="reloadAll" />
          <ToggleSwitch data-test="skill-card-enabled" :model-value="skillSwitchOn(s, workspaceId)" :aria-label="`${workspaceId ? 'On in this workspace' : 'Available to agents'}: ${s.name}`" :title="switchTitle(s)" :disabled="pendingEnabled.has(s.name)" @update:model-value="toggleEnabled(s)" />
          </span>
        </template>
      </SkillCard>
    </div>
  </div>
</template>

<script setup>
import { computed, onMounted, onUnmounted, ref, watch } from 'vue';
import ToggleSwitch from './ToggleSwitch.vue';

import { builtInAddOns, skillGroups, useAddOns } from '../addons';
import {
  importSkills,
  searchSkills,
  searchWorkspaceSkills,
  setSkillEnabled,
  setWorkspaceSkillEnabled,
} from '../api';
import {
  SKILL_FILE,
  SkillsState,
  contentWorkspaceId,
  formatSkillSize,
  mergeSkill,
  orderSkills,
  skillEnabledMessage,
  skillPagePath,
  skillSeenByAgents,
  skillSource,
  skillSwitchOn,
  skillWorkspaceChoices,
  skillWorkspaceCount,
  skillWorkspaceMessage,
  skillsState,
} from '../composables/useSkills';
import { useToasts } from '../composables/useToasts';
import { onWebMCPChange } from '../composables/useWebMCPChanges';
import { useWorkspaceStore } from '../stores/workspaceStore';
import { useEventBus } from '../useEventBus';
import { useStreamReconnect } from '../composables/useStreamReconnect';
import SkillCard from './SkillCard.vue';
import SkillImportForm from './SkillImportForm.vue';
import SkillWorkspaceChoices from './SkillWorkspaceChoices.vue';

// With no workspace, the account's view: the Skills page.
const props = defineProps({ workspaceId: { type: String, default: '' } });

const workspaceStore = useWorkspaceStore();
const { notifySuccess, notifyError } = useToasts();

const skills = ref([]);
const loading = ref(false);
const error = ref(null);
const view = computed(() => skillsState({ loading: loading.value, error: error.value, skills: skills.value }));
const orderedSkills = computed(() => orderSkills(skills.value));

// A quiet reload, after an agent's change, keeps the list on screen.
// A workspace switch or a browser agent's change reloads while a load is out;
// only the newest may write, or the previous workspace's list replaces it.
let loadSeq = 0;

async function loadSkills({ quiet = false } = {}) {
  const mine = ++loadSeq;
  if (!quiet) loading.value = true;
  error.value = null;
  try {
    const res = props.workspaceId ? await searchWorkspaceSkills(props.workspaceId) : await searchSkills();
    if (mine === loadSeq) skills.value = res.skills || [];
  } catch (err) {
    if (mine === loadSeq) error.value = err;
  } finally {
    if (mine === loadSeq) loading.value = false;
  }
}

// ── Skill groups ────────────────────────────────────────────────────────────
// In a workspace, the skill groups it reaches besides its own skills: an
// add-on's, or core's team code's, such as the team skills of the team
// workspaces it is shared into. Each none until read, and none when it cannot
// be: the group then stays hidden, and your own skills are drawn as ever.
const addOns = useAddOns();
const groupDefs = computed(() => skillGroups([...builtInAddOns(), ...addOns.value]));
const groups = ref({});
const shownGroups = computed(() => (props.workspaceId ? groupDefs.value.filter((g) => groups.value[g.name] && g.shown(groups.value[g.name])) : []));
const cardActions = computed(() => shownGroups.value.filter((g) => g.cardAction));
let groupSeq = 0;

async function loadGroups() {
  const mine = ++groupSeq;
  const defs = groupDefs.value;
  if (!props.workspaceId) {
    groups.value = {};
    return;
  }
  const answers = await Promise.all(defs.map((g) => Promise.resolve().then(() => g.load(props.workspaceId)).catch(() => null)));
  if (mine === groupSeq) groups.value = Object.fromEntries(defs.map((g, i) => [g.name, answers[i]]));
}

function reloadAll() {
  return Promise.all([loadSkills({ quiet: true }), loadGroups()]);
}

// A change to a group's skills, a teammate's or another tab's, reads every
// list again: a skill given away leaves your list as it joins the team's.
const { connect, disconnect, onEvent, isConnected } = useEventBus(undefined, { buffer: false });
useStreamReconnect(isConnected, reloadAll);

// ── Turning a skill on or off ───────────────────────────────────────────────
// Skills whose switch was just flipped and whose answer is still out.
const pendingEnabled = ref(new Set());

function switchTitle(s) {
  const on = skillSwitchOn(s, props.workspaceId);
  if (props.workspaceId) return on ? "On: this workspace's agents can find and load it" : "Off: this workspace's agents do not see it";
  return on ? 'On: agents can find and load it where it is on' : 'Off: hidden from agents in every workspace';
}

async function toggleEnabled(s) {
  const on = !skillSwitchOn(s, props.workspaceId);
  pendingEnabled.value = new Set(pendingEnabled.value).add(s.name);
  try {
    const res = props.workspaceId
      ? await setWorkspaceSkillEnabled(props.workspaceId, s.name, on)
      : await setSkillEnabled(s.name, on);
    skills.value = skills.value.map((x) => (x.name === s.name ? mergeSkill(x, res.skill, props.workspaceId) : x));
    notifySuccess(props.workspaceId ? skillWorkspaceMessage(s.name, on) : skillEnabledMessage(s.name, on));
  } catch (err) {
    notifyError(err.message);
  } finally {
    const next = new Set(pendingEnabled.value);
    next.delete(s.name);
    pendingEnabled.value = next;
  }
}

// ── Importing ───────────────────────────────────────────────────────────────
// The workspaces to turn what is imported on in: ticked on the Skills page; in
// a workspace's tab, that workspace — a fork's parent, whose skills the fork uses.
const workspaceChoices = computed(() => skillWorkspaceChoices(workspaceStore.workspaces));
const importWorkspaceIds = ref([]);

function importTargets() {
  if (!props.workspaceId) return [...importWorkspaceIds.value];
  return [contentWorkspaceId(workspaceStore.getWorkspace(props.workspaceId), props.workspaceId)];
}

function runImport(url, overwrite, skills, list, onProgress) {
  return importSkills(url, overwrite, skills, importTargets(), list, onProgress);
}

onMounted(() => {
  loadSkills();
  if (!workspaceStore.workspaces.length) workspaceStore.fetchWorkspaces();
  if (props.workspaceId) {
    loadGroups();
    onEvent((event) => {
      if (groupDefs.value.some((g) => g.events?.test(event?.type || ''))) reloadAll();
    });
    connect();
  }
});
onUnmounted(() => disconnect());
onWebMCPChange(() => reloadAll());
watch(() => props.workspaceId, () => {
  loadSkills();
  loadGroups();
});
// An add-on's groups, once the server says which add-ons are on.
watch(() => groupDefs.value.map((g) => g.name).join(), loadGroups);
</script>

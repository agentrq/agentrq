<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial
-->

<!-- One project: its facts in the header, each saved as it is changed, with
     the version the page read, so a teammate's change is never silently
     overwritten; then its Overview: summary, description, progress,
     milestones, the workspaces working on it and its links; or its Issues,
     as a list or a board (`?tab=issues`). A teammate's change, or an agent's
     moving an issue, shows as it is made. -->
<template>
  <div class="@container flex-1 min-w-0 flex flex-col h-full overflow-y-auto custom-scrollbar" data-test="team-project">
    <LoadingState v-if="loading" class="py-20" />

    <!-- The admin turned Projects off: the team is still yours, so it says so rather than leaving it. -->
    <div v-else-if="off" class="px-4 py-20 flex flex-col items-center text-center" data-test="projects-off">
      <ProjectMark name="no-projects" :size="48" class="mb-3 w-12 h-12 text-gray-300 dark:text-zinc-600" />
      <h1 class="text-lg font-black text-gray-800 dark:text-zinc-200">Projects are turned off</h1>
      <p class="mt-1 text-xs text-gray-500 dark:text-zinc-400">This server's admin has turned Projects off for every team.</p>
    </div>

    <!-- The read failed, which says nothing about the project: try again. -->
    <div v-else-if="failed" class="px-4 py-20 flex flex-col items-center text-center" data-test="project-failed">
      <h1 class="text-lg font-black text-gray-800 dark:text-zinc-200">The project didn't load</h1>
      <p class="mt-1 text-xs text-gray-500 dark:text-zinc-400">{{ failed }}</p>
      <button type="button" class="mt-4 text-xs font-semibold text-gray-900 dark:text-zinc-100 underline underline-offset-2" data-test="project-retry" @click="load()">Try again</button>
    </div>

    <!-- Not in the team, deleted, or never there. -->
    <div v-else-if="!project" class="px-4 py-20 flex flex-col items-center text-center" data-test="project-missing">
      <ProjectMark name="no-projects" :size="48" class="mb-3 w-12 h-12 text-gray-300 dark:text-zinc-600" />
      <h1 class="text-lg font-black text-gray-800 dark:text-zinc-200">Project not found</h1>
      <p class="mt-1 text-xs text-gray-500 dark:text-zinc-400">It was deleted, or it is not one of this team's.</p>
      <router-link :to="link('/projects')" class="mt-4 text-xs font-semibold text-gray-900 dark:text-zinc-100 underline underline-offset-2" data-test="project-missing-back">Back to Projects</router-link>
    </div>

    <template v-else>
      <!-- A save that lost to a teammate's change: said, with the reload a click away. -->
      <div v-if="conflict" role="status" class="mx-4 mb-3 flex items-center gap-3 px-3 h-9 rounded-md bg-gray-100 dark:bg-zinc-800 text-xs text-gray-800 dark:text-zinc-100" data-test="project-conflict">
        <span class="flex-1 min-w-0 truncate">{{ CHANGED_ELSEWHERE }}</span>
        <button type="button" class="shrink-0 font-semibold underline underline-offset-2" data-test="project-reload" @click="reload">Reload</button>
      </div>

      <div class="group/title w-full px-4 py-2 mb-6 shrink-0 flex flex-row items-start justify-between gap-4" data-test="project-header">
        <div class="flex flex-col min-w-0 flex-1">
          <router-link :to="link('/projects')" class="self-start text-xs text-gray-500 dark:text-zinc-400 hover:text-gray-900 dark:hover:text-zinc-100 mb-1" data-test="project-back">Projects</router-link>
          <div class="flex items-center gap-2.5 min-w-0">
            <ProjectIcon :icon="project.icon" :color="project.color" size="md" class="@min-[48rem]:w-5 @min-[48rem]:h-5" />
            <h1 class="text-lg @min-[48rem]:text-2xl font-black text-gray-800 dark:text-zinc-200 truncate leading-tight" data-test="project-title">{{ project.name }}</h1>
          </div>
          <!-- Its facts, each a control that saves it. -->
          <div class="mt-2 flex flex-wrap items-center gap-x-3 @min-[48rem]:gap-x-4 gap-y-1 min-w-0" data-test="project-props">
            <PropertyMenu :model-value="project.status" :options="PROJECT_STATUSES" aria-label="Status" data-test="project-status-menu" @update:model-value="save({ status: $event })">
              <template #icon="{ option }"><StatusIcon v-if="option" :status="option.value" /></template>
            </PropertyMenu>
            <PropertyMenu :model-value="project.priority" :options="PRIORITIES" aria-label="Priority" data-test="project-priority-menu" @update:model-value="save({ priority: $event })">
              <template #icon="{ option }"><PriorityIcon v-if="option" :priority="option.value" /></template>
            </PropertyMenu>
            <PropertyMenu :model-value="project.lead?.userId || ''" :options="leads" aria-label="Lead" placeholder="No lead" data-test="project-lead-menu" @update:model-value="save({ leadUserId: $event })">
              <template #icon="{ option }"><OwnerAvatar v-if="option?.owner" :owner="option.owner" size="sm" /></template>
            </PropertyMenu>
            <span class="inline-flex items-center gap-1.5 h-7 text-xs text-gray-600 dark:text-zinc-300" data-test="project-dates">
              <svg class="w-3.5 h-3.5 text-gray-400 dark:text-zinc-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.75" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" :d="CALENDAR" /></svg>
              <DayButton :model-value="project.startDate" label="Start date" placeholder="Start" :max="project.targetDate" @update:model-value="save({ startDate: $event })" />
              <svg class="w-3 h-3 shrink-0 text-gray-400 dark:text-zinc-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" role="img" aria-label="to"><path stroke-linecap="round" stroke-linejoin="round" d="M13.5 4.5L21 12m0 0l-7.5 7.5M21 12H3" /></svg>
              <DayButton :model-value="project.targetDate" label="Target date" placeholder="Target" :min="project.startDate" :past-warning="isActive" @update:model-value="save({ targetDate: $event })" />
            </span>
          </div>
        </div>
        <div class="shrink-0 flex items-center gap-1">
          <div :class="TITLE_ACTIONS" data-test="project-actions">
            <button type="button" :class="ICON_BUTTON" aria-label="Edit project" data-test="project-edit" @mouseenter="tip($event, 'Edit name, description, icon')" @mouseleave="tooltip.hide()" @click="editing = true">
              <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.75" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" :d="PENCIL" /></svg>
            </button>
            <button type="button" :class="ICON_BUTTON" :aria-label="archived ? 'Unarchive project' : 'Archive project'" data-test="project-archive"
                    @mouseenter="tip($event, archived ? 'Unarchive' : 'Archive')" @mouseleave="tooltip.hide()" @click="toggleArchive">
              <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.75" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" :d="archived ? UNARCHIVE : ARCHIVE" /></svg>
            </button>
            <button type="button" :class="ICON_BUTTON" class="hover:!text-red-600 dark:hover:!text-red-400" aria-label="Delete project" data-test="project-delete"
                    @mouseenter="tip($event, 'Delete')" @mouseleave="tooltip.hide()" @click="deleting = true">
              <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.75" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" :d="TRASH" /></svg>
            </button>
          </div>
          <div class="hidden @min-[48rem]:block ml-2">
            <SegmentedControl v-model="tab" :options="TABS" uppercase aria-label="Section" />
          </div>
        </div>
      </div>
      <!-- On a phone the sections sit under the header, across it, so the name keeps its room. -->
      <div class="@min-[48rem]:hidden px-4 -mt-2 mb-5">
        <SegmentedControl v-model="tab" :options="TABS" uppercase stretch aria-label="Section" />
      </div>

      <IssuesTab v-if="tab === 'issues'" ref="issuesTab" class="px-4 pb-10" :team-id="teamId" :project-id="project.id" :members="members" :me="me" :milestones="milestones" />

      <div v-else class="px-4 pb-10 flex flex-col @min-[64rem]:flex-row gap-10" data-test="project-overview">
        <div class="flex-1 min-w-0 space-y-8">
          <section>
            <p v-if="project.summary" class="text-[15px] leading-relaxed text-gray-800 dark:text-zinc-200" data-test="project-summary">{{ project.summary }}</p>
            <!-- The task messages' own renderer and .md-body styling. -->
            <MarkdownBody v-if="project.description" :text="project.description" class="mt-3 text-[13px] text-gray-700 dark:text-zinc-300" data-test="project-description" />
            <button v-if="!project.summary && !project.description" type="button" :class="QUIET_ADD" data-test="project-describe" @click="editing = true">
              <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M12 4v16m8-8H4" /></svg>
              <span class="[text-box:trim-both_cap_alphabetic]">Add a summary and description</span>
            </button>
          </section>

          <section data-test="project-milestones">
            <h2 :class="SECTION">Milestones <span class="font-normal text-gray-400 dark:text-zinc-500 tabular-nums">{{ milestones.length }}</span></h2>
            <ul class="-mx-2">
              <li v-for="m in milestones" :key="m.id">
                <button type="button" class="w-full flex items-center gap-3 h-9 px-2 rounded-md text-left outline-none hover:bg-gray-100 dark:hover:bg-zinc-800/60 focus-visible:bg-gray-100 dark:focus-visible:bg-zinc-800/60 min-w-0"
                        :aria-label="`Edit milestone ${m.name}`" data-test="milestone-row" @click="openMilestone(m)">
                  <ProjectMark name="milestone" :size="14" :full="!!m.done && m.done === m.total" class="w-3.5 h-3.5"
                               :class="m.done && m.done === m.total ? 'text-gray-500 dark:text-[#aec477]' : 'text-gray-400 dark:text-zinc-500'" />
                  <span class="flex-1 min-w-0 truncate text-[13px] text-gray-900 dark:text-zinc-100 [text-box:trim-both_cap_alphabetic] py-1 -my-1" :title="m.description || null">{{ m.name }}</span>
                  <span class="w-24 shrink-0 text-right text-[12px] tabular-nums text-gray-500 dark:text-zinc-400 [text-box:trim-both_cap_alphabetic]" :title="m.targetDate ? `Target ${longDay(m.targetDate)}` : 'No target date'">{{ formatDay(m.targetDate) }}</span>
                  <span class="w-28 @min-[48rem]:w-44 shrink-0 pl-2"><ProgressMeter :done="m.done || 0" :total="m.total || 0" /></span>
                </button>
              </li>
            </ul>
            <button type="button" :class="QUIET_ADD" class="mt-1" data-test="add-milestone" @click="openMilestone(null)">
              <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M12 4v16m8-8H4" /></svg>
              <span class="[text-box:trim-both_cap_alphabetic]">Add a milestone</span>
            </button>
          </section>
        </div>

        <aside class="@min-[64rem]:w-80 shrink-0 space-y-8">
          <section data-test="project-progress">
            <h2 :class="SECTION">Progress</h2>
            <div class="flex items-baseline gap-2 mb-2">
              <span class="text-2xl font-black tabular-nums text-gray-900 dark:text-zinc-100">{{ Math.round(progress.ratio * 100) }}%</span>
              <span class="text-xs text-gray-500 dark:text-zinc-400" data-test="progress-line">{{ progressLine }}</span>
            </div>
            <ProgressMeter :done="progress.done" :total="progress.total" bare />
            <!-- Who has an open task on one of its issues right now. -->
            <div v-if="working.length" class="mt-3 flex items-center gap-2 text-xs text-gray-500 dark:text-zinc-400" data-test="project-working-now">
              <PeopleStack :people="working" :total="project.working?.total || 0" position="bottom" />
              <span class="[text-box:trim-both_cap_alphabetic]">working on it now</span>
            </div>
            <ul class="mt-3 grid grid-cols-2 gap-x-4 gap-y-1">
              <li v-for="s in ISSUE_STATUSES" :key="s.value" class="flex items-center gap-2 h-6 text-xs text-gray-600 dark:text-zinc-300">
                <StatusIcon :status="s.value" />
                <span class="flex-1 [text-box:trim-both_cap_alphabetic]">{{ s.label }}</span>
                <span class="tabular-nums text-gray-400 dark:text-zinc-500 [text-box:trim-both_cap_alphabetic]">{{ project.counts?.[s.value] || 0 }}</span>
              </li>
            </ul>
          </section>

          <section data-test="project-workspaces">
            <h2 :class="SECTION">Working on it <span class="font-normal text-gray-400 dark:text-zinc-500 tabular-nums">{{ groups.length }}</span></h2>
            <ul class="-mx-2">
              <li v-for="g in groups" :key="g.key" class="group flex items-center gap-2.5 h-8 px-2 rounded-md hover:bg-gray-100 dark:hover:bg-zinc-800/60 focus-within:bg-gray-100 dark:focus-within:bg-zinc-800/60 min-w-0" data-test="project-workspace">
                <svg class="w-3.5 h-3.5 shrink-0 text-gray-400 dark:text-zinc-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.75" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" :d="WORKSPACE_ICON" /></svg>
                <span class="flex-1 min-w-0 truncate text-[13px] text-gray-800 dark:text-zinc-200 [text-box:trim-both_cap_alphabetic] py-1 -my-1">{{ g.name }}</span>
                <button v-for="w in mineIn(g)" :key="w.workspaceId" type="button" :aria-label="`Take ${w.name} off the project`" data-test="workspace-remove"
                        class="shrink-0 w-6 h-6 flex items-center justify-center rounded text-gray-400 dark:text-zinc-500 hover:text-gray-800 dark:hover:text-zinc-100 opacity-0 group-hover:opacity-100 focus-visible:opacity-100 pointer-coarse:opacity-100 outline-none focus-visible:ring-2 focus-visible:ring-gray-900/20 dark:focus-visible:ring-white/25"
                        @mouseenter="tip($event, `Take ${w.name} off`)" @mouseleave="tooltip.hide()" @click="removeWorkspace(w)">
                  <svg class="w-3 h-3" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M6 18L18 6M6 6l12 12" /></svg>
                </button>
                <span class="flex -space-x-1 shrink-0"><OwnerAvatar v-for="o in g.owners" :key="o.userId" :owner="o" size="sm" /></span>
              </li>
            </ul>
            <button type="button" :class="QUIET_ADD" class="mt-1" data-test="add-my-workspace" @click="addingWorkspace = true">
              <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M12 4v16m8-8H4" /></svg>
              <span class="[text-box:trim-both_cap_alphabetic]">Add my workspace</span>
            </button>
          </section>

          <section data-test="project-links">
            <h2 :class="SECTION">Links <span class="font-normal text-gray-400 dark:text-zinc-500 tabular-nums">{{ links.length }}</span></h2>
            <LinkGroups :links="linkItems(links)" :team-id="teamId" removable empty="" @remove="removeLink" />
            <button type="button" :class="QUIET_ADD" class="mt-2" data-test="add-link" @click="addingLink = true">
              <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M12 4v16m8-8H4" /></svg>
              <span class="[text-box:trim-both_cap_alphabetic]">Add a link</span>
            </button>
          </section>
        </aside>
      </div>

      <EditProjectModal :show="editing" :team-id="teamId" :project="project" @close="editing = false" @saved="onEdited" />
      <MilestoneModal :show="milestoneOpen" :team-id="teamId" :project-id="project.id" :milestone="milestone"
                      @close="milestoneOpen = false" @saved="onMilestoneSaved" @removed="onMilestoneRemoved" />
      <AddLinkModal :show="addingLink" :team-id="teamId" :project-id="project.id" :links="links" @close="addingLink = false" @added="onLinkAdded" />
      <AddWorkspaceModal :show="addingWorkspace" :team-id="teamId" :project-id="project.id" :me="me" :workspaces="workspaces"
                         @close="addingWorkspace = false" @added="onWorkspaceAdded" />
      <DeleteModal :show="deleting" title="Delete project" :message="deleteMessage" confirm-label="Delete project"
                   :alternative-label="archived ? '' : 'Archive instead'" @close="deleting = false" @confirm="remove" @alternative="archiveInstead" />
    </template>
  </div>
</template>

<script setup>
import { computed, onBeforeUnmount, onMounted, ref } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import * as api from '../api';
import DeleteModal from '../../components/DeleteModal.vue';
import LoadingState from '../../components/LoadingState.vue';
import MarkdownBody from '../../components/MarkdownBody.vue';
import OwnerAvatar from '../../components/OwnerAvatar.vue';
import IssuesTab from '../components/projects/IssuesTab.vue';
import PeopleStack from '../components/projects/PeopleStack.vue';
import SegmentedControl from '../../components/SegmentedControl.vue';
import AddLinkModal from '../components/projects/AddLinkModal.vue';
import AddWorkspaceModal from '../components/projects/AddWorkspaceModal.vue';
import DayButton from '../components/projects/DayButton.vue';
import EditProjectModal from '../components/projects/EditProjectModal.vue';
import LinkGroups from '../components/projects/LinkGroups.vue';
import MilestoneModal from '../components/projects/MilestoneModal.vue';
import PriorityIcon from '../components/projects/PriorityIcon.vue';
import ProgressMeter from '../components/projects/ProgressMeter.vue';
import ProjectIcon from '../components/projects/ProjectIcon.vue';
import ProjectMark from '../components/projects/ProjectMark.vue';
import PropertyMenu from '../components/projects/PropertyMenu.vue';
import StatusIcon from '../components/projects/StatusIcon.vue';
import { ACTIVE_STATUSES, CHANGED_ELSEWHERE, linkItems, projectProblem, projectProgress, useProjectEvents, workingPeople, workspaceGroups } from '../composables/useProjects';
import { debounced } from '../composables/useIssues';
import { WORKSPACE_ICON, useTeamMode } from '../../composables/useTeamMode';
import { useToasts } from '../../composables/useToasts';
import { useTooltipStore } from '../../stores/tooltipStore';
import { ISSUE_STATUSES, PRIORITIES, PROJECT_STATUSES, TITLE_ACTIONS, formatDay, longDay } from '../utils/projects';

const TABS = [
  { value: 'overview', label: 'Overview', test: 'tab-overview' },
  { value: 'issues', label: 'Issues', test: 'tab-issues' },
];
const SECTION = 'text-xs font-semibold text-gray-800 dark:text-zinc-200 mb-2';
const QUIET_ADD = 'inline-flex items-center gap-1.5 h-7 px-2 -mx-2 rounded-md text-xs text-gray-500 dark:text-zinc-400 hover:text-gray-900 dark:hover:text-zinc-100 hover:bg-gray-100 dark:hover:bg-zinc-800 transition-colors outline-none focus-visible:ring-2 focus-visible:ring-gray-900/20 dark:focus-visible:ring-white/25';
// A page header's buttons are 32px, as every page's "New" button is.
const ICON_BUTTON = 'w-8 h-8 flex items-center justify-center rounded-md text-gray-500 dark:text-zinc-400 hover:text-gray-900 dark:hover:text-zinc-100 hover:bg-gray-100 dark:hover:bg-zinc-800 transition-colors outline-none focus-visible:ring-2 focus-visible:ring-gray-900/20 dark:focus-visible:ring-white/25';
const CALENDAR = 'M6.75 3v2.25M17.25 3v2.25M3 18.75V7.5a2.25 2.25 0 012.25-2.25h13.5A2.25 2.25 0 0121 7.5v11.25m-18 0A2.25 2.25 0 005.25 21h13.5A2.25 2.25 0 0021 18.75m-18 0v-7.5A2.25 2.25 0 015.25 9h13.5A2.25 2.25 0 0121 11.25v7.5';
const PENCIL = 'M16.862 4.487l1.687-1.688a1.875 1.875 0 112.652 2.652L10.582 16.07a4.5 4.5 0 01-1.897 1.13L6 18l.8-2.685a4.5 4.5 0 011.13-1.897l8.932-8.931zm0 0L19.5 7.125';
const ARCHIVE = 'M20.25 7.5l-.625 10.632a2.25 2.25 0 01-2.247 2.118H6.622a2.25 2.25 0 01-2.247-2.118L3.75 7.5m8.25 3v6.75m0 0l-3-3m3 3l3-3M3.375 7.5h17.25c.621 0 1.125-.504 1.125-1.125v-1.5c0-.621-.504-1.125-1.125-1.125H3.375c-.621 0-1.125.504-1.125 1.125v1.5c0 .621.504 1.125 1.125 1.125z';
const UNARCHIVE = 'M20.25 7.5l-.625 10.632a2.25 2.25 0 01-2.247 2.118H6.622a2.25 2.25 0 01-2.247-2.118L3.75 7.5m8.25 9.75V10.5m0 0l3 3m-3-3l-3 3M3.375 7.5h17.25c.621 0 1.125-.504 1.125-1.125v-1.5c0-.621-.504-1.125-1.125-1.125H3.375c-.621 0-1.125.504-1.125 1.125v1.5c0 .621.504 1.125 1.125 1.125z';
const TRASH = 'M14.74 9l-.346 9m-4.788 0L9.26 9m9.968-3.21c.342.052.682.107 1.022.166m-1.022-.165L18.16 19.673a2.25 2.25 0 01-2.244 2.077H8.084a2.25 2.25 0 01-2.244-2.077L4.772 5.79m14.456 0a48.108 48.108 0 00-3.478-.397m-12 .562c.34-.059.68-.114 1.022-.165m0 0a48.11 48.11 0 013.478-.397m7.5 0v-.916c0-1.18-.91-2.164-2.09-2.201a51.964 51.964 0 00-3.32 0c-1.18.037-2.09 1.022-2.09 2.201v.916m7.5 0a48.667 48.667 0 00-7.5 0';

const route = useRoute();
const router = useRouter();
const { teamId, link } = useTeamMode();
const { notifyError, notifySuccess } = useToasts();
const tooltip = useTooltipStore();
const projectId = String(route.params.projectId);

const loading = ref(true);
const project = ref(null);
const milestones = ref([]);
const links = ref([]);
const workspaces = ref([]);
const members = ref([]);
const me = ref('');
const conflict = ref(false);
const off = ref(false);
const failed = ref('');
const editing = ref(false);
const deleting = ref(false);
const addingLink = ref(false);
const addingWorkspace = ref(false);
const milestoneOpen = ref(false);
const milestone = ref(null);

const tip = (e, text) => tooltip.show(e, text, 'bottom');
const leads = computed(() => [{ value: '', label: 'No lead' }, ...members.value.map((m) => ({ value: m.userId, label: m.name || m.email, owner: m }))]);
const archived = computed(() => project.value.status === 'archived');
const isActive = computed(() => ACTIVE_STATUSES.includes(project.value.status));
const progress = computed(() => projectProgress(project.value));
const working = computed(() => workingPeople(project.value.working));
// The section on screen, in the address so a link or Back keeps it.
const tab = computed({
  get: () => (route.query.tab === 'issues' ? 'issues' : 'overview'),
  set: (v) => router.replace({ query: { ...route.query, tab: v === 'issues' ? 'issues' : undefined } }),
});
const issuesTab = ref(null);
const progressLine = computed(() => {
  const { done, total, rejected } = progress.value;
  if (!total && !rejected) return 'No issues yet';
  return `${done} of ${total} issues completed${rejected ? ` (${rejected} rejected not counted)` : ''}`;
});
const groups = computed(() => workspaceGroups(workspaces.value));
const mineIn = (g) => g.workspaces.filter((w) => String(w.owner?.userId) === String(me.value));
const deleteMessage = computed(() => {
  const issues = progress.value.total + progress.value.rejected;
  const goes = issues ? `Its ${issues === 1 ? 'issue' : `${issues} issues`}, milestones and links` : 'Its milestones and links';
  // An archived project is already out of the way, and the dialog offers no Archive.
  return `Delete ${project.value.name} for the whole team? ${goes} go with it.${archived.value ? '' : ' Archiving keeps it, out of the way.'}`;
});

// Reads overlap (a teammate's change while the first is out): only the latest may write.
let latest = 0;
async function load({ quiet = false } = {}) {
  const id = ++latest;
  if (!quiet) loading.value = true;
  try {
    const [detail, roster, user] = await Promise.all([
      api.getProject(teamId.value, projectId),
      api.listTeamMembers(teamId.value),
      api.fetchUser(),
    ]);
    if (id !== latest) return;
    // A read that left before this page's own save answered is older than
    // what the page holds: its version would make the next change a conflict.
    if (!project.value || project.value.id !== detail.project.id || detail.project.version >= project.value.version) project.value = detail.project;
    milestones.value = detail.milestones || [];
    links.value = detail.links || [];
    workspaces.value = detail.workspaces || [];
    members.value = roster.members || [];
    me.value = user?.id || '';
    conflict.value = false;
    failed.value = '';
  } catch (err) {
    if (id !== latest) return;
    // The project is gone, or not this team's (404), the team's too: the page
    // says so, and the Projects page it links back to finds out which.
    // Projects turned off is 403 on every project route, and leaves the team
    // as it is.
    if (err.status === 404) project.value = null;
    else if (err.status === 403) off.value = true;
    else if (project.value) notifyError(err.message);
    else failed.value = projectProblem(err);
  } finally {
    if (id === latest) loading.value = false;
  }
}

function reload() {
  return load({ quiet: true });
}

// The project as a change answered it. An empty description is left out of
// the answer, so it is cleared here rather than kept from before.
const merged = (saved) => ({ ...project.value, ...saved, description: saved.description ?? '' });

// A change, made from the version the page read. One that lost to a
// teammate's change is said, never retried over theirs. Changes run one
// after another, so a second made before the first answers is sent from the
// version the first made, not refused as somebody else's.
let saving = Promise.resolve();
function save(fields) {
  const run = saving.then(async () => {
    try {
      project.value = merged(await api.updateProject(teamId.value, projectId, fields, project.value.version));
      return true;
    } catch (err) {
      if (err.status === 409 && err.conflict) conflict.value = true;
      else notifyError(projectProblem(err));
      return false;
    }
  });
  saving = run;
  return run;
}

// The tip under the pointer named what the button did; it now does the other.
function toggleArchive() {
  tooltip.hide();
  return save({ status: archived.value ? 'notstarted' : 'archived' });
}

async function archiveInstead() {
  deleting.value = false;
  await save({ status: 'archived' });
}

// Set once this page deleted the project, so its own delete, coming back on
// the stream, does not show "not found" on the way out.
let deletedHere = false;
async function remove() {
  deleting.value = false;
  try {
    await api.deleteProject(teamId.value, projectId, project.value.version);
    deletedHere = true;
    notifySuccess(`${project.value.name} deleted`);
    router.push(link('/projects'));
  } catch (err) {
    if (err.status === 409 && err.conflict) conflict.value = true;
    else notifyError(projectProblem(err));
  }
}

function onEdited(saved) {
  editing.value = false;
  project.value = merged(saved);
}

function openMilestone(m) {
  milestone.value = m;
  milestoneOpen.value = true;
}

function onMilestoneSaved(m) {
  milestoneOpen.value = false;
  const at = milestones.value.findIndex((x) => x.id === m.id);
  milestones.value = at < 0 ? [...milestones.value, m] : milestones.value.map((x) => (x.id === m.id ? { ...x, ...m } : x));
}

function onMilestoneRemoved(id) {
  milestoneOpen.value = false;
  milestones.value = milestones.value.filter((x) => x.id !== id);
}

function onLinkAdded(l) {
  addingLink.value = false;
  links.value = [...links.value.filter((x) => x.id !== l.id), l];
}

async function removeLink(item) {
  try {
    await api.removeProjectLink(teamId.value, projectId, item.id);
    links.value = links.value.filter((l) => l.id !== item.id);
  } catch (err) {
    notifyError(projectProblem(err));
  }
}

function onWorkspaceAdded(w) {
  addingWorkspace.value = false;
  workspaces.value = [...workspaces.value.filter((x) => x.workspaceId !== w.workspaceId), w];
}

async function removeWorkspace(w) {
  tooltip.hide();
  try {
    await api.removeProjectWorkspace(teamId.value, projectId, w.workspaceId);
    workspaces.value = workspaces.value.filter((x) => x.workspaceId !== w.workspaceId);
  } catch (err) {
    notifyError(projectProblem(err));
  }
}

// A teammate's change to this project reads it again; one that deleted it
// leaves the page saying so. An issue's change moves its counts, and the
// Issues tab's rows: both read again once a burst of changes settles.
const reloadSoon = debounced(reload, 200);
onBeforeUnmount(() => reloadSoon.cancel());
useProjectEvents(() => teamId.value, (ev) => {
  if (ev?.type === 'project.deleted') {
    if (!deletedHere) project.value = null;
    return;
  }
  if (ev?.type?.startsWith('issue.')) reloadSoon();
  else reload();
  issuesTab.value?.reload();
}, { projectId: () => projectId, issues: true });
onMounted(load);
</script>

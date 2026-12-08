<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial
-->

<!-- A team's projects, grouped by status: one flat row each, its facts in
     slots of fixed width at the row's end so the column reads down. Active
     hides what is done or put away; the team's cap is known before New
     project is pressed. A teammate's change shows as it is made.
     Keys: / search, C new project, ↑ ↓ rows, Enter opens, Esc leaves. -->
<template>
  <div class="@container flex-1 min-w-0 flex flex-col h-full overflow-y-auto custom-scrollbar" data-test="team-projects">
    <div class="w-full px-4 py-2 mb-6 shrink-0 flex flex-row items-start justify-between gap-4">
      <div class="flex flex-col min-w-0 flex-1">
        <h1 class="text-lg @min-[48rem]:text-2xl font-black text-gray-800 dark:text-zinc-200 truncate leading-tight">Projects</h1>
        <p class="text-xs text-gray-500 dark:text-zinc-400 mt-0.5 truncate">What the team is building, and how far each has come.</p>
      </div>
      <PageActionButton v-if="!off" data-test="new-project" aria-label="New project" aria-keyshortcuts="c" class="@max-[40rem]:w-8 @max-[40rem]:px-0 @max-[40rem]:justify-center"
                        @mouseenter="tooltip.show($event, 'New project · C', 'bottom')" @mouseleave="tooltip.hide()" @click="openNew">
        <span class="@max-[40rem]:hidden">New project</span>
      </PageActionButton>
    </div>

    <LoadingState v-if="loading" class="py-20" />

    <!-- The admin turned Projects off: the team is still yours, so it says so rather than leaving it. -->
    <div v-else-if="off" class="px-4 py-16 flex flex-col items-center text-center" data-test="projects-off">
      <ProjectMark name="no-projects" :size="48" class="w-12 h-12 text-gray-300 dark:text-zinc-600" />
      <p class="mt-3 max-w-sm text-[13px] text-gray-600 dark:text-zinc-300">This server's admin has turned Projects off for every team.</p>
    </div>

    <!-- The read failed, which says nothing about the team's projects: try again. -->
    <div v-else-if="failed" class="px-4 py-16 flex flex-col items-center text-center" data-test="projects-failed">
      <p class="text-[13px] text-gray-600 dark:text-zinc-300">The projects didn't load: {{ failed }}</p>
      <button type="button" class="mt-4 text-xs font-semibold text-gray-900 dark:text-zinc-100 underline underline-offset-2" data-test="projects-retry" @click="load()">Try again</button>
    </div>

    <!-- No project yet: what one is, and the way to start. -->
    <div v-else-if="!projects.length" class="px-4 py-16 flex flex-col items-center text-center" data-test="projects-none">
      <ProjectMark name="no-projects" :size="48" class="w-12 h-12 text-gray-300 dark:text-zinc-600" />
      <p class="mt-3 max-w-sm text-[13px] text-gray-600 dark:text-zinc-300">
        A project gathers the team's work towards one goal: its milestones, links and the workspaces working on it, with its progress in one place.
      </p>
      <button type="button" :class="PRIMARY_BUTTON" class="mt-5" data-test="projects-none-new" @click="openNew">New project</button>
    </div>

    <template v-else>
      <!-- The filters: which projects, and a name. -->
      <div class="px-4 mb-4 flex items-center gap-2 min-w-0" data-test="project-filters">
        <!-- 38px, as tall as the search beside it. -->
        <SegmentedControl v-model="filter" :options="PROJECT_FILTERS" aria-label="Which projects" class="!py-[3.5px] shrink-0" />
        <label class="relative ml-auto w-36 @min-[48rem]:w-56 min-w-0">
          <svg class="absolute left-2.5 top-1/2 -translate-y-1/2 w-3.5 h-3.5 text-gray-400 dark:text-zinc-500 pointer-events-none" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M21 21l-6-6m2-5a7 7 0 11-14 0 7 7 0 0114 0z" /></svg>
          <input ref="search" v-model="q" type="search" placeholder="Search" aria-label="Search projects" aria-keyshortcuts="/" data-test="project-search"
                 class="w-full h-9.5 pl-8 pr-2 rounded-lg bg-white dark:bg-zinc-900 border border-gray-200 dark:border-zinc-800 text-xs text-gray-800 dark:text-zinc-100 placeholder:text-gray-400 dark:placeholder:text-zinc-500 outline-none focus:border-gray-400 dark:focus:border-zinc-600"
                 @keydown="onSearchKey" />
        </label>
      </div>

      <div ref="rowsEl" class="px-2 pb-10" @keydown="onRowKey">
        <!-- What the slots at a row's end hold, said once. -->
        <div class="hidden @min-[48rem]:flex items-center gap-3 h-6 px-2 text-[11px] text-gray-400 dark:text-zinc-500" aria-hidden="true">
          <span class="flex-1">Name</span>
          <span class="w-14 text-center">Priority</span>
          <span class="w-10 text-center">Lead</span>
          <span class="w-16 pl-1">Working</span>
          <span class="w-24 text-right">Target</span>
          <span class="w-44 pl-3">Progress</span>
        </div>

        <section v-for="g in groups" :key="g.status" class="mt-3 first:mt-0" :data-test="`project-group-${g.status}`">
          <h2 class="flex items-center gap-2 h-8 px-2 text-xs text-gray-800 dark:text-zinc-200">
            <StatusIcon :status="g.status" />
            <span class="font-semibold [text-box:trim-both_cap_alphabetic]">{{ projectStatusLabel(g.status) }}</span>
            <span class="text-gray-400 dark:text-zinc-500 tabular-nums [text-box:trim-both_cap_alphabetic]">{{ g.projects.length }}</span>
          </h2>
          <router-link v-for="p in g.projects" :key="p.id" :to="link(`/projects/${p.id}`)" data-row data-test="project-row"
                       class="flex items-center gap-3 h-10 px-2 rounded-md outline-none transition-colors hover:bg-gray-100 dark:hover:bg-zinc-800/60 focus-visible:bg-gray-100 dark:focus-visible:bg-zinc-800/60 min-w-0">
            <span class="flex items-center gap-2.5 min-w-0 flex-1">
              <StatusIcon :status="p.status" />
              <ProjectIcon :icon="p.icon" :color="p.color" />
              <span class="truncate min-w-0 text-[13px] font-medium text-gray-900 dark:text-zinc-100 [text-box:trim-both_cap_alphabetic] py-1 -my-1" data-test="project-name">{{ p.name }}</span>
            </span>
            <span class="hidden @min-[48rem]:flex w-14 shrink-0 justify-center"><PriorityIcon :priority="p.priority" /></span>
            <span class="w-6 @min-[48rem]:w-10 shrink-0 flex justify-center" data-test="project-lead">
              <OwnerAvatar v-if="p.lead" :owner="p.lead" size="sm" :title="`Lead: ${p.lead.name}`" />
            </span>
            <!-- Who is working on its issues right now: three faces, then +N. -->
            <span class="hidden @min-[48rem]:flex w-16 shrink-0 items-center pl-1" data-test="project-working">
              <PeopleStack :people="workingPeople(p.working)" :total="p.working?.total || 0" />
            </span>
            <span class="hidden @min-[48rem]:block w-24 shrink-0 text-right text-[12px] tabular-nums [text-box:trim-both_cap_alphabetic]"
                  :class="overdue(p) ? 'text-red-600 dark:text-red-400' : 'text-gray-500 dark:text-zinc-400'" data-test="project-target"
                  :title="p.targetDate ? `Target ${longDay(p.targetDate)}` : 'No target date'">{{ formatDay(p.targetDate) }}</span>
            <span class="w-20 @min-[48rem]:w-44 shrink-0 @min-[48rem]:pl-3">
              <ProgressMeter v-bind="meterOf(p)" />
            </span>
          </router-link>
        </section>

        <p v-if="!groups.length" class="px-2 py-6 text-[12px] text-gray-500 dark:text-zinc-400" data-test="projects-empty">{{ emptyLine }}</p>
      </div>
    </template>

    <NewProjectModal :show="creating" :team-id="teamId" :team="team" :caps="caps" :members="members" :me="me"
                     @close="creating = false" @created="onCreated" @team-changed="refreshTeam" />
  </div>
</template>

<script setup>
import { computed, nextTick, onBeforeUnmount, onMounted, ref } from 'vue';
import { useRouter } from 'vue-router';
import * as api from '../api';
import LoadingState from '../../components/LoadingState.vue';
import OwnerAvatar from '../../components/OwnerAvatar.vue';
import PageActionButton from '../../components/PageActionButton.vue';
import SegmentedControl from '../../components/SegmentedControl.vue';
import NewProjectModal from '../components/projects/NewProjectModal.vue';
import PeopleStack from '../components/projects/PeopleStack.vue';
import PriorityIcon from '../components/projects/PriorityIcon.vue';
import ProgressMeter from '../components/projects/ProgressMeter.vue';
import ProjectIcon from '../components/projects/ProjectIcon.vue';
import ProjectMark from '../components/projects/ProjectMark.vue';
import StatusIcon from '../components/projects/StatusIcon.vue';
import { PROJECT_FILTERS, groupProjects, loadAllProjects, overdue, projectProgress, useProjectEvents, workingPeople } from '../composables/useProjects';
import { debounced } from '../composables/useIssues';
import { useShortcuts } from '../../composables/useKeyboardShortcuts';
import { lostTeam, useTeamMode } from '../../composables/useTeamMode';
import { useToasts } from '../../composables/useToasts';
import { useTeamStore } from '../../stores/teamStore';
import { useTooltipStore } from '../../stores/tooltipStore';
import { PRIMARY_BUTTON } from '../../utils/formStyles';
import { formatDay, longDay, projectStatusLabel } from '../utils/projects';

const router = useRouter();
const { teamId, team, link, leaveTeam } = useTeamMode();
const store = useTeamStore();
const { notifyError, notifySuccess } = useToasts();
const tooltip = useTooltipStore();

const filter = ref('active');
const q = ref('');
const projects = ref([]);
const caps = ref({});
const members = ref([]);
const me = ref('');
const loading = ref(true);
const creating = ref(false);
const off = ref(false);
const failed = ref('');
const search = ref(null);
const rowsEl = ref(null);

const groups = computed(() => groupProjects(projects.value, filter.value, q.value));
const emptyLine = computed(() => {
  if (q.value.trim()) return 'No project matches.';
  return filter.value === 'archived' ? 'Nothing archived.' : 'Nothing here: every project is done or archived.';
});

// Reads overlap (a teammate's change while the first read is out): only the latest may write.
let latest = 0;
async function load({ quiet = false } = {}) {
  const id = ++latest;
  if (!quiet) loading.value = true;
  try {
    const [page, roster, user] = await Promise.all([
      loadAllProjects(api, teamId.value),
      api.listTeamMembers(teamId.value),
      api.fetchUser(),
    ]);
    if (id !== latest) return;
    projects.value = page.projects;
    caps.value = page.caps;
    members.value = roster.members || [];
    me.value = user?.id || '';
    failed.value = '';
  } catch (err) {
    if (id !== latest) return;
    // 403 is Projects turned off (a team you are not in is 404): the team's
    // own read then hides Projects from its navigation.
    if (err.status === 403) {
      off.value = true;
      refreshTeam();
    } else if (lostTeam(err)) leaveTeam();
    else if (projects.value.length) notifyError(err.message);
    else failed.value = err.message;
  } finally {
    if (id === latest) loading.value = false;
  }
}

async function refreshTeam() {
  await store.refresh(teamId.value).catch(() => {});
}

function openNew() {
  if (off.value) return;
  creating.value = true;
}

async function onCreated(detail) {
  creating.value = false;
  notifySuccess(`${detail.project.name} created`);
  // A first project set the team's key: the team is read again for it.
  if (detail.teamVersion) await refreshTeam();
  router.push(link(`/projects/${detail.project.id}`));
}

// ↑ ↓ move through the rows, from the search too; Enter opens one (a link
// already does); Esc goes back to the search, and from it, out.
const rows = () => [...(rowsEl.value?.querySelectorAll('[data-row]') || [])];
function move(step) {
  const all = rows();
  const at = all.indexOf(document.activeElement);
  const next = all[Math.min(all.length - 1, Math.max(0, at < 0 ? 0 : at + step))];
  next?.focus();
  return !!next;
}
function onRowKey(e) {
  if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
    if (move(e.key === 'ArrowDown' ? 1 : -1)) e.preventDefault();
  } else if (e.key === 'Escape') {
    e.stopPropagation();
    search.value?.focus();
  }
}
function onSearchKey(e) {
  if (e.key === 'ArrowDown') {
    e.preventDefault();
    e.stopPropagation();
    move(0);
  } else if (e.key === 'Escape') {
    e.stopPropagation();
    if (q.value) q.value = '';
    else e.target.blur();
  }
}

useShortcuts({
  'new-project': openNew,
  'focus-search': async () => {
    if (creating.value) return;
    await nextTick();
    search.value?.focus();
  },
});

// An issue's change moves a project's progress and who is working on it:
// read again once a burst of them settles.
const loadSoon = debounced(() => load({ quiet: true }), 300);
onBeforeUnmount(() => loadSoon.cancel());
useProjectEvents(() => teamId.value, (ev) => (ev?.type?.startsWith('issue.') ? loadSoon() : load({ quiet: true })), { issues: true });
// A row's meter: completed of all but the rejected, counted apart.
function meterOf(p) {
  const { done, total, rejected } = projectProgress(p);
  return { done, total, rejected };
}
onMounted(load);
</script>

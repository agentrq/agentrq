<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <!-- Laid out by its own width, not the window's (useNarrowLayout): beside
       the desktop side panel it is a phone's width, and shows what a phone
       does. `@min-[40rem]:`, `@min-[48rem]:` and `@min-[64rem]:` are `sm:`,
       `md:` and `lg:` measured against this element. -->
  <div ref="layoutRef" class="@container flex flex-col h-full w-full bg-transparent">
    
    <div v-if="loading" class="flex-1 flex items-center justify-center py-20">
      <LoadingState :label="waiting ? SERVER_AWAY : 'Loading workspace context…'" />
    </div>
    
    <div v-else-if="error" data-test="workspace-error" class="m-4 text-center text-sm font-bold text-red-600 dark:text-red-400 border border-red-300 dark:border-red-500/30 bg-red-50 dark:bg-red-500/10 p-4 rounded-sm">
      {{ error }}
    </div>
    
    <template v-else>
      <!-- Global Header, not over an open task: the sidebar names the workspace
           and the task's own row leads back to the list. A board keeps it. -->
      <div class="w-full px-4 py-2 mb-6 shrink-0 flex flex-col @min-[40rem]:flex-row @min-[40rem]:items-start justify-between gap-3 @min-[40rem]:gap-4"
           :class="selectedTaskId && (isFullPane ? 'hidden @min-[40rem]:flex' : 'hidden')" data-test="workspace-header">
        
        <!-- Title Row -->
        <div class="flex items-center gap-3 min-w-0 flex-1">
          <!-- Agent Status Heartbeat -->
          <div class="flex items-center justify-center shrink-0 cursor-help"
               @mouseenter="tooltipStore.show($event, statusDot.label, 'bottom')"
               @mouseleave="tooltipStore.hide()">
            <div :class="statusDot.dot" data-test="workspace-status-dot"
                 class="w-2 h-2 @min-[48rem]:w-2.5 @min-[48rem]:h-2.5 rounded-full transition-colors duration-500"></div>
          </div>

          <div class="flex flex-col min-w-0 flex-1">
            <h1 class="text-lg @min-[48rem]:text-2xl font-black text-gray-800 dark:text-zinc-200 tracking-tight leading-tight truncate">
              <span v-if="isFullPane" class="opacity-50 cursor-pointer hover:opacity-100" title="Back to the task list" @click="router.push(listPath)">{{ toKebabCase(workspace?.name) }}</span>
              <span v-else>{{ toKebabCase(workspace?.name) || 'Workspace' }}</span>
              <!-- A span, not a <template>: page translation drops the empty
                   text nodes marking a fragment's ends, and removing it then
                   throws, breaking every later patch of this page. -->
              <span v-if="isFullPane">
                <span class="mx-1.5 text-gray-300 dark:text-zinc-700 font-medium">/</span>
                <span class="text-gray-400 dark:text-zinc-500">{{ sectionLabel }}</span>
              </span>
            </h1>
          </div>
        </div>
        
        <!-- Stats & Actions Row -->
        <div class="flex items-center gap-4 shrink-0 justify-between @min-[40rem]:justify-end">
          <div class="flex items-center gap-2">
            <!-- How to reach the finder.
                 Beside the controls because that is where someone looks when
                 they want to get somewhere, and a keystroke nobody discovers is
                 a keystroke nobody uses. Hidden below `lg`: the row is already
                 tight at that width, and a hint is the first thing that should
                 give up its space. Not a button — it says which key to press,
                 and pressing it is the thing being taught. -->
            <span v-if="findTaskHint" class="hidden @min-[64rem]:flex items-center gap-1.5 mr-1 text-gray-400 dark:text-zinc-500 select-none">
              <kbd class="font-sans text-[9px] font-black uppercase tracking-widest border border-gray-200 dark:border-zinc-700 rounded px-1.5 py-[5px] [text-box:trim-both_cap_alphabetic] bg-white dark:bg-zinc-900">{{ findTaskHint.keys }}</kbd>
              <span class="text-[10px] font-medium">{{ findTaskHint.label }}</span>
            </span>

            <!-- Filters Toggle & Menu Wrapper -->
            <div class="relative flex items-center">
              <!-- Mobile Search Button -->
              <ToolbarIconButton icon="search" label="Search Tasks" @click="openSearch" class="@min-[48rem]:hidden mr-1" />

              <ToolbarIconButton icon="filters" label="Filters" :pressed="showMobileFilters" @click="showMobileFilters = !showMobileFilters" class="@min-[48rem]:hidden" />

              <!-- The task lists and the board (Top Right) -->
              <TaskViewSwitcher v-if="showMobileFilters || !isMobile" :workspace-id="listId"
                   @navigate="showMobileFilters = false"
                   class="mr-2 transition-all duration-300"
                   :class="[showMobileFilters ? 'absolute top-10 left-0 z-50 flex shadow-2xl border-gray-900 dark:border-white w-max animate-in fade-in slide-in-from-top-2' : 'hidden @min-[48rem]:flex items-center']" />
            </div>

            <ToolbarIconButton icon="analytics" label="Analytics" @click="router.push(`/workspaces/${listId}/analytics`)" />
            <!-- This workspace's skills: the sidebar has no Skills page. Not
                 on its settings, whose own Skills tab is the same place. -->
            <ToolbarIconButton v-if="!workspace?.archivedAt && sectionLabel !== 'Settings'" data-test="workspace-skills-link" icon="skills" label="Skills" @click="router.push(skillsTabPath(workspaceId))" />
            <!-- Watch the agent working here.
                 Beside the other workspace-wide controls, and present with a
                 task open or not, because it is the workspace's agent rather
                 than any one task's. Drawn only when there is a live session
                 to open and only for Claude Code, which is the kind this page
                 offers no other way to reach. -->
            <!-- Yellow while its agent's question waits there for the person. -->
            <ToolbarIconButton v-if="terminalOffered" data-test="workspace-terminal" icon="terminal"
                               :tone="terminalWaiting ? 'waiting' : 'live'"
                               :label="terminalSays"
                               @click="router.push(terminalPath)" />
            <!-- The same icon in the offline grey, while no agent runs here:
                 it opens the start panel, which a phone otherwise keeps
                 hidden behind the task list. A wide screen already shows it. -->
            <ToolbarIconButton v-else-if="isMobile && !isAgentConnected && !workspace?.archivedAt" data-test="workspace-start-agent"
                               icon="terminal" tone="off" label="Start an agent" @click="openStartAgent" />
            <ToolbarIconButton v-if="!workspace?.archivedAt" icon="settings" label="Workspace Settings" @click="router.push(`/workspaces/${workspaceId}/settings`)" />
            <!-- What extensions offer for this workspace. After our own items
                 and behind a divider, so installing something never shuffles
                 the button somebody's hand already knows. -->
            <template v-if="extensionActions.length > 0">
              <ToolbarDivider />
              <button v-for="action in extensionActions" :key="`${action.owner}:${action.id}`"
                      @click="runExtensionAction(action)"
                      class="h-8 px-2.5 text-[10px] font-bold uppercase tracking-wider text-gray-500 dark:text-zinc-400 hover:text-black dark:hover:text-white hover:bg-gray-100 dark:hover:bg-zinc-800 bg-white dark:bg-zinc-900 border border-gray-100 dark:border-zinc-800 rounded-lg transition-all shadow-sm flex items-center"
                      :title="`${action.label} — ${action.owner}`">
                {{ action.label }}
              </button>
            </template>

            <ToolbarDivider />
            <PageActionButton v-if="!workspace?.archivedAt" @click="router.push(`/workspaces/${workspaceId}/tasks/new`)"
                              title="New Task" aria-label="New Task">
              <span class="hidden @min-[40rem]:inline">New Task</span>
            </PageActionButton>
          </div>
        </div>
      </div>

      <!-- What the agent's terminal shows: its waiting question, or a stopped
           agent's last screen. -->
      <TerminalText :asking="questionHere" :screen="terminalScreen"
                    :screen-at="terminalScreenAt" :to="terminalQuestionPath || (terminalOffered ? terminalPath : '')" class="shrink-0" />
      <NoAnswer :workspace-id="workspaceId" :since="noAnswerSince" :session-id="workspace?.noAnswerSessionId" />

      <!-- Content Area (Split Pane) -->
      <div class="flex flex-col @min-[48rem]:flex-row flex-1 min-h-0 w-full bg-transparent">
        <!-- Tasks Sidebar (Left Pane) -->
        <!-- The list or the open task, never both: the sidebar already names what
             each agent is on, so beside a task the list only said it again. -->
        <div v-show="!isFullPane && !selectedTaskId && !forkPage && !startPage" data-test="workspace-list"
             class="w-full h-full flex flex-col min-h-0 bg-transparent" :class="listAlone ? 'flex-1' : '@min-[48rem]:w-96 shrink-0 @min-[48rem]:border-r border-gray-100 dark:border-zinc-800'">
          
          <!-- A wide screen's start panel says it beside the list. -->
          <AgentOfflineNotice v-if="isMobile && !isAgentConnected" :workspace="workspace" only-held class="mx-3 mb-2" />

          <!-- Task Feed Area -->
          <div class="flex-1 flex flex-col min-h-0 overflow-hidden">
          <TaskFeed
            ref="taskFeed"
            :workspaceId="listId"
            :initialTasks="tasks"
            :liveEvents="events"
            :isArchived="!!workspace?.archivedAt"
            :isAgentConnected="isAgentConnected"
            :filter="activeFilter"
            :selectedTaskId="selectedTaskId"
            :narrow="isMobile"
            :wide="listAlone"
            @filter-change="activeFilter = $event"
            @tasks-updated="tasks = $event"
          />
        </div>
        </div>
    <!-- Task Detail / Analytics Pane (Right) -->
    <div v-show="selectedTaskId || isFullPane || (!isMobile && !listAlone) || startAgentShown || forkPage"
         class="flex-1 min-w-0 flex flex-col h-full bg-transparent">
      <router-view v-if="selectedTaskId || isFullPane" @shows-question="taskShowsQuestion = $event" @shows-no-answer="taskShowsNoAnswer = $event" />
      
      <!-- Empty state when no task is selected -->
      <!-- On a phone that opened it from the toolbar, a page of its own like
           the new-task screen's: no dashed box, so the picker keeps the width. -->
      <div v-else data-test="workspace-empty-pane"
           :class="startPage
             ? 'pt-2 px-2 pb-24'
             : 'justify-center-safe m-4 md:mb-0 p-8 bg-gray-50 dark:bg-zinc-900/50 rounded-sm border border-dashed border-gray-200 dark:border-zinc-800'"
           class="relative flex-1 min-h-0 overflow-y-auto custom-scrollbar flex flex-col items-center text-center h-full animate-in fade-in zoom-in-95 duration-500">

        <template v-if="!isAgentConnected">
          <!-- A phone shows this pane instead of the list: the way back. -->
          <button v-if="startPage" type="button" @click="closeStartAgent"
                  data-test="start-agent-back"
                  class="self-start mb-2 h-7 pr-2 flex items-center gap-1 text-xs font-bold text-gray-500 dark:text-zinc-400 hover:text-black dark:hover:text-white transition-colors">
            <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M15 19l-7-7 7-7" /></svg>
            Back to tasks
          </button>
          <!-- Folded away while the start form is open: its own heading
               says the same, and the form needs the room. -->
          <template v-if="!startFormOpen">
           <div class="w-16 h-16 bg-white dark:bg-zinc-800 rounded-sm border border-gray-100 dark:border-zinc-700 flex items-center justify-center mb-5 shadow-sm">
             <svg class="w-8 h-8 text-gray-400 dark:text-zinc-500" fill="none" viewBox="0 0 24 24" stroke="currentColor">
               <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.5" d="M13 10V3L4 14h7v7l9-11h-7z" />
             </svg>
           </div>
           <h3 class="text-xl font-black text-gray-800 dark:text-zinc-100 tracking-tight">{{ tasks.length === 0 && !toConfirm ? 'Start your first agent' : 'Agent is Offline' }}</h3>
           <p class="text-sm text-gray-500 dark:text-zinc-400 mt-2 max-w-[420px] leading-relaxed font-medium">
            {{ offlineIntro }}
           </p>
          </template>
           <!-- A machine is the one way to run an agent: with one online the
                panel starts it, and with none the button sets one up. -->
           <div class="w-full max-w-4xl flex flex-col items-center gap-3" :class="startFormOpen ? '' : 'mt-8'">
             <StartAgentPanel
               :workspace="workspace"
               :bare="startPage"
               @availability="canStartAgent = $event"
               @no-machine="noMachine = $event"
               @offline-machine="offlineMachine = $event"
               @confirm-machine="toConfirm = $event"
               @open="startFormOpen = $event"
             />
             <!-- A machine that is only down, usually after a restart, is
                  started again rather than set up anew. -->
             <CopyField v-if="offlineMachine" data-test="start-machine-again"
               class="w-full max-w-[420px] text-left" :value="SERVE_COMMAND" label="Start agentrqd" wrap
               copy-label="Copy command" />
             <router-link v-else-if="toConfirm" :to="`/machines/${toConfirm.id}`" data-test="confirm-machine"
               :class="['w-full max-w-[420px]', PRIMARY_BUTTON]">
               Confirm the machine
             </router-link>
             <router-link v-else-if="noMachine && !toConfirm" to="/machines" data-test="set-up-machine"
               :class="['w-full max-w-[420px]', PRIMARY_BUTTON]">
               Set up a machine
             </router-link>
           </div>
        </template>

        <template v-else-if="tasks.length === 0">
           <div class="w-16 h-16 bg-white dark:bg-zinc-800 rounded-sm border border-gray-100 dark:border-zinc-700 flex items-center justify-center mb-5 shadow-sm">
             <svg class="w-8 h-8 text-gray-400 dark:text-zinc-500" fill="none" viewBox="0 0 24 24" stroke="currentColor">
               <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.5" d="M12 4v16m8-8H4" />
             </svg>
           </div>
           <h3 class="text-xl font-black text-gray-800 dark:text-zinc-100 tracking-tight">No tasks yet</h3>
           <p class="text-sm text-gray-500 dark:text-zinc-400 mt-2 max-w-[420px] leading-relaxed font-medium">Agent is connected and ready. Create your first task to see the agent in action.</p>
           <button @click="router.push(`/workspaces/${workspaceId}/tasks/new`)" :class="['mt-8', PRIMARY_BUTTON]">
             Create First Task
           </button>
        </template>

        <template v-else>
          <div class="w-16 h-16 bg-white dark:bg-zinc-800 rounded-sm border border-gray-100 dark:border-zinc-700 flex items-center justify-center mb-5 shadow-sm">
            <svg class="w-8 h-8 text-gray-400 dark:text-zinc-500" fill="none" viewBox="0 0 24 24" stroke="currentColor">
               <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.5" d="M9 5H7a2 2 0 00-2 2v12a2 2 0 002 2h10a2 2 0 002-2V7a2 2 0 00-2-2h-2M9 5a2 2 0 002 2h2a2 2 0 002-2M9 5a2 2 0 012-2h2a2 2 0 012 2m-3 7h3m-3 4h3m-6-4h.01M9 16h.01" />
            </svg>
          </div>
          <h3 class="text-xl font-black text-gray-800 dark:text-zinc-100 tracking-tight">Select a task</h3>
          <p class="text-sm text-gray-500 dark:text-zinc-400 mt-2 max-w-[420px] leading-relaxed font-medium">Choose a task from the list to view its details, conversation history, and take actions.</p>
        </template>
      </div>
    </div>
      </div>
    </template>
    <ExtensionViewPanel v-if="extensionPanel" :view="extensionPanel" :values="extensionSurfaces.values"
                      @action="onExtensionAction" @input="extensionSurfaces.setValue"
                      @submit="extensionSurfaces.submit" @close="extensionSurfaces.dismiss" />
  </div>

  <!-- Modals -->
</template>

<script setup>
import { ref, onMounted, watch, computed, onUnmounted, inject, provide } from 'vue';
import { PRIMARY_BUTTON } from '../utils/formStyles';
import PageActionButton from '../components/PageActionButton.vue';
import { workspaceDot } from '../composables/useWorkspaceOverview';
import { useRoute, useRouter } from 'vue-router';
import { getWorkspace, fetchTasks, archiveWorkspace, unarchiveWorkspace, updateWorkspace, deleteWorkspace } from '../api';
import { useEventBus } from '../useEventBus';
import { useToasts } from '../composables/useToasts';
import { useTooltipStore } from '../stores/tooltipStore';
import { useViewport } from '../composables/useViewport';
import { useNarrowLayout } from '../composables/useNarrowLayout';
import { useWorkspaceStore } from '../stores/workspaceStore';
import { useFormat } from '../composables/useFormat';
import { shortcutHint, usesCommandKey } from '../composables/useKeyboardShortcuts';
import { usePlatformStore } from '../stores/platformStore';
import { useExtensionPages } from '../composables/useExtensionPages';
import { useWorkspaceTerminal } from '../composables/useWorkspaceTerminal';
import NoAnswer from '../components/NoAnswer.vue';
import { usePageMode } from '../composables/usePageMode';
import { SERVER_AWAY, useServerWait } from '../composables/useServerWait';
import { skillsTabPath } from '../composables/useSkills';
import { listWorkspaceId } from '../composables/useWorkspaceForks';
import ExtensionViewPanel from '../components/ExtensionViewPanel.vue';
import AgentOfflineNotice from '../components/AgentOfflineNotice.vue';
import TaskFeed from '../components/TaskFeed.vue';
import TaskViewSwitcher from '../components/TaskViewSwitcher.vue';
import ToolbarDivider from '../components/ToolbarDivider.vue';
import ToolbarIconButton from '../components/ToolbarIconButton.vue';
import LoadingState from '../components/LoadingState.vue';
import StartAgentPanel from '../components/StartAgentPanel.vue';
import TerminalText from '../components/TerminalText.vue';
import { useTerminalText } from '../composables/useTerminalText';
import CopyField from '../components/CopyField.vue';
import { SERVE_COMMAND } from '../composables/useDaemonInstall';

const { toKebabCase } = useFormat();

const route = useRoute();
const router = useRouter();
const { notifySuccess, notifyError } = useToasts();
// A phone's layout on a phone, and beside the desktop side panel. The board
// only follows the window: it is a page of its own, not a squeezed one.
const { isMobile: isMobileWindow } = useViewport();
const layoutRef = ref(null);
const isNarrow = useNarrowLayout(layoutRef);
const isMobile = computed(() => isMobileWindow.value || isNarrow.value);

const platformStore = usePlatformStore();
// Which modifier this keyboard has is a per-machine fact, so the hint is
// computed rather than written: ⌘K on a Mac, Ctrl+K everywhere else, in both
// the browser and the desktop app.
const findTaskHint = computed(() =>
  shortcutHint('find-task', { mac: usesCommandKey(platformStore.$state) })
);
// The board, with or without a card's chat open beside it.
const isBoard = computed(() => /\/board(\/chat\/[^/]+)?$/.test(route.path));
const workspaceStore = useWorkspaceStore();
// A fork's card open beside the board has the fork in the address, but the
// board and everything in its header are the parent's.
const workspaceId = computed(() => (isBoard.value && listWorkspaceId(workspaceStore.getWorkspace(route.params.id))) || route.params.id);
const selectedTaskId = computed(() => route.params.taskId);

// Full-width sub-views replace the task list/detail split pane.
const sectionLabel = computed(() => {
  if (route.path.endsWith('/settings') || route.path.includes('/settings/skills/')) return 'Settings';
  if (route.path.endsWith('/analytics')) return 'Analytics';
  if (isBoard.value) return 'Board';
  return '';
});
const isFullPane = computed(() => !!sectionLabel.value);

// Whether the list has the page to itself: on a wide screen with an agent and
// tasks. Without either, the pane beside it starts an agent or a first task.
const listAlone = computed(() => !isMobile.value && isAgentConnected.value && tasks.value.length > 0);

// The store first, because it is the copy the event stream keeps current. The
// locally fetched one is only a fallback for the moment before the shell's
// workspace list has landed.
const workspace = computed(() => workspaceStore.getWorkspace(workspaceId.value) || localWorkspace.value);
const localWorkspace = ref(null);
// A fork has no list of its own: its tasks are on its parent's.
const listId = computed(() => String(workspace.value?.forkOfId || workspaceId.value));
const listPath = computed(() => `/workspaces/${listId.value}`);
// So a fork's own address only starts its agent, and is left once one runs.
const forkPage = computed(() => listId.value !== String(workspaceId.value) && !isFullPane.value && !selectedTaskId.value);
const tasks = ref([]);
const loading = ref(true);
const error = ref(null);
const activeFilter = ref(route.query.filter || 'active');
const showMobileFilters = ref(false);

function openSearch() {
  window.dispatchEvent(new CustomEvent('open-command-palette'));
}

const tooltipStore = useTooltipStore();
const taskFeed = ref(null);

// The account's stream: a workspace's own leaves out its forks' tasks.
const { connect, disconnect, events, isConnected } = useEventBus();

const scheduledCount = computed(() => tasks.value.filter(t => t.status === 'cron').length);
const activeTaskCount = computed(() => tasks.value.length - scheduledCount.value);
const pendingInputCount = computed(() => tasks.value.filter(t => t.createdBy === 'agent' && (t.status === 'notstarted')).length);

// Derived, not stored. A ref set at load time is exactly what made this header
// dot lie until the page was reloaded.
const isAgentConnected = computed(() => workspace.value?.agentConnected === true);
// The sidebar's dot for this workspace, from the shell's task counts.
const taskOverview = inject('taskOverview', ref(new Map()));
const statusDot = computed(() => workspaceDot(taskOverview.value.get(workspaceId.value)?.counts, isAgentConnected.value, terminalWaiting.value));

// Which session is running here, so the header can offer a way into its
// terminal. Handed the connected flag as well as the id: it re-asks when an
// agent comes or goes, which is what keeps the button from outliving the
// session it opens.
const {
  offered: terminalOffered,
  to: terminalPath,
  label: terminalLabel,
} = useWorkspaceTerminal({ workspaceId, agentConnected: isAgentConnected });
// Whether its agent's question waits in the terminal: what the server last
// read, or the event stream said since. Never a copy kept from the page's
// load: a list read again after the answer would bring it back.
const terminalWaiting = computed(() => workspace.value?.agentAsking === true);
const terminalSays = computed(() => (terminalWaiting.value ? 'Claude Code is waiting for you in its terminal' : terminalLabel.value));
// An open task has no header above it, so it offers the terminal in its own row.
provide('chatTerminal', computed(() => (terminalOffered.value && !isFullPane.value
  ? { to: terminalPath.value, label: terminalSays.value, waiting: terminalWaiting.value } : null)));
// An open task that says it under its own working line is left to say it, so
// it is not said twice.
const taskShowsQuestion = ref(false);
// Likewise for an agent that does not answer.
const taskShowsNoAnswer = ref(false);
// From the store alone, which drops a warning no heartbeat repeats: a copy read
// for this page would keep it for good.
const listed = computed(() => workspaceStore.getWorkspace(workspaceId.value));
const noAnswerSince = computed(() => (isAgentConnected.value && !(selectedTaskId.value && taskShowsNoAnswer.value)
  ? listed.value?.noAnswerSince : null));
const questionHere = computed(() => terminalWaiting.value && !(selectedTaskId.value && taskShowsQuestion.value));
const { questionPath: terminalQuestionPath, screen: terminalScreen, screenAt: terminalScreenAt } = useTerminalText({
  workspaceId,
  asking: questionHere,
  // Unknown until the workspace is read: nothing is asked for before.
  connected: computed(() => workspace.value?.agentConnected),
});

// Reported by the panel, which is the thing that knows whether any machine is
// online: with one, the offline state says to start the agent; with none, to
// set a machine up.
const canStartAgent = ref(false);
const noMachine = ref(false);
// The machine to start again, when every one of them is only down.
const offlineMachine = ref(null);
// The one that waits to be confirmed, when there is no other to run on.
const toConfirm = ref(null);
const offlineIntro = computed(() => {
  const held = toConfirm.value;
  if (held) return `${held.name || held.hostname} waits to be confirmed, and no agent runs there until then.`;
  if (canStartAgent.value) return 'No agent is running here. Start one on your machine.';
  const down = offlineMachine.value;
  if (down) return `${down.name || down.hostname} is offline. On it, run this to start agentrqd again:`;
  return 'This workspace is offline. Set up a machine to run its agent.';
});
const startFormOpen = ref(false);

// Asked for from the header's offline terminal icon. In the URL, so a phone's
// back button returns to the list; gone once an agent connects.
const startAgentShown = computed(() => route.query.start === 'agent' && !isAgentConnected.value);
// A phone showing the start pane instead of the list.
const startPage = computed(() => (startAgentShown.value || forkPage.value) && isMobile.value);
// In the page mode on screen, as a team's workspace page is.
const { link } = usePageMode();
function openStartAgent() {
  router.push(link({
    path: `/workspaces/${workspaceId.value}`,
    query: { ...route.query, start: 'agent' },
  }));
}
function closeStartAgent() {
  const { start: _start, ...query } = route.query;
  router.push(link({ path: listPath.value, query }));
}

// A fork has no board or analytics of its own: both are its parent's.
const parentsTab = computed(() => {
  if (selectedTaskId.value || listId.value === String(route.params.id)) return '';
  return { Board: 'board', Analytics: 'analytics' }[sectionLabel.value] || '';
});
watch([forkPage, isAgentConnected, loading, parentsTab], ([onForkPage, connected, busy, tab]) => {
  if (!busy && tab) return router.replace(link({ path: `${listPath.value}/${tab}`, query: route.query }));
  if (busy || !onForkPage || !connected) return;
  const { start: _start, ...query } = route.query;
  router.replace(link({ path: listPath.value, query }));
}, { immediate: true });

/**
 * What extensions offer for this workspace.
 *
 * Asked per workspace, because a `when` on a header action gets to decide about
 * *this* one — and re-asked when the workspace changes, since the same
 * component serves every one of them.
 */
const { actions: extensionActions, load: loadExtensionActions, surfaces: extensionSurfaces } = useExtensionPages();
const extensionPanel = extensionSurfaces.panel;

function runExtensionAction(action) {
  extensionSurfaces.invoke(
    { owner: action.owner, id: action.id, surface: 'workspace-action' },
    { workspaceId: workspaceId.value },
  );
}

/**
 * A button inside the panel, handed back to whatever drew it.
 *
 * The panel carries the owner and id of the entry that produced it, so the
 * action goes to the same one. It is never interpreted here — it is a string
 * the extension chose, passed back verbatim as `normaliseNode` documents.
 */
function onExtensionAction(action) {
  const panel = extensionPanel.value;
  if (!panel) return;
  extensionSurfaces.invoke(
    { owner: panel.owner, id: panel.id, surface: 'workspace-action' },
    { workspaceId: workspaceId.value, action },
  );
}

watch(
  workspaceId,
  (id) => {
    if (id) loadExtensionActions({ workspaceId: id });
  },
  { immediate: true },
);

// A refusal the extension could not draw around — a narrowed grant, a `run`
// that threw. Silence here is indistinguishable from a button that does
// nothing, which is the failure this whole surface is most likely to have.
watch(extensionSurfaces.error, (reason) => {
  if (reason) notifyError(reason);
});

onMounted(() => {
  load();
});

onUnmounted(() => {
  disconnect();
});

watch(() => route.query.filter, (newFilter) => {
  activeFilter.value = newFilter || 'active';
});

// The kanban board is desktop-only; if a narrow viewport lands on /board
// (direct link or window resize), fall back to the list view.
watch([isMobileWindow, isBoard], ([mobile, board]) => {
  if (mobile && board) router.replace(`/workspaces/${route.params.id}${selectedTaskId.value ? `/tasks/${selectedTaskId.value}` : ''}`);
}, { immediate: true });

// Between a workspace and its forks the list stays, so it is not read again.
watch([workspaceId, listId], ([newId, list], [oldId, oldList]) => {
  if (newId && newId !== oldId) load(list !== oldList);
});

watch(isConnected, (val, old) => {
  if (val && old === false) {
    // Re-fetch everything if reconnected
    load(false);
  }
});

const { read, abandon, waiting } = useServerWait();

// The page on screen holds what somebody may be typing, in a task's box or in
// the settings, so a server that is away never takes it down: only an answer does.
async function load(showLoading = true) {
  abandon();
  if (showLoading) loading.value = true;
  try {
    const pRes = await read(() => getWorkspace(workspaceId.value));
    error.value = null;
    localWorkspace.value = pRes.workspace;
    workspaceStore.updateWorkspaceMetadata(pRes.workspace);
    if (!isConnected.value) connect();
  } catch (err) {
    if (err.status === 404) error.value = 'This workspace does not exist, or it was deleted.';
    else if (loading.value || err.status === 401) error.value = err.message;
  } finally {
    loading.value = false;
  }
}

async function handleArchive() { router.push(`/workspaces/${workspaceId.value}/settings`) }

watch(() => workspace.value?.name, (name) => {
  if (name) document.title = `${name} | AgentRQ`;
}, { immediate: true });
</script>

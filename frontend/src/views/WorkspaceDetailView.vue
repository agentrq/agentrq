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
      <LoadingState label="Loading workspace context…" />
    </div>
    
    <div v-else-if="error" class="flex-1 text-center py-6 text-sm font-bold text-red-600 border border-red-300 bg-red-50 p-4 rounded-sm">
      {{ error }}
    </div>
    
    <template v-else>
      <!-- Global Header -->
      <!-- Global Header -->
      <div class="w-full px-4 py-2 mb-6 shrink-0 flex flex-col @min-[40rem]:flex-row @min-[40rem]:items-start justify-between gap-3 @min-[40rem]:gap-4"
           :class="{'hidden @min-[40rem]:flex': selectedTaskId}">
        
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
              <span v-if="isFullPane" class="opacity-50 cursor-pointer hover:opacity-100" @click="router.push(`/workspaces/${workspaceId}`)">{{ toKebabCase(workspace?.name) }}</span>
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
              <button @click="openSearch" 
                      class="@min-[48rem]:hidden h-8 w-8 text-gray-500 hover:bg-gray-100 dark:hover:bg-zinc-800 bg-white dark:bg-zinc-900 border border-gray-100 dark:border-zinc-800 rounded-lg transition-all shadow-sm flex items-center justify-center shrink-0 mr-1" 
                      title="Search Tasks">
                <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2">
                  <path stroke-linecap="round" stroke-linejoin="round" d="M21 21l-6-6m2-5a7 7 0 11-14 0 7 7 0 0114 0z" />
                </svg>
              </button>

              <button @click="showMobileFilters = !showMobileFilters" 
                      class="@min-[48rem]:hidden h-8 w-8 text-gray-500 hover:bg-gray-100 dark:hover:bg-zinc-800 bg-white dark:bg-zinc-900 border border-gray-100 dark:border-zinc-800 rounded-lg transition-all shadow-sm flex items-center justify-center shrink-0" 
                      :class="{'bg-gray-100 dark:bg-zinc-800 text-black dark:text-white border-black dark:border-white': showMobileFilters}"
                      title="Filters">
                <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M3 4h13M3 8h9m-9 4h6m4 0l4-4m0 0l4 4m-4-4v12" /></svg>
              </button>

              <!-- Filters Segment Control (Top Right) -->
              <div v-if="showMobileFilters || !isMobile" 
                   class="h-8 p-0.5 bg-gray-100 dark:bg-zinc-800 rounded-md border border-gray-200 dark:border-zinc-700/50 mr-2 overflow-x-auto no-scrollbar transition-all duration-300"
                   :class="[showMobileFilters ? 'absolute top-10 left-0 z-50 flex shadow-2xl border-gray-900 dark:border-white w-max animate-in fade-in slide-in-from-top-2' : 'hidden @min-[48rem]:flex items-center']">
                <button v-for="f in filters" :key="f.id"
                        @click="selectFilter(f.id)"
                        @mouseenter="tooltipStore.show($event, f.label, 'bottom')"
                        @mouseleave="tooltipStore.hide()"
                        :class="[activeFilter === f.id ? 'bg-white dark:bg-zinc-700 text-black dark:text-white shadow-sm' : 'text-gray-500 dark:text-zinc-400 hover:text-gray-700 dark:hover:text-zinc-300']"
                        class="h-7 px-2 rounded-sm transition-all duration-200 flex items-center justify-center">
                  <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2">
                    <path stroke-linecap="round" stroke-linejoin="round" :d="f.icon" />
                  </svg>
                </button>
              </div>
            </div>

            <button @click="router.push(isBoard ? `/workspaces/${workspaceId}` : `/workspaces/${workspaceId}/board`)"
                    class="h-8 w-8 hover:text-black dark:hover:text-white hover:bg-gray-100 dark:hover:bg-zinc-800 border rounded-lg transition-all shadow-sm hidden @min-[48rem]:flex items-center justify-center"
                    :class="isBoard ? 'bg-gray-100 dark:bg-zinc-800 text-black dark:text-white border-black dark:border-white' : 'text-gray-500 dark:text-zinc-400 bg-white dark:bg-zinc-900 border-gray-100 dark:border-zinc-800'"
                    :title="isBoard ? 'List view' : 'Kanban board'">
              <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M4 5a1 1 0 011-1h3a1 1 0 011 1v14a1 1 0 01-1 1H5a1 1 0 01-1-1V5zM15 5a1 1 0 011-1h3a1 1 0 011 1v9a1 1 0 01-1 1h-3a1 1 0 01-1-1V5z" /></svg>
            </button>
            <button @click="router.push(`/workspaces/${workspaceId}/analytics`)" class="h-8 w-8 text-gray-500 dark:text-zinc-400 hover:text-black dark:hover:text-white hover:bg-gray-100 dark:hover:bg-zinc-800 bg-white dark:bg-zinc-900 border border-gray-100 dark:border-zinc-800 rounded-lg transition-all shadow-sm flex items-center justify-center" title="Analytics">
              <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M7 12l3-3 3 3 4-4M8 21l4-4 4 4M3 4h18M4 4h16v12a1 1 0 01-1 1H5a1 1 0 01-1-1V4z" /></svg>
            </button>
            <!-- This workspace's skills: the sidebar has no Skills page. Not
                 on its settings, whose own Skills tab is the same place. -->
            <button v-if="!workspace?.archivedAt && sectionLabel !== 'Settings'" data-test="workspace-skills-link" @click="router.push(skillsTabPath(workspaceId))" class="h-8 w-8 text-gray-500 dark:text-zinc-400 hover:text-black dark:hover:text-white hover:bg-gray-100 dark:hover:bg-zinc-800 bg-white dark:bg-zinc-900 border border-gray-100 dark:border-zinc-800 rounded-lg transition-all shadow-sm flex items-center justify-center" title="Skills" aria-label="Skills">
              <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M12 11.5v9M12 11.5c-2-1.3-4.5-2-7.5-2V19c3 0 5.5.7 7.5 2M12 11.5c2-1.3 4.5-2 7.5-2V19c-3 0-5.5.7-7.5 2M15.5 1.5c.3 1.6 1.4 2.7 3 3-1.6.3-2.7 1.4-3 3-.3-1.6-1.4-2.7-3-3 1.6-.3 2.7-1.4 3-3zM8 3.5c.2.9.6 1.3 1.5 1.5-.9.2-1.3.6-1.5 1.5-.2-.9-.6-1.3-1.5-1.5.9-.2 1.3-.6 1.5-1.5z" /></svg>
            </button>
            <!-- Watch the agent working here.
                 Beside the other workspace-wide controls, and present with a
                 task open or not, because it is the workspace's agent rather
                 than any one task's. Drawn only when there is a live session
                 to open and only for Claude Code, which is the kind this page
                 offers no other way to reach. -->
            <!-- Yellow while its agent's question waits there for the person. -->
            <button v-if="terminalOffered"
                    @click="router.push(terminalPath)"
                    data-test="workspace-terminal"
                    class="h-8 w-8 hover:text-black dark:hover:text-white hover:bg-gray-100 dark:hover:bg-zinc-800 bg-white dark:bg-zinc-900 border rounded-lg transition-all shadow-sm flex items-center justify-center"
                    :class="terminalWaiting ? 'text-yellow-500 dark:text-yellow-400 border-yellow-300 dark:border-yellow-500/50' : 'text-emerald-600 dark:text-emerald-400 border-gray-100 dark:border-zinc-800'"
                    :title="terminalWaiting ? 'Claude Code is waiting for you in its terminal' : terminalLabel">
              <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M6.75 7.5l3 2.25-3 2.25m4.5 0h3m-9 8.25h13.5A2.25 2.25 0 0021 18V6a2.25 2.25 0 00-2.25-2.25H5.25A2.25 2.25 0 003 6v12a2.25 2.25 0 002.25 2.25z" /></svg>
            </button>
            <!-- The same icon in the offline grey, while no agent runs here:
                 it opens the start panel, which a phone otherwise keeps
                 hidden behind the task list. A wide screen already shows it. -->
            <button v-else-if="isMobile && !isAgentConnected && !workspace?.archivedAt"
                    @click="openStartAgent"
                    data-test="workspace-start-agent"
                    class="h-8 w-8 text-gray-400 dark:text-zinc-500 hover:text-black dark:hover:text-white hover:bg-gray-100 dark:hover:bg-zinc-800 bg-white dark:bg-zinc-900 border border-gray-100 dark:border-zinc-800 rounded-lg transition-all shadow-sm flex items-center justify-center"
                    title="Start an agent" aria-label="Start an agent">
              <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M6.75 7.5l3 2.25-3 2.25m4.5 0h3m-9 8.25h13.5A2.25 2.25 0 0021 18V6a2.25 2.25 0 00-2.25-2.25H5.25A2.25 2.25 0 003 6v12a2.25 2.25 0 002.25 2.25z" /></svg>
            </button>
            <button v-if="!workspace?.archivedAt" @click="router.push(`/workspaces/${workspaceId}/settings`)" class="h-8 w-8 text-gray-500 dark:text-zinc-400 hover:text-black dark:hover:text-white hover:bg-gray-100 dark:hover:bg-zinc-800 bg-white dark:bg-zinc-900 border border-gray-100 dark:border-zinc-800 rounded-lg transition-all shadow-sm flex items-center justify-center" title="Workspace Settings">
              <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M10.325 4.317c.426-1.756 2.924-1.756 3.35 0a1.724 1.724 0 002.573 1.066c1.543-.94 3.31.826 2.37 2.37a1.724 1.724 0 001.065 2.572c1.756.426 1.756 2.924 0 3.35a1.724 1.724 0 00-1.066 2.573c.94 1.543-.826 3.31-2.37 2.37a1.724 1.724 0 00-2.572 1.065c-.426 1.756-2.924 1.756-3.35 0a1.724 1.724 0 00-2.573-1.066c-1.543.94-3.31-.826-2.37-2.37a1.724 1.724 0 00-1.065-2.572c-1.756-.426-1.756-2.924 0-3.35a1.724 1.724 0 001.066-2.573c-.94-1.543.826-3.31 2.37-2.37.996.608 2.296.07 2.572-1.065z" /></svg>
            </button>
            <!-- What extensions offer for this workspace. After our own items
                 and behind a divider, so installing something never shuffles
                 the button somebody's hand already knows. -->
            <template v-if="extensionActions.length > 0">
              <div class="w-px h-4 bg-gray-200 dark:bg-zinc-800"></div>
              <button v-for="action in extensionActions" :key="`${action.owner}:${action.id}`"
                      @click="runExtensionAction(action)"
                      class="h-8 px-2.5 text-[10px] font-bold uppercase tracking-wider text-gray-500 dark:text-zinc-400 hover:text-black dark:hover:text-white hover:bg-gray-100 dark:hover:bg-zinc-800 bg-white dark:bg-zinc-900 border border-gray-100 dark:border-zinc-800 rounded-lg transition-all shadow-sm flex items-center"
                      :title="`${action.label} — ${action.owner}`">
                {{ action.label }}
              </button>
            </template>

            <div class="w-px h-4 bg-gray-200 dark:bg-zinc-800"></div>
            <PageActionButton v-if="!workspace?.archivedAt" @click="router.push(`/workspaces/${workspaceId}/tasks/new`)"
                              title="New Task" aria-label="New Task">
              <span class="hidden @min-[40rem]:inline">New Task</span>
            </PageActionButton>
          </div>
        </div>
      </div>

      <!-- Content Area (Split Pane) -->
      <div class="flex flex-col @min-[48rem]:flex-row flex-1 min-h-0 w-full bg-transparent">
        <!-- Tasks Sidebar (Left Pane) -->
        <div v-show="!isFullPane && (!selectedTaskId || !isMobile) && !(startAgentShown && isMobile)" class="w-full @min-[48rem]:w-96 shrink-0 h-full flex flex-col min-h-0 bg-transparent @min-[48rem]:border-r border-gray-100 dark:border-zinc-800">
          
          <!-- Task Feed Area -->
          <div class="flex-1 flex flex-col min-h-0 overflow-hidden">
          <TaskFeed
            ref="taskFeed"
            :workspaceId="workspaceId"
            :initialTasks="tasks"
            :liveEvents="events"
            :isArchived="!!workspace?.archivedAt"
            :isAgentConnected="isAgentConnected"
            :filter="activeFilter"
            :selectedTaskId="selectedTaskId"
            :narrow="isMobile"
            @filter-change="activeFilter = $event"
            @tasks-updated="tasks = $event"
          />
        </div>
        </div>
    <!-- Task Detail / Analytics Pane (Right) -->
    <div v-show="selectedTaskId || isFullPane || !isMobile || startAgentShown"
         class="flex-1 min-w-0 flex flex-col h-full bg-transparent">
      <router-view v-if="selectedTaskId || isFullPane" />
      
      <!-- Empty state when no task is selected -->
      <div v-else class="relative flex-1 min-h-0 overflow-y-auto custom-scrollbar flex flex-col items-center justify-center-safe m-4 md:mb-0 p-8 text-center h-full bg-gray-50 dark:bg-zinc-900/50 rounded-sm border border-dashed border-gray-200 dark:border-zinc-800 animate-in fade-in zoom-in-95 duration-500">
        
        <template v-if="!isAgentConnected">
          <!-- A phone shows this pane instead of the list: the way back. -->
          <button v-if="startAgentShown && isMobile" type="button" @click="closeStartAgent"
                  data-test="start-agent-back"
                  class="absolute top-2 left-2 h-7 pr-2 flex items-center gap-1 text-xs font-bold text-gray-500 dark:text-zinc-400 hover:text-black dark:hover:text-white transition-colors">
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
           <h3 class="text-xl font-black text-gray-800 dark:text-zinc-100 tracking-tight">{{ tasks.length === 0 ? 'Start your first agent' : 'Agent is Offline' }}</h3>
           <p class="text-sm text-gray-500 dark:text-zinc-400 mt-2 max-w-[420px] leading-relaxed font-medium">
            {{ offlineIntro }}
           </p>
          </template>
           <!-- A machine is the one way to run an agent: with one online the
                panel starts it, and with none the button sets one up. -->
           <div class="w-full max-w-4xl flex flex-col items-center gap-3" :class="startFormOpen ? '' : 'mt-8'">
             <StartAgentPanel
               :workspace="workspace"
               @availability="canStartAgent = $event"
               @no-machine="noMachine = $event"
               @offline-machine="offlineMachine = $event"
               @open="startFormOpen = $event"
             />
             <!-- A machine that is only down, usually after a restart, is
                  started again rather than set up anew. -->
             <CopyField v-if="offlineMachine" data-test="start-machine-again"
               class="w-full max-w-[420px] text-left" :value="SERVE_COMMAND" label="Start agentrqd" wrap
               copy-label="Copy command" @copied="notifySuccess('Command copied')" />
             <router-link v-else-if="noMachine" to="/machines" data-test="set-up-machine"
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
import { ref, onMounted, watch, computed, onUnmounted, inject } from 'vue';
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
import { teamIdOf, withTeam } from '../composables/useTeamMode';
import { skillsTabPath } from '../composables/useSkills';
import ExtensionViewPanel from '../components/ExtensionViewPanel.vue';
import TaskFeed from '../components/TaskFeed.vue';
import LoadingState from '../components/LoadingState.vue';
import StartAgentPanel from '../components/StartAgentPanel.vue';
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
const workspaceId = computed(() => route.params.id);
const selectedTaskId = computed(() => route.params.taskId);

// The board, with or without a card's chat open beside it.
const isBoard = computed(() => /\/board(\/chat\/[^/]+)?$/.test(route.path));
// Full-width sub-views replace the task list/detail split pane.
const sectionLabel = computed(() => {
  if (route.path.endsWith('/settings') || route.path.includes('/settings/skills/')) return 'Settings';
  if (route.path.endsWith('/analytics')) return 'Analytics';
  if (isBoard.value) return 'Board';
  return '';
});
const isFullPane = computed(() => !!sectionLabel.value);

const workspaceStore = useWorkspaceStore();
// The store first, because it is the copy the event stream keeps current. The
// locally fetched one is only a fallback for the moment before the shell's
// workspace list has landed.
const workspace = computed(() => workspaceStore.getWorkspace(workspaceId.value) || localWorkspace.value);
const localWorkspace = ref(null);
const tasks = ref([]);
const loading = ref(true);
const error = ref(null);
const activeFilter = ref(route.query.filter || 'active');
const showMobileFilters = ref(false);

function openSearch() {
  window.dispatchEvent(new CustomEvent('open-command-palette'));
}

const tooltipStore = useTooltipStore();
const filters = [
  { id: 'active', label: 'Active', icon: 'M4 6a2 2 0 012-2h2a2 2 0 012 2v2a2 2 0 01-2 2H6a2 2 0 01-2-2V6zM14 6a2 2 0 012-2h2a2 2 0 012 2v2a2 2 0 01-2 2h-2a2 2 0 01-2-2V6zM4 16a2 2 0 012-2h2a2 2 0 012 2v2a2 2 0 01-2 2H6a2 2 0 01-2-2v-2zM14 16a2 2 0 012-2h2a2 2 0 012 2v2a2 2 0 01-2 2h-2a2 2 0 01-2-2v-2z' },
  { id: 'notstarted', label: 'Not Started', icon: 'M9 5H7a2 2 0 00-2 2v12a2 2 0 002 2h10a2 2 0 002-2V7a2 2 0 00-2-2h-2M9 5a2 2 0 002 2h2a2 2 0 002-2M9 5a2 2 0 012-2h2a2 2 0 012 2' },
  { id: 'pending', label: 'Pending on Me', icon: 'M10 9v6m4-6v6m7-3a9 9 0 11-18 0 9 9 0 0118 0z' },
  { id: 'ongoing', label: 'Ongoing', icon: 'M13 10V3L4 14h7v7l9-11h-7z' },
  { id: 'completed', label: 'Completed', icon: 'M9 12l2 2 4-4m6 2a9 9 0 11-18 0 9 9 0 0118 0z' },
  { id: 'scheduled', label: 'Scheduled', icon: 'M12 8v4l3 3m6-3a9 9 0 11-18 0 9 9 0 0118 0z' }
];
const taskFeed = ref(null);

const { connect, disconnect, events, isConnected } = useEventBus(workspaceId);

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

// Reported by the panel, which is the thing that knows whether any machine is
// online: with one, the offline state says to start the agent; with none, to
// set a machine up.
const canStartAgent = ref(false);
const noMachine = ref(false);
// The machine to start again, when every one of them is only down.
const offlineMachine = ref(null);
const offlineIntro = computed(() => {
  if (canStartAgent.value) return 'No agent is running here. Start one on your machine.';
  const down = offlineMachine.value;
  if (down) return `${down.name || down.hostname} is offline. On it, run this to start agentrqd again:`;
  return 'This workspace is offline. Set up a machine to run its agent.';
});
const startFormOpen = ref(false);

// Asked for from the header's offline terminal icon. In the URL, so a phone's
// back button returns to the list; gone once an agent connects.
const startAgentShown = computed(() => route.query.start === 'agent' && !isAgentConnected.value);
function openStartAgent() {
  router.push(withTeam({
    path: `/workspaces/${workspaceId.value}`,
    query: { ...route.query, start: 'agent' },
  }, teamIdOf(route)));
}
function closeStartAgent() {
  const { start: _start, ...query } = route.query;
  router.push(withTeam({ path: `/workspaces/${workspaceId.value}`, query }, teamIdOf(route)));
}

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

function selectFilter(filterId) {
  activeFilter.value = filterId;
  if (isMobile.value) {
    showMobileFilters.value = false;
  }
  tooltipStore.hide();
  // Navigate to unselect task and update active filter in URL
  router.push(withTeam({
    path: `/workspaces/${workspaceId.value}`,
    query: { ...route.query, filter: filterId }
  }, teamIdOf(route)));
}

watch(() => route.query.filter, (newFilter) => {
  activeFilter.value = newFilter || 'active';
});

// The kanban board is desktop-only; if a narrow viewport lands on /board
// (direct link or window resize), fall back to the list view.
watch([isMobileWindow, isBoard], ([mobile, board]) => {
  if (mobile && board) router.replace(`/workspaces/${workspaceId.value}${selectedTaskId.value ? `/tasks/${selectedTaskId.value}` : ''}`);
}, { immediate: true });

watch(workspaceId, (newId) => {
  if (newId) {
    disconnect();
    load();
  }
});

watch(isConnected, (val, old) => {
  if (val && old === false) {
    // Re-fetch everything if reconnected
    load(false);
  }
});

async function load(showLoading = true) {
  if (showLoading) loading.value = true;
  try {
    const pRes = await getWorkspace(workspaceId.value);
    localWorkspace.value = pRes.workspace;
    workspaceStore.updateWorkspaceMetadata(pRes.workspace);
    if (!isConnected.value) connect();
  } catch (err) {
    error.value = err.message;
  } finally {
    loading.value = false;
  }
}

async function handleArchive() { router.push(`/workspaces/${workspaceId.value}/settings`) }

watch(() => workspace.value?.name, (name) => {
  if (name) document.title = `${name} | AgentRQ`;
}, { immediate: true });
</script>

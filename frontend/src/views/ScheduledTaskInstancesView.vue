<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <div class="h-full flex flex-col w-full max-w-full overflow-x-hidden bg-transparent" v-if="!loading">


    <!-- Error -->
    <div v-if="error" class="mt-6 text-center py-8 text-sm font-bold text-red-600 dark:text-red-400 border border-red-200 dark:border-red-500/30 bg-red-50 dark:bg-red-500/10 rounded-sm m-6">
      {{ error }}
    </div>

    <div v-else class="flex-1 flex flex-col min-h-0 overflow-y-auto custom-scrollbar w-full">
      <!-- Main Detail Section (Matching KeywordInbox Design) -->
      <div v-if="scheduledTask" class="px-4 py-2 mb-6">
        <div class="flex flex-col gap-1">
          <!-- Top Metadata Row -->

          <!-- Title -->
          <div class="flex items-center justify-between gap-4">
            <div class="flex items-center gap-2 min-w-0">
              <button @click="router.push(taskListPath(route, workspaceStore.getWorkspace(route.params.id)?.forkOfId || route.params.id))" data-test="task-back" class="h-7 w-7 -ml-1.5 shrink-0 text-gray-500 hover:text-black dark:hover:text-white transition-colors flex items-center justify-center" title="Back to tasks">
                <svg class="w-4.5 h-4.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5"><path stroke-linecap="round" stroke-linejoin="round" d="M15 19l-7-7 7-7" /></svg>
              </button>
              <h1 class="text-lg md:text-xl font-black text-gray-800 dark:text-zinc-200 tracking-tight leading-tight truncate">
                {{ scheduledTask.title }}
              </h1>
            </div>
            <div class="flex items-center gap-3 shrink-0">
              <div class="flex items-center gap-2 px-4 py-2 text-[10px] font-black text-gray-700 dark:text-zinc-200 bg-gray-100 dark:bg-zinc-800 rounded-sm border border-transparent h-8">
                <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 8v4l3 3m6-3a9 9 0 11-18 0 9 9 0 0118 0z" /></svg>
                <span>RUNS {{ formatCron(scheduledTask.cronSchedule).toUpperCase() }}</span>
              </div>
            </div>
          </div>

          <!-- Secondary Metadata -->
          <div class="flex flex-wrap items-center gap-4 text-[9px] text-gray-500 dark:text-zinc-500 font-bold uppercase tracking-wider">
            <div class="flex items-center gap-2">
              <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M8 7V3m8 4V3m-9 8h10M5 21h14a2 2 0 002-2V7a2 2 0 00-2-2H5a2 2 0 00-2 2v12a2 2 0 002 2z" /></svg>
              <span v-if="scheduledTask.status === 'paused'" data-test="schedule-paused">Paused, as somebody left the account. An admin can start it again.</span>
              <span v-else data-test="schedule-next-run">{{ scheduledTask.missedAt ? '' : 'NEXT RUN: ' }}{{ getNextRunDateTime(scheduledTask.cronSchedule, scheduledTask.missedAt) }}</span>
            </div>
            <div class="flex items-center gap-2">
              <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M7 20l4-16m2 16l4-16" /></svg>
              <span>{{ workspaceName }}</span>
            </div>
          </div>

          <div v-if="scheduledTask.body" class="mt-1">
            <div @click="expandDescription"
                 :class="[
                   isDescriptionCollapsed 
                     ? 'truncate text-[11px] text-gray-500 dark:text-zinc-500 py-1 cursor-pointer font-medium hover:text-gray-800 dark:hover:text-zinc-100' 
                     : 'p-3 bg-gray-50/50 dark:bg-zinc-800/30 rounded-xl border border-gray-100 dark:border-zinc-800 text-[13px] text-gray-600 dark:text-zinc-300 animate-in fade-in slide-in-from-top-1 duration-200'
                 ]"
                 class="transition-all">
              <div v-if="isDescriptionCollapsed">
                {{ stripNote(scheduledTask.body) }}
              </div>
              <div v-else>
                <div class="flex items-center justify-between mb-1.5 pb-1 border-b border-gray-100 dark:border-zinc-800/60">
                  <span class="text-[9px] font-semibold text-gray-400 dark:text-zinc-500 uppercase tracking-wider"></span>
                  <div class="flex items-center gap-1.5">
                    <button type="button" @click.stop="toggleTaskBodyRender"
                            :class="!isTaskBodyRaw ? 'text-gray-700 dark:text-zinc-200' : 'text-gray-400 dark:text-zinc-500 hover:text-gray-600 dark:hover:text-zinc-300'"
                            class="text-[8px] font-black uppercase tracking-wider transition-colors px-1 py-0.5 rounded">MD</button>
                    <button type="button" @click.stop="copyTaskBodyText"
                            class="text-gray-400 dark:text-zinc-500 hover:text-gray-600 dark:hover:text-zinc-300 transition-colors p-0.5 rounded" title="Copy raw text">
                      <svg v-if="!taskBodyCopied" class="w-2.5 h-2.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><rect x="9" y="9" width="13" height="13" rx="2"/><path d="M5 15H4a2 2 0 01-2-2V4a2 2 0 012-2h9a2 2 0 012 2v1"/></svg>
                      <CopiedIcon v-else class="w-2.5 h-2.5 text-gray-900 dark:text-white" />
                    </button>
                    <button type="button" @click.stop="isDescriptionCollapsed = true"
                            class="text-gray-400 dark:text-zinc-500 hover:text-gray-600 dark:hover:text-zinc-300 transition-colors p-0.5 rounded ml-1" title="Collapse details">
                      <svg class="w-3 h-3" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M5 15l7-7 7 7"/></svg>
                    </button>
                  </div>
                </div>
                <div v-if="!isTaskBodyRaw" class="md-body text-[13px] text-gray-800 dark:text-zinc-200" v-html="renderMarkdown(stripNote(scheduledTask.body))"></div>
                <div v-else class="text-[13px] font-medium text-gray-800 dark:text-zinc-200 leading-relaxed whitespace-pre-wrap break-words">{{ stripNote(scheduledTask.body) }}</div>
              </div>
            </div>
          </div>

          <!-- Attachments, sent with every run -->
          <div v-if="scheduledTask.attachments && scheduledTask.attachments.length > 0" class="mt-3 flex flex-wrap gap-3">
            <div v-for="(att, i) in scheduledTask.attachments" :key="i"
                 @click="selectedAtt = att"
                 class="flex items-center gap-3 max-w-full min-w-0 px-4 py-2 rounded-xl border border-gray-100 dark:border-zinc-800 bg-gray-50 dark:bg-zinc-800/50 hover:bg-gray-100 dark:hover:bg-zinc-800 transition-all cursor-pointer group shadow-sm">
              <div class="w-6 h-6 shrink-0 flex items-center justify-center overflow-hidden rounded-lg">
                <img v-if="isInlineImage(att) && !brokenImages.has(att.id)" :src="attachmentUrl(att)" class="w-full h-full object-cover" @error="brokenImages.add(att.id)" />
                <svg v-else class="w-4 h-4 text-gray-500 group-hover:text-black dark:group-hover:text-white transition-colors" fill="none" stroke="currentColor" viewBox="0 0 24 24"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M7 21h10a2 2 0 002-2V9.414a1 1 0 00-.293-.707l-5.414-5.414A1 1 0 0012.586 3H7a2 2 0 00-2 2v14a2 2 0 002 2z"/></svg>
              </div>
              <span class="min-w-0 truncate text-[10px] font-bold text-gray-500 dark:text-zinc-400 group-hover:text-black dark:group-hover:text-white transition-colors uppercase tracking-widest" :title="att.filename">{{ att.filename }}</span>
            </div>
          </div>
        </div>
      </div>

      <!-- Instances List Section -->
      <div class="px-4 pb-8">
        <div class="flex items-center justify-between mb-8">
          <div class="flex items-center gap-3">
            <h3 class="text-xs font-black text-gray-900 dark:text-zinc-100 uppercase tracking-widest">Recent Instances</h3>
            <span :class="COUNT_BADGE">{{ instances.length }}</span>
          </div>
        </div>

        <div v-if="instances.length === 0" class="flex flex-col items-center justify-center text-gray-500 dark:text-zinc-500 opacity-80 py-20 border border-dashed border-gray-200 dark:border-zinc-800 bg-gray-50/50 dark:bg-zinc-900/50 rounded-3xl">
          <svg class="w-10 h-10 mb-4 text-gray-300 dark:text-zinc-600" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5">
            <path stroke-linecap="round" stroke-linejoin="round" d="M12 6v6h4m6 0a9 9 0 11-18 0 9 9 0 0118 0z" />
          </svg>
          <span class="text-sm font-bold">No instances yet</span>
          <p class="text-[11px] mt-2 text-gray-500 dark:text-zinc-500">This scheduled task hasn't run yet.</p>
        </div>

        <div v-else class="grid grid-cols-1 sm:grid-cols-2 md:grid-cols-3 lg:grid-cols-4 gap-2">
          <div v-for="instance in instances" :key="instance.id"
               @click="router.push(`/workspaces/${workspaceId}/tasks/${instance.id}`)"
               class="flex items-center justify-between p-3 cursor-pointer border border-gray-100 dark:border-zinc-800/50 bg-gray-50/30 dark:bg-zinc-900/30 hover:bg-gray-100 dark:hover:bg-zinc-800 rounded-sm group transition-all">
            
            <div class="flex items-center gap-3 min-w-0">
              <div class="w-2 h-2 rounded-full shrink-0" :class="taskDotClass(instance)"></div>
              <span class="text-[11px] font-bold text-gray-700 dark:text-zinc-200 truncate uppercase tracking-tight group-hover:text-black dark:group-hover:text-white">{{ formatDateShort(instance.createdAt) }}</span>
            </div>
            
            <div class="flex items-center gap-2 shrink-0">
              <span class="text-[9px] font-black text-gray-400 dark:text-zinc-500 tracking-tighter">#{{ instance.id.toString().slice(-4) }}</span>
              <svg class="w-3 h-3 text-gray-300 dark:text-zinc-600 group-hover:text-gray-900 dark:group-hover:text-zinc-400 transition-colors" fill="none" viewBox="0 0 24 24" stroke="currentColor"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M9 5l7 7-7 7" /></svg>
            </div>
          </div>
        </div>
      </div>

    </div>
    <AttachmentPreview :attachment="selectedAtt" :src="selectedAtt ? attachmentUrl(selectedAtt) : ''"
                       :public-link="selectedAtt?.url || ''" @close="selectedAtt = null" />
  </div>

  <div v-else class="h-full flex items-center justify-center bg-transparent">
    <LoadingState class="p-8" />
  </div>
</template>

<script setup>
import { ref, computed, onMounted, watch } from 'vue';
import { COUNT_BADGE } from '../utils/formStyles';
import { useRoute, useRouter } from 'vue-router';
import cronParser from 'cron-parser';
import { renderMarkdown } from '../utils/markdown';
import { fetchTasks, getWorkspace, getAttachmentUrl } from '../api';
import { isInlineImage } from '../composables/useAttachmentDownload';
import AttachmentPreview from '../components/AttachmentPreview.vue';
import LoadingState from '../components/LoadingState.vue';
import CopiedIcon from '../components/CopiedIcon.vue';
import { useCron } from '../composables/useCron';
import { taskDotClass } from '../composables/useTaskStatusStyle';
import { withClock } from '../composables/useTimeFormat';
import { taskListPath } from '../composables/taskListPath';
import { useWorkspaceStore } from '../stores/workspaceStore';

const { formatCron, getNextRunLabel, getNextRunDateTime } = useCron();

const route = useRoute();
const router = useRouter();
const workspaceStore = useWorkspaceStore();

const workspaceId = computed(() => route.params.id || route.params.workspaceId);
const taskId = computed(() => route.params.taskId);

const loading = ref(true);
const error = ref('');
const workspaceName = ref('');
const scheduledTask = ref(null);
const instances = ref([]);
const isDescriptionCollapsed = ref(true);
const isTaskBodyRaw = ref(false);
const taskBodyCopied = ref(false);
const selectedAtt = ref(null);
// Images that did not load, a file gone from storage among them: the icon instead.
const brokenImages = ref(new Set());

const attachmentUrl = (att) => getAttachmentUrl(workspaceId.value, taskId.value, att.id);

function expandDescription() {
  if (isDescriptionCollapsed.value) {
    isDescriptionCollapsed.value = false;
  }
}

function toggleTaskBodyRender() {
  isTaskBodyRaw.value = !isTaskBodyRaw.value;
}

async function copyTaskBodyText() {
  const text = stripNote(scheduledTask.value?.body || '');
  await navigator.clipboard.writeText(text);
  taskBodyCopied.value = true;
  setTimeout(() => {
    taskBodyCopied.value = false;
  }, 1500);
}

// Moving between scheduled tasks reloads while a load is out; only the newest
// may write, or the previous task's instances replace this one's.
let loadSeq = 0;

async function loadData() {
  const mine = ++loadSeq;
  loading.value = true;
  error.value = '';
  try {
    const [wsData, tasksData] = await Promise.all([
      getWorkspace(workspaceId.value),
      fetchTasks(workspaceId.value)
    ]);
    if (mine !== loadSeq) return;

    workspaceName.value = wsData.workspace?.name || wsData.name || '';
    const allTasks = tasksData.tasks || tasksData || [];
    scheduledTask.value = allTasks.find(t => t.id === taskId.value) || null;

    // Find instances: tasks whose parentId matches this task's id, sorted newest first, limit 24
    instances.value = allTasks
      .filter(t => t.parentId === taskId.value)
      .sort((a, b) => new Date(b.createdAt) - new Date(a.createdAt))
      .slice(0, 24);
  } catch (err) {
    if (mine === loadSeq) error.value = err.message || 'Failed to load instances';
  } finally {
    if (mine === loadSeq) loading.value = false;
  }
}

onMounted(loadData);
watch(taskId, loadData);

const nextRunLabel = computed(() => {
  if (!scheduledTask.value?.cronSchedule) return '';
  return getNextRunLabel(scheduledTask.value.cronSchedule);
});

function formatDate(dateStr) {
  if (!dateStr) return '—';
  const d = new Date(dateStr);
  if (isNaN(d.getTime())) return '—';
  return d.toLocaleString([], withClock({ month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' }));
}

function formatDateShort(dateStr) {
  if (!dateStr) return '';
  const date = new Date(dateStr);
  const timeStr = date.toLocaleTimeString('en-US', withClock({ hour: '2-digit', minute: '2-digit' }));
  const dateStrShort = date.toLocaleDateString('en-US', { month: 'short', day: 'numeric' });
  return `${dateStrShort} ${timeStr}`;
}


function getTaskBgStyle(status) {
  if (status === 'ongoing') return 'border-yellow-200 dark:border-yellow-500/30';
  if (status === 'blocked') return 'border-red-200 dark:border-red-500/30';
  if (status === 'completed') return 'border-gray-900 dark:border-white';
  return 'border-gray-200 dark:border-zinc-800';
}

function getTaskBadgeStyle(status) {
  if (status === 'ongoing') return 'bg-yellow-100 dark:bg-yellow-500/20 text-yellow-700 dark:text-yellow-500 border-yellow-200 dark:border-yellow-500/30';
  if (status === 'blocked') return 'bg-red-100 dark:bg-red-500/20 text-red-700 dark:text-red-500 border-red-200 dark:border-red-500/30';
  if (status === 'completed') return 'bg-gray-900 dark:bg-white text-white dark:text-black border-black dark:border-white';
  if (status === 'rejected') return 'bg-red-100 dark:bg-red-500/20 text-red-700 dark:text-red-500 border-red-200 dark:border-red-500/30';
  return 'bg-gray-100 dark:bg-zinc-800 text-gray-500 dark:text-zinc-400 border-gray-200 dark:border-zinc-700';
}

function getTaskLabel(status) {
  if (status === 'notstarted') return 'NOT STARTED';
  return status.toUpperCase();
}
function stripNote(body) {
  if (!body) return '';
  const markerRegex = /\n\n(Self[\s-]Learning[\s-]Loop[\s-]Note|\[Self[\s-]Learning[\s-]Loop[\s-]Note\]|Self[\s-]Learning[\s-]Loop:)/i;
  const match = body.match(markerRegex);
  if (match) {
    return body.substring(0, match.index).trim();
  }
  return body;
}
</script>

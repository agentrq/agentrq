<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <div class="flex-1 min-h-0 flex flex-col overflow-hidden bg-white dark:bg-zinc-900">

      <!-- Minimap -->
      <div v-if="items.length > 0" class="px-4 py-2 border-b border-gray-100 dark:border-zinc-800 shrink-0">
        <div class="flex gap-2 overflow-x-auto custom-scrollbar pb-1">
          <div class="flex flex-col gap-0.5 shrink-0 pr-2 mr-1 border-r border-gray-100 dark:border-zinc-800">
            <span v-for="lane in LANES" :key="lane.key" class="text-[7px] font-black uppercase tracking-wider text-gray-400 dark:text-zinc-500 h-2 leading-2 flex items-center">{{ lane.label }}</span>
          </div>
          <div class="flex flex-col gap-0.5 shrink-0">
            <div v-for="lane in LANES" :key="lane.key" class="flex gap-[3px] h-2">
              <button v-for="(it, idx) in items" :key="it.id"
                      type="button"
                      @click="pick(it.id)"
                      class="w-1.5 h-2 rounded-[1px] shrink-0 transition-transform"
                      :class="[
                        it.lane === lane.key ? laneDotClass(it) : 'bg-gray-100 dark:bg-zinc-800/60',
                        selectedId === it.id ? 'ring-1 ring-offset-1 ring-gray-900 dark:ring-white ring-offset-white dark:ring-offset-zinc-900 scale-125' : ''
                      ]"
                      :title="it.label"
              ></button>
            </div>
          </div>
        </div>
      </div>

      <!-- Categories — the trace answers one question at a time: what was said,
           what the agent thought, what it ran. -->
      <div v-if="items.length > 0" class="px-4 py-2 border-b border-gray-100 dark:border-zinc-800 shrink-0 flex items-center gap-1.5 overflow-x-auto custom-scrollbar">
        <button type="button" @click="laneFilter = null" :class="laneChipClass(null)"
                class="shrink-0 text-[9px] font-black uppercase tracking-wider px-2 py-1 rounded-lg border transition-colors">
          All <span class="font-bold opacity-60">{{ items.length }}</span>
        </button>
        <button v-for="lane in LANES" :key="lane.key" type="button"
                @click="toggleLane(lane.key)"
                :disabled="laneCounts[lane.key] === 0"
                :class="laneChipClass(lane.key)"
                class="shrink-0 text-[9px] font-black uppercase tracking-wider px-2 py-1 rounded-lg border transition-colors disabled:opacity-40 disabled:cursor-not-allowed">
          {{ lane.label }} <span class="font-bold opacity-60">{{ laneCounts[lane.key] }}</span>
        </button>
        <button v-if="failedCount > 0" type="button" data-testid="trajectory-failed-filter"
                @click="toggleLane(FAILED_FILTER)"
                :class="laneFilter === FAILED_FILTER
                  ? 'bg-red-600 text-white border-transparent'
                  : 'bg-white dark:bg-zinc-900 text-red-600 dark:text-red-400 border-red-200 dark:border-red-500/30 hover:border-red-300 dark:hover:border-red-500/50'"
                class="shrink-0 text-[9px] font-black uppercase tracking-wider px-2 py-1 rounded-lg border transition-colors">
          Failed <span class="font-bold opacity-60">{{ failedCount }}</span>
        </button>
      </div>

      <!-- Search -->
      <div class="px-4 py-2 border-b border-gray-100 dark:border-zinc-800 shrink-0 flex items-center gap-3">
        <div class="relative flex-1 min-w-0">
          <svg class="w-3 h-3 absolute left-2.5 top-1/2 -translate-y-1/2 text-gray-400 dark:text-zinc-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><circle cx="11" cy="11" r="7"/><path stroke-linecap="round" d="M21 21l-4.35-4.35"/></svg>
          <input v-model="query" type="text" placeholder="Search tool calls and messages..."
                 class="w-full pl-8 pr-3 py-1.5 text-[11px] font-medium bg-gray-50 dark:bg-zinc-800 border border-gray-200 dark:border-zinc-700 rounded-lg text-gray-800 dark:text-zinc-200 placeholder:text-gray-400 dark:placeholder:text-zinc-500 outline-none focus:border-gray-400 dark:focus:border-zinc-500 transition-colors" />
        </div>
        <!-- Follow: the selection keeps up with the stream, a row at a time. -->
        <label class="shrink-0 flex items-center gap-2 cursor-pointer" title="Show each new entry as it arrives">
          <span id="trajectory-follow-label" class="text-[9px] font-black uppercase tracking-wider text-gray-500 dark:text-zinc-400">Follow</span>
          <ToggleSwitch data-testid="trajectory-follow" aria-labelledby="trajectory-follow-label" :model-value="following" @update:model-value="setFollowing(!following)" />
        </label>
      </div>

      <!-- Body -->
      <div class="flex flex-1 min-h-0">
        <!-- List -->
        <div ref="listEl" data-testid="trajectory-list" tabindex="0" @keydown="onListKeydown"
             class="w-2/5 border-r border-gray-100 dark:border-zinc-800 overflow-y-auto custom-scrollbar outline-none">
          <button v-if="hasEarlier" type="button" data-testid="trajectory-load-earlier"
                  @click="$emit('load-earlier')" :disabled="loadingEarlier"
                  class="w-full px-3 py-2 border-b border-gray-100 dark:border-zinc-800 text-[9px] font-black uppercase tracking-wider text-gray-500 dark:text-zinc-400 hover:bg-gray-50 dark:hover:bg-zinc-800/50 transition-colors disabled:opacity-60 disabled:cursor-wait">
            {{ loadingEarlier ? 'Loading…' : 'Load earlier' }} <span class="font-bold opacity-60">{{ earlierCount }}</span>
          </button>
          <div v-if="filteredItems.length === 0" class="py-10 text-center text-[11px] text-gray-400 dark:text-zinc-500 font-medium px-4">
            {{ emptyListMessage }}
          </div>
          <button v-for="it in filteredItems" :key="it.id"
                  type="button" :data-trajectory-id="it.id"
                  @click="pick(it.id)"
                  class="w-full text-left flex items-center gap-2 px-3 py-2 border-b border-gray-50 dark:border-zinc-800/60 transition-colors outline-none"
                  :class="selectedId === it.id ? 'bg-gray-100 dark:bg-zinc-800' : 'hover:bg-gray-50 dark:hover:bg-zinc-800/50'">
            <span class="text-[7px] font-black uppercase tracking-wider px-1 py-0.5 rounded shrink-0" :class="laneBadgeClass(it)">{{ it.laneLabel }}</span>
            <span class="text-[11px] text-gray-700 dark:text-zinc-300 truncate flex-1 min-w-0 font-mono">{{ it.preview }}</span>
            <span class="text-[9px] text-gray-400 dark:text-zinc-500 shrink-0">{{ formatDateTime(it.createdAt) }}</span>
          </button>
        </div>

        <!-- Detail panel -->
        <div class="w-3/5 overflow-y-auto custom-scrollbar p-4">
          <div v-if="!selectedItem" class="h-full flex items-center justify-center text-[11px] text-gray-400 dark:text-zinc-500 font-medium">
            Select an entry to view details.
          </div>
          <div v-else class="flex flex-col gap-3">
            <div class="flex items-center gap-2">
              <span class="text-[7px] font-black uppercase tracking-wider px-1.5 py-0.5 rounded shrink-0" :class="laneBadgeClass(selectedItem)">{{ selectedItem.laneLabel }}</span>
              <h3 class="text-[13px] font-bold text-gray-800 dark:text-zinc-200 truncate">{{ selectedItem.label }}</h3>
              <span v-if="selectedItem.lane === 'tool'" class="text-[8px] font-black uppercase tracking-wider px-1.5 py-0.5 rounded shrink-0" :class="toolCallStatusStyle(selectedItem.raw.status)">{{ toolCallStatusLabel(selectedItem.raw.status) }}</span>
            </div>

            <!-- Tabs -->
            <div class="flex items-center gap-1 border-b border-gray-100 dark:border-zinc-800">
              <button v-for="tab in detailTabs" :key="tab.key" type="button" @click="activeTab = tab.key"
                      class="px-2.5 py-1.5 text-[9px] font-black uppercase tracking-wider transition-colors border-b-2 -mb-px"
                      :class="activeTab === tab.key ? 'border-gray-900 dark:border-white text-gray-900 dark:text-white' : 'border-transparent text-gray-400 dark:text-zinc-500 hover:text-gray-600 dark:hover:text-zinc-300'">
                {{ tab.label }}
                <kbd data-testid="trajectory-tab-hint" class="hidden @md:inline ml-1 font-sans border border-gray-200 dark:border-zinc-700 rounded px-1 py-px">{{ tab.hint }}</kbd>
              </button>
            </div>

            <!-- Summary -->
            <div v-if="activeTab === 'summary'" class="flex flex-col gap-2">
              <div v-if="selectedItem.lane === 'tool'" class="grid grid-cols-[80px_1fr] gap-y-1.5 text-[11px]">
                <span class="text-gray-400 dark:text-zinc-500 font-semibold">Tool</span>
                <span class="text-gray-800 dark:text-zinc-200 font-mono break-all">{{ selectedItem.raw.toolName }}</span>
                <span class="text-gray-400 dark:text-zinc-500 font-semibold">Status</span>
                <span class="text-gray-800 dark:text-zinc-200">{{ toolCallStatusLabel(selectedItem.raw.status) }}</span>
                <span class="text-gray-400 dark:text-zinc-500 font-semibold">Created</span>
                <span class="text-gray-800 dark:text-zinc-200">{{ formatAbsolute(selectedItem.createdAt) }}</span>
              </div>
              <div v-else class="grid grid-cols-[80px_1fr] gap-y-1.5 text-[11px]">
                <span class="text-gray-400 dark:text-zinc-500 font-semibold">{{ selectedItem.lane === 'notice' ? 'Severity' : selectedItem.lane === 'thought' ? 'Kind' : 'Sender' }}</span>
                <span class="text-gray-800 dark:text-zinc-200">{{ selectedItem.lane === 'notice' ? selectedItem.raw.severity : selectedItem.label }}</span>
                <template v-if="selectedItem.raw.agentModel">
                  <span class="text-gray-400 dark:text-zinc-500 font-semibold">Model</span>
                  <span data-testid="trajectory-model" class="text-gray-800 dark:text-zinc-200">{{ selectedItem.raw.agentModel }}</span>
                </template>
                <template v-if="selectedItem.raw.agentEffort">
                  <span class="text-gray-400 dark:text-zinc-500 font-semibold">Effort</span>
                  <span data-testid="trajectory-effort" class="text-gray-800 dark:text-zinc-200">{{ selectedItem.raw.agentEffort }}</span>
                </template>
                <span class="text-gray-400 dark:text-zinc-500 font-semibold">Created</span>
                <span class="text-gray-800 dark:text-zinc-200">{{ formatAbsolute(selectedItem.createdAt) }}</span>
              </div>
              <p v-if="selectedItem.raw.description" class="text-[11px] text-gray-600 dark:text-zinc-400 italic border-l-2 border-gray-200 dark:border-zinc-700 pl-2 mt-1">"{{ selectedItem.raw.description }}"</p>
              <div v-if="selectedItem.lane === 'tool' && selectedItem.raw.output" class="mt-1">
                <span class="text-[9px] font-black uppercase tracking-wider text-red-700 dark:text-red-400">Error</span>
                <pre data-testid="trajectory-tool-output" class="mt-1 text-[10px] font-mono bg-red-50 text-red-800 border border-red-200 dark:bg-red-500/10 dark:text-red-300 dark:border-transparent p-3 rounded-lg overflow-x-auto whitespace-pre-wrap break-all custom-scrollbar">{{ selectedItem.raw.output }}</pre>
              </div>
            </div>

            <!-- Payload (tool only) -->
            <div v-else-if="activeTab === 'payload'">
              <div class="flex items-center justify-end gap-1 mb-2">
                <button v-if="prettyPayload !== null" type="button" data-testid="trajectory-payload-json" @click="toggleContentRaw(selectedItem.id)"
                        :class="!rawContent.has(selectedItem.id) ? 'text-gray-700 dark:text-zinc-200' : 'text-gray-400 dark:text-zinc-500 hover:text-gray-600 dark:hover:text-zinc-300'"
                        class="text-[8px] font-black uppercase tracking-wider transition-colors px-1 py-0.5 rounded">JSON</button>
                <button type="button" @click="copyContentText(selectedItem.id, selectedItem.raw.inputPreview)"
                        class="text-gray-400 dark:text-zinc-500 hover:text-gray-600 dark:hover:text-zinc-300 transition-colors p-0.5 rounded" title="Copy raw text">
                  <svg v-if="!copiedContent.has(selectedItem.id)" class="w-2.5 h-2.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><rect x="9" y="9" width="13" height="13" rx="2"/><path d="M5 15H4a2 2 0 01-2-2V4a2 2 0 012-2h9a2 2 0 012 2v1"/></svg>
                  <svg v-else class="w-2.5 h-2.5 text-green-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5"><path stroke-linecap="round" stroke-linejoin="round" d="M5 13l4 4L19 7"/></svg>
                </button>
              </div>
              <pre data-testid="trajectory-payload"class="text-[10px] font-mono bg-gray-50 text-gray-800 border border-gray-200 dark:bg-zinc-950 dark:text-zinc-300 dark:border-transparent p-3 rounded-lg overflow-x-auto whitespace-pre-wrap break-all custom-scrollbar">{{ formattedPayload }}</pre>
            </div>

            <!-- Output (tool calls only): what it said, which comes only live -->
            <div v-else-if="activeTab === 'output'">
              <pre v-if="callOutput" data-testid="trajectory-output" class="text-[10px] font-mono bg-gray-50 text-gray-800 border border-gray-200 dark:bg-zinc-950 dark:text-zinc-300 dark:border-transparent p-3 rounded-lg overflow-x-auto whitespace-pre-wrap break-all custom-scrollbar">{{ callOutput }}</pre>
              <p v-else data-testid="trajectory-output-note" class="text-[11px] text-gray-400 dark:text-zinc-500">{{ outputNote }}</p>
            </div>

            <!-- Diff (tool calls only, when the stream sent one) -->
            <DiffView v-else-if="activeTab === 'diff'" :diff="selectedLive.diff" :added="selectedLive.added ?? 0" :removed="selectedLive.removed ?? 0" />

            <!-- Content (messages only) -->
            <div v-else-if="activeTab === 'content'" class="bg-gray-50 dark:bg-zinc-800/50 rounded-lg p-3">
              <div class="flex items-center justify-end gap-1 mb-2">
                <button type="button" @click="toggleContentRaw(selectedItem.id)"
                        :class="!rawContent.has(selectedItem.id) ? 'text-gray-700 dark:text-zinc-200' : 'text-gray-400 dark:text-zinc-500 hover:text-gray-600 dark:hover:text-zinc-300'"
                        class="text-[8px] font-black uppercase tracking-wider transition-colors px-1 py-0.5 rounded">MD</button>
                <button type="button" @click="copyContentText(selectedItem.id, selectedItem.raw.text)"
                        class="text-gray-400 dark:text-zinc-500 hover:text-gray-600 dark:hover:text-zinc-300 transition-colors p-0.5 rounded" title="Copy raw text">
                  <svg v-if="!copiedContent.has(selectedItem.id)" class="w-2.5 h-2.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><rect x="9" y="9" width="13" height="13" rx="2"/><path d="M5 15H4a2 2 0 01-2-2V4a2 2 0 012-2h9a2 2 0 012 2v1"/></svg>
                  <svg v-else class="w-2.5 h-2.5 text-green-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5"><path stroke-linecap="round" stroke-linejoin="round" d="M5 13l4 4L19 7"/></svg>
                </button>
              </div>
              <div v-if="!rawContent.has(selectedItem.id)" class="md-body text-[13px] text-gray-800 dark:text-zinc-200" v-html="renderMarkdown(selectedItem.raw.text)"></div>
              <div v-else class="text-[13px] font-medium text-gray-800 dark:text-zinc-200 leading-relaxed whitespace-pre-wrap break-words">{{ selectedItem.raw.text || '(empty message)' }}</div>
            </div>
          </div>
        </div>
      </div>
  </div>
</template>

<script setup>
import { ref, computed, watch, nextTick, onMounted, onUnmounted } from 'vue';
import ToggleSwitch from './ToggleSwitch.vue';
import DiffView from './DiffView.vue';
import { renderMarkdown } from '../utils/markdown';
import { withClock } from '../composables/useTimeFormat';
import { agentDisplayName } from '../composables/useAgentPicker';
import { plainOutput } from '../composables/useToolActivity';
import { isTypingTarget } from '../composables/useKeyboardShortcuts';
import {
  TRAJECTORY_LANES,
  buildTrajectory,
  defaultDetailTab,
  detailTabForKey,
  FAILED_FILTER,
  filterTrajectory,
  isFailedCall,
  stepTrajectory,
  trajectoryLaneCounts,
  useTrajectoryFollow,
} from '../composables/useTrajectory';

const props = defineProps({
  messages: { type: Array, default: () => [] },
  toolCalls: { type: Array, default: () => [] },
  // How many tool calls are not loaded yet; the list offers to load them.
  earlierCount: { type: Number, default: 0 },
  loadingEarlier: { type: Boolean, default: false },
  // Names a reply's agent as the chat does.
  workspace: { type: Object, default: null },
  // What the stream said of each tool call while the page was open, by id.
  live: { type: Object, default: () => ({}) },
});
defineEmits(['load-earlier']);
// Held by the task page, which outlives this panel across Chat/Trajectory switches.
const followModel = defineModel('following', { type: Boolean, default: false });
const hasEarlier = computed(() => props.earlierCount > 0);

const LANES = TRAJECTORY_LANES;

// A reply that names its agent is labelled with it, not "Agent".
const items = computed(() => buildTrajectory(props.messages, props.toolCalls).map((it) =>
  it.lane === 'agent' && it.raw.agent ? { ...it, label: agentDisplayName(props.workspace, it.raw.agent) } : it
));

const laneCounts = computed(() => trajectoryLaneCounts(items.value));
const failedCount = computed(() => items.value.filter(isFailedCall).length);

// Which category the reader has narrowed to, or null for all of them. Reading
// a long run means asking one question at a time — what did it think, what did
// it run — and the lanes are what separate those.
const laneFilter = ref(null);
function toggleLane(key) {
  laneFilter.value = laneFilter.value === key ? null : key;
}

function laneChipClass(key) {
  return laneFilter.value === key
    ? 'bg-gray-900 dark:bg-white text-white dark:text-black border-transparent'
    : 'bg-white dark:bg-zinc-900 text-gray-500 dark:text-zinc-400 border-gray-200 dark:border-zinc-700 hover:border-gray-300 dark:hover:border-zinc-600';
}

const query = ref('');
const filteredItems = computed(() =>
  filterTrajectory(items.value, { lane: laneFilter.value, query: query.value })
);

const emptyListMessage = computed(() => {
  if (items.value.length === 0) return 'No activity recorded yet.';
  if (query.value.trim()) return 'No matches for this search.';
  return 'Nothing in this category.';
});

const selectedId = ref(null);
const selectedItem = computed(() => items.value.find(it => it.id === selectedId.value) || null);
// What the stream said of the selected call: only while the page is open.
// These are read only once an entry is selected.
const selectedLive = computed(() => (selectedItem.value.toolCall ? props.live[selectedItem.value.raw.id] ?? null : null));
const callOutput = computed(() => plainOutput(selectedLive.value?.output || selectedItem.value.raw.output));
// Only a call a native agent ran unasked is stored running, completed or
// failed, so only it surely streamed; one put to a person keeps its verdict
// and may be from an agent on MCP, which streams nothing.
const STREAMED = new Set(['running', 'completed', 'failed']);
const outputNote = computed(() => {
  if (selectedLive.value) return 'No output.';
  if (STREAMED.has(selectedItem.value.raw.status)) return 'Output is shown only while the page is open, and is not kept.';
  return 'No output reached this page.';
});

// A row the reader chose: they have taken over from Follow.
function pick(id) {
  setFollowing(false);
  selectedId.value = id;
}

const { following, setFollowing } = useTrajectoryFollow(filteredItems, selectedId, { following: followModel });

// A tab's key picks it wherever the reader is while the panel is open, not
// only in the list: first, so the shell's bare P does not open the Pano.
function onTabKey(e) {
  if (isTypingTarget(e.target)) return;
  const tab = detailTabForKey(e, detailTabs.value);
  if (!tab) return;
  e.preventDefault();
  e.stopImmediatePropagation();
  activeTab.value = tab;
}
onMounted(() => window.addEventListener('keydown', onTabKey, true));
onUnmounted(() => window.removeEventListener('keydown', onTabKey, true));

function onListKeydown(e) {
  const delta = { ArrowDown: 1, ArrowUp: -1 }[e.key];
  if (!delta) return;
  e.preventDefault();
  const id = stepTrajectory(filteredItems.value, selectedId.value, delta);
  if (id) pick(id);
}

// Keep the selected row on screen, whoever moved it, and keep the keyboard on
// it while the reader is in the list.
const listEl = ref(null);
watch(selectedId, async (id) => {
  await nextTick();
  const list = listEl.value;
  const row = [...(list?.querySelectorAll('[data-trajectory-id]') ?? [])]
    .find((el) => el.dataset.trajectoryId === String(id));
  if (!row) return;
  if (list.contains(document.activeElement)) row.focus({ preventScroll: true });
  row.scrollIntoView?.({ block: 'nearest' });
});

watch(items, (list) => {
  if (!selectedId.value && list.length > 0) {
    selectedId.value = list[list.length - 1].id;
  }
}, { immediate: true });

// The newest entry is selected before this runs, and it deserves the same tab
// a clicked one gets — the watcher below fires only on a *change* of selection.
const activeTab = ref(defaultDetailTab(selectedItem.value));
// A tool call's tabs: its summary, its payload when it has one, what it said,
// and the diff of what it changed when the stream sent one.
const detailTabs = computed(() => {
  const item = selectedItem.value;
  if (!item) return [];
  const summary = { key: 'summary', label: 'Summary', hint: 'S' };
  if (item.lane !== 'tool') return [summary, { key: 'content', label: 'Content', hint: 'P' }];
  return [
    summary,
    (!item.toolCall || item.raw.inputPreview) && { key: 'payload', label: 'Payload', hint: 'P' },
    item.toolCall && { key: 'output', label: 'Output', hint: 'O' },
    selectedLive.value?.diff && { key: 'diff', label: 'Diff', hint: 'D' },
  ].filter(Boolean);
});

watch(selectedItem, (item) => {
  activeTab.value = defaultDetailTab(item);
});

// The pretty-printed payload, or null when it is not JSON and has no toggle.
const prettyPayload = computed(() => {
  const raw = selectedItem.value?.raw?.inputPreview;
  if (!raw) return null;
  try {
    return JSON.stringify(JSON.parse(raw), null, 2);
  } catch {
    return null;
  }
});

const formattedPayload = computed(() => {
  const raw = selectedItem.value?.raw?.inputPreview;
  if (!raw) return '(no payload recorded)';
  if (prettyPayload.value === null || rawContent.value.has(selectedItem.value.id)) return raw;
  return prettyPayload.value;
});

const rawContent = ref(new Set());
function toggleContentRaw(id) {
  const s = new Set(rawContent.value);
  s.has(id) ? s.delete(id) : s.add(id);
  rawContent.value = s;
}
const copiedContent = ref(new Set());
async function copyContentText(id, text) {
  await navigator.clipboard.writeText(text || '');
  const s = new Set(copiedContent.value);
  s.add(id);
  copiedContent.value = s;
  setTimeout(() => {
    const s2 = new Set(copiedContent.value);
    s2.delete(id);
    copiedContent.value = s2;
  }, 1500);
}

// A notice is coloured by how serious it is, like a tool call by its outcome.
const NOTICE_DOTS = { info: 'bg-gray-400', warning: 'bg-amber-400', error: 'bg-red-500' };
const NOTICE_BADGES = {
  info: 'text-gray-600 dark:text-zinc-300 bg-gray-100 dark:bg-zinc-800',
  warning: 'text-amber-700 dark:text-amber-400 bg-amber-50 dark:bg-amber-500/10',
  error: 'text-red-700 dark:text-red-400 bg-red-50 dark:bg-red-500/10',
};

function laneDotClass(it) {
  if (it.lane === 'tool') {
    switch (it.raw.status) {
      case 'denied':
      case 'decline':
      case 'cancel':
      case 'failed':
        return 'bg-red-500';
      case 'pending':
      case 'running':
        return 'bg-amber-400';
      case 'allowed':
      case 'auto_allowed':
      case 'accept':
      default:
        return 'bg-emerald-500';
    }
  }
  if (it.lane === 'agent') return 'bg-violet-500';
  if (it.lane === 'notice') return NOTICE_DOTS[it.raw.severity];
  return it.lane === 'thought' ? 'bg-teal-500' : 'bg-sky-400';
}

function laneBadgeClass(it) {
  if (it.lane === 'tool') return 'text-amber-700 dark:text-amber-400 bg-amber-50 dark:bg-amber-500/10';
  if (it.lane === 'agent') return 'text-violet-700 dark:text-violet-400 bg-violet-50 dark:bg-violet-500/10';
  if (it.lane === 'thought') return 'text-teal-700 dark:text-teal-400 bg-teal-50 dark:bg-teal-500/10';
  if (it.lane === 'notice') return NOTICE_BADGES[it.raw.severity];
  return 'text-sky-700 dark:text-sky-400 bg-sky-50 dark:bg-sky-500/10';
}

function toolCallStatusStyle(status) {
  switch (status) {
    case 'allowed':
    case 'auto_allowed':
    case 'accept':
    case 'completed':
      return 'text-gray-600 dark:text-zinc-300 bg-gray-100 dark:bg-zinc-800';
    case 'denied':
    case 'decline':
    case 'cancel':
    case 'failed':
      return 'text-red-700 dark:text-red-500 bg-red-50 dark:bg-red-500/10';
    case 'pending':
    case 'running':
      return 'text-amber-700 dark:text-amber-400 bg-amber-50 dark:bg-amber-500/10';
    default:
      return 'text-gray-500 dark:text-zinc-400 bg-gray-100 dark:bg-zinc-800';
  }
}

function toolCallStatusLabel(status) {
  switch (status) {
    case 'allowed': return 'Allowed';
    case 'auto_allowed': return 'Auto-allowed';
    case 'denied': return 'Denied';
    case 'pending': return 'Pending';
    case 'accept': return 'Answered';
    case 'decline': return 'Declined';
    case 'cancel': return 'Cancelled';
    case 'running': return 'Running';
    case 'completed': return 'Completed';
    case 'failed': return 'Failed';
    default: return status;
  }
}

function formatDateTime(dateStr) {
  if (!dateStr) return '';
  const date = new Date(dateStr);
  const now = new Date();
  const diffMs = now.getTime() - date.getTime();

  if (diffMs >= 0 && diffMs < 24 * 60 * 60 * 1000) {
    const diffMin = Math.floor(diffMs / (60 * 1000));
    if (diffMin < 1) return 'JUST NOW';
    if (diffMin < 60) return `${diffMin}M AGO`;
    const diffHours = Math.floor(diffMin / 60);
    return `${diffHours}H AGO`;
  } else if (diffMs < 0 && diffMs > -60000) {
    return 'JUST NOW';
  }

  return date.toLocaleString('en-US', withClock({ month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' }));
}

function formatAbsolute(dateStr) {
  if (!dateStr) return '';
  return new Date(dateStr).toLocaleString('en-US', withClock({
    month: 'short', day: 'numeric', year: 'numeric', hour: '2-digit', minute: '2-digit', second: '2-digit'
  }));
}
</script>

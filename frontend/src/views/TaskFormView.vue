<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <!-- Laid out by its own width, not the window's: beside the desktop side
       panel the form gets a phone's width, and should look like it does on a
       phone. `@min-[40rem]:` and `@min-[48rem]:` are `sm:` and `md:` measured
       against this element. -->
  <div class="@container h-full page-surface flex flex-col w-full max-w-full overflow-x-hidden relative">
    <!-- Breadcrumb Header -->
    <header class="py-2 border-b border-gray-100 dark:border-zinc-800 shrink-0 flex items-center justify-between gap-4 page-surface sticky top-0 z-30 px-4">
      <div class="flex items-center gap-2 text-xs font-semibold min-w-0 flex-1">
        <router-link :to="'/workspaces/' + listId" class="text-gray-500 dark:text-zinc-400 hover:text-gray-900 dark:hover:text-zinc-50 transition-colors shrink-0">
          {{ workspaceStore.getWorkspace(listId)?.name || workspace?.name || 'Workspace' }}
        </router-link>
        <svg class="w-3 h-3 text-gray-300 dark:text-zinc-600 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M9 5l7 7-7 7" /></svg>
        <span class="text-gray-900 dark:text-zinc-50 truncate flex-1 min-w-0 text-sm">{{ isEditMode ? 'Edit Task' : 'New Task' }}</span>
      </div>
      <div class="flex items-center gap-2 shrink-0">
        <button @click="() => goBack()" class="p-2 @min-[48rem]:p-1.5 text-gray-500 dark:text-zinc-500 hover:text-gray-900 dark:hover:text-zinc-50 hover:bg-gray-100 dark:hover:bg-zinc-800 rounded-sm transition-all">
          <svg class="w-5 h-5" fill="none" viewBox="0 0 24 24" stroke="currentColor"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12" /></svg>
        </button>
      </div>
    </header>

    <main ref="scroller" class="flex-1 overflow-y-auto pt-8 @min-[48rem]:pt-16 pb-24 px-1 @min-[40rem]:px-2 @min-[48rem]:px-4 scroll-smooth custom-scrollbar flex items-start justify-center"
          @dragover.prevent="isDragging = true"
          @dragleave.prevent="isDragging = false"
          @drop.prevent="handleDrop">
      
      <!-- Wide enough that the toolbar, with a long model name in it, keeps
           the send button on the same row. -->
      <div ref="formColumn" :class="['w-full space-y-4', expanded ? 'max-w-none' : 'max-w-5xl']" :style="formWidth ? { maxWidth: `${formWidth}px` } : null">
        
        <h1 class="text-xl @min-[48rem]:text-3xl font-black text-gray-800 dark:text-zinc-200 tracking-tight text-center mb-8">
          {{ isEditMode ? 'Edit Task' : 'What do you want to achieve?' }}
        </h1>

        <!-- Drag & Drop Overlay inside the main container -->
        <div v-if="isDragging" class="absolute inset-4 z-50 border-4 border-dashed border-gray-300 dark:border-zinc-700 bg-white/95 dark:bg-zinc-900/95 rounded-2xl flex flex-col items-center justify-center shadow-2xl animate-in zoom-in-95 pointer-events-none">
           <svg class="w-16 h-16 text-gray-400 mb-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path d="M7 16a4 4 0 01-.88-7.903A5 5 0 1115.9 6L16 6a5 5 0 011 9.9M15 13l-3-3m0 0l-3 3m3-3v12" /></svg>
           <p class="text-xl font-black text-gray-700 dark:text-zinc-300">Drop files to attach</p>
        </div>

        <!-- Not before the task is read: it replaces whatever the form holds. -->
        <LoadingState v-if="!formReady" class="py-10" :label="waiting ? SERVER_AWAY : 'Loading task…'" />
        <!-- Over the header, which a menu opening upward on a phone may reach. -->
        <form v-show="formReady" id="taskForm" data-input-box @submit.prevent="isEditMode ? submitEditProtocol() : submitHumanTask()" 
              class="flex flex-col bg-white dark:bg-zinc-900 border border-gray-200 dark:border-zinc-700 rounded-xl focus-within:border-gray-900 dark:focus-within:border-white focus-within:ring-0 transition-all shadow-xl relative overflow-visible z-40">

          <!-- Its edges widen the form only when dragged, both sides at once so
               it stays centred; a double-click gives the page's width back.
               A width of 0 makes each report how far its edge moved. -->
          <ResizeHandle v-for="edge in ['left', 'right']" :key="edge" :edge="edge" :width="0"
                        v-model:dragging="resizingWidth"
                        :class="['hidden @min-[48rem]:flex', edge === 'left' ? '-left-4' : '-right-4']"
                        @resize="resizeWidth" @reset="resetWidth" />
          
          <!-- Auto-generated Title Input (Top edge) -->
          <div class="px-4 pt-3 pb-1 border-b border-gray-100 dark:border-zinc-800/50 flex items-center gap-2 group relative">
            <svg class="w-3.5 h-3.5 text-gray-400 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M11 5H6a2 2 0 00-2 2v11a2 2 0 002 2h11a2 2 0 002-2v-5m-1.414-9.414a2 2 0 112.828 2.828L11.828 15H9v-2.828l8.586-8.586z" /></svg>
            
            <input v-model="titleRef" 
                   @input="markOverridden"
                   :placeholder="titlePlaceholder"
                   class="w-full bg-transparent outline-none border-none text-[13px] font-bold text-gray-900 dark:text-zinc-100 placeholder:text-gray-400 dark:placeholder:text-zinc-600 pl-1" />

            <!-- AI Sparkles Button -->
            <button v-if="isAutoTitleSupported && bodyRef && bodyRef.trim().length >= 5" type="button" @click="generateTitle(); tooltipStore.hide()"
                    :disabled="isGenerating"
                    @mouseenter="tooltipStore.show($event, isModelLoading ? `Loading Model… ${modelProgress}%` : 'Generate title from description using local AI', 'top')"
                    @mouseleave="tooltipStore.hide()"
                    class="p-1 hover:bg-gray-100 dark:hover:bg-zinc-800 rounded text-gray-400 dark:text-zinc-500 hover:text-sky-600 dark:hover:text-sky-400 transition-all shrink-0">
               <svg v-if="isGenerating" class="w-3.5 h-3.5 animate-spin" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle><path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4z"></path></svg>
               <svg v-else class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M9.813 15.904L9 21l-.813-5.096L3 15l5.188-.813L9 9l.813 5.187L15 15l-5.187.813zM19.071 4.929l-.571 3.571-3.571.571 3.571.571.571 3.571.571-3.571 3.571-.571-3.571-.571-.571-3.571z" /></svg>
            </button>

            <!-- Widens the form to the page and gives the description all the
                 height left; dragging the form's edges sets a width instead. -->
            <button type="button" @click="toggleExpanded(); tooltipStore.hide()"
                    :aria-label="expanded ? 'Restore editor size' : 'Expand editor'"
                    :aria-pressed="expanded"
                    @mouseenter="tooltipStore.show($event, expanded ? 'Restore editor size' : 'Expand editor', 'top')"
                    @mouseleave="tooltipStore.hide()"
                    class="p-1 hover:bg-gray-100 dark:hover:bg-zinc-800 rounded text-gray-400 dark:text-zinc-500 hover:text-gray-900 dark:hover:text-zinc-100 transition-all shrink-0">
               <svg v-if="expanded" class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M9 9V4.5M9 9H4.5M9 9 3.75 3.75M9 15v4.5M9 15H4.5M9 15l-5.25 5.25M15 9h4.5M15 9V4.5M15 9l5.25-5.25M15 15h4.5M15 15v4.5m0-4.5 5.25 5.25" /></svg>
               <svg v-else class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M3.75 3.75v4.5m0-4.5h4.5m-4.5 0L9 9M3.75 20.25v-4.5m0 4.5h4.5m-4.5 0L9 15M20.25 3.75h-4.5m4.5 0v4.5m0-4.5L15 9m5.25 11.25h-4.5m4.5 0v-4.5m0 4.5L15 15" /></svg>
            </button>
          </div>

          <div v-if="clashes.title !== undefined" data-test="conflict-title" class="px-4 pb-2">
            <FieldClash :saved="clashes.title" :mine="fields.title"
              @keep-mine="elsewhere.keepMine('title')" @use-saved="elsewhere.useSaved('title')" />
          </div>

          <!-- Description Textarea -->
          <textarea v-model="bodyRef"
                    ref="bodyInput"
                    @keydown="onDescriptionKeydown"
                    @paste="pasteFiles($event, opts.processFiles)"
                    placeholder="Provide detailed context or instructions..." 
                    class="w-full px-4 pt-3 pb-2 text-[13px] font-medium text-gray-800 dark:text-zinc-200 bg-transparent outline-none border-none focus:outline-none focus:ring-0 resize-y min-h-[160px] custom-scrollbar"
                    required></textarea>

          <div v-if="clashes.body !== undefined" data-test="conflict-body" class="px-4 pb-2">
            <FieldClash :saved="clashes.body" :mine="fields.body"
              @keep-mine="elsewhere.keepMine('body')" @use-saved="elsewhere.useSaved('body')" />
          </div>

          <!-- The workspace's skills, offered as a word starts with `/`. -->
          <SlashCommandMenu :menu="slashMenu" class="mx-4 mb-2" @accept="slashMenu.accept" />
          <!-- The workspace's presets, offered as a word starts with `#`. -->
          <SlashCommandMenu :menu="presetMenu" prefix="#" label="Presets" class="mx-4 mb-2" @accept="acceptPreset" />

          <!-- Attachments Preview -->
          <TaskAttachmentChips :attachments="opts.attachments.value" @remove="(i) => opts.attachments.value.splice(i, 1)"
                               class="px-4 pb-2 border-t border-gray-50 dark:border-zinc-800/50 pt-2" />

          <!-- What the toolbar sets has no place of its own to say this in. -->
          <template v-for="option in OPTION_FIELDS" :key="option.key">
            <div v-if="clashes[option.key] !== undefined" :data-test="`conflict-${option.key}`" class="px-4 pb-2">
              <FieldClash :name="option.name" :saved="option.say(clashes[option.key], fields[option.key])"
                :mine="option.say(fields[option.key], clashes[option.key])"
                @keep-mine="elsewhere.keepMine(option.key)" @use-saved="elsewhere.useSaved(option.key)" />
            </div>
          </template>

          <!-- Bottom Toolbar -->
          <!-- One row of actions: on a phone the gaps close and send is as
               tall as the tools to make room; if the tools still run out of
               it they wrap among themselves, and send never leaves their row. -->
          <div class="flex items-center justify-between px-3 pb-2 pt-2 border-t border-gray-100 dark:border-zinc-800 bg-gray-50/50 dark:bg-zinc-900/50 rounded-b-xl gap-1 @min-[40rem]:gap-2 relative">
             <div data-test="task-form-tools" class="flex items-center gap-0.5 @min-[40rem]:gap-2 flex-wrap min-w-0">
                <TaskOptionsTools :opts="opts" v-model:text="bodyRef" :workspace="liveWorkspace" :workspace-id="workspaceId"
                  :clear-context-offered="clearContextOffered && !newFork" :is-edit-mode="isEditMode" :input-el="bodyInput">
                  <!-- Each fork has an agent of its own: which one takes it, or a new one. -->
                  <template #after-assignee>
                    <ItemPicker v-if="!isEditMode && takers.length > 1" v-model="taker" :items="takers" tool :chosen="taker !== listId"
                                :aria-label="takerSays" data-test="fork-picker"
                                @mouseenter="tooltipStore.show($event, takerSays, 'top')" @mouseleave="tooltipStore.hide()" @click="tooltipStore.hide()">
                      <ForkIcon class="w-3.5 h-3.5 shrink-0" />
                    </ItemPicker>
                  </template>
                </TaskOptionsTools>
             </div>

             <!-- The shortcut, said out loud. Hidden on narrow screens, where
                  there is no keyboard to press it with and no room to say so. -->
             <span class="hidden @min-[40rem]:inline ml-auto text-[10px] font-medium text-gray-400 dark:text-zinc-500 mr-2 shrink-0">
               {{ isEditMode ? 'Cmd ⌘ + Enter to save' : 'Cmd ⌘ + Enter to create' }}
             </span>

             <!-- Submit Button -->
             <button type="submit"
                     :disabled="!canSubmit"
                     class="ml-auto h-7 w-7 @min-[40rem]:h-9 @min-[40rem]:w-9 rounded-full bg-black dark:bg-white text-white dark:text-zinc-900 hover:opacity-90 disabled:opacity-30 transition-all flex items-center justify-center shrink-0 shadow-md border border-transparent">
                <svg v-if="sending" class="w-4 h-4 animate-spin" viewBox="0 0 24 24" fill="none" stroke="currentColor"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 12a8 8 0 018-8v8H4z" /></svg>
                <svg v-else class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5"><path d="M5 10l7-7m0 0l7 7m-7-7v18" /></svg>
             </button>
          </div>
        </form>
        
        <!-- At the card's right edge, under its round submit, as every
             form's Cancel is. -->
        <div data-test="task-form-actions" :class="BUTTON_ROW">
          <button type="button" data-test="task-form-cancel" @click="() => goBack()" :class="CANCEL_BUTTON">Cancel</button>
        </div>
      </div>
    </main>
  </div>
</template>

<script setup>
import { ref, computed, watch, onMounted, onUnmounted, nextTick, reactive, shallowRef, inject } from 'vue';
import { BUTTON_ROW, CANCEL_BUTTON } from '../utils/formStyles';
import { useRoute, useRouter } from 'vue-router';
import { getWorkspace, createTask, forkWorkspace, updateScheduledTask, getTask, fetchEvents, fetchWorkflows } from '../api';
import { useToasts } from '../composables/useToasts';
import { startTaskAgent } from '../composables/useTaskAgentStart';
import { useTaskOptions } from '../composables/useTaskOptions';
import { useAutoTitle } from '../composables/useAutoTitle';
import { nameUntitledTask } from '../composables/useUntitledTaskTitles';
import { useTooltipStore } from '../stores/tooltipStore';
import { useWorkspaceStore } from '../stores/workspaceStore';
import { useClearContext } from '../composables/useClearContext';
import { useEscapeKey } from '../composables/useEscapeKey';
import TaskOptionsTools from '../components/TaskOptionsTools.vue';
import TaskAttachmentChips from '../components/TaskAttachmentChips.vue';
import SlashCommandMenu from '../components/SlashCommandMenu.vue';
import { useInlineSkillMenu } from '../composables/useSlashCommands';
import { usePresetMenu } from '../composables/usePresets';
import { useComposerFit } from '../composables/useComposerFit';
import ResizeHandle from '../components/ResizeHandle.vue';
import LoadingState from '../components/LoadingState.vue';
import { SERVER_AWAY, useServerWait } from '../composables/useServerWait';
import { pasteFiles } from '../utils/pasteFiles';
import { boardReturnPath } from '../utils/boardReturn';
import FieldClash from '../components/FieldClash.vue';
import ForkIcon from '../components/ForkIcon.vue';
import ItemPicker from '../components/ItemPicker.vue';
import { canFork, defaultForkName, forkShortName, isFork, listWorkspaceId } from '../composables/useWorkspaceForks';
import { currentTask } from '../composables/useWorkspaceOverview';
import { useFormat } from '../composables/useFormat';
import { useChangedElsewhere } from '../composables/useChangedElsewhere';
import { isOneTime, useCron } from '../composables/useCron';
import { whileSaving } from '../utils/whileSaving';

const route = useRoute();
const router = useRouter();
const { notifyError, notifySuccess, notifyInfo } = useToasts();
const { toKebabCase } = useFormat();
const tooltipStore = useTooltipStore();

const home = String(route.params.id);
// The fork a new task was opened for: ?fork=<id> on its parent's form.
const askedFork = () => (!route.params.taskId && String(route.params.id) === home && route.query.fork) || '';
// A new task's may be changed to another of its forks.
const workspaceId = ref(String(askedFork() || home));
// Whether this workspace has a terminal to type /clear into. Asked once, on
// mount; a workspace with no running Claude Code session simply never shows
// the icon.
const { read, waiting } = useServerWait();
const {
  offered: clearContextOffered,
  load: loadClearContext,
} = useClearContext({ workspaceId, read });
const sessionKnown = ref(false);
// Only ever true when the icon was there to be pressed: the option is hidden
// when nothing could act on it. Until that is known, what is set stays set.
const clearContextWanted = () => (clearContextOffered.value || !sessionKnown.value) && opts.clearContext.value;
const taskId = route.params.taskId;
const isEditMode = computed(() => !!taskId);
const formReady = ref(!taskId);

const workspace = ref(null);
const sending = ref(false);

// The model picker reads the *store's* copy of this workspace, not the one
// fetched above. The agent's confirming report arrives on the event stream and
// lands in the store, so a picker bound to this view's own snapshot would show
// a switch as pending forever — the answer would never reach it.
const workspaceStore = useWorkspaceStore();
// Falls back to this view's own copy only until the store has one. That copy
// cannot receive the confirming report, so it is a starting value rather than a
// source: enough to draw the picker on a cold load, replaced the moment the
// store knows about this workspace.
const liveWorkspace = computed(() => workspaceStore.getWorkspace(workspaceId.value) || workspace.value);

const NEW_FORK = 'new';
// The workspace whose page lists this task: a fork's parent.
const listId = computed(() => listWorkspaceId(liveWorkspace.value) || workspaceId.value);
const taskOverview = inject('taskOverview', ref(new Map()));
// The workspace and its forks, each with what its agent is on.
const takers = computed(() => {
  const parent = workspaceStore.getWorkspace(listId.value);
  const family = workspaceStore.workspaces
    .filter((w) => !w.archivedAt && listWorkspaceId(w) === listId.value)
    .sort((a, b) => isFork(a) - isFork(b))
    .map((w) => ({
      value: String(w.id),
      label: isFork(w) ? forkShortName(w, parent) : toKebabCase(w.name),
      detail: currentTask(taskOverview.value.get(String(w.id))?.tasks)?.title || (w.agentConnected ? 'Free' : 'No agent running'),
    }));
  return canFork(parent) ? [...family, { value: NEW_FORK, label: 'New fork', detail: 'Made with the task' }] : family;
});
// A fork made as the task is sent, not before.
const newFork = ref(false);
const taker = computed({
  get: () => (newFork.value ? NEW_FORK : workspaceId.value),
  set: (v) => {
    newFork.value = v === NEW_FORK;
    // Until it is made it is the parent's: its settings are what it will have.
    workspaceId.value = newFork.value ? listId.value : v;
  },
});
// Asked for another fork while the form is open: what was written stays.
watch(askedFork, (id) => { if (id) taker.value = String(id); });
const takerSays = computed(() => (newFork.value ? 'Goes to a new fork' : `Goes to ${takers.value.find((t) => t.value === workspaceId.value)?.label}`));

/** Makes the fork asked for, and picks it: a send tried again makes no second one. */
async function makeFork() {
  const parent = workspaceStore.getWorkspace(listId.value);
  const { workspace: fork } = await forkWorkspace(parent.id, { name: defaultForkName(parent.name, workspaceStore.workspaces) });
  await workspaceStore.fetchWorkspaces();
  taker.value = String(fork.id);
  return fork;
}

const newTask = ref({ title: '', body: '' });
const opts = useTaskOptions();

// We use computed refs to bridge to the composables
const titleRef = computed({
  get: () => newTask.value.title,
  set: (v) => { newTask.value.title = v; },
});
const bodyRef = computed({
  get: () => newTask.value.body,
  set: (v) => { newTask.value.body = v; },
});

/**
 * Cmd/Ctrl-Enter submits the form from the description.
 *
 * Guarded exactly as the button is, so the shortcut and the button agree: a
 * shortcut that quietly does nothing on an incomplete form is worse than one
 * that is simply not offered, and worse still if it disagrees with what the
 * button would have done.
 */
function onDescriptionKeydown(event) {
  if (slashMenu.handleKeydown(event)) return;
  const claimed = presetMenu.handleKeydown(event);
  if (claimed) {
    event.preventDefault();
    if (claimed.text !== null) setBody(claimed.text);
    return;
  }
  if (event.key !== 'Enter' || !(event.metaKey || event.ctrlKey)) return;
  event.preventDefault();
  if (!canSubmit.value) return;
  if (isEditMode.value) submitEditProtocol();
  else submitHumanTask();
}

const bodyInput = ref(null);
const scroller = ref(null);
const formColumn = ref(null);
const {
  expanded,
  toggleExpanded,
  width: formWidth,
  dragging: resizingWidth,
  resize: resizeWidth,
  reset: resetWidth,
} = useComposerFit({ el: bodyInput, container: scroller, content: formColumn, text: bodyRef });

const slashMenu = useInlineSkillMenu({ text: bodyRef, workspaceId, el: bodyInput });

const presetMenu = usePresetMenu({ text: bodyRef, workspaceId });

/** Puts the chosen preset's body in place of its `#name`. */
function acceptPreset(preset) {
  const applied = presetMenu.accept(preset);
  if (applied !== null) setBody(applied);
}

function setBody(text) {
  bodyRef.value = text;
  nextTick(() => bodyInput.value?.focus());
}

// Auto-Title
const {
  isSupported: isAutoTitleSupported,
  isGenerating,
  isModelLoading,
  modelProgress,
  isOverridden,
  markOverridden,
  generateTitle
} = useAutoTitle(bodyRef, titleRef, workspaceId);

// A new task may leave its title out: the server calls it Untitled and this
// browser names it afterwards (see useUntitledTaskTitles). Editing a scheduled
// task still needs one, since that saves the title as typed.
const canSubmit = computed(() =>
  !sending.value && !!newTask.value.body && (!isEditMode.value || !!newTask.value.title)
);

const titlePlaceholder = computed(() => {
  if (isModelLoading.value) return `Loading AI Model… ${modelProgress.value}%`;
  if (isGenerating.value) return 'Generating title...';
  if (isEditMode.value) return isAutoTitleSupported ? 'Task Title (Click sparkle to auto-generate)' : 'Task Title';
  // Short enough to fit a phone; the sparkle button says what it does on hover.
  return 'Task Title (optional)';
});

const isDragging = ref(false);

function handleDrop(e) {
  isDragging.value = false;
  const files = e.dataTransfer.files;
  if (files && files.length > 0) {
    opts.processFiles(files);
  }
}

// A task left open may have changed since: a save reads it again, and sends
// only what was changed here (useChangedElsewhere).
const choiceKey = (c) => (c?.agent ? JSON.stringify({ agent: c.agent, model: c.model || '', effort: c.effort || '', mode: c.mode || '' }) : '');
let missedAt = '';
const fields = reactive({
  title: titleRef,
  body: bodyRef,
  assignee: opts.assignee,
  allowAllCommands: opts.allowAllCommands,
  clearContext: opts.clearContext,
  cronSchedule: computed({ get: () => opts.cronSchedule.value, set: (v) => opts.parseCronToUI(v, missedAt) }),
  choice: computed({ get: () => choiceKey(opts.agentChoice.value), set: (v) => { opts.agentChoice.value = v ? JSON.parse(v) : null; } }),
});
const fieldsOf = (t) => ({
  title: t.title ?? '',
  body: t.body ?? '',
  assignee: t.assignee || 'agent',
  allowAllCommands: !!t.allowAllCommands,
  clearContext: !!t.clearContext,
  cronSchedule: t.cronSchedule ?? '',
  choice: choiceKey({ agent: t.chosenAgent, model: t.chosenModel, effort: t.chosenEffort, mode: t.chosenMode }),
});
// Set once the task is read.
const elsewhere = shallowRef(null);
let left = false;
onUnmounted(() => { left = true; });
const clashes = computed(() => elsewhere.value?.clashes ?? {});

const { formatCron, getNextRunDateTime } = useCron();
const onOff = (on) => (on ? 'On' : 'Off');
function scheduleName(cron, other) {
  if (!cron) return 'Not scheduled';
  if (isOneTime(cron)) return `Once, ${getNextRunDateTime(cron)}`;
  // Two schedules can read the same, as two weekly ones do.
  const name = formatCron(cron);
  return name !== cron && !isOneTime(other) && other && formatCron(other) === name ? `${name} (${cron} UTC)` : name;
}
const OPTION_FIELDS = [
  { key: 'cronSchedule', name: 'Schedule', say: scheduleName },
  { key: 'assignee', name: 'Assignee', say: (v) => (v === 'human' ? 'Human' : 'Agent') },
  { key: 'allowAllCommands', name: 'YOLO mode', say: onOff },
  { key: 'clearContext', name: 'Clear context', say: onOff },
  { key: 'choice', name: 'Agent and model', say: (v) => (v ? Object.values(JSON.parse(v)).filter(Boolean).join(' · ') : "The running agent's own") },
];

// The defaults the app already knows, until the workspace itself is read.
if (!taskId) opts.applyWorkspaceDefaults(liveWorkspace.value);
// The switches set by hand: on or off, they stay as they were set when a
// workspace's defaults are read, or another fork is picked.
const switches = [opts.allowAllCommands, opts.clearContext];
const setByHand = new Set();
let applying = false;
for (const s of switches) watch(s, () => { if (!applying) setByHand.add(s); }, { flush: 'sync' });
function applyDefaults(from) {
  const kept = [...setByHand].map((s) => [s, s.value]);
  applying = true;
  opts.applyWorkspaceDefaults(from);
  for (const [s, value] of kept) s.value = value;
  applying = false;
}
function askForSession() {
  sessionKnown.value = false;
  const asked = workspaceId.value;
  loadClearContext().then(() => { if (asked === workspaceId.value) sessionKnown.value = true; });
}
watch(workspaceId, () => {
  applyDefaults(liveWorkspace.value);
  askForSession();
});

onMounted(async () => {
  bodyInput.value?.focus();
  try {
    // Both pickers degrade to empty rather than blocking the form: a task can
    // always be created without an on-completion trigger.
    read(() => fetchEvents()).then((res) => { opts.events.value = res.events ?? []; }, () => {});
    read(() => fetchWorkflows()).then((res) => { opts.workflows.value = res.workflows ?? []; }, () => {});
    // Alongside the rest rather than after: it decides one icon, and the
    // form must not wait on it. It swallows its own failures.
    askForSession();
    let opened = workspaceId.value;
    const wsRes = await read(() => getWorkspace(opened).catch((err) => {
      if (err.status !== 404 || opened === home) throw err;
      // The fork asked for was merged since: its parent takes the task.
      workspaceId.value = opened = home;
      return getWorkspace(home);
    }));
    workspace.value = wsRes.workspace;

    if (isEditMode.value) {
      const taskRes = await read(() => getTask(workspaceId.value, taskId));
      const t = taskRes.task;
      newTask.value = { title: t.title, body: t.body };
      opts.assignee.value = t.assignee;
      opts.allowAllCommands.value = t.allowAllCommands || false;
      opts.clearContext.value = t.clearContext || false;
      opts.agentChoice.value = t.chosenAgent ? { agent: t.chosenAgent, model: t.chosenModel || '', effort: t.chosenEffort || '', mode: t.chosenMode } : null;
      markOverridden(); // Assume edited tasks shouldn't auto-title

      missedAt = t.missedAt;
      if (t.cronSchedule) {
        opts.parseCronToUI(t.cronSchedule, missedAt);
      }
      elsewhere.value = useChangedElsewhere(fields);
      formReady.value = true;
      await nextTick();
      bodyInput.value?.focus();
      document.title = `Edit Task | ${workspace.value?.name || 'Workspace'} | AgentRQ`;
    } else {
      // The form is in use while this is waited for.
      if (workspaceId.value === opened) applyDefaults(wsRes.workspace);
      document.title = `New Task | ${workspace.value?.name || 'Workspace'} | AgentRQ`;
    }
  } catch (err) {
    notifyError("Access Error: " + err.message);
    // A new task being written is not thrown away for a read that failed.
    if (isEditMode.value || err.status === 404) router.push(`/workspaces/${listId.value}`);
  }
});

// The fork made for this task, kept while a send failed after it.
let made = null;
async function submitHumanTask() {
  sending.value = true;
  try {
    const status = opts.scheduleType.value !== 'none' ? 'cron' : 'notstarted';
    const title = newTask.value.title.trim();
    // Read before a fork is made: picking it takes its own defaults.
    const task = [
      title, newTask.value.body,
      opts.assignee.value, opts.attachments.value,
      status, opts.cronSchedule.value, opts.allowAllCommands.value,
      opts.selectedEventId.value, opts.selectedWorkflowId.value,
      !newFork.value && clearContextWanted(),
      '', opts.chosen(), opts.blockerTaskIds(),
    ];
    const [, body, assignee] = task;
    if (newFork.value) made = await makeFork();
    const id = workspaceId.value;
    const fork = made && String(made.id) === id ? made : null;
    const res = await createTask(id, ...task);
    if (!title) nameUntitledTask(id, res?.task?.id, body);
    notifySuccess('Task Created successfully');
    // A task for an agent not running here starts it, rather than wait for it.
    const agent = status === 'notstarted' ? opts.chosen()?.agent : '';
    const starting = agent ? startTaskAgent(fork || liveWorkspace.value, agent) : null;
    starting?.then(({ reason }) => reason && notifyInfo(reason));
    // A fork just made has no agent: its own page starts one, unless this does.
    if (fork && assignee === 'agent' && (await starting)?.state !== 'starting') router.push(`/workspaces/${id}`);
    else goBack(status === 'cron');
  } catch(err) {
    notifyError("Dispatch Error: " + err.message);
  } finally { sending.value = false; }
}

async function submitEditProtocol() {
  sending.value = true;
  try {
    const { task, updatesKeepOmitted } = await whileSaving(getTask(workspaceId.value, taskId));
    // Left meanwhile, and so not saved.
    if (left) return;
    missedAt = task.missedAt;
    // Allow-all is asked about together with whose task it is and how often it
    // runs: one changed here never takes the other's change along unseen.
    const { opened } = elsewhere.value;
    const held = [];
    if (fields.allowAllCommands && !opened.allowAllCommands) held.push('assignee', 'cronSchedule');
    if (fields.assignee !== opened.assignee || fields.cronSchedule !== opened.cronSchedule) held.push('allowAllCommands');
    // A person's task has no model and no context to clear: one set here is not
    // dropped without saying whose the task now is.
    if (fields.choice !== opened.choice || fields.clearContext !== opened.clearContext) held.push('assignee');
    const changed = elsewhere.value.changes(fieldsOf(task), held);
    if (!changed) {
      await nextTick();
      formColumn.value.querySelector('[role="status"][tabindex="-1"]').focus();
      return;
    }
    if (!changed.length) {
      notifyInfo('No changes to save');
      return goBack(fields.cronSchedule !== '');
    }
    let allowAll = fields.allowAllCommands;
    // Handed over, it takes no other agent's choice along, and only an agent
    // runs commands.
    if (changed.includes('assignee')) {
      allowAll = fields.assignee === 'agent' && allowAll;
      for (const key of ['allowAllCommands', 'choice']) if (!changed.includes(key)) changed.push(key);
    }
    await updateScheduledTask(
      workspaceId.value, taskId, fields.title, fields.body,
      fields.assignee, fields.cronSchedule,
      allowAll,
      fields.clearContext,
      opts.chosen(),
      updatesKeepOmitted ? changed : undefined
    );
    notifySuccess('Task Updated');
    goBack(fields.cronSchedule !== '');
  } catch(err) {
    notifyError(err.status === 404 ? 'This task was deleted somewhere else' : "Update Error: " + err.message);
  } finally { sending.value = false; }
}

useEscapeKey(() => goBack());

// Opened from a Kanban board, the form goes back to it. Read now: the router
// overwrites `history.state` once the form navigates away.
const fromBoard = boardReturnPath(window.history.state?.back);

function goBack(isScheduled = false) {
  if (fromBoard) {
    router.push(fromBoard);
  } else if (isScheduled) {
    router.push({ path: `/workspaces/${listId.value}`, query: { scheduled: 'true' } });
  } else {
    router.push(`/workspaces/${listId.value}`);
  }
}
</script>

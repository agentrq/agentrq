<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <!-- Laid out by its own width, not the window's: beside the desktop side
       panel the task gets a phone's width, and should look like it does on a
       phone. `@min-[40rem]:` and `@min-[48rem]:` are `sm:` and `md:` measured
       against this element. Clipped, not hidden: `hidden` makes it a scroll
       container, and in WebKitGTK the timeline's ping inside one cost ~45% of
       a core beside the panel, idle. `min-h-0` keeps a scroll container's height. -->
  <!-- A teammate's task that stopped being shared while it was open (§9). -->
  <div class="@container h-full flex flex-col w-full max-w-full min-h-0 overflow-x-hidden supports-[overflow:clip]:overflow-x-clip relative page-surface" v-if="!gone && !failed && task && workspace"
       @dragenter="onDragEnter"
       @dragover="onDragOver"
       @dragleave="onDragLeave"
       @drop="onDrop">

    <!-- Main Header Section (Matching KeywordInbox Design) -->
    <!-- A 28px row, which the window's padding puts where other pages' 32px one is. -->
    <div class="px-1.5 @min-[48rem]:px-4 pt-1 md:pt-[9.5px] pb-1 shrink-0">
      <div class="flex flex-col gap-1">
        <!-- Title & Status Row -->
        <div class="flex items-start justify-between gap-2">
          <div class="flex items-center gap-1 flex-wrap flex-1 min-w-0">
            <button @click="router.push(taskListPath(route, workspace?.forkOfId || route.params.id))" data-test="task-back" :class="ownPage ? '' : '@min-[48rem]:hidden'" class="h-7 w-7 -ml-1.5 text-gray-500 hover:text-black dark:hover:text-white transition-colors flex items-center justify-center" title="Back to tasks">
              <svg class="w-4.5 h-4.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5"><path stroke-linecap="round" stroke-linejoin="round" d="M15 19l-7-7 7-7" /></svg>
            </button>
            <!-- Removed workspace name on mobile per user request -->
            <!-- Click the title to rename it, for 7 days after the task was
                 created; the server refuses past that, so it stays plain text. -->
            <input v-if="renaming" ref="titleInput" v-model="renameDraft" data-test="task-title-input"
                   :disabled="renameSaving" maxlength="200" aria-label="Task title"
                   @keydown.enter.prevent="saveRename" @keydown.esc.prevent="cancelRename" @blur="saveRename"
                   class="text-lg @min-[48rem]:text-xl font-black text-gray-800 dark:text-zinc-200 tracking-tight leading-tight flex-1 min-w-0 bg-transparent outline-none border-b border-gray-300 dark:border-zinc-600 focus:border-gray-900 dark:focus:border-white" />
            <!-- The hint is drawn in the title row itself, beside the text, on
                 hover or keyboard focus; a phone, with no hover, just taps, and
                 its title keeps the room. -->
            <h1 v-else class="flex items-baseline gap-2 flex-1 min-w-0 text-lg @min-[48rem]:text-xl font-black text-gray-800 dark:text-zinc-200 tracking-tight leading-tight">
              <span data-test="task-title"
                    :role="canRename ? 'button' : undefined" :tabindex="canRename ? 0 : undefined"
                    @click="canRename && startRename()"
                    @keydown.enter.prevent="canRename && startRename()"
                    :class="canRename ? 'peer cursor-text outline-none focus-visible:underline' : ''"
                    class="truncate min-w-0">{{ task.title }}</span>
              <span v-if="canRename" data-test="task-title-hint" aria-hidden="true"
                    class="hidden @min-[48rem]:inline shrink-0 text-[9px] font-bold uppercase tracking-widest text-gray-400 dark:text-zinc-500 opacity-0 peer-hover:opacity-100 peer-focus-visible:opacity-100 transition-opacity pointer-events-none">Click to rename</span>
            </h1>
          </div>

          <div class="flex items-center gap-1.5 shrink-0 relative z-10">
            <!-- The view, as icons: chat with its tool calls, chat alone,
                 trajectory. Which chat is kept in this browser. -->
            <SegmentedControl chat class="self-stretch" :options="VIEWS" :model-value="viewChoice" @update:model-value="pickView" @click.stop>
              <template #default="{ option }">
                <span class="inline-flex items-center gap-1">
                  <span class="sr-only">{{ option.label }}</span>
                  <!-- The chat bubble, with the chat's own tool-call wrench cut into its corner. -->
                  <svg v-if="option.value === 'tools'" class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <mask id="task-view-tools-cut"><rect width="24" height="24" fill="white" /><path transform="translate(10.5 9) scale(.7)" d="M14.7 6.3a4 4 0 00-5.4 5.4L3 18l3 3 6.3-6.3a4 4 0 005.4-5.4l-2.5 2.5-2.4-.6-.6-2.4z" fill="black" stroke="black" stroke-width="8" /></mask>
                    <g mask="url(#task-view-tools-cut)"><path transform="scale(.8)" stroke-width="2.75" d="M8 12h.01M12 12h.01M16 12h.01M21 12c0 4.418-4.03 8-9 8-1.06 0-2.077-.163-3.02-.463L3 21l1.51-4.532A7.965 7.965 0 013 12c0-4.418 4.03-8 9-8s9 3.582 9 8z" /></g>
                    <path transform="translate(10.5 9) scale(.7)" stroke-width="3.1" d="M14.7 6.3a4 4 0 00-5.4 5.4L3 18l3 3 6.3-6.3a4 4 0 005.4-5.4l-2.5 2.5-2.4-.6-.6-2.4z" />
                  </svg>
                  <svg v-else-if="option.value === 'chat'" class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M8 12h.01M12 12h.01M16 12h.01M21 12c0 4.418-4.03 8-9 8-1.06 0-2.077-.163-3.02-.463L3 21l1.51-4.532A7.965 7.965 0 013 12c0-4.418 4.03-8 9-8s9 3.582 9 8z"/></svg>
                  <template v-else>
                    <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M11.42 15.17L17.25 21A2.652 2.652 0 1021 17.25l-5.877-5.877M11.42 15.17l2.496-3.03c.317-.384.74-.626 1.208-.766M11.42 15.17l-4.655 5.653a2.548 2.548 0 11-3.586-3.586l6.837-5.63m5.108-.929a2.548 2.548 0 00-3.586-3.586l-6.837 5.63m5.108-.929l-4.655 5.653" /></svg>
                    <span v-if="toolCallTotal > 0" :class="COUNT_BADGE">{{ toolCallTotal }}</span>
                  </template>
                </span>
              </template>
            </SegmentedControl>

            <!-- Watch the agent in its terminal. Not on a phone, whose row is full. -->
            <button v-if="chatTerminal" type="button" data-test="chat-terminal" @click.stop="tooltipStore.hide(); router.push(chatTerminal.to)"
                    :aria-label="chatTerminal.label"
                    @mouseenter="tooltipStore.show($event, chatTerminal.label, 'bottom')"
                    @mouseleave="tooltipStore.hide()"
                    :class="chatTerminal.waiting ? 'text-yellow-500 dark:text-yellow-400' : 'text-emerald-600 dark:text-emerald-400'"
                    class="self-stretch shrink-0 w-[26px] @min-[40rem]:w-[29px] rounded-lg border border-gray-200 dark:border-zinc-700/50 bg-gray-100 dark:bg-zinc-800 transition-all hidden @min-[40rem]:flex items-center justify-center">
              <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" :d="TOOLBAR_ICONS.terminal" /></svg>
            </button>

            <!-- Beside a board or a doc: opens the task on its own page. -->
            <button v-if="taskPage" type="button" data-test="task-expand" @click.stop="tooltipStore.hide(); router.push(taskPage)"
                    aria-label="Open full task"
                    @mouseenter="tooltipStore.show($event, 'Open full task', 'bottom')"
                    @mouseleave="tooltipStore.hide()"
                    class="self-stretch shrink-0 w-[26px] @min-[40rem]:w-[29px] rounded-lg border border-gray-200 dark:border-zinc-700/50 bg-gray-100 dark:bg-zinc-800 text-gray-400 dark:text-zinc-500 hover:text-gray-600 dark:hover:text-zinc-300 transition-all flex items-center justify-center">
              <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <path d="M15 3h6v6M9 21H3v-6M21 3l-7 7M3 21l7-7" />
              </svg>
            </button>

            <!-- Opens the desktop side panel beside the task. Gone while it is
                 open: the panel has its own close button, right there. -->
            <button v-if="platformStore.isDesktop && !sidePanel.state.open" type="button" data-side-panel-toggle @click.stop="sidePanel.open()"
                    aria-label="Side panel"
                    @mouseenter="tooltipStore.show($event, `Open side panel  ${usesCommandKey(platformStore.$state) ? '⌘\\' : 'Ctrl+\\'}`, 'bottom')"
                    @mouseleave="tooltipStore.hide()"
                    class="self-stretch shrink-0 w-[26px] @min-[40rem]:w-[29px] rounded-lg border border-gray-200 dark:border-zinc-700/50 bg-gray-100 dark:bg-zinc-800 text-gray-400 dark:text-zinc-500 hover:text-gray-600 dark:hover:text-zinc-300 transition-all flex items-center justify-center">
              <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true">
                <path stroke-linecap="round" stroke-linejoin="round" d="M4 5h16a1 1 0 011 1v12a1 1 0 01-1 1H4a1 1 0 01-1-1V6a1 1 0 011-1zm11 0v14" />
              </svg>
            </button>

            <!-- A page mode's task, such as a teammate's, read-only: its own
                 actions in place of the status menu. -->
            <component :is="mode.parts.taskActions" v-if="mode" :mode-key="modeKey" :task="task" :workspace="workspace" />
            <template v-else>
            <!-- Status Selector: stretched to the row, as on a phone its
                 label is hidden and the dot alone leaves it shorter. -->
            <div class="relative self-stretch flex">
              <button ref="statusTrigger" @click.stop="toggleStatusMenu()" data-test="status-trigger"
                      :disabled="task.status === 'paused'"
                      aria-haspopup="menu" :aria-expanded="isStatusMenuOpen"
                      @mouseenter="tooltipStore.show($event, 'Change Task Status', 'bottom')"
                      @mouseleave="tooltipStore.hide()"
                      class="px-2.5 py-1.5 text-[10px] leading-[15px] font-bold text-gray-700 dark:text-zinc-200 bg-gray-100 dark:bg-zinc-800 rounded-lg border border-gray-200 dark:border-zinc-700/50 hover:border-gray-300 dark:hover:border-zinc-600 transition-all flex items-center gap-1.5 uppercase tracking-widest">
                <div class="w-1.5 h-1.5 rounded-full" :class="taskDotClass(task.status)"></div>
                <span class="hidden @min-[48rem]:inline">{{ task.status }}</span>
                <svg class="w-2.5 h-2.5 transition-transform" :class="isStatusMenuOpen ? 'rotate-180' : ''" fill="none" viewBox="0 0 24 24" stroke="currentColor"><path stroke-linecap="round" stroke-linejoin="round" d="M19 9l-7 7-7-7" /></svg>
              </button>
              <!-- Status Menu -->
              <div v-if="isStatusMenuOpen" v-click-outside="() => isStatusMenuOpen = false"
                   ref="statusMenu" role="menu" aria-label="Task status" data-test="status-menu" @keydown="onStatusMenuKey"
                   class="absolute right-0 top-full mt-2 w-12 @min-[48rem]:w-40 bg-white dark:bg-zinc-900 border border-gray-100 dark:border-zinc-800 rounded-2xl shadow-xl z-50 p-1 @min-[48rem]:p-2 animate-in fade-in slide-in-from-top-2">
                <button v-for="s in STATUS_CHOICES" :key="s" type="button" role="menuitem" data-test="status-option"
                        :tabindex="s === task.status ? 0 : -1"
                        @click="updateStatus(s); closeStatusMenu()"
                        class="w-full flex items-center justify-center @min-[48rem]:justify-start gap-3 px-3 py-3 @min-[48rem]:py-2 text-[10px] font-bold uppercase tracking-widest text-gray-600 dark:text-zinc-100 hover:bg-gray-50 dark:hover:bg-zinc-800 rounded-xl transition-colors cursor-pointer"
                        :title="s">
                  <div class="w-2 h-2 rounded-full shrink-0" :class="taskDotClass(s)"></div>
                  <span class="hidden @min-[48rem]:inline text-gray-900 dark:text-zinc-100">{{ s }}</span>
                </button>
              </div>
            </div>
            </template>
          </div>
        </div>

        <!-- Whose it is, in a page mode: the owner and their workspace. -->
        <div v-if="inMode" data-test="mode-task-owner" class="flex items-center gap-1.5 min-w-0 text-[10px] text-gray-500 dark:text-zinc-400">
          <OwnerAvatar :owner="modeOwner" label />
          <span class="truncate">· {{ workspace.name }}</span>
        </div>

        <!-- Who created it, once someone else is part of the task. -->
        <div v-else-if="creator" data-test="task-created-by" class="flex items-center gap-1.5 min-w-0 text-[10px] text-gray-500 dark:text-zinc-400">
          <OwnerAvatar :owner="creator" size="xs" />
          <span class="truncate">Created by {{ creator.label }}</span>
        </div>

        <!-- Body Content (Collapsed) -->
        <div class="mt-0.5">
          <div v-if="task.body" class="mb-1">
            <div @click="expandDescription"
                 :class="[
                   isDescriptionCollapsed 
                     ? 'truncate text-[11px] text-gray-500 dark:text-zinc-500 py-1 cursor-pointer font-medium hover:text-gray-800 dark:hover:text-zinc-100' 
                     : 'p-3 bg-gray-50/50 dark:bg-zinc-800/30 rounded-xl border border-gray-100 dark:border-zinc-800 text-[13px] text-gray-600 dark:text-zinc-300 animate-in fade-in slide-in-from-top-1 duration-200'
                 ]"
                 class="transition-all">
              <div v-if="isDescriptionCollapsed">
                {{ stripNote(task.body) }}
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
                <!-- Capped, and scrolled on its own: the header cannot shrink, so a long
                     description would squeeze the conversation below it to a sliver
                     where new messages arrive out of sight. -->
                <div data-test="task-description-body" class="max-h-[30vh] overflow-y-auto">
                  <MarkdownBody v-if="!isTaskBodyRaw" :text="stripNote(task.body)" class="text-[13px] text-gray-800 dark:text-zinc-200" />
                  <div v-else class="text-[13px] font-medium text-gray-800 dark:text-zinc-200 leading-relaxed whitespace-pre-wrap break-words">{{ stripNote(task.body) }}</div>
                  <div v-if="agentNote" data-test="task-agent-note" class="mt-3 pt-2 border-t border-gray-100 dark:border-zinc-800/60">
                    <div class="text-[9px] font-semibold text-gray-400 dark:text-zinc-500 uppercase tracking-wider mb-1">Self-learning loop{{ agentNote.sent ? '' : ' · not sent yet' }}</div>
                    <MarkdownBody v-if="!isTaskBodyRaw" :text="agentNote.text" class="text-[13px] text-gray-500 dark:text-zinc-400" />
                    <div v-else class="text-[13px] text-gray-500 dark:text-zinc-400 leading-relaxed whitespace-pre-wrap break-words">{{ agentNote.text }}</div>
                  </div>
                </div>
              </div>
            </div>
          </div>
          
          <!-- Status timeline: every state the task has been in, and for how long -->
          <div v-if="stateTransitions.length" class="mb-1">
            <TaskTimeline class="hidden @min-[48rem]:flex" :transitions="timelineTransitions" :current-tone="taskStatusTone(task)" />
            <TaskTimeline class="@min-[48rem]:hidden" compact :transitions="timelineTransitions" :current-tone="taskStatusTone(task)" />
          </div>

          <WaitingOnLabel v-if="inMode" class="mb-1" :task="task" />

          <!-- The progress card the person pinned: here, out of the scrolling conversation, and still updated in place -->
          <A2uiPinnedCard v-for="m in [cardPins.pinnedCard(task.messages)].filter(Boolean)" :key="m.id" class="mb-1" :message="m"
                          :collapsed="cardPins.isCollapsed('pinned:' + m.id)" @toggle="cardPins.toggleCollapsed('pinned:' + m.id)" @unpin="cardPins.togglePin(m.id)"
                          :read-only="cardReadOnly(m)" :busy="cardsSending.has(m.id)" @action="sendCardAction(m, $event)" />

          <!-- The agent's plan, pinned here so it stays in view however long the conversation gets -->
          <TaskPlanPanel v-if="taskPlan" class="mb-1" :plan="taskPlan" :messages="task.messages || []" :disabled="offline || readOnly" @comment="commentOnPlan" />

          <!-- The tasks it waits on, those that need it, and every link it
               mentions. Pinned over the conversation where there is room for
               it; here, under the plan, where there is not. -->
          <TaskLinksPanel class="mb-1 @min-[48rem]:hidden" :task="task" :task-id="taskId" :pano-docs="panoDocs" :workspace-id="workspaceId" :blocked-by="blockedBy" :blocks="blocks" :read-only="offline || readOnly || inMode" @changed="blockersChanged" @stale="readAround" @follow="recordUiAction(TELEMETRY_UI_TASK_LINK_OPEN, route)" />

          <!-- Attachments -->
          <div v-if="task.attachments && task.attachments.length > 0" class="mt-8 flex flex-wrap gap-3">
            <div v-for="(att, i) in task.attachments" :key="i"
                 @click="previewAttachment(att)"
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
    </div>

    <!-- Above the chat and the trajectory alike, and never unmounted with them. -->
    <NoAnswer :workspace-id="workspaceId" :since="noAnswerSince" :session-id="workspace?.noAnswerSessionId" />

    <!-- The conversation, with the task's links pinned over its corner -->
    <div v-if="activeView === 'chat'" class="flex-1 min-h-0 flex relative">
    <!-- Scrollable chat area. Never `scroll-smooth`: in macOS WebKit (the desktop app) a smooth
         jump to the newest message, cut short by the next one, leaves clicks landing at the old
         scroll offset, so links and attachments stop responding until the reader scrolls. -->
    <div ref="scrollContainer" class="flex-1 min-w-0 overflow-y-auto px-1 @min-[40rem]:px-4 pt-0 pb-6 flex flex-col gap-4 custom-scrollbar overflow-x-hidden relative" style="overscroll-behavior-y: contain;">

      <!-- Under text selected in an agent's message: quote it into the reply, or copy it.
           mousedown.prevent keeps the selection while a button is pressed. -->
      <div v-if="selectionToolbar" data-test="selection-toolbar" @mousedown.prevent
           class="absolute z-40 -translate-x-full mt-1.5 flex items-center gap-0.5 p-0.5 rounded-md border border-gray-200 dark:border-zinc-700 bg-white dark:bg-zinc-800 shadow-sm"
           :style="{ top: `${selectionToolbar.top}px`, left: `${selectionToolbar.right}px` }">
        <button v-if="canReply" type="button" @click="quoteSelection" title="Quote in reply" aria-label="Quote in reply" data-test="selection-quote"
                class="p-1.5 rounded text-gray-500 hover:text-gray-900 hover:bg-gray-100 dark:text-zinc-400 dark:hover:text-white dark:hover:bg-zinc-700 transition-colors">
          <svg class="w-3.5 h-3.5" fill="currentColor" viewBox="0 0 24 24" aria-hidden="true"><path d="M4.583 17.321C3.553 16.227 3 15 3 13.011c0-3.5 2.457-6.637 6.03-8.188l.893 1.378c-3.335 1.804-3.987 4.145-4.247 5.621.537-.278 1.24-.375 1.929-.311 1.804.167 3.226 1.648 3.226 3.489a3.5 3.5 0 01-3.5 3.5c-1.073 0-2.099-.49-2.748-1.179zm10 0C13.553 16.227 13 15 13 13.011c0-3.5 2.457-6.637 6.03-8.188l.893 1.378c-3.335 1.804-3.987 4.145-4.247 5.621.537-.278 1.24-.375 1.929-.311 1.804.167 3.226 1.648 3.226 3.489a3.5 3.5 0 01-3.5 3.5c-1.073 0-2.099-.49-2.748-1.179z"/></svg>
        </button>
        <button type="button" @click="copySelection" title="Copy" aria-label="Copy" data-test="selection-copy"
                class="p-1.5 rounded text-gray-500 hover:text-gray-900 hover:bg-gray-100 dark:text-zinc-400 dark:hover:text-white dark:hover:bg-zinc-700 transition-colors">
          <svg v-if="!copiedMessages.has('selection')" class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><rect x="9" y="9" width="13" height="13" rx="2"/><path d="M5 15H4a2 2 0 01-2-2V4a2 2 0 012-2h9a2 2 0 012 2v1"/></svg>
          <CopiedIcon v-else data-test="selection-copied" class="w-3.5 h-3.5 text-gray-900 dark:text-white" />
        </button>
      </div>

      <!-- Drag & Drop Overlay -->
      <div v-if="isDragging" class="absolute inset-0 bg-white/95 dark:bg-zinc-900/95 z-50 flex flex-col items-center justify-center border-4 border-dashed border-gray-300 dark:border-zinc-700 m-4 rounded-xl transition-all duration-200 animate-in fade-in zoom-in-95">
        <div class="flex flex-col items-center gap-3 text-center pointer-events-none">
          <div class="w-16 h-16 rounded-full bg-gray-100 dark:bg-zinc-800 flex items-center justify-center text-gray-600 dark:text-zinc-300 shadow-md">
            <svg class="w-8 h-8" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2">
              <path stroke-linecap="round" stroke-linejoin="round" d="M7 16a4 4 0 01-.88-7.903A5 5 0 1115.9 6L16 6a5 5 0 011 9.9M15 13l-3-3m0 0l-3 3m3-3v12" />
            </svg>
          </div>
          <div>
            <p class="text-sm font-bold text-gray-800 dark:text-zinc-200">Drop files to attach</p>
            <p class="text-[10px] text-gray-500 dark:text-zinc-500 mt-1">Files will be uploaded with your next message</p>
          </div>
        </div>
      </div>

      <!-- The tool calls made before anybody spoke, then each turn's under the message that started it.
           The one still running is listed under the working line instead. -->
      <ToolActivityGroup v-if="activityShown && activityGroups.has('start') && !activityGroups.get('start').running" :key="'tools-start'" :group="activityGroups.get('start')" :live="liveActivity"
                         :now="busyClock" @inspect="recordUiAction(TELEMETRY_UI_TOOL_ACTIVITY_INSPECT, route)" />

      <!-- Messages -->
      <template v-for="m in drawnThread" :key="m.id">

        <!-- The answer the agent is still writing, drawn as its reply will be
             and where it will land; the reply takes its place, unanimated. -->
        <div v-if="m._draft" data-testid="agent-draft" class="flex w-full">
          <div class="flex flex-col items-stretch flex-1 min-w-0 max-w-full">
            <div class="flex items-center gap-1.5 mb-1.5 text-gray-500 dark:text-zinc-400">
              <span class="text-gray-400 dark:text-zinc-500" title="Agent"><AssigneeIcon class="w-3 h-3" /></span>
              <span class="text-[9px] font-semibold">{{ workingAgent }} · writing…</span>
            </div>
            <AgentDraftBody :text="m.text" class="text-[13px] text-gray-800 dark:text-zinc-200" />
            <!-- The height of the actions under a message, which the reply brings: 16px, measured. -->
            <div class="h-4 mt-1" aria-hidden="true"></div>
          </div>
        </div>

        <!-- The agent's plan, indented under its avatar. The rest of the
             telemetry is not in the conversation but about it, and is read in
             the trajectory instead — see belongsInThread. -->
        <!-- A handoff: the task left one agent for another here. -->
        <div v-else-if="isHandoffDivider(m)" role="separator" :aria-label="handoffLine(workspace, m.metadata)" data-test="handoff-divider"
             class="flex items-center gap-3 w-full text-[10px] font-semibold text-gray-500 dark:text-zinc-400 animate-in fade-in duration-300">
          <span class="flex-1 h-px bg-gray-200 dark:bg-zinc-700"></span>
          <span class="min-w-0 truncate">{{ handoffLine(workspace, m.metadata) }}</span>
          <span class="flex-1 h-px bg-gray-200 dark:bg-zinc-700"></span>
        </div>
        <div v-else-if="isThreadTelemetry(m)" class="flex animate-in fade-in slide-in-from-bottom-2 duration-300 w-full">
          <div class="flex flex-col items-start min-w-0 w-full">

            <!-- Plan: one card per plan, rewritten in place as the agent works -->
            <div class="w-full border border-gray-200 dark:border-zinc-700 rounded-sm bg-white dark:bg-zinc-900 overflow-hidden shadow-sm"
                 :class="planIsWithdrawn(m) ? 'opacity-60' : ''">
              <div class="bg-gray-50 dark:bg-zinc-800/80 border-b border-gray-200 dark:border-zinc-700 px-3 py-2 flex items-center gap-2">
                <svg class="w-3.5 h-3.5 shrink-0 text-gray-500 dark:text-zinc-400" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M9 5H7a2 2 0 00-2 2v12a2 2 0 002 2h10a2 2 0 002-2V7a2 2 0 00-2-2h-2M9 5a2 2 0 002 2h2a2 2 0 002-2M9 5a2 2 0 012-2h2a2 2 0 012 2m-3 7h3m-3 4h3m-6-4h.01M9 16h.01" /></svg>
                <span class="text-[10px] font-semibold text-gray-800 dark:text-zinc-200">Plan</span>
                <span v-if="planIsWithdrawn(m)" class="text-[8px] font-bold uppercase tracking-wider text-gray-400 dark:text-zinc-500">Withdrawn</span>
                <span class="flex-1"></span>
                <span v-if="planProgress(m)" class="text-[9px] font-semibold text-gray-500 dark:text-zinc-400 shrink-0">{{ planProgress(m).done }} / {{ planProgress(m).total }}</span>
              </div>
              <div class="p-3 min-w-0">
                <ul v-if="planContent(m).type === 'items' && planContent(m).entries.length" class="flex flex-col gap-1.5">
                  <li v-for="(entry, i) in planContent(m).entries" :key="i" class="flex items-start gap-2 text-[11px] min-w-0">
                    <span class="mt-[3px] w-3 h-3 shrink-0 rounded-[3px] border flex items-center justify-center"
                          :class="entry.done ? 'bg-gray-900 dark:bg-white border-gray-900 dark:border-white'
                                  : entry.active ? 'border-gray-900 dark:border-white'
                                  : 'border-gray-300 dark:border-zinc-600'">
                      <svg v-if="entry.done" class="w-2 h-2 text-white dark:text-black" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="4"><path stroke-linecap="round" stroke-linejoin="round" d="M5 13l4 4L19 7" /></svg>
                      <span v-else-if="entry.active" class="w-1.5 h-1.5 rounded-full bg-gray-900 dark:bg-white animate-pulse"></span>
                    </span>
                    <span class="min-w-0 break-words"
                          :class="entry.done ? 'line-through text-gray-400 dark:text-zinc-500'
                                  : entry.active ? 'font-semibold text-gray-900 dark:text-zinc-100'
                                  : 'text-gray-600 dark:text-zinc-400'">{{ entry.content }}</span>
                    <span v-if="entry.priority === 'high' && !entry.done" class="ml-auto shrink-0 text-[8px] font-bold uppercase tracking-wider text-amber-600 dark:text-amber-500">High</span>
                  </li>
                </ul>
                <a v-else-if="planContent(m).type === 'file'" :href="planContent(m).uri" target="_blank" rel="noopener noreferrer"
                   class="text-[11px] font-medium text-gray-700 dark:text-zinc-300 underline break-all">{{ planContent(m).uri }}</a>
                <div v-else class="md-body text-[12px] text-gray-600 dark:text-zinc-400"
                     v-html="renderMarkdown(planContent(m).type === 'markdown' ? planContent(m).content : telemetryText(m))"></div>
              </div>
            </div>
          </div>
        </div>

        <!-- Agent message — left aligned -->
        <div v-else-if="m.sender === 'agent'" class="group flex w-full" :class="draftSwapped.includes(m.id) ? '' : 'animate-in fade-in slide-in-from-bottom-2 duration-300'">
          <div class="flex flex-col items-stretch flex-1 min-w-0 max-w-full">
             <div class="min-w-0 max-w-full">
               <div class="flex items-center gap-1.5 mb-1.5 text-gray-500 dark:text-zinc-400">
                 <span class="text-gray-400 dark:text-zinc-500" title="Agent"><AssigneeIcon class="w-3 h-3" /></span>
                 <!-- One span pair, no gap: the writer may be cut short, the time never. -->
                 <span class="flex min-w-0 text-[9px] font-semibold whitespace-pre"><span class="truncate" data-test="message-writer">{{ messageWriter(workspace, m) }}</span><span class="shrink-0"> · {{ formatDateTime(m.createdAt) }}</span></span>
                 <!-- How long the agent took over what it is answering; room for it on a wide screen only. -->
                 <span v-if="workedFor[m.id]" class="hidden @min-[40rem]:inline text-[9px] font-semibold text-gray-400 dark:text-zinc-500" title="Time since the message this answers">· worked for {{ workedFor[m.id] }}</span>
                 <!-- A progress card folds to its top: the title and bar. -->
                 <button v-if="isProgressCard(m) && !rawMessages.has(m.id)" type="button" @click="cardPins.toggleCollapsed(m.id)" :aria-expanded="!cardPins.isCollapsed(m.id)"
                         :title="cardPins.isCollapsed(m.id) ? 'Expand card' : 'Collapse card'" data-test="card-collapse"
                         class="p-0.5 rounded text-gray-400 dark:text-zinc-500 hover:text-gray-800 dark:hover:text-zinc-200 transition-colors">
                   <svg class="w-3 h-3 transition-transform" :class="cardPins.isCollapsed(m.id) ? '' : 'rotate-180'" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M19 9l-7 7-7-7" /></svg>
                 </button>
               </div>
               <!-- A card the agent drew, or its question drawn as one, under its text unless the card shows it (folded: the card alone); the raw toggle shows the text alone. -->
               <A2uiSurface v-if="isCardMetadata(m.metadata) && !rawMessages.has(m.id)" :metadata="m.metadata" :text="m.text"
                            :attachments="m.attachments" :card-id="m.id" class="text-[13px] text-gray-800 dark:text-zinc-200"
                            :read-only="cardReadOnly(m)" :busy="cardsSending.has(m.id)" @action="sendCardAction(m, $event)"
                            :with-text="!(isProgressCard(m) && cardPins.isCollapsed(m.id))"
                            :class="isProgressCard(m) && cardPins.isCollapsed(m.id) ? FOLDED_CARD : ''" :data-collapsed="isProgressCard(m) && cardPins.isCollapsed(m.id) ? 'true' : undefined" data-quote-source />
               <!-- A permission request's text is its description, which its card shows as the agent's words. -->
               <template v-else-if="m.metadata?.type === 'permission_request'" />
               <MarkdownBody v-else-if="!rawMessages.has(m.id)" :text="m.text" class="text-[13px] text-gray-800 dark:text-zinc-200" data-quote-source />
               <div v-else data-quote-source class="text-[13px] font-medium text-gray-800 dark:text-zinc-200 leading-relaxed whitespace-pre-wrap break-words">{{ m.text }}</div>

               <!-- Permission Request (agent message) -->
               <div v-if="m.metadata?.type === 'permission_request'" class="mt-4 border border-gray-200 dark:border-zinc-700 rounded-sm bg-white dark:bg-zinc-900 overflow-hidden shadow-sm">
                 <div class="bg-gray-50 dark:bg-zinc-800/80 border-b border-gray-200 dark:border-zinc-700 px-3 py-2 flex items-center justify-between gap-3">
                   <div class="flex items-center gap-2">
                     <svg class="w-3.5 h-3.5 text-yellow-500" fill="none" viewBox="0 0 24 24" stroke="currentColor"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 15v2m-6 4h12a2 2 0 002-2v-6a2 2 0 00-2-2H6a2 2 0 00-2 2v6a2 2 0 002 2zm10-10V7a4 4 0 00-8 0v4h8z" /></svg>
                     <span class="text-[10px] font-semibold text-gray-800 dark:text-zinc-200">Authorization Required</span>
                   </div>
                   <span class="text-[9px] font-semibold text-gray-500 dark:text-zinc-500 hidden @min-[40rem]:block">{{ permMeta(m).requestId }}</span>
                 </div>
                 <div class="p-3 flex flex-col gap-3 min-w-0">
                   <template v-if="m.metadata.status === 'pending'">
                     <div class="min-w-0">
                       <span class="text-[9px] font-semibold text-gray-500 dark:text-zinc-500">Action</span>
                       <div class="relative mt-0.5">
                         <pre class="text-[10px] font-mono bg-gray-50 text-gray-800 border border-gray-200 dark:bg-zinc-950 dark:text-zinc-300 dark:border-transparent p-3 pr-8 rounded-sm overflow-x-auto whitespace-pre-wrap break-all custom-scrollbar">{{ permMeta(m).toolName }}</pre>
                         <button type="button" @click.stop="copyMessageText(m.id + '-action', permMeta(m).toolNameSent)"
                                 class="absolute top-1.5 right-1.5 p-1 rounded bg-white/80 hover:bg-gray-200 text-gray-500 hover:text-gray-900 dark:bg-black/40 dark:hover:bg-black/60 dark:text-zinc-400 dark:hover:text-white transition-colors" title="Copy">
                           <svg v-if="!copiedMessages.has(m.id + '-action')" class="w-2.5 h-2.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><rect x="9" y="9" width="13" height="13" rx="2"/><path d="M5 15H4a2 2 0 01-2-2V4a2 2 0 012-2h9a2 2 0 012 2v1"/></svg>
                           <CopiedIcon v-else class="w-2.5 h-2.5 text-gray-900 dark:text-white" />
                         </button>
                       </div>
                     </div>
                     <ApprovalInput v-if="permMeta(m).inputPreview" :input="toolInput(m)" :copied="copiedMessages.has(m.id + '-payload')"
                                    @copy="copyMessageText(m.id + '-payload', copyOfInput(permMeta(m).inputSent))" @opened="openedInputs.add(m.id)" />
                     <p v-if="!toolInput(m).sent" data-test="input-missing" class="text-[10px] font-medium text-amber-700 dark:text-amber-500">
                       {{ toolInput(m).main || toolInput(m).args ? 'The agent sent only a part of this. What it will do may be more than what is shown.' : 'The agent did not send what it will do.' }}
                     </p>
                     <p v-if="toolInput(m).agent" data-test="agent-words" class="text-[11px] text-gray-600 dark:text-zinc-400 break-words">The agent's own words: {{ toolInput(m).agent }}</p>

                     <!-- Pending verdict buttons -->
                     <div v-if="!readOnly" v-settled="m.id" class="flex flex-wrap gap-2 pt-2 border-t border-gray-100 dark:border-zinc-800">
                        <!-- Works while the input is folded: the input says how much is
                             not shown. Always Allow, which holds for later calls too, waits. -->
                        <button @click="handleVerdict(m, 'allow')"
                                :disabled="!!workspace.archivedAt"
                                :class="[CHAT_PRIMARY_BUTTON, DISABLED_BUTTON]">
                          Allow Once
                        </button>
                        <button @click="handleVerdict(m, 'allow_always')"
                                :disabled="!!workspace.archivedAt || notRead(m)"
                                :aria-describedby="notRead(m) ? `allow-waits-${m.id}` : undefined"
                                class="px-3 py-1.5 rounded-sm bg-white dark:bg-zinc-800 hover:bg-gray-50 dark:hover:bg-zinc-700 text-gray-700 dark:text-zinc-100 border border-gray-200 dark:border-zinc-700 text-[10px] font-semibold transition-all disabled:opacity-50 shadow-sm">
                          Always Allow
                        </button>
                        <button @click="handleVerdict(m, 'deny')"
                                :disabled="!!workspace.archivedAt"
                                :class="CHAT_DANGER_BUTTON">
                          Deny
                        </button>
                        <span v-if="unsentAnswers.has(m.id)" role="status" data-test="verdict-unsent" class="self-center text-[10px] font-medium text-amber-700 dark:text-amber-500">Not sent: the server could not take your answer. Please answer again.</span>
                        <span v-if="notRead(m)" :id="`allow-waits-${m.id}`" data-test="allow-waits" class="self-center text-[10px] text-gray-500 dark:text-zinc-400">Show all of it to always allow.</span>
                     </div>
                   </template>

                   <!-- Resolved verdict (collapsible) -->
                   <div v-else
                        @click="m._detailsExpanded = !m._detailsExpanded"
                        class="border rounded-sm cursor-pointer transition-all select-none overflow-hidden min-w-0"
                        :class="m.metadata.status === 'allow' || m.metadata.status === 'allow_always' ? 'border-gray-200 dark:border-zinc-700 bg-gray-50 dark:bg-zinc-800/50' : 'border-red-200 dark:border-red-500/30 bg-red-50 dark:bg-red-500/5'">
                     <div class="flex items-center gap-2.5 px-3 py-2 min-w-0">
                       <svg v-if="m.metadata.status === 'allow' || m.metadata.status === 'allow_always'" class="w-3.5 h-3.5 text-gray-700 dark:text-zinc-300 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M5 13l4 4L19 7" /></svg>
                       <svg v-else class="w-3.5 h-3.5 text-red-600 dark:text-red-500 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M6 18L18 6M6 6l12 12" /></svg>
                       <span class="text-[10px] font-semibold flex-1 min-w-0 truncate"
                             :class="m.metadata.status === 'allow' || m.metadata.status === 'allow_always' ? 'text-gray-700 dark:text-zinc-100' : 'text-red-700 dark:text-red-500'">
                         {{ permMeta(m).toolName }}
                       </span>
                       <span class="text-[9px] font-semibold shrink-0"
                             :class="m.metadata.status === 'allow' || m.metadata.status === 'allow_always' ? 'text-gray-500 dark:text-zinc-400' : 'text-red-600 dark:text-red-500'">
                         {{ m.metadata.status === 'deny' ? 'Denied' : m.metadata.status === 'cancelled' ? 'Stopped' : m.metadata.status === 'allow_always' ? 'Always' : 'Allowed' }}
                       </span>
                       <!-- Who, when it was not you. Next to the verdict rather
                            than inside the collapsed details, because it changes
                            what the verdict means and the details are shut. -->
                       <span v-if="permMeta(m).decidedBy" class="text-[9px] font-semibold shrink-0 text-gray-500 dark:text-zinc-400 truncate max-w-[9rem]"
                             :title="`Decided by the ${permMeta(m).decidedBy} extension`">
                         by {{ permMeta(m).decidedBy }}
                       </span>
                       <svg class="w-3 h-3 text-gray-500 shrink-0 transition-transform duration-200" :class="m._detailsExpanded ? 'rotate-180' : ''" fill="none" viewBox="0 0 24 24" stroke="currentColor"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 9l-7 7-7-7" /></svg>
                     </div>
                     <div v-if="m._detailsExpanded" class="px-3 pb-3 pt-1 border-t border-dashed min-w-0"
                          :class="m.metadata.status === 'allow' || m.metadata.status === 'allow_always' ? 'border-gray-200 dark:border-zinc-700' : 'border-red-200 dark:border-red-500/20'">
                       <div class="relative mb-2">
                         <pre class="text-[9px] font-mono bg-gray-50 text-gray-800 border border-gray-200 dark:bg-zinc-950 dark:text-gray-300 dark:border-transparent p-2 pr-8 rounded overflow-x-auto whitespace-pre-wrap break-all">{{ permMeta(m).toolName }}</pre>
                         <button type="button" @click.stop="copyMessageText(m.id + '-action', permMeta(m).toolNameSent)"
                                 class="absolute top-1.5 right-1.5 p-1 rounded bg-white/80 hover:bg-gray-200 text-gray-500 hover:text-gray-900 dark:bg-black/40 dark:hover:bg-black/60 dark:text-zinc-400 dark:hover:text-white transition-colors" title="Copy">
                           <svg v-if="!copiedMessages.has(m.id + '-action')" class="w-2.5 h-2.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><rect x="9" y="9" width="13" height="13" rx="2"/><path d="M5 15H4a2 2 0 01-2-2V4a2 2 0 012-2h9a2 2 0 012 2v1"/></svg>
                           <CopiedIcon v-else class="w-2.5 h-2.5 text-gray-900 dark:text-white" />
                         </button>
                       </div>
                       <div v-if="permMeta(m).inputPreview" class="relative mb-2">
                         <pre class="text-[9px] font-mono bg-gray-50 text-gray-800 border border-gray-200 dark:bg-zinc-950 dark:text-gray-300 dark:border-transparent p-2 pr-8 rounded overflow-x-auto whitespace-pre-wrap break-all">{{ permMeta(m).inputPreview }}</pre>
                         <button type="button" @click.stop="copyMessageText(m.id + '-payload', permMeta(m).inputSent)"
                                 class="absolute top-1.5 right-1.5 p-1 rounded bg-white/80 hover:bg-gray-200 text-gray-500 hover:text-gray-900 dark:bg-black/40 dark:hover:bg-black/60 dark:text-zinc-400 dark:hover:text-white transition-colors" title="Copy">
                           <svg v-if="!copiedMessages.has(m.id + '-payload')" class="w-2.5 h-2.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><rect x="9" y="9" width="13" height="13" rx="2"/><path d="M5 15H4a2 2 0 01-2-2V4a2 2 0 012-2h9a2 2 0 012 2v1"/></svg>
                           <CopiedIcon v-else class="w-2.5 h-2.5 text-gray-900 dark:text-white" />
                         </button>
                       </div>
                     </div>
                   </div>
                 </div>
               </div>

               <!-- Elicitation Request (agent message) -->
               <!-- A question drawn as a card is answered on the card: this box is only for one nobody waits for. -->
               <div v-else-if="m.metadata?.type === 'elicitation_request' && m.metadata.status === 'pending' && (m.metadata.mode !== 'a2ui' || isElicitExpired(m, elicitNow))" class="mt-4 border border-gray-200 dark:border-zinc-700 rounded-sm bg-white dark:bg-zinc-900 overflow-hidden shadow-sm">
                 <div class="bg-gray-50 dark:bg-zinc-800/80 border-b border-gray-200 dark:border-zinc-700 px-3 py-2 flex items-center justify-between gap-3">
                   <div class="flex items-center gap-2">
                     <svg class="w-3.5 h-3.5 text-blue-500" fill="none" viewBox="0 0 24 24" stroke="currentColor"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M8.228 9c.549-1.165 2.03-2 3.772-2 2.21 0 4 1.343 4 3 0 1.4-1.278 2.575-3.006 2.907-.542.104-.994.54-.994 1.093m0 3h.01M21 12a9 9 0 11-18 0 9 9 0 0118 0z" /></svg>
                     <span class="text-[10px] font-semibold text-gray-800 dark:text-zinc-200">Input Requested</span>
                   </div>
                   <span class="text-[9px] font-semibold text-gray-500 dark:text-zinc-500 hidden @min-[40rem]:block">{{ m.metadata.requestId }}</span>
                 </div>
                 <div class="p-3 flex flex-col gap-3 min-w-0">
                   <template v-if="m.metadata.status === 'pending' && isElicitExpired(m, elicitNow)">
                     <p class="text-[11px] text-gray-600 dark:text-zinc-400">The agent stopped waiting for this answer. It has to ask again.</p>
                     <div v-if="!readOnly" v-settled="m.id" data-test="elicit-actions" :class="[BUTTON_ROW, 'pt-2 border-t border-gray-100 dark:border-zinc-800']">
                        <button @click="submitElicitation(m, 'cancel')" :disabled="!!workspace.archivedAt"
                                :class="CHAT_SECONDARY_BUTTON">
                          Dismiss
                        </button>
                     </div>
                   </template>
                   <template v-else>
                     <template v-if="m.metadata.mode === 'form'">
                       <div v-for="field in schemaFields(m)" :key="field.name" class="min-w-0">
                         <label class="text-[10px] font-semibold text-gray-700 dark:text-zinc-300">
                           {{ field.title || field.name }}<span v-if="(m.metadata.requestedSchema.required || []).includes(field.name)" class="text-red-500">*</span>
                         </label>
                         <p v-if="field.description" class="text-[9px] text-gray-400 dark:text-zinc-500 mb-1">{{ field.description }}</p>
                         <!-- Multi-select: array of primitives (checkboxes) -->
                         <div v-if="field.type === 'array' && fieldChoices(field)" class="flex flex-col gap-1.5 mt-1">
                           <label v-for="choice in fieldChoices(field)" :key="choice.value"
                                  class="flex items-center gap-2 px-2.5 py-1.5 rounded-sm border cursor-pointer transition-colors text-[11px]"
                                  :class="(getElicitFormValue(m, field.name) || []).includes(choice.value)
                                    ? 'border-gray-900 dark:border-white bg-gray-50 dark:bg-zinc-800 text-gray-900 dark:text-white'
                                    : 'border-gray-200 dark:border-zinc-700 text-gray-600 dark:text-zinc-400 hover:border-gray-300 dark:hover:border-zinc-600'">
                             <input type="checkbox" :value="choice.value"
                                    :checked="(getElicitFormValue(m, field.name) || []).includes(choice.value)"
                                    @change="toggleElicitArrayValue(m, field.name, choice.value)"
                                    class="sr-only" />
                             <span class="w-3.5 h-3.5 rounded-sm border flex items-center justify-center shrink-0"
                                   :class="(getElicitFormValue(m, field.name) || []).includes(choice.value) ? 'border-gray-900 dark:border-white bg-gray-900 dark:bg-white' : 'border-gray-300 dark:border-zinc-600'">
                               <svg v-if="(getElicitFormValue(m, field.name) || []).includes(choice.value)" class="w-2.5 h-2.5 text-white dark:text-black" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="3"><path stroke-linecap="round" stroke-linejoin="round" d="M5 13l4 4L19 7" /></svg>
                             </span>
                             <span class="flex flex-col">
                               <span class="font-medium">{{ choice.label }}</span>
                               <span v-if="choice.description" class="text-[9px] text-gray-400 dark:text-zinc-500">{{ choice.description }}</span>
                             </span>
                           </label>
                         </div>
                         <!-- Single-select: enum / oneOf / anyOf (radio) -->
                         <div v-else-if="fieldChoices(field)" class="flex flex-col gap-1.5 mt-1">
                           <label v-for="choice in fieldChoices(field)" :key="choice.value"
                                  class="flex items-center gap-2 px-2.5 py-1.5 rounded-sm border cursor-pointer transition-colors text-[11px]"
                                  :class="getElicitFormValue(m, field.name) === choice.value
                                    ? 'border-gray-900 dark:border-white bg-gray-50 dark:bg-zinc-800 text-gray-900 dark:text-white'
                                    : 'border-gray-200 dark:border-zinc-700 text-gray-600 dark:text-zinc-400 hover:border-gray-300 dark:hover:border-zinc-600'">
                             <input type="radio" :name="`${m.id}-${field.name}`" :value="choice.value"
                                    :checked="getElicitFormValue(m, field.name) === choice.value"
                                    @change="setElicitFormValue(m, field.name, choice.value)"
                                    class="sr-only" />
                             <span class="w-3.5 h-3.5 rounded-full border flex items-center justify-center shrink-0"
                                   :class="getElicitFormValue(m, field.name) === choice.value ? 'border-gray-900 dark:border-white' : 'border-gray-300 dark:border-zinc-600'">
                               <span v-if="getElicitFormValue(m, field.name) === choice.value" class="w-1.5 h-1.5 rounded-full bg-gray-900 dark:bg-white"></span>
                             </span>
                             <span class="flex flex-col">
                               <span class="font-medium">{{ choice.label }}</span>
                               <span v-if="choice.description" class="text-[9px] text-gray-400 dark:text-zinc-500">{{ choice.description }}</span>
                             </span>
                           </label>
                         </div>
                         <label v-else-if="field.type === 'boolean'" class="flex items-center gap-2 mt-1">
                           <input type="checkbox" :checked="!!getElicitFormValue(m, field.name)" @change="setElicitFormValue(m, field.name, $event.target.checked)" />
                           <span class="text-[10px] text-gray-600 dark:text-zinc-400">Yes</span>
                         </label>
                         <DateTimeInput v-else-if="field.format === 'date-time'" data-test="elicit-datetime"
                                        :model-value="getElicitFormValue(m, field.name) || ''" @update:model-value="setElicitFormValue(m, field.name, $event)"
                                        :class="['mt-0.5', ELICIT_FIELD]" />
                         <input v-else :type="elicitInputType(field)"
                                :pattern="field.pattern" :minlength="field.minLength" :maxlength="field.maxLength"
                                :min="field.minimum" :max="field.maximum"
                                :value="getElicitFormValue(m, field.name)" @input="setElicitFormValue(m, field.name, $event.target.value)"
                                :class="['mt-0.5', ELICIT_FIELD]" />
                       </div>
                       <div v-if="!readOnly" v-settled="m.id" data-test="elicit-actions" :class="[BUTTON_ROW, 'pt-2 border-t border-gray-100 dark:border-zinc-800']">
                          <button @click="submitElicitation(m, 'decline')" :disabled="!!workspace.archivedAt"
                                  :class="CHAT_SECONDARY_BUTTON">
                            Decline
                          </button>
                          <button @click="submitElicitation(m, 'accept')" :disabled="!!workspace.archivedAt"
                                  :class="CHAT_PRIMARY_BUTTON">
                            Submit
                          </button>
                       </div>
                     </template>
                     <template v-else>
                       <a :href="m.metadata.url" target="_blank" rel="noopener noreferrer"
                          class="text-[11px] text-blue-600 dark:text-blue-400 underline break-all">{{ m.metadata.url }}</a>
                       <div v-if="!readOnly" v-settled="m.id" data-test="elicit-actions" :class="[BUTTON_ROW, 'pt-2 border-t border-gray-100 dark:border-zinc-800']">
                          <button @click="submitElicitation(m, 'cancel')" :disabled="!!workspace.archivedAt"
                                  :class="CHAT_SECONDARY_BUTTON">
                            Cancel
                          </button>
                          <button @click="submitElicitation(m, 'accept')" :disabled="!!workspace.archivedAt"
                                  :class="CHAT_PRIMARY_BUTTON">
                            I'm Done
                          </button>
                       </div>
                     </template>
                   </template>
                 </div>
               </div>

               <!-- Elicitation closed: a checklist of what was asked, no card -->
               <div v-else-if="m.metadata?.type === 'elicitation_request' && m.metadata.status !== 'pending'" class="mt-4 min-w-0">
                 <template v-if="elicitOutcome(m) === 'answered' || elicitOutcome(m) === 'missed'">
                   <ol class="min-w-0">
                     <li v-for="(row, i) in elicitRows(m)" :key="row.key" class="relative grid grid-cols-[15px_minmax(0,1fr)] gap-x-2.5 min-w-0" :class="i < elicitRows(m).length - 1 ? 'pb-3' : ''">
                       <span v-if="i < elicitRows(m).length - 1" class="absolute left-[7px] top-[18px] bottom-0 w-px bg-gray-200 dark:bg-zinc-700"></span>
                       <span class="h-[18px] flex items-center">
                         <span v-if="row.answer !== null" class="w-[15px] h-[15px] rounded-full bg-gray-900 dark:bg-zinc-100 text-white dark:text-zinc-900 flex items-center justify-center">
                           <svg class="w-2.5 h-2.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.75"><path stroke-linecap="round" stroke-linejoin="round" d="M5 12.5l4.5 4.5L19 7.5" /></svg>
                         </span>
                         <span v-else class="w-[15px] h-[15px] rounded-full border-2 border-dashed border-gray-300 dark:border-zinc-600"></span>
                       </span>
                       <p class="text-[11px] leading-[18px] text-gray-500 dark:text-zinc-400 break-words">{{ row.label }}</p>
                       <p v-if="row.answer !== null" class="col-start-2 text-[12px] leading-[18px] font-medium text-gray-900 dark:text-zinc-100 break-words">{{ row.answer }}</p>
                       <p v-else class="col-start-2 text-[12px] leading-[18px] italic text-gray-400 dark:text-zinc-500">No answer</p>
                     </li>
                   </ol>
                   <p v-if="elicitOutcome(m) === 'missed'" class="mt-2 flex items-center gap-x-2.5 text-[11px] leading-[18px] text-gray-500 dark:text-zinc-400">
                     <svg class="w-[15px] h-3 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.25"><circle cx="12" cy="12" r="9" /><path stroke-linecap="round" d="M12 7v5l3 2" /></svg>
                     Not answered in time — the agent stopped waiting
                   </p>
                   <p v-else-if="answeredBy(m)" data-test="answered-by" class="mt-2 text-[11px] leading-[18px] text-gray-500 dark:text-zinc-400 break-words">Answered by {{ answeredBy(m) }}</p>
                 </template>
                 <p v-else class="flex items-center gap-x-2.5 text-[11px] leading-[18px] font-medium" :class="elicitOutcome(m) === 'done' ? 'text-gray-700 dark:text-zinc-200' : 'text-red-600 dark:text-red-400'">
                   <span class="w-[15px] h-[15px] rounded-full flex items-center justify-center shrink-0" :class="elicitOutcome(m) === 'done' ? 'bg-gray-900 dark:bg-zinc-100 text-white dark:text-zinc-900' : 'bg-red-600 dark:bg-red-500 text-white'">
                     <svg v-if="elicitOutcome(m) === 'done'" class="w-2.5 h-2.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.75"><path stroke-linecap="round" stroke-linejoin="round" d="M5 12.5l4.5 4.5L19 7.5" /></svg>
                     <svg v-else class="w-2.5 h-2.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.75"><path stroke-linecap="round" stroke-linejoin="round" d="M7 17L17 7M7 7l10 10" /></svg>
                   </span>
                   {{ elicitOutcome(m) === 'closed' ? `Cancelled: the task was ${m.metadata.taskClosed}` : (elicitOutcome(m) === 'done' ? 'Answered' : elicitOutcome(m) === 'declined' ? 'Declined' : 'Cancelled') + (answeredBy(m) ? ` by ${answeredBy(m)}` : '') }}
                 </p>
               </div>

               <!-- Attachments on agent message -->
               <div v-if="m.attachments && m.attachments.length > 0" class="flex flex-wrap gap-2 mt-3 pt-3 border-t border-gray-200 dark:border-zinc-700">
                 <div v-for="(att, i) in m.attachments" :key="i"
                      @click="previewAttachment(att)"
                      class="flex items-center gap-1.5 px-2.5 py-1.5 rounded-sm border border-gray-200 dark:border-zinc-600 bg-white dark:bg-zinc-700 hover:bg-gray-50 dark:hover:bg-zinc-600 transition-colors cursor-pointer text-[9px] font-semibold text-gray-700 dark:text-zinc-200 shadow-sm">
                   <svg class="w-3 h-3" fill="none" stroke="currentColor" viewBox="0 0 24 24"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M15.172 7l-6.586 6.586a2 2 0 102.828 2.828l6.414-6.586a4 4 0 00-5.656-5.656l-6.415 6.585a6 6 0 108.486 8.486L20.5 13"></path></svg>
                   <span class="truncate max-w-[140px]">{{ att.filename }}</span>
                 </div>
               </div>
             </div>
             <!-- Reactions: replies that were a single emoji, hung on the
                    message they answer — see useEmojiReactions. -->
               <div v-if="reactionBadges[m.id]" class="flex justify-end -mt-1 relative z-10">
                 <div class="inline-flex items-center gap-1.5 px-2.5 h-6 rounded-full bg-gray-200 dark:bg-zinc-700 shadow-sm">
                   <span v-for="r in reactionBadges[m.id]" :key="r.emoji" role="img" :aria-label="r.label"
                         @mouseenter="tooltipStore.show($event, r.label, 'top')"
                         @mouseleave="tooltipStore.hide()"
                         class="flex items-center gap-0.5 text-[12px] leading-none cursor-default">{{ r.emoji }}<span v-if="r.count > 1" class="text-[9px] font-semibold text-gray-500 dark:text-zinc-400">{{ r.count }}</span></span>
                 </div>
               </div>
          <!-- Message actions sit under the message, where the eye lands when it has read it. -->
          <div class="flex items-center gap-1.5 mt-1 ">
                   <div class="flex items-center gap-1 @min-[40rem]:opacity-0 @min-[40rem]:group-hover:opacity-100 transition-opacity duration-150">
                     <button type="button" @click.stop="toggleMessageRender(m.id)"
                             :class="!rawMessages.has(m.id) ? 'text-gray-700 dark:text-zinc-200' : 'text-gray-400 dark:text-zinc-500 hover:text-gray-600 dark:hover:text-zinc-300'"
                             class="text-[8px] font-black uppercase tracking-wider transition-colors px-1 py-0.5 rounded">MD</button>
                     <button type="button" @click.stop="copyMessageText(m.id, m.text)"
                             class="text-gray-400 dark:text-zinc-500 hover:text-gray-600 dark:hover:text-zinc-300 transition-colors p-0.5 rounded" title="Copy raw text">
                       <svg v-if="!copiedMessages.has(m.id)" class="w-2.5 h-2.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><rect x="9" y="9" width="13" height="13" rx="2"/><path d="M5 15H4a2 2 0 01-2-2V4a2 2 0 012-2h9a2 2 0 012 2v1"/></svg>
                       <CopiedIcon v-else class="w-2.5 h-2.5 text-gray-900 dark:text-white" />
                     </button>
                     <!-- A progress card pins over the conversation, under the timeline. -->
                     <button v-if="isProgressCard(m)" type="button" @click.stop="cardPins.togglePin(m.id)" :aria-pressed="cardPins.isPinned(m.id)"
                             :title="cardPins.isPinned(m.id) ? 'Unpin card' : 'Pin card under the timeline'" data-test="card-pin"
                             class="transition-colors p-0.5 rounded hover:text-gray-600 dark:hover:text-zinc-300"
                             :class="cardPins.isPinned(m.id) ? 'text-gray-700 dark:text-zinc-200' : 'text-gray-400 dark:text-zinc-500'">
                       <svg class="w-2.5 h-2.5" fill="currentColor" viewBox="0 0 24 24" aria-hidden="true"><path :d="PIN_ICON" /></svg>
                     </button>
                     <button v-if="!readOnly" type="button" @click.stop="forkFromMessage(m)" :disabled="forkingMessageId !== null"
                             class="text-gray-400 dark:text-zinc-500 hover:text-gray-600 dark:hover:text-zinc-300 disabled:opacity-40 transition-colors p-0.5 rounded" title="Fork into a new task from here">
                       <svg class="w-2.5 h-2.5" :class="forkingMessageId === m.id ? 'animate-pulse' : ''" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="6" cy="5" r="2.5"/><circle cx="18" cy="5" r="2.5"/><circle cx="12" cy="19" r="2.5"/><path d="M6 7.5v1.5a3 3 0 003 3h6a3 3 0 003-3V7.5M12 12v4.5"/></svg>
                     </button>
                   </div>
                   <!-- Reacting answers the agent's latest message, because that
                        is where a reply of one emoji lands; offering it on an
                        older one would put the badge somewhere else. -->
                   <div v-if="m.id === reactTargetId && canReply" class="relative flex items-center transition-opacity duration-150"
                        :class="reactPickerOpen ? '' : '@min-[40rem]:opacity-0 @min-[40rem]:group-hover:opacity-100'">
                     <button type="button" @click.stop="reactPickerOpen = !reactPickerOpen"
                             :class="reactPickerOpen ? 'text-gray-700 dark:text-zinc-200' : 'text-gray-400 dark:text-zinc-500 hover:text-gray-600 dark:hover:text-zinc-300'"
                             class="transition-colors p-0.5 rounded" title="React" aria-label="React">
                       <svg class="w-2.5 h-2.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="10"/><path d="M8 14s1.5 2 4 2 4-2 4-2"/><path d="M9 9h.01M15 9h.01"/></svg>
                     </button>
                     <EmojiPicker v-if="reactPickerOpen" class="left-0 bottom-full mb-1"
                                  @pick="sendReaction" @close="reactPickerOpen = false" />
                   </div>
          </div>
          </div>
        </div>

        <!-- Slack message — right aligned -->
        <div v-else-if="m.sender === 'slack'" class="group flex flex-row-reverse animate-in fade-in slide-in-from-bottom-2 duration-300 self-end max-w-[90%] @min-[48rem]:max-w-[80%]">
          <div class="flex flex-col items-end min-w-0 max-w-full">
             <div class="bg-gray-100 text-gray-900 dark:bg-zinc-800/70 dark:text-zinc-100 rounded-2xl rounded-br-md px-3.5 py-2.5 min-w-0 max-w-full">
               <div class="flex items-center justify-between mb-1.5">
                 <span class="text-[9px] font-semibold text-gray-500 dark:text-zinc-400 text-right">Slack ({{ getSlackUser(m) }}) · {{ formatDateTime(m.createdAt) }}</span>
                 <div class="flex items-center gap-1.5 shrink-0">
                   <span class="text-gray-400 dark:text-zinc-500" title="Slack"><svg viewBox="0 0 127 127" class="w-3 h-3" fill="currentColor"><path d="M27.2 80c0 7.3-5.9 13.2-13.2 13.2C6.7 93.2.8 87.3.8 80c0-7.3 5.9-13.2 13.2-13.2h13.2V80zm6.6 0c0-7.3 5.9-13.2 13.2-13.2 7.3 0 13.2 5.9 13.2 13.2v33c0 7.3-5.9 13.2-13.2 13.2-7.3 0-13.2-5.9-13.2-13.2V80zM47 27.2c-7.3 0-13.2-5.9-13.2-13.2C33.8 6.7 39.7.8 47 .8c7.3 0 13.2 5.9 13.2 13.2V27.2H47zm0 6.6c7.3 0 13.2 5.9 13.2 13.2 0 7.3-5.9 13.2-13.2 13.2H14c-7.3 0-13.2-5.9-13.2-13.2 0-7.3 5.9-13.2 13.2-13.2h33zM99.8 47c0-7.3 5.9-13.2 13.2-13.2 7.3 0 13.2 5.9 13.2 13.2 0 7.3-5.9 13.2-13.2 13.2H99.8V47zm-6.6 0c0 7.3-5.9 13.2-13.2 13.2-7.3 0-13.2-5.9-13.2-13.2V14c0-7.3 5.9-13.2 13.2-13.2 7.3 0 13.2 5.9 13.2 13.2v33zM80 99.8c7.3 0 13.2 5.9 13.2 13.2 0 7.3-5.9 13.2-13.2 13.2-7.3 0-13.2-5.9-13.2-13.2V99.8H80zm0-6.6c-7.3 0-13.2-5.9-13.2-13.2 0-7.3 5.9-13.2 13.2-13.2h33c7.3 0 13.2 5.9 13.2 13.2 0 7.3-5.9 13.2-13.2 13.2H80z"/></svg></span>
                 </div>
               </div>
               <MarkdownBody v-if="!rawMessages.has(m.id)" :text="m.text" class="text-[13px] text-gray-800 dark:text-zinc-200" />
               <div v-else class="text-[13px] font-medium leading-relaxed whitespace-pre-wrap text-right break-words text-gray-800 dark:text-zinc-200">{{ m.text }}</div>
               <NotDeliveredRow v-if="notDelivered(m)" :working="agentWorking" :can-send="canSendHeld" :busy="sendingHeld !== null" @send="sendHeld(m)" />
               <!-- Attachments on slack message -->
               <div v-if="m.attachments && m.attachments.length > 0" class="flex flex-wrap gap-2 mt-3 pt-3 border-t border-gray-200 dark:border-zinc-600 justify-end">
                 <div v-for="(att, i) in m.attachments" :key="i"
                      @click="previewAttachment(att)"
                      class="flex items-center gap-1.5 px-2.5 py-1.5 rounded-sm border border-gray-200 dark:border-zinc-600 bg-white dark:bg-zinc-700 hover:bg-gray-50 dark:hover:bg-zinc-600 transition-colors cursor-pointer text-[9px] font-semibold text-gray-700 dark:text-zinc-200 shadow-sm">
                   <svg class="w-3 h-3 text-gray-500 dark:text-gray-300" fill="none" stroke="currentColor" viewBox="0 0 24 24"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M15.172 7l-6.586 6.586a2 2 0 102.828 2.828l6.414-6.586a4 4 0 00-5.656-5.656l-6.415 6.585a6 6 0 108.486 8.486L20.5 13"></path></svg>
                   <span class="truncate max-w-[140px] text-gray-700 dark:text-gray-200">{{ att.filename }}</span>
                 </div>
               </div>
             </div>
               <!-- Reactions: replies that were a single emoji, hung on the
                    message they answer — see useEmojiReactions. -->
               <div v-if="reactionBadges[m.id]" class="flex justify-end -mt-2 mr-2 relative z-10">
                 <div class="inline-flex items-center gap-1.5 px-2.5 h-6 rounded-full bg-gray-200 dark:bg-zinc-700 shadow-sm">
                   <span v-for="r in reactionBadges[m.id]" :key="r.emoji" role="img" :aria-label="r.label"
                         @mouseenter="tooltipStore.show($event, r.label, 'top')"
                         @mouseleave="tooltipStore.hide()"
                         class="flex items-center gap-0.5 text-[12px] leading-none cursor-default">{{ r.emoji }}<span v-if="r.count > 1" class="text-[9px] font-semibold text-gray-500 dark:text-zinc-400">{{ r.count }}</span></span>
                 </div>
               </div>
          <!-- Message actions sit under the message, where the eye lands when it has read it. -->
          <div class="flex items-center gap-1.5 mt-1 self-end">
                   <div class="flex items-center gap-1 @min-[40rem]:opacity-0 @min-[40rem]:group-hover:opacity-100 transition-opacity duration-150">
                     <button type="button" @click.stop="toggleMessageRender(m.id)"
                             :class="!rawMessages.has(m.id) ? 'text-gray-700 dark:text-zinc-200' : 'text-gray-400 dark:text-zinc-500 hover:text-gray-600 dark:hover:text-zinc-300'"
                             class="text-[8px] font-black uppercase tracking-wider transition-colors px-1 py-0.5 rounded">MD</button>
                     <button type="button" @click.stop="copyMessageText(m.id, m.text)"
                             class="text-gray-400 dark:text-zinc-500 hover:text-gray-600 dark:hover:text-zinc-300 transition-colors p-0.5 rounded" title="Copy raw text">
                       <svg v-if="!copiedMessages.has(m.id)" class="w-2.5 h-2.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><rect x="9" y="9" width="13" height="13" rx="2"/><path d="M5 15H4a2 2 0 01-2-2V4a2 2 0 012-2h9a2 2 0 012 2v1"/></svg>
                       <CopiedIcon v-else class="w-2.5 h-2.5 text-gray-900 dark:text-white" />
                     </button>
                     <button v-if="!readOnly" type="button" @click.stop="forkFromMessage(m)" :disabled="forkingMessageId !== null"
                             class="text-gray-400 dark:text-zinc-500 hover:text-gray-600 dark:hover:text-zinc-300 disabled:opacity-40 transition-colors p-0.5 rounded" title="Fork into a new task from here">
                       <svg class="w-2.5 h-2.5" :class="forkingMessageId === m.id ? 'animate-pulse' : ''" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="6" cy="5" r="2.5"/><circle cx="18" cy="5" r="2.5"/><circle cx="12" cy="19" r="2.5"/><path d="M6 7.5v1.5a3 3 0 003 3h6a3 3 0 003-3V7.5M12 12v4.5"/></svg>
                     </button>
                   </div>
          </div>
          </div>
        </div>

        <!-- Human message — right aligned -->
        <div v-else class="group flex flex-row-reverse animate-in fade-in slide-in-from-bottom-2 duration-300 self-end max-w-[90%] @min-[48rem]:max-w-[80%] scroll-mt-4" :class="m._pending || m._queued ? 'opacity-80' : ''"
             :data-minimap-id="m._pending || m._queued ? null : m.id">
          <div class="flex flex-col items-end min-w-0 max-w-full">
             <div class="text-gray-900 dark:text-zinc-100 rounded-2xl rounded-br-md px-3.5 py-2.5 min-w-0 max-w-full"
                  :class="m._pending || m._queued ? 'bg-gray-50 dark:bg-zinc-800/40 border border-dashed border-gray-300 dark:border-zinc-600' : 'bg-gray-100 dark:bg-zinc-800/70'">
               <div class="flex items-center justify-between mb-1.5">
                 <span v-if="m._pending" class="text-[9px] font-semibold text-gray-500 dark:text-zinc-400 text-right flex items-center gap-1.5">
                   <span class="w-1.5 h-1.5 rounded-full bg-gray-900 dark:bg-white animate-pulse shrink-0"></span>
                   Sending in {{ m._secondsLeft }}s&hellip;
                 </span>
                 <!-- Says what it is waiting for, not just that it is waiting:
                      a message parked with no stated end looks lost. -->
                 <span v-else-if="m._queued" class="text-[9px] font-semibold text-gray-500 dark:text-zinc-400 text-right flex items-center gap-1.5">
                   <span class="w-1.5 h-1.5 rounded-full bg-gray-400 dark:bg-zinc-500 shrink-0"></span>
                   {{ queuedLabel(m) }}
                 </span>
                 <span v-else class="flex min-w-0 text-[9px] font-semibold whitespace-pre text-gray-500 dark:text-zinc-400"><span class="truncate" data-test="person-writer">{{ writerName(m) }}</span><span class="shrink-0"> · {{ formatDateTime(m.createdAt) }}</span></span>
                 <div class="flex items-center gap-1.5 shrink-0 ml-2">
                   <OwnerAvatar v-if="otherPerson(m.byUserId)" :owner="otherPerson(m.byUserId)" size="xs" />
                   <span v-else class="text-gray-400 dark:text-zinc-500" title="You"><AssigneeIcon human class="w-3 h-3" /></span>
                 </div>
               </div>
               <!-- A queued message is edited in place. It has not been sent,
                    so this is a rewrite rather than a correction, and the
                    bubble is where the message already is. -->
               <textarea v-if="m._queued && !m._sending && editingQueuedId === m._queuedId"
                         v-model="editingQueuedText"
                         rows="3"
                         dir="auto"
                         class="w-full @min-[40rem]:min-w-[340px] text-[13px] font-medium leading-relaxed bg-white dark:bg-zinc-900 border border-gray-300 dark:border-zinc-600 rounded-sm px-2 py-1.5 text-gray-900 dark:text-zinc-100 outline-none focus:border-gray-900 dark:focus:border-white resize-none custom-scrollbar"></textarea>
               <MarkdownBody v-else-if="!rawMessages.has(m.id)" :text="m.text" class="text-[13px] text-gray-800 dark:text-zinc-200" />
               <div v-else dir="auto" class="text-[13px] font-medium leading-relaxed whitespace-pre-wrap break-words">{{ m.text }}</div>
               <!-- Cancel / Send Now controls on the pending message -->
               <div v-if="m._pending" class="flex items-center gap-2 mt-3 pt-3 border-t border-dashed border-gray-300 dark:border-zinc-600 justify-end">
                 <button type="button" @click="cancelPendingSend" :class="CHAT_SECONDARY_BUTTON">Cancel</button>
                 <button type="button" @click="sendPendingNow" :class="CHAT_PRIMARY_BUTTON">Send Now</button>
               </div>
               <!-- Edit / Delete / Send Now on a queued message. Send Now does
                    not post it mid-turn, which the gateway would only chain
                    behind the turn: it stops the turn, and the turn's end sends
                    it first. -->
               <div v-else-if="m._queued && !m._sending" class="flex items-center gap-2 mt-3 pt-3 border-t border-dashed border-gray-300 dark:border-zinc-600 justify-end">
                 <template v-if="editingQueuedId === m._queuedId">
                   <button type="button" @click="cancelEditingQueued" :class="CHAT_SECONDARY_BUTTON">Cancel</button>
                   <button type="button" @click="saveEditedQueued" :class="CHAT_PRIMARY_BUTTON">Save</button>
                 </template>
                 <template v-else>
                   <!-- Icon chips, as tall as the words beside them: a 15px line. -->
                   <button type="button" @click="tooltipStore.hide(); discardQueued(m)" :class="CHAT_SECONDARY_BUTTON" aria-label="Delete" data-test="queued-delete"
                           @mouseenter="tooltipStore.show($event, 'Delete', 'top')" @mouseleave="tooltipStore.hide()">
                     <span class="h-[15px] flex items-center" aria-hidden="true">
                       <svg class="w-3 h-3" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M19 7l-.867 12.142A2 2 0 0116.138 21H7.862a2 2 0 01-1.995-1.858L5 7m5 4v6m4-6v6m1-10V4a1 1 0 00-1-1h-4a1 1 0 00-1 1v3M4 7h16" /></svg>
                     </span>
                   </button>
                   <button type="button" @click="tooltipStore.hide(); startEditingQueued(m)" :class="CHAT_SECONDARY_BUTTON" aria-label="Edit" data-test="queued-edit"
                           @mouseenter="tooltipStore.show($event, 'Edit', 'top')" @mouseleave="tooltipStore.hide()">
                     <span class="h-[15px] flex items-center" aria-hidden="true">
                       <svg class="w-3 h-3" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M11 5H6a2 2 0 00-2 2v11a2 2 0 002 2h11a2 2 0 002-2v-5m-1.414-9.414a2 2 0 112.828 2.828L11.828 15H9v-2.828l8.586-8.586z" /></svg>
                     </span>
                   </button>
                   <button type="button" @click="sendQueuedNow(m)" title="Stop the agent and send this next" :class="CHAT_PRIMARY_BUTTON">Send Now</button>
                 </template>
               </div>
               <NotDeliveredRow v-else-if="notDelivered(m)" :working="agentWorking" :can-send="canSendHeld" :busy="sendingHeld !== null" @send="sendHeld(m)" />
               <!-- Attachments on human message -->
               <div v-if="m.attachments && m.attachments.length > 0" class="flex flex-wrap gap-2 mt-3 pt-3 border-t border-gray-300 dark:border-zinc-600 justify-end">
                 <div v-for="(att, i) in m.attachments" :key="i"
                      @click="previewAttachment(att)"
                      class="flex items-center gap-1.5 px-2.5 py-1.5 rounded-sm border border-gray-300 dark:border-zinc-600 bg-gray-100 dark:bg-zinc-700 hover:bg-gray-50 dark:hover:bg-zinc-600 transition-colors cursor-pointer text-[9px] font-semibold">
                   <svg class="w-3 h-3 text-gray-500 dark:text-gray-300" fill="none" stroke="currentColor" viewBox="0 0 24 24"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M15.172 7l-6.586 6.586a2 2 0 102.828 2.828l6.414-6.586a4 4 0 00-5.656-5.656l-6.415 6.585a6 6 0 108.486 8.486L20.5 13"></path></svg>
                   <span class="truncate max-w-[140px] text-gray-700 dark:text-gray-200">{{ att.filename }}</span>
                 </div>
               </div>
             </div>
               <!-- Reactions: replies that were a single emoji, hung on the
                    message they answer — see useEmojiReactions. -->
               <div v-if="reactionBadges[m.id]" class="flex justify-end -mt-2 mr-2 relative z-10">
                 <div class="inline-flex items-center gap-1.5 px-2.5 h-6 rounded-full bg-gray-200 dark:bg-zinc-700 shadow-sm">
                   <span v-for="r in reactionBadges[m.id]" :key="r.emoji" role="img" :aria-label="r.label"
                         @mouseenter="tooltipStore.show($event, r.label, 'top')"
                         @mouseleave="tooltipStore.hide()"
                         class="flex items-center gap-0.5 text-[12px] leading-none cursor-default">{{ r.emoji }}<span v-if="r.count > 1" class="text-[9px] font-semibold text-gray-500 dark:text-zinc-400">{{ r.count }}</span></span>
                 </div>
               </div>
          <!-- Message actions sit under the message, where the eye lands when it has read it. -->
          <div class="relative flex items-center gap-1.5 mt-1 self-end">
                   <!-- In the buttons' row, so it comes and goes without moving
                        anything: beside them on a phone, and in their place
                        until the pointer brings them on a wide page. -->
                   <span v-if="notWithAgent(m)" data-test="not-with-agent" class="text-[10px] leading-none font-medium whitespace-nowrap text-gray-500 dark:text-zinc-400 @min-[40rem]:absolute @min-[40rem]:right-0 @min-[40rem]:pointer-events-none @min-[40rem]:group-hover:opacity-0 transition-opacity duration-150">Not with the agent yet</span>
                   <!-- MD and copy work on a message not yet sent too; forking
                        from one does not, as there is nothing on the server to fork. -->
                   <div class="flex items-center gap-1 @min-[40rem]:opacity-0 @min-[40rem]:group-hover:opacity-100 transition-opacity duration-150">
                     <button type="button" @click.stop="toggleMessageRender(m.id)"
                             :class="!rawMessages.has(m.id) ? 'text-gray-700 dark:text-zinc-200' : 'text-gray-400 dark:text-zinc-500 hover:text-gray-600 dark:hover:text-zinc-300'"
                             class="text-[8px] font-black uppercase tracking-wider transition-colors px-1 py-0.5 rounded">MD</button>
                     <button type="button" @click.stop="copyMessageText(m.id, m.text)"
                             class="text-gray-400 dark:text-zinc-500 hover:text-gray-600 dark:hover:text-zinc-300 transition-colors p-0.5 rounded" title="Copy raw text">
                       <svg v-if="!copiedMessages.has(m.id)" class="w-2.5 h-2.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><rect x="9" y="9" width="13" height="13" rx="2"/><path d="M5 15H4a2 2 0 01-2-2V4a2 2 0 012-2h9a2 2 0 012 2v1"/></svg>
                       <CopiedIcon v-else class="w-2.5 h-2.5 text-gray-900 dark:text-white" />
                     </button>
                     <button v-if="!m._pending && !m._queued && !readOnly" type="button" @click.stop="forkFromMessage(m)" :disabled="forkingMessageId !== null"
                             class="text-gray-400 dark:text-zinc-500 hover:text-gray-600 dark:hover:text-zinc-300 disabled:opacity-40 transition-colors p-0.5 rounded" title="Fork into a new task from here">
                       <svg class="w-2.5 h-2.5" :class="forkingMessageId === m.id ? 'animate-pulse' : ''" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="6" cy="5" r="2.5"/><circle cx="18" cy="5" r="2.5"/><circle cx="12" cy="19" r="2.5"/><path d="M6 7.5v1.5a3 3 0 003 3h6a3 3 0 003-3V7.5M12 12v4.5"/></svg>
                     </button>
                   </div>
          </div>
          </div>
        </div>

        <ToolActivityGroup v-if="activityShown && activityGroups.has(String(m.id)) && !activityGroups.get(String(m.id)).running" :group="activityGroups.get(String(m.id))" :live="liveActivity"
                           :now="busyClock" @inspect="recordUiAction(TELEMETRY_UI_TOOL_ACTIVITY_INSPECT, route)" />

      </template>

      <!-- Agent is working: shown even before there is anything to read in the
           trajectory, so a quiet chat does not look like a stalled one. -->
      <div v-if="agentBusy || sessionResuming" role="status" aria-live="polite" data-testid="agent-working"
           class="flex items-center gap-2 text-[11px] font-medium animate-in fade-in duration-300"
           :class="agentAsking ? 'text-yellow-600 dark:text-yellow-400' : 'text-gray-500 dark:text-zinc-400'">
        <!-- Stopped on a question in its terminal: no turn ends until it is
             answered there, so the line says who it waits for (#1669). -->
        <template v-if="agentAsking">
          <span class="w-1.5 h-1.5 rounded-full bg-yellow-500 dark:bg-yellow-400 animate-pulse" aria-hidden="true"></span>
          <!-- A phone keeps it on one line: the link beside it names the terminal. -->
          <span class="min-w-0 truncate">{{ workingAgent }} is waiting for you<span :class="terminalQuestionPath || askingTerminalPath ? 'hidden @min-[28rem]:inline' : ''"> in its terminal</span> · {{ busyElapsed }}</span>
          <RouterLink v-if="terminalQuestionPath || askingTerminalPath" :to="terminalQuestionPath || askingTerminalPath" data-testid="agent-asking-terminal"
                      class="shrink-0 underline underline-offset-2 hover:text-yellow-700 dark:hover:text-yellow-300 transition-colors">Open terminal</RouterLink>
        </template>
        <template v-else>
        <span class="flex items-center gap-0.5" aria-hidden="true">
          <span class="w-1 h-1 rounded-full bg-gray-400 dark:bg-zinc-500 animate-bounce [animation-delay:-0.3s]"></span>
          <span class="w-1 h-1 rounded-full bg-gray-400 dark:bg-zinc-500 animate-bounce [animation-delay:-0.15s]"></span>
          <span class="w-1 h-1 rounded-full bg-gray-400 dark:bg-zinc-500 animate-bounce"></span>
        </span>
        <span v-if="sessionResuming" data-testid="agent-resuming" class="shrink-0">Resuming session…</span>
        <!-- Folds the calls under it to a count, and opens them again. -->
        <button v-else-if="agentBusy && busyToolCalls.length" type="button" data-testid="agent-working-fold" :aria-expanded="!busyToolsFolded"
                @click="busyToolsFolded = !busyToolsFolded"
                class="shrink-0 flex items-center gap-1 hover:text-gray-800 dark:hover:text-zinc-200 transition-colors">
          <span>{{ workingAgent }} is working · {{ busyElapsed }}</span>
          <span v-if="busyToolsFolded" data-testid="agent-working-summary">· {{ busySummary }}</span>
          <svg class="w-3 h-3 shrink-0 transition-transform" :class="busyToolsFolded ? '' : 'rotate-90'" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M9 5l7 7-7 7" /></svg>
        </button>
        <span v-else class="shrink-0">{{ workingAgent }} is working · {{ busyElapsed }}</span>
        <!-- The first sentence of what it is thinking now. -->
        <span v-if="agentDraft?.thought" data-testid="agent-working-thought" class="min-w-0 truncate font-normal italic text-gray-400 dark:text-zinc-500">{{ agentDraft.thought }}</span>
        </template>
      </div>
      <!-- The glance: its last three calls since it last spoke. With tool calls
           shown in the chat, a row opens its details. -->
      <ul v-if="agentBusy && !agentAsking && busyToolCalls.length && !busyToolsFolded" data-testid="agent-working-tools"
          class="flex flex-col gap-1.5 -mt-3 ml-1 pl-3 border-l-2 border-gray-200 dark:border-zinc-700 min-w-0">
        <li v-for="(call, i) in busyToolCalls" :key="call.id" class="min-w-0">
          <component :is="activityShown ? 'button' : 'div'" :type="activityShown ? 'button' : undefined"
                     :aria-expanded="activityShown ? inspectedBusyCall === call.id : undefined"
                     @click="activityShown && inspectBusyCall(call.id)"
                     class="flex items-center gap-2 w-full min-w-0 text-left text-[11px] text-gray-500 dark:text-zinc-400"
                     :class="[i < busyToolCalls.length - 1 ? 'opacity-70' : '', activityShown ? 'hover:text-gray-800 dark:hover:text-zinc-200 transition-colors' : '']">
            <svg class="w-3 h-3 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
              <path v-if="call.kind === 'run'" d="M4 17l6-6-6-6M12 19h8" />
              <g v-else-if="call.kind === 'search'"><circle cx="11" cy="11" r="7" /><path d="M21 21l-4.3-4.3" /></g>
              <g v-else-if="call.kind === 'read'"><path d="M14 3H7a2 2 0 00-2 2v14a2 2 0 002 2h10a2 2 0 002-2V8z" /><path d="M14 3v5h5" /></g>
              <path v-else-if="call.kind === 'edit'" d="M12 20h9M16.5 3.5a2.1 2.1 0 013 3L7 19l-4 1 1-4z" />
              <path v-else d="M14.7 6.3a4 4 0 00-5.4 5.4L3 18l3 3 6.3-6.3a4 4 0 005.4-5.4l-2.5 2.5-2.4-.6-.6-2.4z" />
            </svg>
            <span class="truncate">{{ call.text }}</span>
          </component>
          <ToolCallInspector v-if="activityShown && inspectedBusyCall === call.id && toolCallById.get(call.id)"
                             :call="toolCallById.get(call.id)" :live="liveActivity[call.id] ?? null" />
        </li>
      </ul>
    </div>
    <ChatMinimap v-if="minimapShown" class="flex shrink-0" :entries="minimapDots" :active-id="minimapActiveId" :paused="autoscrollPaused" @jump="jumpToMessageAndPause" @toggle-autoscroll="toggleAutoscroll" />
    <TaskLinksPanel pinned class="hidden @min-[48rem]:flex absolute top-0 z-10 has-[[data-test=blocker-menu]]:z-30 max-h-[calc(100%-0.5rem)] shadow-lg" :class="minimapShown ? 'right-10' : 'right-4'" :task="task" :task-id="taskId" :pano-docs="panoDocs" :workspace-id="workspaceId" :blocked-by="blockedBy" :blocks="blocks" :read-only="offline || readOnly || inMode" @changed="blockersChanged" @stale="readAround" @follow="recordUiAction(TELEMETRY_UI_TASK_LINK_OPEN, route)" />
    </div>

    <!-- Tool call trajectory (replaces the chat area in place) -->
    <TrajectoryPanel v-else :messages="trajectoryMessages" :tool-calls="sortedToolCalls" :workspace="workspace" :live="liveActivity"
                     :earlier-count="toolCallTotal - sortedToolCalls.length" :loading-earlier="loadingEarlierToolCalls"
                     v-model:following="trajectoryFollowing" @load-earlier="loadEarlierToolCalls" />

    <!-- Reply Box -->
    <footer v-if="activeView === 'chat' && !workspace.archivedAt && !readOnly" class="px-1 @min-[40rem]:px-4 py-2 @min-[40rem]:py-4 @min-[48rem]:pb-0 border-t border-gray-100 dark:border-zinc-800 shrink-0 z-20 bg-white dark:bg-zinc-900/50">

      <!-- Offline. The composer stays visible but inert: a box that silently
           accepts a reply with nowhere to send it is worse than one that says
           why it cannot. -->
      <div v-if="offline" class="mb-3 flex items-start gap-2 px-3 py-2 rounded-lg bg-amber-50 dark:bg-amber-500/10 border border-amber-200 dark:border-amber-500/20">
        <svg class="w-3.5 h-3.5 shrink-0 mt-0.5 text-amber-600 dark:text-amber-400" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2">
          <path stroke-linecap="round" stroke-linejoin="round" d="M18.364 5.636a9 9 0 010 12.728m-12.728 0a9 9 0 010-12.728m9.9 9.9a5 5 0 010-7.072m-7.072 0a5 5 0 010 7.072M13 12a1 1 0 11-2 0 1 1 0 012 0z" />
        </svg>
        <p class="text-[11px] font-medium text-amber-900 dark:text-amber-200 leading-relaxed">{{ OFFLINE_NOTICE }}</p>
      </div>

      <TaskAgentWaiting :workspace="workspace" :task="task" />

      <!-- Attachment previews -->
      <div v-if="replyAttachments.length > 0" class="flex flex-wrap gap-2 mb-3">
        <div v-for="(att, i) in replyAttachments" :key="i"
             class="flex items-center text-[10px] bg-white dark:bg-zinc-800 text-gray-900 dark:text-zinc-100 border border-gray-200 dark:border-zinc-700 rounded-lg px-2.5 py-1.5 font-bold shadow-sm">
          <span class="truncate max-w-[150px]">{{ att.filename }}</span>
          <button @click="replyAttachments.splice(i, 1)" class="ml-2 text-gray-500 hover:text-red-500 transition-colors">
            <svg class="w-3.5 h-3.5" fill="none" stroke="currentColor" viewBox="0 0 24 24" stroke-width="2"><path d="M6 18L18 6M6 6l12 12"></path></svg>
          </button>
        </div>
      </div>

      <!-- The agent's slash commands and the workspace's skills. Sits above
           the composer so it never covers what is being typed. -->
      <SlashCommandMenu :menu="slashMenu" class="mb-2" @accept="slashMenu.accept" />
      <SlashCommandMenu :menu="presetMenu" prefix="#" label="Presets" class="mb-2" @accept="acceptPreset" />

      <form @submit.prevent="submitReply">
        <input type="file" ref="fileInput" multiple class="hidden" @change="handleFileUpload" />

        <ComposerBox v-model="replyText"
          :input-ref="(el) => { textareaRef = el }"
          @keydown.meta.enter="submitReply"
          @keydown.ctrl.enter="submitReply"
          @keydown="onComposerKeydown"
          @paste="pasteFiles($event, processFiles)"
          :disabled="offline || (!stagedHandoff && !workspace.agentConnected && task.assignee !== 'human' && task.status !== 'pending')"
          :placeholder="offline ? 'Offline — reconnect to reply' : stagedHandoff ? handoffPlaceholder(workspace, stagedHandoff) : agentWorking ? workingPlaceholder() : ((!workspace.agentConnected && task.assignee !== 'human' && task.status !== 'pending') ? 'Waiting for agent...' : 'Type instructions... (Cmd ⌘ + Enter to send)')"
          :send-title="stagedHandoff ? 'Hand the task over' : agentWorking ? 'Queue this message until the agent finishes' : 'Send Message'"
          :send-disabled="stagedHandoff ? handingOff : ((!replyText.trim() && replyAttachments.length === 0) || (task.assignee !== 'human' && (!workspace.agentConnected || notBegun)))">
            <!-- Left actions (Attachment paperclip & Mode info badge). The
                 emoji picker opens from this row's left edge rather than from
                 its own button, so it fits a phone's width. -->
            <template #tools>
              <button type="button" @click="$refs.fileInput.click()"
                      :disabled="!workspace.agentConnected && task.assignee !== 'human' && task.status !== 'pending'"
                      class="h-6 w-6 rounded-sm text-gray-500 dark:text-zinc-400 hover:text-gray-900 dark:hover:text-zinc-50 hover:bg-gray-100 dark:hover:bg-zinc-700 transition-colors flex items-center justify-center disabled:opacity-30"
                      title="Attach files">
                <svg class="w-3.5 h-3.5" fill="none" stroke="currentColor" viewBox="0 0 24 24" stroke-width="2">
                  <path stroke-linecap="round" stroke-linejoin="round" d="M15.172 7l-6.586 6.586a2 2 0 102.828 2.828l6.414-6.586a4 4 0 00-5.656-5.656l-6.415 6.585a6 6 0 108.486 8.486L20.5 13"></path>
                </svg>
              </button>
              <!-- Speech-to-Text Mic -->
              <button v-if="sttSupported" type="button" @click="sttToggle"
                      :disabled="sttTranscribing || (!workspace.agentConnected && task.assignee !== 'human' && task.status !== 'pending')"
                      @mouseenter="tooltipStore.show($event, sttRecording ? 'Stop recording' : sttTranscribing ? (sttModelLoading ? `Loading model… ${sttProgress}%` : 'Transcribing...') : 'Voice input', 'top')"
                      @mouseleave="tooltipStore.hide()"
                      :class="[
                        sttRecording ? 'bg-red-500 text-white border-red-500' : sttTranscribing ? 'bg-gray-200 dark:bg-zinc-600 text-gray-500 dark:text-zinc-300 border-transparent' : 'bg-gray-100 dark:bg-zinc-700/50 text-gray-400 dark:text-zinc-500 border-transparent hover:text-gray-700 dark:hover:text-zinc-300'
                      ]"
                      class="h-6 w-6 rounded-sm border transition-all flex items-center justify-center disabled:opacity-30 relative">
                <!-- Recording: pulsing dot -->
                <span v-if="sttRecording" class="w-2 h-2 rounded-full bg-white animate-pulse"></span>
                <!-- Transcribing: spinner -->
                <svg v-else-if="sttTranscribing" class="w-3 h-3 animate-spin" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5"><path stroke-linecap="round" stroke-linejoin="round" d="M4 12a8 8 0 018-8v8H4z" /></svg>
                <!-- Idle: mic icon -->
                <svg v-else class="w-3 h-3" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M19 11a7 7 0 01-7 7m0 0a7 7 0 01-7-7m7 7v4m0 0H8m4 0h4M12 15a3 3 0 003-3V5a3 3 0 00-6 0v7a3 3 0 003 3z" /></svg>
              </button>
              <!-- Emoji: the quick reactions go in at the cursor, and the
                   plus opens the system's own emoji keyboard where the app
                   can (the desktop app on macOS and Windows) and says how to
                   open it where it cannot. A message of one emoji is drawn
                   as a reaction to the agent's last message. -->
              <div>
                <button type="button" @click.stop="composerPickerOpen = !composerPickerOpen; tooltipStore.hide()"
                        :disabled="offline || (!workspace.agentConnected && task.assignee !== 'human' && task.status !== 'pending')"
                        @mouseenter="tooltipStore.show($event, 'Emoji', 'top')"
                        @mouseleave="tooltipStore.hide()"
                        aria-label="Emoji"
                        :class="composerPickerOpen ? 'text-gray-900 dark:text-zinc-50 bg-gray-100 dark:bg-zinc-700' : 'text-gray-500 dark:text-zinc-400'"
                        class="h-6 w-6 rounded-sm hover:text-gray-900 dark:hover:text-zinc-50 hover:bg-gray-100 dark:hover:bg-zinc-700 transition-colors flex items-center justify-center disabled:opacity-30">
                  <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="10"/><path d="M8 14s1.5 2 4 2 4-2 4-2"/><path d="M9 9h.01M15 9h.01"/></svg>
                </button>
                <EmojiPicker v-if="composerPickerOpen" show-more class="left-0 bottom-full mb-2"
                             @pick="insertEmoji" @more="openSystemEmoji" @close="composerPickerOpen = false" />
              </div>
              <!-- YOLO Toggle -->
              <button type="button" @click.stop="toggleYOLO"
                      @mouseenter="tooltipStore.show($event, task.allowAllCommands ? 'YOLO Active: Agent will execute all commands without approval' : 'YOLO Mode: Skip approval for sensitive commands', 'top')"
                      @mouseleave="tooltipStore.hide()"
                      :class="task.allowAllCommands ? 'bg-gray-600 text-white border-transparent' : 'bg-gray-100 dark:bg-zinc-700/50 text-gray-400 dark:text-zinc-500 border-transparent hover:text-gray-700 dark:hover:text-zinc-300'"
                      class="flex items-center gap-1 px-2 h-6 rounded-sm border transition-all text-[9px] font-bold uppercase tracking-wider">
                <svg class="w-3 h-3" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5"><path stroke-linecap="round" stroke-linejoin="round" d="M17.657 18.657A8 8 0 016.343 7.343S7 9 9 10c0-2 .5-5 2.986-7C14 5 16.09 5.777 17.656 7.343A7.99 7.99 0 0120 13a7.98 7.98 0 01-2.343 5.657z" /><path stroke-linecap="round" stroke-linejoin="round" d="M9.879 16.121A3 3 0 1012.015 11L11 14l2.015-2.879z" /></svg>
                YOLO
              </button>
              <!-- The running agent's model and effort, switched in place;
                   nothing unless it offers a choice it will act on. After
                   YOLO, as in the New Task form, so YOLO keeps its place. -->
              <!-- Another agent picked here is staged: Send hands it the task. -->
              <AgentPickerChip v-if="task.assignee !== 'human'" :workspace="workspace" :task-agent="task.chosenAgent || ''"
                               :handoff="!readOnly" v-model:staged="stagedHandoff" />
              <!-- Context window. Not a message: the counters describe the
                   session as a whole and only the current value means
                   anything, so they sit here where they stay in view rather
                   than scrolling away up the thread. -->
              <div v-if="contextUsage" role="img" tabindex="0"
                   :aria-label="contextUsage.tooltip"
                   @mouseenter="tooltipStore.show($event, contextUsage.tooltip, 'top')"
                   @mouseleave="tooltipStore.hide()"
                   @focus="tooltipStore.show($event, contextUsage.tooltip, 'top')"
                   @blur="tooltipStore.hide()"
                   class="h-6 w-6 rounded-sm bg-gray-100 dark:bg-zinc-700/50 flex items-center justify-center cursor-default focus:outline-none focus-visible:ring-1 focus-visible:ring-gray-400 dark:focus-visible:ring-zinc-500">
                <svg class="w-3.5 h-3.5 -rotate-90" viewBox="0 0 20 20" aria-hidden="true">
                  <circle cx="10" cy="10" r="8" fill="none" stroke-width="3.5" stroke="currentColor" class="text-gray-300 dark:text-zinc-600" />
                  <circle cx="10" cy="10" r="8" fill="none" stroke-width="3.5" stroke-linecap="round" stroke="currentColor"
                          :stroke-dasharray="contextUsage.dashArray"
                          :stroke-dashoffset="contextUsage.dashOffset"
                          :class="contextUsage.tone === 'critical' ? 'text-red-500'
                                  : contextUsage.tone === 'high' ? 'text-amber-500'
                                  : 'text-gray-500 dark:text-zinc-300'"
                          class="transition-all duration-500" />
                </svg>
              </div>
            </template>

            <!-- Right actions: Stop, while the agent is working, and Send,
                 always.

                 Both, because both now do something. The ACP gateway does not
                 interrupt — a message posted mid-turn is chained behind it
                 rather than read — so Send holds the message in the browser
                 instead of posting it, and the queue goes out a message per
                 turn. Stop is still the only thing that acts on the agent now.

                 Stopping travels over a notification only the ACP gateway acts
                 on, which is why it never appears for Claude Code speaking MCP
                 directly: there a turn is not a thing that can be stopped, and
                 Send posts immediately as it always has.

                 type="button" on the stop is load-bearing — this sits inside
                 the reply form, and a button without it submits the form.

                 The stop wears the toolbar's own chip surface with a red mark,
                 not Send's filled circle: two filled circles in one corner read
                 as two states of the same control rather than opposite acts. -->
            <template #actions>
              <button v-if="agentWorking"
                      type="button"
                      @click.stop="stopRunningTask()"
                      @mouseenter="tooltipStore.show($event, 'Stop the agent working on this task', 'top')"
                      @mouseleave="tooltipStore.hide()"
                      class="h-6 w-6 rounded-full bg-gray-100 dark:bg-zinc-700/50 text-red-500 dark:text-red-400 hover:bg-gray-200 dark:hover:bg-zinc-700 transition-all flex items-center justify-center shrink-0"
                      title="Stop the agent working on this task">
                <svg class="w-3.5 h-3.5" viewBox="0 0 24 24" fill="currentColor" stroke="none"><rect x="5" y="5" width="14" height="14" rx="2"></rect></svg>
              </button>
            </template>
        </ComposerBox>

        <!-- Status Warning Messages -->
        <!-- A staged handoff is what Send does now, whatever the agent it leaves is doing. -->
        <ComposerNotice v-if="databaseAway && waiting" tone="amber" role="status" data-test="database-away">{{ DATABASE_AWAY }}</ComposerNotice>
        <ComposerNotice v-else-if="stagedHandoff" tone="gray" data-test="handoff-notice">{{ handoffNotice(workspace, stagedHandoff) }}</ComposerNotice>
        <AgentOfflineNotice v-else-if="!workspace.agentConnected && task.assignee !== 'human'" :workspace="workspace" />

        <!-- Said rather than left for someone to work out: a Send that does
             not send needs to say where the message went, and the queue is
             only trustworthy if its rule is stated. -->
        <ComposerNotice v-else-if="agentWorking" tone="gray" pulse>The agent is working. Messages are queued here and sent one at a time, each editable until its turn to go. Press stop to interrupt it.</ComposerNotice>

        <ComposerNotice v-else-if="task.status === 'paused'" tone="amber" data-test="paused-notice">Paused, since the person it was from left. An admin of the account can start it again.</ComposerNotice>

        <ComposerNotice v-else-if="task.assignee !== 'human' && notBegun" tone="amber">Task must be started before messaging.</ComposerNotice>
      </form>
    </footer>

    <AttachmentPreview :attachment="selectedAtt" :src="selectedAtt ? attachmentUrl(selectedAtt) : ''"
                       :public-link="selectedAtt ? publicLink(selectedAtt) : ''" @close="selectedAtt = null" />

    <!-- Custom Tooltip -->
    <div v-if="tooltip.visible"
      class="fixed z-[100] px-3 py-1.5 text-[9px] font-semibold text-black dark:text-white bg-white dark:bg-zinc-800 border border-gray-200 dark:border-zinc-700 rounded-sm shadow-lg pointer-events-none transform -translate-x-1/2 whitespace-nowrap"
      :style="tooltip.style">
      {{ tooltip.text }}
    </div>
  </div>

  <!-- Loading State -->
  <div v-else-if="gone" data-test="no-longer-shared" class="flex-1 flex flex-col items-center justify-center m-4 p-8 text-center bg-gray-50 dark:bg-zinc-900/50 rounded-sm border border-dashed border-gray-200 dark:border-zinc-800">
    <p class="text-lg font-bold text-gray-800 dark:text-zinc-200 tracking-tight">{{ goneCopy.title }}</p>
    <p class="text-sm text-gray-500 dark:text-zinc-400 mt-2 max-w-[420px] leading-relaxed">{{ goneCopy.text }}</p>
  </div>
  <div v-else class="h-full flex flex-col items-center justify-center bg-transparent">
    <div v-if="failed" data-test="task-failed" class="m-4 p-8 flex flex-col items-center text-center">
      <p class="text-lg font-bold text-gray-800 dark:text-zinc-200 tracking-tight">The task didn't load</p>
      <p class="text-sm text-gray-500 dark:text-zinc-400 mt-2 mb-4 max-w-[420px] leading-relaxed">{{ failed }}</p>
      <button type="button" data-test="task-retry" :class="CHAT_SECONDARY_BUTTON" @click="load()">Try again</button>
    </div>
    <LoadingState v-else class="p-8" :label="waiting ? SERVER_AWAY : undefined" />
  </div>
</template>

<script setup>
import { ref, onMounted, computed, onUnmounted, watch, nextTick, inject } from 'vue';
import { useEscapeKey } from '../composables/useEscapeKey';
import { isInlineImage } from '../composables/useAttachmentDownload';
import AssigneeIcon from '../components/AssigneeIcon.vue';
import AttachmentPreview from '../components/AttachmentPreview.vue';
import LoadingState from '../components/LoadingState.vue';
import NotDeliveredRow from '../components/NotDeliveredRow.vue';
import { SERVER_AWAY, useServerWait } from '../composables/useServerWait';
import { DATABASE_AWAY, DATABASE_AWAY_EVENT, databaseAway } from '../utils/databaseAway';
import CopiedIcon from '../components/CopiedIcon.vue';
import { useRoute, useRouter } from 'vue-router';
import { getWorkspace, fetchTasks, archiveWorkspace, unarchiveWorkspace, updateWorkspace, getWorkspaceToken, getTask, listTaskToolCalls, updateTaskStatus, respondToTask, getAttachmentUrl, sendPermissionVerdict, respondToElicitation, sendA2uiAction, stopTask, sendHeldMessage, updateTaskAllowAllCommands, fetchUser, forkTask, TELEMETRY_UI_COPY_MARKDOWN, TELEMETRY_UI_SHORTCUT_USE, TELEMETRY_UI_TRAJECTORY_VIEW, TELEMETRY_UI_MESSAGE_REACT, TELEMETRY_UI_PLAN_COMMENT, TELEMETRY_UI_TASK_LINK_OPEN, TELEMETRY_UI_AUTOSCROLL_PAUSE, TELEMETRY_UI_SELECTION_QUOTE, TELEMETRY_UI_SELECTION_COPY, TELEMETRY_UI_TOOL_ACTIVITY_INSPECT, TELEMETRY_UI_TOOL_ACTIVITY_VISIBILITY } from '../api';
import { useTooltipStore } from '../stores/tooltipStore';
import { useToasts } from '../composables/useToasts';
import { useViewport } from '../composables/useViewport';
import { useSpeechToText } from '../composables/useSpeechToText';
import { usePendingSend } from '../composables/usePendingSend';
import { useQueuedMessages, stopRefused } from '../composables/useQueuedMessages';
import { useWaitingMessages } from '../composables/useWaitingMessages';
import { scrollToBottom as scrollContainerToBottom, shouldScrollOnViewChange } from '../composables/useChatScroll';
import { useEventBus } from '../useEventBus';
import { movedByHand } from '../movedByHand';
import { useWorkspaceStore } from '../stores/workspaceStore';
import { stripMode } from '../pageModes';
import { TOOLBAR_ICONS } from '../utils/toolbarIcons';
import { useWorkspaceTerminal } from '../composables/useWorkspaceTerminal';
import { useTerminalText } from '../composables/useTerminalText';
import NoAnswer from '../components/NoAnswer.vue';
import * as api from '../api';
import { useInlineSkillMenu } from '../composables/useSlashCommands';
import SlashCommandMenu from '../components/SlashCommandMenu.vue';
import { usePresetMenu } from '../composables/usePresets';
import { renderMarkdown } from '../utils/markdown';
import {
  contextGauge,
  isThreadTelemetry,
  latestUsageMessage,
  planContent,
  planIsWithdrawn,
  planProgress,
  telemetryText,
} from '../composables/useAgentTelemetry';
import { belongsInThread, messagesSince, recentToolCalls } from '../composables/useTrajectory';
import { copyOfInput, foldedOnCard, readToolInput, visible } from '../composables/useToolInput';
import ApprovalInput from '../components/ApprovalInput.vue';
import AgentOfflineNotice from '../components/AgentOfflineNotice.vue';
import { vSettled } from '../composables/useSettledAnswer';
import { groupTurns, summarize, useActivityShown } from '../composables/useToolActivity';
import { agentIsWorking, agentIsBusy, turnStartedAt, NOTHING_TO_STOP, activitySince, formatElapsed, workDurations, workingPlaceholder } from '../composables/useAgentTurn';
import { agentDisplayName, messageWriter } from '../composables/useAgentPicker';
import { handoffLine, handoffNotice, handoffPlaceholder, isHandoffDivider, sendHandoff } from '../composables/useTaskHandoff';
import { recordUiAction } from '../composables/useUiTelemetry';
import { writeClipboard } from '../composables/useMarkdownLinks';
import { mergeTaskUpdate, upsertToolCall } from '../composables/useTaskEvents';
import { taskDotClass, taskStatusTone } from '../composables/useTaskStatusStyle';
import { taskListPath, taskPagePath } from '../composables/taskListPath';
import { forkNotice, forkedTaskPath } from '../composables/useTaskFork';
import { useTaskRename } from '../composables/useTaskRename';
import { agentTextOf, useAddOns } from '../addons';
import { usePageMode } from '../composables/usePageMode';
import OwnerAvatar from '../components/OwnerAvatar.vue';
import { elicitOutcome, elicitRows, isElicitExpired } from '../composables/useElicitAnswer';
import { withRequestAnswered } from '../composables/useRequestAnswer';
import { cardReadOnly as cardReadOnlyFor, useCardActions } from '../composables/useCardActions';
import MarkdownBody from '../components/MarkdownBody.vue';
import AgentDraftBody from '../components/AgentDraftBody.vue';
import { draftEnded, draftReplacedBy, useAgentDraft, withDraft } from '../composables/useAgentDraft';
import A2uiSurface from '../components/a2ui/A2uiSurface.vue';
import A2uiPinnedCard from '../components/a2ui/A2uiPinnedCard.vue';
import { FOLDED_CARD, PIN_ICON, isProgressCard, useCardPins } from '../composables/useCardPins';
import { DISABLED_BUTTON, BUTTON_ROW, CHAT_DANGER_BUTTON, CHAT_PRIMARY_BUTTON, CHAT_SECONDARY_BUTTON, COUNT_BADGE, fieldClass } from '../utils/formStyles';
import DateTimeInput from '../components/DateTimeInput.vue';
import SegmentedControl from '../components/SegmentedControl.vue';
import { isCardMetadata } from '../a2ui/surface.js';
import TaskPlanPanel from '../components/TaskPlanPanel.vue';
import TaskLinksPanel from '../components/TaskLinksPanel.vue';
import WaitingOnLabel from '../components/WaitingOnLabel.vue';
import { mayChangeLinks } from '../composables/useTaskBlockers';
import { coalesce } from '../composables/useWorkspaceOverview';
import ChatMinimap from '../components/ChatMinimap.vue';
import { minimapEntries, minimapWindow, useChatMinimap, useAutoscrollPause } from '../composables/useChatMinimap';
import { useTaskPlan, planCommentText } from '../composables/useTaskPlan';
import EmojiPicker from '../components/EmojiPicker.vue';
import ComposerBox from '../components/ComposerBox.vue';
import AgentPickerChip from '../components/AgentPickerChip.vue';
import TaskAgentWaiting from '../components/TaskAgentWaiting.vue';
import ComposerNotice from '../components/ComposerNotice.vue';
import { foldReactions, summarizeReactions, emojiKeyboardHint, openEmojiKeyboard } from '../composables/useEmojiReactions';
import { insertAtCursor } from '../utils/insertAtCursor';
import { useSelectionQuote, lineEnding, quoteText, appendQuote } from '../composables/useSelectionQuote';
import { pasteFiles } from '../utils/pasteFiles';
import { attachFiles } from '../utils/attachFiles';
import { ongoingTaskLink } from '../utils/ongoingTask';
import TrajectoryPanel from '../components/TrajectoryPanel.vue';
import ToolActivityGroup from '../components/ToolActivityGroup.vue';
import ToolCallInspector from '../components/ToolCallInspector.vue';
import TaskTimeline from '../components/TaskTimeline.vue';
import { useTaskPeople } from '../composables/useTaskPeople';
import {
  SHORTCUTS,
  formatShortcut,
  useShortcuts,
  usesCommandKey,
} from '../composables/useKeyboardShortcuts';
import { usePlatformStore } from '../stores/platformStore';
import { useSidePanel } from '../composables/useSidePanel';
import { cacheTask, cacheTaskUpdate, sharedCache } from '../composables/useCachedTasks';
import { OFFLINE_NOTICE, readCachedTask, useOffline } from '../composables/useCachedReads';
import { withClock } from '../composables/useTimeFormat';

const { notifyError, notifySuccess, notifyInfo } = useToasts();
const tooltipStore = useTooltipStore();
const platformStore = usePlatformStore();
const sidePanel = useSidePanel();
const { offline } = useOffline();
const route = useRoute();
const router = useRouter();
const workspaceId = computed(() => route.params.id || route.params.workspaceId);
const taskId = computed(() => route.params.taskId);
// Beside a board or a doc, the task's own page; null on that page.
const taskPage = computed(() => taskPagePath(route));

// Prefer the store's copy: it is the one the shell keeps current from the event
// stream. A workspace fetched once at load meant `agentConnected` was frozen at
// whatever it was then, so the reply box stayed disabled with "Waiting for
// agent..." for as long as this view was open, however long ago the agent had
// actually connected. The fetched copy is only the fallback for the moment
// before the shell's workspace list has landed.
const workspaceStore = useWorkspaceStore();
const localWorkspace = ref(null);
// A page mode (pageModes.js), such as a team's (/teams/<id>): a task read
// through it, such as a teammate's, shown read-only; the workspace is theirs,
// as the mode's answer describes it.
const pageMode = usePageMode();
const { mode, modeKey } = pageMode;
// Your own task there, one in a workspace of yours, is read and written as on
// your own page, so it can be answered; only the address and the header's
// actions stay the mode's. It stays yours while that workspace is shown, though
// your list drops it: archived, or forgotten on a sign-out.
const ownWorkspaceId = computed((was) => (was === workspaceId.value || workspaceStore.getWorkspace(workspaceId.value) ? workspaceId.value : ''));
const inMode = computed(() => pageMode.inMode.value && !ownWorkspaceId.value);
const readOnly = computed(() => pageMode.readOnly.value && !ownWorkspaceId.value);
const modeWorkspace = ref(null);
const modeOwner = ref(null);
// A task the mode no longer shows, such as a share withdrawn while it was open.
const gone = ref(false);
// Why the task could not be read, when the server has not answered with it yet.
const failed = ref('');
const goneCopy = computed(() => (inMode.value && mode.value.copy?.gone)
  || { title: 'Task not found', text: 'This task does not exist, or it was deleted or moved.' });
const workspace = computed(() => (inMode.value
  ? modeWorkspace.value
  : workspaceStore.getWorkspace(workspaceId.value) || localWorkspace.value));
// The local cache is your own tasks; a teammate's is merged on screen only.
const applyTaskUpdate = (current, incoming) => (inMode.value
  ? mergeTaskUpdate(current, incoming)
  : cacheTaskUpdate(sharedCache(), current, incoming));
// In team mode a file's link is the server's, the team route that checks the
// share on every read: used as given, never built here.
const attachmentUrl = (att) => (inMode.value
  ? pageMode.fileUrl(att)
  : getAttachmentUrl(workspaceId.value, taskId.value, att.id));
const task = ref(null);
// The workspace's notes, which the agent gets after the body and which are never
// stored with the task (#1211): the ones it was last handed, as recorded, or,
// before its first hand-off, the ones it is about to be. A task handed over
// before notes were recorded shows none, and a body stored with them shows them once.
// The add-ons that may give the agent a text in place of the workspace's
// own, such as a team workspace's.
const textAddOns = useAddOns();
const agentNote = computed(() => {
  const t = task.value;
  if (!t || t.assignee !== 'agent') return null;
  const sent = t.agentNote != null;
  const text = sent ? t.agentNote : (t.status === 'notstarted' ? agentTextOf(textAddOns.value, workspace.value, 'selfLearningLoopNote', localWorkspace.value) : '');
  if (!text || (t.body || '').includes(text)) return null;
  return { text, sent };
});
const { plan: taskPlan, load: loadTaskPlan, apply: applyTaskPlan } = useTaskPlan();
// The task's status history, oldest first, from the single-task GET only.
const stateTransitions = ref([]);

// Which person did what, shown only for someone else than the signed-in one.
const { otherPerson, creator } = useTaskPeople(task, stateTransitions, { inMode, owner: modeOwner });
const timelineTransitions = computed(() => stateTransitions.value.map((t) => {
  const by = otherPerson(t.byUserId)?.name;
  return by ? { ...t, by } : t;
}));
// Who wrote a person's message.
const writerName = (m) => otherPerson(m.byUserId)?.name ?? 'You';
// Who answered a card the agent put up, when it was someone else.
const answeredBy = (m) => (m.metadata?.status === 'pending' ? '' : otherPerson(m.byUserId)?.name ?? '');
// A message or answered card with the name of someone else who wrote or
// answered it, for the reactions and the trajectory. A card an extension
// decided stays the extension's.
function named(m) {
  const other = m.metadata?.decidedBy ? null : otherPerson(m.byUserId);
  return other ? { ...m, personName: other.name } : m;
}
// The Pano docs linked to the task, for its links.
const panoDocs = ref([]);
// The tasks this one waits on, and those waiting on it.
const blockedBy = ref([]);
const blocks = ref([]);
function setBlockers(res) {
  blockedBy.value = res?.blockedBy || [];
  blocks.value = res?.blocks || [];
}
// Counts the changes made here: a read asked for before one is older than it.
let linkChanges = 0;
function blockersChanged(res) {
  if (res.task.id !== taskId.value) return;
  linkChanges++;
  setBlockers(res);
  task.value = applyTaskUpdate(task.value, res.task);
}
const user = ref(null);

const titleInput = ref(null);
const {
  editing: renaming,
  draft: renameDraft,
  saving: renameSaving,
  renamable,
  start: beginRename,
  cancel: cancelRename,
  save: saveRename,
} = useTaskRename(task, workspaceId, { onError: notifyError });
const canRename = computed(() => !readOnly.value && renamable.value);

function startRename() {
  beginRename();
  nextTick(() => {
    titleInput.value?.focus();
    titleInput.value?.select();
  });
}

const descExpanded = ref(false);
const replyText = ref('');

// The workspace's skills, offered for a `/name` typed anywhere in the message,
// and the agent's own slash commands, offered only at its start: the agent
// reads one only as the whole message. An agent's command wins a name a skill
// also has. No skills for a teammate's task: their workspace's skills are
// theirs, and there is no composer to offer them in.
const textareaRef = ref(null);
const slashMenu = useInlineSkillMenu({
  text: replyText,
  workspaceId: computed(() => (inMode.value ? '' : workspaceId.value)),
  el: textareaRef,
  leading: computed(() => workspace.value?.agentCommands?.commands ?? []),
});

// The workspace's presets, offered as a word starts with `#`; none for a
// teammate's task, like the skills.
const presetMenu = usePresetMenu({
  text: replyText,
  workspaceId: computed(() => (inMode.value ? '' : workspaceId.value)),
});

/** Puts the chosen preset's body in place of its `#name`. */
function acceptPreset(preset) {
  const applied = presetMenu.accept(preset);
  if (applied !== null) setReplyText(applied);
}

/** The menu's keys while it is open; everything else stays the composer's. */
function onComposerKeydown(event) {
  if (slashMenu.handleKeydown(event)) return;
  const claimed = presetMenu.handleKeydown(event);
  if (!claimed) return;
  event.preventDefault();
  if (claimed.text !== null) setReplyText(claimed.text);
}

function setReplyText(text) {
  replyText.value = text;
  nextTick(() => {
    textareaRef.value?.focus();
  });
}

const replyAttachments = ref([]);
// A held message is addressed to the task it was written in, so switching tasks
// cannot redirect it. See usePendingSend.
const {
  pending: pendingSend,
  start: holdMessage,
  flush: flushHeldMessage,
  cancel: cancelCountdown,
  stop: stopCountdown,
} = usePendingSend({ deliver: (held) => deliverReply(held.text, held.atts, held.target, held.key) });
// A page the browser brings back must not count on: the queue shows the message.
window.addEventListener('pagehide', stopCountdown);
onUnmounted(() => window.removeEventListener('pagehide', stopCountdown));

// Messages written while the agent is mid-turn. They stay in the browser —
// nothing is pushed — and leave one at a time, one per turn, which is what
// keeps every one of them editable until its own turn to go. One sent at once
// is in here too, until the server has it.
const {
  queued: queuedMessages,
  underWay: messageUnderWay,
  enqueue: queueMessage,
  edit: editQueuedMessage,
  remove: removeQueuedMessage,
  promote: promoteQueuedMessage,
  hold: holdQueued,
  next: nextQueued,
  countDown: keepCountingDown,
  takeBack: takeBackCounted,
  put: putMessage,
  carry: carryQueued,
  settle: settleQueue,
  send: sendMessage,
} = useQueuedMessages({
  target: () => ({ workspaceId: workspaceId.value, taskId: taskId.value }),
  // Not while the task is still being read: `agentWorking` says nothing then,
  // and load() sends for it.
  onOverdue: () => { if (answered === taskId.value && !answering && !agentWorking.value) sendNextQueued(); },
});

// Which queued message is being rewritten, and what it currently says. Held
// apart from the queue so abandoning an edit leaves the original alone.
const editingQueuedId = ref(null);
const editingQueuedText = ref('');

const {
  isRecording: sttRecording,
  isTranscribing: sttTranscribing,
  isModelLoading: sttModelLoading,
  modelProgress: sttProgress,
  error: sttError,
  isSupported: sttSupported,
  toggleRecording: sttToggle,
} = useSpeechToText(replyText, workspaceId, textareaRef);
const scrollContainer = ref(null);

// Text selected in an agent's message gets a toolbar under it.
const { toolbar: selectionToolbar, clear: clearSelection } = useSelectionQuote(scrollContainer);

/** Quotes the selection into the reply, in the OS's line endings, and leaves the cursor under it. */
function quoteSelection() {
  const eol = lineEnding(platformStore.$state);
  replyText.value = appendQuote(replyText.value, quoteText(selectionToolbar.value.text, eol), eol);
  clearSelection();
  recordUiAction(TELEMETRY_UI_SELECTION_QUOTE, route);
  nextTick(() => {
    const el = textareaRef.value;
    el?.focus();
    el?.setSelectionRange(el.value.length, el.value.length);
  });
}

function copySelection() {
  copyMessageText('selection', selectionToolbar.value.text, TELEMETRY_UI_SELECTION_COPY);
}

const isDragging = ref(false);
let dragCounter = 0;

// Read once a card: a thread is drawn again at every message.
const toolInputs = new WeakMap();
function toolInput(m) {
  if (!toolInputs.has(m.metadata)) toolInputs.set(m.metadata, readToolInput(m.metadata));
  return toolInputs.get(m.metadata);
}

// No Always Allow for what has not been shown: a folded card waits to be opened
// once. Allow Once does not wait.
// The one place that decides it: answer false here to take the rule out.
const openedInputs = ref(new Set());
// Worked out once a card: it reads all of an input, which may be a whole file,
// and is asked several times at every redraw.
const folded = new WeakMap();
function isFolded(m) {
  if (!folded.has(m.metadata)) folded.set(m.metadata, !!permMeta(m).inputPreview && foldedOnCard(toolInput(m)));
  return folded.get(m.metadata);
}
const notRead = (m) => !openedInputs.value.has(m.id) && isFolded(m);

// Normalizes permission_request metadata: the API now sends camelCase keys,
// but messages persisted before that change still have snake_case keys.
function permMeta(m) {
  const md = m.metadata || {};
  const toolNameSent = md.toolName ?? md.tool_name ?? '';
  const inputSent = md.inputPreview ?? md.input_preview ?? '';
  // Some harnesses relay the same command as both toolName and inputPreview
  // (no distinct structured payload) — don't render it twice in that case.
  const inputPreview = inputSent && inputSent !== toolNameSent ? visible(inputSent) : null;
  return {
    requestId: md.requestId ?? md.request_id,
    toolName: visible(toolNameSent),
    inputPreview,
    // As the agent sent them, for Copy.
    toolNameSent,
    inputSent,
    // Empty for every verdict a person gave, which is how "you did this" is
    // said: an absent field, exactly as every message written before extensions
    // existed has it. Present only when something answered in your place, and
    // then the card has to say so — a decision you are invited to remember
    // making, and did not, is the one outcome this must never produce.
    decidedBy: md.decidedBy ?? '',
  };
}

const rawMessages = ref(new Set());
const cardPins = useCardPins(taskId);
function toggleMessageRender(id) {
  const s = new Set(rawMessages.value);
  s.has(id) ? s.delete(id) : s.add(id);
  rawMessages.value = s;
}
const copiedMessages = ref(new Set());

/**
 * Put text on the clipboard, saying so when it does not work.
 *
 * `navigator.clipboard.writeText` rejects outright when the document is not
 * focused, and these buttons used to await it bare: the rejection went nowhere,
 * so a failed copy looked exactly like a successful one — no tick, no message,
 * nothing on the clipboard. `writeClipboard` prefers the desktop shell, which
 * has no such condition, and the caller now hears about a failure either way.
 *
 * @returns {Promise<boolean>} whether the text actually got there
 */
async function copyToClipboard(text, action = TELEMETRY_UI_COPY_MARKDOWN) {
  try {
    await writeClipboard(text || '', {
      bridge: window.agentrq?.clipboard,
      clipboard: navigator.clipboard,
    });
    // Only a copy that happened is a copy that gets counted.
    recordUiAction(action, route);
    return true;
  } catch {
    notifyError('Could not copy to the clipboard.');
    return false;
  }
}

async function copyMessageText(id, text, action) {
  if (!(await copyToClipboard(text, action))) return;
  const s = new Set(copiedMessages.value);
  s.add(id);
  copiedMessages.value = s;
  setTimeout(() => {
    const s2 = new Set(copiedMessages.value);
    s2.delete(id);
    copiedMessages.value = s2;
  }, 1500);
}

const forkingMessageId = ref(null);

// Copies the conversation up to and including this message into a new task,
// then opens it.
async function forkFromMessage(m) {
  if (forkingMessageId.value !== null) return;
  forkingMessageId.value = m.id;
  try {
    const res = await forkTask(workspaceId.value, taskId.value, m.id);
    const notice = forkNotice(res.task);
    notifySuccess(notice.message, notice.title);
    router.push({ path: forkedTaskPath(route.path, res.task.id), query: route.query });
  } catch (err) {
    notifyError('Could not fork the task: ' + err.message);
  } finally {
    forkingMessageId.value = null;
  }
}

function processFiles(files) {
  return attachFiles(files, replyAttachments, notifyError);
}

function onDragEnter(e) {
  e.preventDefault();
  if (readOnly.value || workspace.value?.archivedAt) return;
  if (!workspace.value?.agentConnected && task.value?.assignee !== 'human' && task.value?.status !== 'pending') {
    return;
  }
  dragCounter++;
  isDragging.value = true;
}

function onDragLeave(e) {
  e.preventDefault();
  dragCounter--;
  if (dragCounter <= 0) {
    isDragging.value = false;
    dragCounter = 0;
  }
}

function onDragOver(e) {
  e.preventDefault();
}

function onDrop(e) {
  e.preventDefault();
  isDragging.value = false;
  dragCounter = 0;
  if (readOnly.value || workspace.value?.archivedAt) return;
  if (!workspace.value?.agentConnected && task.value?.assignee !== 'human' && task.value?.status !== 'pending') {
    return;
  }
  processFiles(e.dataTransfer.files);
}
const isStatusMenuOpen = ref(false);
const STATUS_CHOICES = ['notstarted', 'ongoing', 'completed', 'rejected'];
const statusTrigger = ref(null);
const statusMenu = ref(null);
const statusItems = () => [...(statusMenu.value?.querySelectorAll('[role=menuitem]') ?? [])];
// A menu takes the focus when it opens, on the current status, so the arrows,
// Home/End and Escape work from the keyboard; Escape hands the focus back.
function toggleStatusMenu() {
  isStatusMenuOpen.value = !isStatusMenuOpen.value;
  if (!isStatusMenuOpen.value) return;
  nextTick(() => {
    const items = statusItems();
    (items.find(el => el.tabIndex === 0) ?? items[0])?.focus();
  });
}
function closeStatusMenu(refocus = false) {
  isStatusMenuOpen.value = false;
  if (refocus) statusTrigger.value?.focus();
}
// Tab closes it: the focus goes back to the button first, so Tab and
// Shift+Tab then move on from there rather than from a removed item.
function onStatusMenuKey(e) {
  if (e.key === 'Tab') return closeStatusMenu(true);
  const items = statusItems();
  const i = items.indexOf(document.activeElement);
  const next = { ArrowDown: i + 1, ArrowUp: i - 1, Home: 0, End: items.length - 1 }[e.key];
  if (next === undefined) return;
  e.preventDefault();
  items[(next + items.length) % items.length].focus();
}
useEscapeKey(() => {
  if (!isStatusMenuOpen.value) return false;
  closeStatusMenu(true);
});
const isDescriptionCollapsed = ref(true);
const isTaskBodyRaw = ref(false);
const taskBodyCopied = ref(false);

function expandDescription() {
  if (isDescriptionCollapsed.value) {
    isDescriptionCollapsed.value = false;
  }
}

function toggleTaskBodyRender() {
  isTaskBodyRaw.value = !isTaskBodyRaw.value;
}

async function copyTaskBodyText() {
  if (!(await copyToClipboard(stripNote(task.value?.body || '')))) return;
  taskBodyCopied.value = true;
  setTimeout(() => {
    taskBodyCopied.value = false;
  }, 1500);
}


const tooltip = ref({
  visible: false,
  text: '',
  style: { top: '0px', left: '0px' }
});

const showTooltip = (event, text) => {
  const rect = event.currentTarget.getBoundingClientRect();
  tooltip.value = {
    visible: true,
    text: text,
    style: {
      top: `${rect.bottom + 8}px`,
      left: `${rect.left + (rect.width / 2)}px`
    }
  };
};

const hideTooltip = () => {
  tooltip.value.visible = false;
};

const { isMobile } = useViewport();
// A workspace's page shows its list or this task, so the way back is always there.
// The workspace page's, while its agent has a terminal to watch.
const chatTerminal = inject('chatTerminal', ref(null));
const ownPage = computed(() => /^\/(workspaces\/[^/]+\/tasks|tasks\/[^/]+\/[^/]+)\/[^/]+$/.test(stripMode(route.path)));
const showHeader = ref(true);

// A teammate's task's events come on your account stream, as team.<type>.
const { connect, disconnect, events, isConnected, onEvent } = useEventBus(computed(() => (inMode.value ? '' : workspaceId.value)));
const { draft: agentDraft, seed: seedAgentDraft, asked: draftAsked } = useAgentDraft(taskId, onEvent);

// The stream reopening (a drop, or the app back from the background) means
// events may have been missed, and nothing replays them: re-read the task. On a
// task's first open too, when its read was sent before the stream was there.
let streamOpenedFor = '';
watch(isConnected, (now) => {
  if (!now) return;
  if (streamOpenedFor === taskId.value) load();
  else {
    missed = true;
    if (answered === taskId.value && !loading) load({ again: true, catchUp: true });
  }
  streamOpenedFor = taskId.value;
});

// Whether the read under way may lack something: it was sent before the stream
// opened, or the stream told of the task since. The task is then read once more.
let missed = false;
// The read under way takes the place of the task on screen, live events and all.
let replacing = false;
// What the stream told since a read that keeps it was sent: the task whole, or
// calls of it. The answer is older, and must not put back what they changed.
let toldTask = false;
let toldCalls = [];
function readSent() {
  missed = false;
  toldTask = false;
  toldCalls = [];
  draftAsked();
}
function keepTold(answer) {
  if (toldTask) return applyTaskUpdate(answer, task.value);
  return applyTaskUpdate(task.value, toldCalls.reduce(upsertToolCall, answer));
}
const TASK_EVENTS = ['task.updated', 'task.created', 'reply.received', 'respond.ack', 'status.updated'];
onEvent((event) => {
  if (!loading) return;
  const { type, payload } = (inMode.value ? pageMode.event(event) : event) || {};
  const id = type === 'toolCall.updated' ? payload?.toolCall?.taskId
    : ['messages.given', 'taskPlan.updated'].includes(type) ? payload?.taskId : payload?.id;
  if (id !== taskId.value) return;
  if (replacing) missed = true;
  else if (type === 'toolCall.updated') toldCalls.push(payload.toolCall);
  else if (TASK_EVENTS.includes(type)) toldTask = true;
});

const sortedMessages = computed(() => {
  if (!task.value || !task.value.messages) return [];
  return [...task.value.messages].sort((a,b) => new Date(a.createdAt) - new Date(b.createdAt));
});

// What the conversation shows: what was said, and anything still waiting on a
// human. The agent's reasoning and its resolved permission cards are how the
// answer came about rather than part of it, and are read in the trajectory —
// see belongsInThread.
const threadMessages = computed(() => sortedMessages.value.filter(belongsInThread));

// Whether the agent is mid-turn, which is what decides between Send and Stop.
//
// The ACP gateway does not interrupt: a message sent now is queued behind the
// turn rather than reaching the agent, so offering Send would be offering
// something that does not do what it looks like it does.
// The turn a Stop found nothing running for (#1347): the agent ended it
// without saying so, so the composer is released until somebody speaks again.
const nothingRunningFor = ref(null);
// The server said the agent had nothing running for this turn (a Stop that
// found none): neither the composer nor the banner says it is working.
const knownIdle = computed(() => {
  const idle = nothingRunningFor.value;
  return !!idle && idle.taskId === taskId.value && idle.at === turnStartedAt(sortedMessages.value);
});
// The agent the working line names: the task's own, as people know it.
// A task with no agent of its own is named by whoever last replied in it, as
// that reply's header names it.
const workingAgent = computed(() => agentDisplayName(
  workspace.value,
  task.value?.chosenAgent || sortedMessages.value.findLast((m) => m.sender === 'agent' && m.agent)?.agent,
));
const agentWorking = computed(() => {
  if (knownIdle.value) return false;
  return agentIsWorking({
    task: task.value,
    workspace: workspace.value,
    messages: sortedMessages.value,
  });
});

// The sign of life at the foot of the conversation: the agent is connected and
// on the task, whether or not anything shows in the trajectory yet. The clock
// counts from the message it is answering, and from now if there is none.
const agentBusy = computed(() => !knownIdle.value && agentIsBusy({
  task: task.value,
  workspace: workspace.value,
  messages: sortedMessages.value,
}));
// The agent's session being taken up again: after a reconnect, or to put it on
// a model or level just picked, which can happen between turns too.
const sessionResuming = computed(() => workspaceStore.isResuming(taskId.value));
// Its agent stopped on a question in its terminal, as the workspace reports it.
// The terminal's session is asked for only then, not on every task opened.
const agentAsking = computed(() => agentBusy.value && !sessionResuming.value && !readOnly.value
  && workspace.value?.agentAsking === true);
const { to: askingTerminalPath } = useWorkspaceTerminal({
  workspaceId: computed(() => (agentAsking.value ? workspaceId.value : null)),
  fetchWorkspaceSession: (id) => api.fetchWorkspaceSession(id),
});
const { questionPath: terminalQuestionPath } = useTerminalText({ workspaceId, asking: agentAsking });
// The workspace says it itself while this task does not.
const emit = defineEmits(['shows-question', 'shows-no-answer']);
watch(agentAsking, (shows) => emit('shows-question', shows), { immediate: true });
onUnmounted(() => emit('shows-question', false));

// An agent of the workspace does not answer, and this is a task of that agent's:
// its buttons stop it.
// From the store alone, which drops a warning no heartbeat repeats: a copy read
// for this page would keep it for good.
const noAnswerSince = computed(() => {
  const listed = workspaceStore.getWorkspace(workspaceId.value);
  return task.value?.status === 'ongoing' && task.value?.assignee === 'agent'
    && !readOnly.value && workspace.value?.agentConnected && listed?.noAnswerTaskIds?.includes(task.value.id)
    ? listed.noAnswerSince : null;
});
watch(noAnswerSince, (since) => emit('shows-no-answer', Boolean(since)), { immediate: true });
onUnmounted(() => emit('shows-no-answer', false));
const busyClock = ref(Date.now());
const busyFallbackStart = ref(Date.now());
// On appearing only, and scrolled into view: it sits below the last message,
// where a reader who is following the conversation is already looking.
watch(agentBusy, (busy) => {
  if (!busy) return;
  busyFallbackStart.value = Date.now();
  if (!autoscrollPaused.value) scrollToBottom();
});
const busyClockTimer = setInterval(() => { busyClock.value = Date.now(); }, 1000);
// Not on somebody else's task: that page is not told when the agent has them.
const { onEvent: givenToAgent, notWithAgent, notDelivered } = useWaitingMessages({ task: () => (inMode.value ? null : task.value), now: () => busyClock.value });
onUnmounted(() => clearInterval(busyClockTimer));
// What it is doing, in words: its last three tool calls since the turn began or
// the agent last spoke, newest at the foot. The trajectory has them all, filterable; this is the glance.
const busyToolCalls = computed(() => recentToolCalls(sortedToolCalls.value, activitySince(sortedMessages.value), 3));
// Each turn's tool calls, under the message that started it; the last one runs
// while the agent works. What a call shows as it runs comes only on the stream.
const activityGroups = computed(() => {
  const groups = groupTurns(shownThread.value.thread, sortedToolCalls.value);
  for (const group of groups.values()) group.running = group.last && agentBusy.value;
  return groups;
});
const liveActivity = ref({});
// The calls under the working line folded to a count, and what that count says:
// every call since the agent last spoke.
const busyToolsFolded = ref(false);
const busySummary = computed(() => {
  const since = activitySince(sortedMessages.value);
  return summarize(sortedToolCalls.value.filter((c) => since === null || new Date(c.createdAt).getTime() >= since), liveActivity.value);
});
// The call under the working line whose details are open, by id.
const inspectedBusyCall = ref(null);
const toolCallById = computed(() => new Map(sortedToolCalls.value.map((c) => [c.id, c])));
function inspectBusyCall(id) {
  inspectedBusyCall.value = inspectedBusyCall.value === id ? null : id;
  if (inspectedBusyCall.value) recordUiAction(TELEMETRY_UI_TOOL_ACTIVITY_INSPECT, route);
}
const activityShown = useActivityShown();
watch(activityShown, () => recordUiAction(TELEMETRY_UI_TOOL_ACTIVITY_VISIBILITY, route));
watch(taskId, () => { liveActivity.value = {}; });
onEvent((event) => {
  const a = event?.type === 'toolCall.activity' ? event.payload : null;
  if (a && a.taskId === taskId.value && !inMode.value) liveActivity.value = { ...liveActivity.value, [a.toolCallId]: a };
});
// The work began at the later of the last message a person sent or the agent
// replied with, and the last time the task went ongoing; counting from when
// this view mounted restarted the clock on every visit.
const busyStartedAt = computed(() => {
  const times = [activitySince(sortedMessages.value)];
  const ongoing = (stateTransitions.value || []).filter((t) => t.toState === 'ongoing');
  if (ongoing.length) times.push(new Date(ongoing[ongoing.length - 1].createdAt).getTime());
  const valid = times.filter((t) => Number.isFinite(t));
  return valid.length ? Math.max(...valid) : null;
});
const busyElapsed = computed(() => formatElapsed(
  busyClock.value - (busyStartedAt.value ?? busyFallbackStart.value),
));

// Everything queued for this task, as bubbles the thread can render. Only the
// first goes when the turn ends, so only the first can say so.
// One sent at once is no more than sent, until its send fails.
const queuedBubbles = computed(() => queuedMessages.value.filter((m) => !(m.direct && messageUnderWay(m, { here: true }))).map((m) => ({
  id: `__queued-${m.id}__`,
  sender: 'human',
  text: m.text,
  attachments: m.atts,
  _queued: true,
  _queuedId: m.id,
  _queuedNext: m === queuedMessages.value.find((q) => !q.refused && !q.held),
  _sending: messageUnderWay(m),
  _tried: !!m.tried,
  _refused: !!m.refused,
  _held: !!m.held,
})));

// Says what it is waiting for.
function queuedLabel(m) {
  if (m._sending) return 'Sending…';
  if (m._held) return 'Not delivered · Send Now sends it';
  if (m._refused) return 'Not accepted · Edit it, or Send Now tries again';
  if (!m._queuedNext) return 'Queued · sends after the one before it';
  if (m._tried && !agentWorking.value) return 'Not sent yet · Send Now tries again';
  return 'Queued · sends when the agent finishes';
}

// The session's context and cost as they stand, or null until an agent reports
// them or once that agent has left. Only a connected ACP gateway sends these.
const contextUsage = computed(() => contextGauge(latestUsageMessage(sortedMessages.value)));

// The thread, plus the messages that have not been sent yet: one counting down
// behind the send delay, and any held back while the agent works. Both are
// shown where the conversation is rather than tucked under the composer, so
// what is about to go out can be read, changed or taken back in place.
const displayMessages = computed(() => {
  const held = pendingSend.value ? [{
    id: '__pending-send__',
    sender: 'human',
    text: pendingSend.value.text,
    attachments: pendingSend.value.atts,
    _pending: true,
    _secondsLeft: pendingSend.value.secondsLeft,
  }] : [];
  return [...threadMessages.value, ...held, ...queuedBubbles.value];
});

// The thread as drawn: a reply of a single emoji is a reaction, shown as a
// badge on the message it answers rather than as a bubble. The plan card is
// not something said, so it is never what a reaction answers.
// A held emoji stays a message of its own, where its Send is.
const shownThread = computed(() => foldReactions(displayMessages.value, (m) => !isThreadTelemetry(m), notDelivered));
const canSendHeld = computed(() => !readOnly.value && !workspace.value.archivedAt && task.value?.assignee !== 'human');

// The agent's answer as it writes it, until the message that stands for it
// arrives: that message takes its place in the same render, without the
// entrance animation, so nothing moves.
const draftReply = computed(() => (agentDraft.value ? draftReplacedBy(agentDraft.value, threadMessages.value) : null));
// Until its turn's footer, whatever the task's status says: an agent may mark
// the task completed and then write its answer.
const shownDraft = computed(() => (!knownIdle.value && agentDraft.value && agentDraft.value.text.trim() && !draftReply.value
  && !draftEnded(agentDraft.value, sortedMessages.value) ? agentDraft.value : null));
const draftSwapped = ref([]);
watch(draftReply, (id) => { if (id) draftSwapped.value.push(id); });
watch(taskId, () => { draftSwapped.value = []; });
const drawnThread = computed(() => withDraft(shownThread.value.thread, shownDraft.value));

// The person's own messages, as dots down the side of the chat to jump between.
const minimap = computed(() => minimapEntries(shownThread.value.thread));
const { activeId: minimapActiveId, shown: minimapShown, jumpTo: jumpToMessage } = useChatMinimap(scrollContainer, minimap);
const minimapDots = computed(() => minimapWindow(minimap.value, minimapActiveId.value));
const { paused: autoscrollPaused, pause: pauseAutoscroll, toggle: toggleAutoscroll } = useAutoscrollPause(taskId, () => recordUiAction(TELEMETRY_UI_AUTOSCROLL_PAUSE, route));
// Jumping to a message is reading back: the chat stays there until resumed.
function jumpToMessageAndPause(id) {
  pauseAutoscroll();
  jumpToMessage(id);
}

// What each agent message cost in time: from the person's message it answers.
const workedFor = computed(() => workDurations(sortedMessages.value));

const reactionBadges = computed(() => Object.fromEntries(
  Object.entries(shownThread.value.reactions).map(([id, list]) => [id, summarizeReactions(list.map(named))])
));

// The message a reaction sent now would land on: the agent's latest.
const reactTargetId = computed(() => shownThread.value.thread
  .findLast((m) => m.sender === 'agent' && !isThreadTelemetry(m))?.id ?? null);

// Not taken up yet: a message has no turn to go to.
const notBegun = computed(() => ['notstarted', 'pending', 'paused'].includes(task.value?.status));

// Whether a reply can go out at all, by the same rules as the send button.
const canReply = computed(() => !readOnly.value && !offline.value && !workspace.value?.archivedAt
  && !(task.value?.assignee !== 'human' && (!workspace.value?.agentConnected || notBegun.value)));

const reactPickerOpen = ref(false);
const composerPickerOpen = ref(false);

// A reaction is a reply like any other, so it goes the way a typed one does:
// queued while the agent works, held for the send delay otherwise.
async function sendReaction(emoji) {
  reactPickerOpen.value = false;
  if (!canReply.value) return;
  recordUiAction(TELEMETRY_UI_MESSAGE_REACT, route);
  await dispatchReply(emoji, []);
}

function insertEmoji(emoji) {
  composerPickerOpen.value = false;
  const el = textareaRef.value;
  const { value, caret } = insertAtCursor(replyText.value, emoji, el);
  replyText.value = value;
  nextTick(() => {
    el?.focus();
    el?.setSelectionRange(caret, caret);
  });
}

async function openSystemEmoji() {
  composerPickerOpen.value = false;
  const opened = await openEmojiKeyboard({
    field: textareaRef.value,
    isDesktop: platformStore.isDesktop,
    bridge: window.agentrq?.emoji,
  });
  if (!opened) notifyInfo(emojiKeyboardHint(platformStore.$state));
}

// The header's view toggle, the chat's own (SegmentedControl chat). Chat with
// tool calls is offered only once the task has some.
const VIEWS = computed(() => [
  ...(toolCallTotal.value > 0 ? [{ value: 'tools', label: 'Chat with tool calls', tip: `Chat with tool calls  ${viewShortcut('chat-view')}`, test: 'task-view-tools' }] : []),
  { value: 'chat', label: 'Chat', tip: `Chat  ${viewShortcut('chat-view')}`, test: 'task-view-chat' },
  { value: 'trajectory', label: 'Trajectory', tip: `Tool call trajectory  ${viewShortcut('trajectory-view')}`, test: 'task-view-trajectory' },
]);
const activeView = ref('chat');
const viewChoice = computed(() => {
  if (activeView.value === 'trajectory') return 'trajectory';
  return activityShown.value && toolCallTotal.value > 0 ? 'tools' : 'chat';
});
function pickView(choice) {
  if (choice === 'trajectory') return showTrajectory();
  activeView.value = 'chat';
  // With no tool calls there is only Chat: the browser's choice is kept.
  if (toolCallTotal.value > 0) activityShown.value = choice === 'tools';
}
// The trajectory's Follow switch, kept here because the panel unmounts on Chat.
const trajectoryFollowing = ref(false);

// The two view shortcuts are registered by the view that owns the state rather
// than by the shell, which has no `activeView` to switch. Registering on mount
// also means they only exist while a task is open — pressing C on the board
// does nothing, which is correct.
useShortcuts(
  {
    'chat-view': () => { activeView.value = 'chat'; },
    'trajectory-view': () => showTrajectory(),
  },
  { mac: () => usesCommandKey(platformStore.$state), onUse: () => recordUiAction(TELEMETRY_UI_SHORTCUT_USE, route) }
);

/**
 * Switch to the trajectory, and count it.
 *
 * Both ways in go through here — the toggle and the `T` shortcut — because the
 * question is how often people read the trajectory, not which control they
 * reached for. Switching to it while already there is not a second read.
 */
function showTrajectory() {
  if (activeView.value === 'trajectory') return;
  activeView.value = 'trajectory';
  recordUiAction(TELEMETRY_UI_TRAJECTORY_VIEW, route);
}

/** The key hint shown in each toggle's tooltip. */
const viewShortcut = (id) =>
  formatShortcut(SHORTCUTS.find((s) => s.id === id), { mac: usesCommandKey(platformStore.$state) });

const sortedToolCalls = computed(() => {
  if (!task.value || !task.value.toolCalls) return [];
  return [...task.value.toolCalls].sort((a,b) => new Date(a.createdAt) - new Date(b.createdAt));
});

// A task arrives with only its latest tool calls (#921); the rest page in.
const TOOL_CALLS_PAGE = 200;
const toolCallTotal = computed(() => Math.max(task.value?.toolCallCount || 0, sortedToolCalls.value.length));
const trajectoryMessages = computed(() =>
  (toolCallTotal.value > sortedToolCalls.value.length
    ? messagesSince(sortedMessages.value, sortedToolCalls.value[0]?.createdAt)
    : sortedMessages.value
  ).map(named)
);
const loadingEarlierToolCalls = ref(false);

async function loadEarlierToolCalls() {
  const forTask = taskId.value;
  // No call loaded yet (a cached first frame) asks for the latest page. The
  // button is disabled while a page loads, so one is in flight at a time.
  const before = sortedToolCalls.value[0]?.id;
  loadingEarlierToolCalls.value = true;
  try {
    const res = await listTaskToolCalls(workspaceId.value, forTask, { before, limit: TOOL_CALLS_PAGE });
    if (taskId.value !== forTask) return;
    const earlier = res.toolCalls;
    let merged = mergeTaskUpdate(task.value, { ...task.value, toolCalls: earlier });
    // A short page is the first one: nothing older is left to count.
    if (earlier.length < TOOL_CALLS_PAGE) merged = { ...merged, toolCallCount: merged.toolCalls.length };
    task.value = merged;
    cacheTask(sharedCache(), merged);
  } catch (err) {
    notifyError('Failed to load earlier tool calls: ' + err.message);
  } finally {
    loadingEarlierToolCalls.value = false;
  }
}

// The description is open while a task has nothing but it to read, and out of
// the conversation's way once there is more: load() decides it for each task,
// and the first reply closes it.
watch(() => sortedMessages.value.length, (count, before) => {
  if (before === 0 && count > 0) isDescriptionCollapsed.value = true;
});
// The answer being written is that first reply: it closes the description when
// it starts, a line long, and not under the reader when the stored reply lands.
watch(() => !!shownDraft.value, (shown) => {
  if (shown && sortedMessages.value.length === 0) isDescriptionCollapsed.value = true;
});

function scrollToBottom() {
  // The container is resolved after the wait, not before: see useChatScroll.
  scrollContainerToBottom(() => scrollContainer.value);
}

// Not deep: a new/updated message always produces a new array from the
// computed above, so a shallow watch already catches it. Deep watching would
// also fire on in-place UI-only mutations on existing messages (e.g. toggling
// a resolved permission card's expanded state), yanking the scroll position
// to the bottom just from expanding a card.
// Paused from the minimap, a new message leaves the reader where they are.
watch(sortedMessages, () => {
  if (!autoscrollPaused.value) scrollToBottom();
});

// Resuming catches up with whatever arrived during the pause.
watch(autoscrollPaused, (paused) => {
  if (!paused) scrollToBottom();
});

// The chat pane is behind a v-if, so switching to History destroys the scroll
// container and coming back builds a fresh one sitting at the top. Nothing
// else brings it down again — the message list has not changed, so the watcher
// above never fires — which left the reader at the oldest message.
watch(activeView, (view) => {
  if (shouldScrollOnViewChange(view)) scrollToBottom();
});

// Scroll when the pending bubble first appears, not on every countdown tick
// thereafter — ticking secondsLeft rebuilds displayMessages every second, and
// re-scrolling on that would yank the view out from under anyone reading up.
watch(() => !!pendingSend.value, (isPending) => {
  if (isPending) scrollToBottom();
});

// Queuing a message appends a bubble below the thread, and the watcher above
// does not fire for it: `sortedMessages` is the server's list, which a queued
// message is deliberately not part of. Without this the bubble lands under the
// fold and Send looks like it did nothing. On growth only, so removing one
// does not yank the view down.
watch(() => queuedBubbles.value.length, (now, before) => {
  if (now > before) scrollToBottom();
});

// One queued message goes out each time a turn ends — the usage footer,
// including the one a stop produces. That send starts the next turn, so the
// rest of the queue drains through this same watcher, one per turn. Watched on
// the transition rather than on the value, because `agentWorking` is also
// false while the task is still loading, and sending then would post into a
// turn that is in fact running. And only for the task still on screen: another
// one taking its place ends no turn, and the queue read is already that one's.
//
// A turn starting while a message is held for the send delay (one the person
// did not start: the footer marks it) takes the message into the queue
// rather than let the countdown post it into that turn.
watch([agentWorking, () => task.value?.id], ([working, id], [wasWorking, was]) => {
  // What a read brings, its own check below sends for: both would send two.
  if (wasWorking && !working && id === was && id === taskId.value && !answering) sendNextQueued();
  if (!wasWorking && working && pendingSend.value) {
    const held = takeBackHeldMessage();
    if (held) queueMessage({ text: held.text, atts: held.atts });
  }
});

const { read, abandon, waiting } = useServerWait();

// A page mode's task, such as a teammate's: through the mode, never the cache
// (it holds your own tasks), and with nothing to send. 404 is a task it no
// longer shows, such as a share withdrawn while it was open; any other loss
// of the mode's key goes back out of it.
async function loadModeTask({ again = false } = {}) {
  try {
    const res = await read(() => {
      readSent();
      return pageMode.getTask(taskId.value);
    });
    const kept = again && answered === asked;
    loading = false;
    databaseAway.value = false;
    modeWorkspace.value = res.workspace || { id: res.task.workspaceId, name: '' };
    modeOwner.value = res.owner || res.task.owner || null;
    task.value = kept ? keepTold(res.task) : res.task;
    answered = asked;
    if (!kept) isDescriptionCollapsed.value = !res.task.body || !!res.task.messages?.length;
    stateTransitions.value = res.stateTransitions || [];
    panoDocs.value = [];
    applyTaskPlan({ taskId: taskId.value, plan: res.plan ?? null }, taskId.value);
    nextTick(() => {
      if (!kept) scrollToBottom();
      if (missed) lookAgain();
    });
  } catch (err) {
    loading = false;
    if (!answered) disconnect();
    if (err.status === 404) gone.value = true;
    else if (pageMode.lost(err)) pageMode.leave();
    else loadFailed(err);
  }
}

function paintCached() {
  readCachedTask(sharedCache(), workspaceId.value, taskId.value).then((cached) => {
    if (cached?.id === taskId.value && !task.value) task.value = cached;
  });
}

// The task last open stays for the moment a read takes, no longer: under this
// one's address, a reply typed to it would go to this one.
const SWITCH_MS = 300;
let switching = null;
function dropOtherTask() {
  if (!task.value || task.value.id === taskId.value) return;
  task.value = null;
  answered = null;
  if (!inMode.value) paintCached();
}
watch(waiting, (away) => { if (away) dropOtherTask(); });

// One call failing is not yet an outage, so the task is read again: only while
// that fails too is it said. One look at a time, or a slow server gets more.
let loading = false;
function lookAgain() {
  if (!loading) load({ again: true });
}
watch(databaseAway, (away) => { if (away) lookAgain(); });
onEvent((event) => { if (event?.type === DATABASE_AWAY_EVENT) lookAgain(); });
onUnmounted(() => clearTimeout(switching));

function loadFailed(err) {
  dropOtherTask();
  // One the server answered with stays, with what is being written in it. A
  // copy from this device does not: it follows no stream, and may be old.
  if (!answered) failed.value = err.message;
  notifyError("Failed to load task context: " + err.message);
}

// The task last asked for: until its answer is in, the one on screen is another.
let asked;
// The task on screen, once the server has answered with it, unlike one painted
// from this device; and whether that answer is being drawn.
let answered = null;
let answering = false;
// `catchUp`: again at once, for what the last read missed.
async function load({ again = false, catchUp = false } = {}) {
  loading = true;
  if (waiting.value) dropOtherTask();
  abandon();
  clearTimeout(switching);
  switching = setTimeout(dropOtherTask, SWITCH_MS);
  if (asked !== taskId.value) answered = null;
  asked = taskId.value;
  gone.value = false;
  failed.value = '';
  replacing = !(again && answered === asked);
  // Before the read: what is said while it is under way is told by nothing else.
  connect();
  if (inMode.value) return loadModeTask({ again });
  try {
    // The first frame, and only the first frame. Everything below replaces
    // this; nothing merges into it.
    paintCached();

    let tries = 0;
    const [me, pRes, tRes] = await read(async () => {
      tries += 1;
      const me = await fetchUser();
      const ws = await getWorkspace(workspaceId.value);
      readSent();
      return [me, ws, await getTask(workspaceId.value, taskId.value)];
    });
    loading = false;
    databaseAway.value = false;
    user.value = me;
    localWorkspace.value = pRes.workspace;
    workspaceStore.updateWorkspaceMetadata(pRes.workspace);
    // Assigned, not merged. The cached copy may have painted the first frame
    // above, and the server's answer replaces it outright — a conversation is
    // the one thing where showing something stale is worse than showing
    // nothing, so nothing local survives this line.
    // Looked at again, the task on screen follows the stream, which may have
    // told more since this was read, and its reader keeps their place.
    const kept = again && answered === asked;
    answering = true;
    task.value = kept ? keepTold(tRes.task) : tRes.task;
    answered = asked;
    if (!kept) isDescriptionCollapsed.value = !tRes.task.body || !!tRes.task.messages?.length;
    stateTransitions.value = tRes.stateTransitions || [];
    panoDocs.value = tRes.panoDocs || [];
    setBlockers(tRes);
    seedAgentDraft(tRes.agentDraft, { kept });
    // Kept, it is cached as merged.
    if (!kept) cacheTask(sharedCache(), tRes.task);
    loadTaskPlan(workspaceId.value, taskId.value);
    nextTick(() => {
      answering = false;
      if (!kept) scrollToBottom();
      // Whether the agent is mid-turn is not known before that read either.
      if (missed) {
        load({ again: true, catchUp: true });
        return;
      }
      // A queue restored from the last session has no turn-end to wait for if
      // the turn ended while the page was closed. This is the only other
      // moment it can be known, and by now the task is real rather than null.
      // Still one message: it starts a turn, and the watcher takes it from
      // there. A look that worked at once saw no outage end: what failed is a
      // write, and sending it again now would go round without a pause.
      if (!agentWorking.value && !(kept && tries === 1 && !catchUp)) sendNextQueued();
    });
  } catch(err) {
    loading = false;
    if (!answered) disconnect();
    console.error(err);
    if (err.status === 404 && !answered) {
      gone.value = true;
      followMove();
    } else loadFailed(err);
    // Left to this read, and no turn's end may come to send it.
    if (catchUp && answered === taskId.value && !agentWorking.value) sendNextQueued();
  }
}

// Your own task, gone from the workspace in a mode's address: the mode finds it
// by its id alone, so one you moved is opened where it is now.
async function followMove() {
  if (!pageMode.inMode.value) return;
  const { path } = route;
  const moved = await pageMode.getTask(taskId.value).catch(() => null);
  if (route.path === path) openIn(moved?.task.workspaceId);
}

// The task on screen, opened in the workspace it has moved to.
let movedTo = '';
function openIn(to) {
  if (!to || to === workspaceId.value) return false;
  movedTo = to;
  carryQueued({ workspaceId: to, taskId: taskId.value });
  router.replace({ path: route.path.replace(`/${workspaceId.value}/`, `/${to}/`), query: route.query });
  return true;
}

// Your workspaces came in after the task was read: read it as yours. Not for
// another task just opened, which its own watcher reads. The other stream
// opening is this read's, not a reconnect, unless it was open already.
watch(inMode, () => {
  if (asked !== taskId.value) return;
  nextTick(() => { streamOpenedFor = isConnected.value ? taskId.value : ''; });
  load();
});

// A task moved to another workspace is opened there under the same id.
watch(workspaceId, () => { if (gone.value || movedTo === workspaceId.value) load(); });

// Automatically reload task when route param changes (important for nested routes)
watch(() => route.params.taskId, (newTaskId, oldTaskId) => {
  if (newTaskId === oldTaskId) return;

  // Two things the composer must not carry across tasks. A message still
  // counting down goes to the task it was written in, before that task stops
  // being the one on screen. And a half-typed draft belongs to the task it was
  // typed into, so the next one opens empty rather than pre-filled with
  // something meant for someone else.
  flushHeldMessage();
  replyText.value = '';
  replyAttachments.value = [];
  isDescriptionCollapsed.value = true;

  // Straight back to the one still shown, too: the other's answer is on its way.
  if (newTaskId && (newTaskId !== task.value?.id || newTaskId !== asked)) {
    disconnect();
    stateTransitions.value = [];
    panoDocs.value = [];
    setBlockers();
    load();
  }
});

async function handleFileUpload(e) {
  processFiles(e.target.files);
  e.target.value = '';
}

// The cards whose answer never reached the server, by message id: each says so
// itself until it is answered again.
const unsentAnswers = ref(new Set());

const handleVerdict = async (m, behavior) => {
  const { requestId } = permMeta(m);
  unsentAnswers.value.delete(m.id);
  try {
    await sendPermissionVerdict(workspaceId.value, taskId.value, requestId, behavior, m.id);
    markAnswered(requestId, { status: behavior }, m.id);
    notifySuccess("Verdict sent successfully");
  } catch (err) {
    if (err.status === 503) {
      unsentAnswers.value.add(m.id);
      return;
    }
    // The server's own sentence, or "Failed to send verdict" when it gave none.
    // A TypeError is fetch's own: the server was not reached.
    notifyError(err instanceof TypeError ? `Failed to send verdict: ${err.message}` : err.message);
  }
};

function schemaFields(m) {
  const props = m.metadata?.requestedSchema?.properties;
  if (!props) return [];
  return Object.entries(props).map(([name, def]) => ({ name, ...def }));
}

// Normalizes a field's enum, whichever form it's expressed in (ACP allows
// both a plain `enum: [...]` array and titled `oneOf`/`anyOf` options), into
// a consistent {value, label, description} list. For an array-typed field
// (multi-select) the choices come from its `items` sub-schema instead.
function fieldChoices(field) {
  const source = field.type === 'array' ? field.items : field;
  if (!source) return null;
  if (Array.isArray(source.enum)) {
    return source.enum.map(v => ({ value: v, label: String(v) }));
  }
  const options = source.oneOf || source.anyOf;
  if (Array.isArray(options)) {
    return options.map(o => ({ value: o.const, label: o.title || String(o.const), description: o.description }));
  }
  return null;
}

// Maps a schema property to the best-matching native <input type="...">,
// so browser-native validation/keyboards apply (e.g. a numeric keypad on
// mobile for 'number', native date picker for 'date'). A date-time is a
// DateTimeInput instead, whose time is on the account's clock.
function elicitInputType(field) {
  if (field.type === 'number' || field.type === 'integer') return 'number';
  const byFormat = { email: 'email', date: 'date', uri: 'url', url: 'url' };
  return byFormat[field.format] || 'text';
}

// A question's text field is the chat's own size, as the A2UI cards' are.
const ELICIT_FIELD = fieldClass(false, { size: 'chat' });

const elicitFormValues = ref({});
// Ticks so a question flips to expired at its deadline without a reload.
const elicitNow = ref(Date.now());
const elicitClock = setInterval(() => { elicitNow.value = Date.now(); }, 15000);
onUnmounted(() => clearInterval(elicitClock));
function getElicitFormValue(m, field) {
  return (elicitFormValues.value[m.id] || {})[field];
}
function setElicitFormValue(m, field, value) {
  if (!elicitFormValues.value[m.id]) elicitFormValues.value[m.id] = {};
  elicitFormValues.value[m.id][field] = value;
}
function toggleElicitArrayValue(m, field, value) {
  if (!elicitFormValues.value[m.id]) elicitFormValues.value[m.id] = {};
  const current = elicitFormValues.value[m.id][field] || [];
  elicitFormValues.value[m.id][field] = current.includes(value)
    ? current.filter(v => v !== value)
    : [...current, value];
}

async function submitElicitation(m, action) {
  const requestId = m.metadata?.requestId;
  if (!requestId) return;
  const content = action === 'accept' && m.metadata.mode === 'form' ? (elicitFormValues.value[m.id] || {}) : undefined;
  try {
    await respondToElicitation(workspaceId.value, taskId.value, requestId, action, content);
    markAnswered(requestId, content ? { status: action, content } : { status: action });
    notifySuccess(action === 'accept' ? 'Response sent' : action === 'decline' ? 'Declined' : 'Cancelled');
  } catch (err) {
    // Dismissing a question nobody waits for any more is done once it is closed.
    if (err.closed) markAnswered(requestId, { status: 'cancel' });
    if (err.closed && action === 'cancel') notifySuccess('Dismissed');
    else notifyError('Failed to send response: ' + err.message);
  }
}

// Shows a card answered as soon as the server confirms it, rather than waiting
// on the live event — see withRequestAnswered.
function markAnswered(requestId, answer, messageId) {
  task.value = cacheTaskUpdate(sharedCache(), task.value, withRequestAnswered(task.value, requestId, answer, messageId));
}

// A card's Button clicks — see useCardActions.
const { cardsSending, sendCardAction } = useCardActions({
  // Looked up at the click: a test's mock of the api need not carry them.
  api: {
    respondToElicitation: (...a) => respondToElicitation(...a),
    sendA2uiAction: (...a) => sendA2uiAction(...a),
  },
  ids: () => ({ workspaceId: workspaceId.value, taskId: taskId.value }),
  task,
  applyTaskUpdate,
  markAnswered,
  notifySuccess,
  notifyError,
});
const cardReadOnly = (m) => cardReadOnlyFor(m, { archived: !!workspace.value?.archivedAt, modeReadOnly: readOnly.value, now: elicitNow.value });

async function updateStatus(newStatus) {
  try {
    const res = await updateTaskStatus(workspaceId.value, taskId.value, newStatus);
    // The answer carries the task row only: merge it, or the chat goes blank.
    task.value = cacheTaskUpdate(sharedCache(), task.value, res.task);
    notifySuccess(`Status updated to ${newStatus}`);
  } catch (err) {
    notifyError("Failed to update status: " + err.message, null, ongoingTaskLink(err));
  }
}

// Asks the agent to stop what it is doing. The task's own status is left
// alone: this is a message to the agent, and what it does next is its to say.
//
// An agent whose turn cannot be ended is refused the command it was standing
// at instead, which is a different thing to have happened and is said so.
// What has been asked and not answered. A second Stop would hold nothing, and
// the first's refusal would then send what the second holds.
const stopsUnderWay = new Set();
const stopRunningTask = async ({ keepWaiting = false } = {}) => {
  if (!task.value) return;
  const asking = `${taskId.value} ${keepWaiting}`;
  if (stopsUnderWay.has(asking)) return;
  stopsUnderWay.add(asking);
  // A Stop holds what is queued here, and before it asks: the turn's end,
  // which sends the next, can be heard before the answer.
  const release = keepWaiting ? undefined : holdQueued();
  const stopping = taskId.value;
  try {
    const result = await stopTask(workspaceId.value, taskId.value, ...(keepWaiting ? [{ keepWaiting }] : []))
      .finally(() => stopsUnderWay.delete(asking));
    if (result?.stopped) {
      notifySuccess("Asked the agent to stop this task.");
    } else {
      notifySuccess("This agent cannot be stopped, so the command it was waiting on was refused.");
    }
  } catch (err) {
    // Only a refusal says nothing was stopped. With the answer lost, or a
    // server error, the queue stays held, for the person to send.
    const refused = stopRefused(err);
    if (refused) release?.();
    if (err.message === NOTHING_TO_STOP && agentWorking.value) {
      // Releasing the composer sends the next queued message.
      nothingRunningFor.value = { taskId: taskId.value, at: turnStartedAt(sortedMessages.value) };
      notifySuccess("Stopped.");
      return;
    }
    notifyError("Failed to stop the task: " + err.message);
    // A turn that ended meanwhile found the queue held, and sends nothing more.
    if (refused && release && !agentWorking.value && stopping === taskId.value) await sendNextQueued();
  }
};

const toggleYOLO = async () => {
  if (!task.value) return;
  const newVal = !task.value.allowAllCommands;
  try {
    const res = await updateTaskAllowAllCommands(workspaceId.value, taskId.value, newVal);
    // The answer carries the task row only: merge it, or the chat goes blank.
    task.value = cacheTaskUpdate(sharedCache(), task.value, res.task);
    if (newVal) notifySuccess("YOLO mode active: Agent will execute commands without approval.");
    else notifySuccess("YOLO mode disabled: Approval required for sensitive commands.");
  } catch (err) {
    notifyError("Failed to update YOLO mode: " + err.message);
  }
};

// `target` is where the message was written, never whatever is showing when it
// finally goes. It is in that task's queue until the server has it, so a send
// that fails, wherever the person is by then, leaves it there.
async function deliverReply(text, atts, target, key) {
  const head = putMessage(target, { text, atts }, key);
  if (head) return deliverMessage(head, target);
  // Not queued: the browser no longer says it is this person's, which clearing
  // its storage by hand does too. Given back rather than dropped.
  if (head === undefined && String(target.taskId) === String(taskId.value)) {
    replyText.value = replyText.value ? `${text}\n\n${replyText.value}` : text;
    replyAttachments.value = [...atts, ...replyAttachments.value];
    notifyError('Failed to deliver message: reload the page and send it again.');
  }
}

// The thread of the task `to` names, when it is on screen as the server has it:
// a copy from this device may lack messages that look like the one being sent.
const threadOf = (to) => (to.taskId === answered && to.taskId === task.value?.id ? task.value.messages ?? [] : undefined);

// How long a second try waits to read the thread first.
const LOOK_LIMIT_MS = 30000;

async function deliverMessage(item, to) {
  const viewing = () => String(to.taskId) === String(taskId.value);
  const { task: answer, error, next } = await sendMessage(item, to, {
    post: () => respondToTask(to.workspaceId, to.taskId, 'text', item.text, item.atts, item.key),
    look: () => getTask(to.workspaceId, to.taskId, { limitMs: LOOK_LIMIT_MS }),
    // Left meanwhile, it waits for its task to be opened again.
    idle: (fresh) => {
      if (!viewing()) return false;
      task.value = applyTaskUpdate(task.value, fresh);
      return !agentWorking.value;
    },
    messages: threadOf(to),
  });
  // While the page shows the line, it says so for every message.
  if (error && !(databaseAway.value && waiting.value && viewing())) notifyError(`Failed to deliver message: ${error.message}. It is kept in its task's queue.`);
  // Only adopt the reply if that task is still the one being shown; otherwise
  // this would paint another task's thread over the current one. Merged, not
  // assigned: the answer was built before a turn that ended at once revised
  // its footer, and assigning it put the working banner back (#1350).
  if (!viewing()) return;
  if (answer?.workspaceId && answer.workspaceId !== to.workspaceId) {
    notifySuccess('The agent is on another task, so this one goes on in a fork of its own.');
    openIn(answer.workspaceId);
    return;
  }
  if (answer) task.value = applyTaskUpdate(task.value, answer);
  // With no turn running there is no turn's end to send the next one.
  if (next && !agentWorking.value) await sendNextQueued();
}

// What the thread shows is sent, whoever's answer was lost.
watch(() => task.value?.messages, () => {
  const shown = { workspaceId: workspaceId.value, taskId: taskId.value };
  settleQueue(shown, threadOf(shown));
});

// Another agent picked on the chip, to hand the task to on Send; none on
// another task.
const stagedHandoff = ref(null);
const handingOff = ref(false);
watch(taskId, () => { stagedHandoff.value = null; });

/**
 * Hands the task to the staged agent with what was typed, never queued or
 * delayed: the old agent's turn is stopped, not waited on. Files stay in the
 * box, for a message once the new agent has the task.
 */
async function handOff() {
  if (handingOff.value) return;
  handingOff.value = true;
  try {
    const { task: handed, reason } = await sendHandoff(workspace.value, taskId.value, stagedHandoff.value, replyText.value);
    replyText.value = '';
    stagedHandoff.value = null;
    task.value = applyTaskUpdate(task.value, handed);
    if (reason) notifyInfo(reason);
    if (replyAttachments.value.length) notifyInfo('Your files stay in the box: send them once the new agent has the task.');
  } catch (err) {
    notifyError(err.message);
  } finally {
    handingOff.value = false;
  }
}

async function submitReply() {
  // The keyboard shortcuts reach this without touching the disabled textarea,
  // so the guard lives here too rather than only in the markup.
  if (offline.value) return;
  if (stagedHandoff.value) return handOff();
  if (!replyText.value.trim() && replyAttachments.value.length === 0) return;
  const text = replyText.value;
  const atts = [...replyAttachments.value];
  replyText.value = '';
  replyAttachments.value = [];
  await dispatchReply(text, atts);
}

async function dispatchReply(text, atts) {
  // Mid-turn the message is held here rather than posted. The gateway would
  // chain it behind the running turn, out of sight and out of reach; queued it
  // stays visible and editable until the turn ends. The send delay is skipped
  // for the same reason — a countdown is a window to change your mind, and the
  // queue is a larger one.
  if (agentWorking.value) {
    queueMessage({ text, atts });
    return;
  }

  // Captured now, while we know which task this was typed into.
  const target = { workspaceId: workspaceId.value, taskId: taskId.value };

  const delaySeconds = workspace.value?.inputSendDelaySeconds || 0;
  if (delaySeconds <= 0) {
    await deliverReply(text, atts, target);
    return;
  }

  const key = keepCountingDown(target, { text, atts }, delaySeconds);
  holdMessage({ text, atts, seconds: delaySeconds, target, key });
}

// A comment on a plan step is a message to the agent quoting the step, sent the
// way the composer sends one: held mid-turn, delayed if the workspace asks.
function commentOnPlan(step, text) {
  recordUiAction(TELEMETRY_UI_PLAN_COMMENT, route);
  dispatchReply(planCommentText(step, text), []);
}

/**
 * Send the message at the head of the queue, and only that one.
 *
 * The gateway gives a session one turn at a time, so this send starts a turn
 * of its own and whatever is still queued waits for *that* turn to end. One
 * per turn, in the order they were written — and a message still waiting is
 * still editable, which is the point of not sending them together.
 */
async function sendNextQueued() {
  if (offline.value) return;
  const next = nextQueued();
  if (!next) return;
  // Only the message that is leaving stops being editable. Someone rewriting a
  // later one must not have the box closed under them.
  if (editingQueuedId.value === next.item.id) editingQueuedId.value = null;
  await deliverMessage(next.item, next.target);
}

/** Rewrite a queued message in place. Nothing has been sent, so this is safe. */
function startEditingQueued(m) {
  editingQueuedId.value = m._queuedId;
  editingQueuedText.value = m.text;
}

function saveEditedQueued() {
  editQueuedMessage(editingQueuedId.value, editingQueuedText.value);
  editingQueuedId.value = null;
}

function cancelEditingQueued() {
  editingQueuedId.value = null;
}

// The one being rewritten has left: sent, or deleted in another tab.
watch(queuedMessages, (items) => {
  if (!items.some((m) => m.id === editingQueuedId.value)) editingQueuedId.value = null;
});

function discardQueued(m) {
  removeQueuedMessage(m._queuedId);
}

/**
 * Send a queued message ahead of the rest, interrupting the agent to do it.
 *
 * It goes to the head of the queue and the turn is stopped; the turn's end
 * sends the head, as for any other. If the turn has already ended there is
 * nothing to stop, and it goes now.
 */
async function sendQueuedNow(m) {
  promoteQueuedMessage(m._queuedId);
  if (!agentWorking.value) {
    await sendNextQueued();
    return;
  }
  await stopRunningTask({ keepWaiting: true });
}

// The one being sent after a Stop kept it from the agent, one at a time.
const sendingHeld = ref(null);
async function sendHeld(m) {
  if (sendingHeld.value) return;
  sendingHeld.value = m.id;
  const to = { workspaceId: workspaceId.value, taskId: taskId.value };
  const shown = task.value;
  try {
    const res = await sendHeldMessage(to.workspaceId, to.taskId, m.id);
    // A change heard meanwhile, a Stop's say, is newer than this answer.
    if (to.taskId === taskId.value && task.value === shown) task.value = applyTaskUpdate(task.value, res.task);
  } catch (err) {
    notifyError('Failed to send the message: ' + err.message);
  } finally {
    sendingHeld.value = null;
  }
}

function sendPendingNow() {
  flushHeldMessage();
}

// Nothing when another tab has sent, changed or deleted it meanwhile.
function takeBackHeldMessage() {
  const held = cancelCountdown();
  return held && takeBackCounted(held.target, held.key) ? held : null;
}

function cancelPendingSend() {
  const held = takeBackHeldMessage();
  if (!held) return;
  replyText.value = held.text;
  replyAttachments.value = held.atts;
  nextTick(() => {
    textareaRef.value?.focus();
  });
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

  return date.toLocaleString('en-US', withClock({
    month: 'short',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit'
  }));
}

// A status change, from whichever side made it, is a new transition: fetch
// the history again rather than guess the row the server wrote, the Pano
// docs, which the agent may have linked meanwhile, the note it was handed,
// which only the single-task read carries, and the tasks it waits on.
const readAround = coalesce(async () => {
  const forTask = taskId.value;
  const before = linkChanges;
  try {
    const res = await getTask(workspaceId.value, forTask);
    if (taskId.value === forTask) {
      stateTransitions.value = res.stateTransitions || [];
      panoDocs.value = res.panoDocs || [];
      if (before === linkChanges) setBlockers(res);
      if (res.task && task.value) task.value = { ...task.value, agentNote: res.task.agentNote };
    }
  } catch {
    // The timeline keeps what it had; the next change tries again.
  }
});
watch(() => task.value?.status, (status, previous) => {
  if (previous && !inMode.value) readAround();
});
// The account's stream: a task linked to this one may be in any workspace.
const { connect: connectLinked, onEvent: onLinkedEvent } = useEventBus(undefined, { buffer: false });
onLinkedEvent((ev) => {
  // Moved while open: only the workspace it went to says where it is.
  if (!inMode.value && ev.type === 'task.created' && ev.payload?.id === taskId.value && !movedByHand.has(taskId.value) && openIn(ev.payload.workspaceId)) return;
  if (!task.value || inMode.value) return;
  if (mayChangeLinks(ev, taskId.value, [...blockedBy.value, ...blocks.value].map((t) => t.id))) readAround();
});
onMounted(connectLinked);

// Global SSE listener to update local task state
watch(events, (evts) => {
  // In a page mode, its events and nothing else.
  const latest = evts[evts.length - 1];
  const last = inMode.value ? pageMode.event(latest) : latest;
  if (!last) return;

  // Deleted or moved while open, or gone from the team: no other event says so.
  // One from the workspace it was just followed out of is late.
  if (last.type === 'task.deleted' && last.payload?.id === taskId.value && (last.payload.workspaceId ?? workspaceId.value) === workspaceId.value) {
    if (inMode.value) load();
    else {
      // A read sent before it would bring the task back.
      abandon();
      loading = false;
      // Forgotten, or a reconnect's 404 would leave it on screen again.
      task.value = null;
      answered = null;
      gone.value = true;
      followMove();
    }
  }

  // Nothing is drawn before the server's answer: what comes meanwhile is `missed`.
  if (answered !== taskId.value) return;

  if (TASK_EVENTS.includes(last.type)) {
    if (last.payload && last.payload.id === taskId.value) {
      // Merged, not assigned: a payload built without the task's tool calls
      // would otherwise wipe the trajectory — see useTaskEvents. The cache gets
      // the merge for the same reason, never the raw payload.
      task.value = applyTaskUpdate(task.value, last.payload);
    }
  }

  givenToAgent(last);
  if (last.type === 'taskPlan.updated') applyTaskPlan(last.payload, taskId.value);

  // One tool call, never the whole task: see upsertToolCall.
  if (last.type === 'toolCall.updated') {
    const updated = upsertToolCall(task.value, last.payload?.toolCall);
    if (updated !== task.value) task.value = applyTaskUpdate(task.value, updated);
  }
}, { deep: true });

const selectedAtt = ref(null);
// Images that did not load, a file gone from storage among them: the icon instead.
const brokenImages = ref(new Set());

// A file's public link, '' when it has none: a team file's link is the
// session-checked team route, which opens for nobody else.
const publicLink = (att) => (inMode.value ? '' : att.url || '');

function previewAttachment(att) {
  selectedAtt.value = att;
}

watch(() => task.value?.title, (title) => {
  if (title) document.title = `${title} | AgentRQ`;
}, { immediate: true });

onMounted(() => {
  load();
});
onUnmounted(disconnect);
onUnmounted(() => {
  // Leaving the view resolves a held message the same way switching tasks does:
  // it was asked for, and it is addressed to a task that is no longer on screen.
  flushHeldMessage();
});
function getSlackUser(m) {
  return m.metadata?.slack_user || 'Slack';
}

function stripNote(body) {
  if (!body) return '';
  const markerRegex = /\n\n(Self[\s-]Learning[\s-]Loop[\s-]Note|\[Self[\s-]Learning[\s-]Loop[\s-]Note\]|Self[\s-]Learning[\s-]Loop):/i;
  const match = body.match(markerRegex);
  if (match) {
    return body.substring(0, match.index).trim();
  }
  return body;
}
</script>

<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <div class="flex flex-col h-full w-full min-w-0 bg-transparent overflow-y-auto custom-scrollbar">
    <!-- Main Content Grid -->
    <div class="flex-1 px-4 pb-20 min-w-0">
      <div class="w-full min-w-0 flex flex-col md:flex-row gap-8">
        
        <!-- Sidebar Navigation -->
        <div class="w-full md:w-48 shrink-0">
          <SettingsTabs :model-value="activeTab" :tabs="sidebarTabs" label="Workspace settings" @update:model-value="selectTab" />
        </div>

        <!-- Form Area -->
        <div class="flex-1 min-w-0">
          <div role="tabpanel" :aria-labelledby="`settings-tab-${activeTab}`" class="bg-white dark:bg-zinc-900 border border-gray-100 dark:border-zinc-800 rounded-sm shadow-sm overflow-hidden min-h-[500px]">
            <!-- Never the empty form: what is typed in it would be replaced once
                 the settings are read, and saving it would blank them. -->
            <LoadingState v-if="loading" class="py-20" :label="waiting ? SERVER_AWAY : 'Loading settings…'" />
            <form v-else @submit.prevent="save" class="h-full flex flex-col min-w-0">
              <div class="p-4 sm:p-8 flex-1 min-w-0">
                <!-- A fork keeps its own name, mission and folder; the rest is
                     its parent's, and is changed there. -->
                <div v-if="isFork" data-test="fork-banner"
                     class="mb-6 flex items-start gap-3 p-4 rounded-sm border border-gray-200 dark:border-zinc-700 bg-gray-50 dark:bg-zinc-800/40">
                  <ForkIcon class="w-4 h-4 shrink-0 mt-0.5 text-gray-600 dark:text-zinc-300" />
                  <p class="text-[12px] text-gray-700 dark:text-zinc-300 font-medium leading-relaxed min-w-0">
                    Settings, memory and skills are inherited from
                    <router-link :to="`/workspaces/${workspace.forkOfId}/settings`" class="font-bold underline text-gray-900 dark:text-white break-words">{{ forkParentName }}</router-link>.
                    <span class="block text-gray-500 dark:text-zinc-400">Change settings there. Memory and skills are the same ones, so what is saved here is saved there.</span>
                  </p>
                </div>
                
                <!-- General Settings -->
                <div v-if="activeTab === 'general'" class="space-y-8 animate-in fade-in slide-in-from-bottom-2 duration-300">
                  <div class="space-y-6">
                    <!-- Side by side, a quarter and three quarters: a name is short, a path is not. -->
                    <div class="grid grid-cols-1 md:grid-cols-4 gap-6">
                      <div class="space-y-2 min-w-0">
                        <label for="workspaceName" :class="LABEL">Workspace Name</label>
                        <input id="workspaceName" v-model="form.name" @input="typeName" @blur="tidyName" type="text" required :class="FIELD" placeholder="e.g. project-redstone" />
                        <FieldClash v-if="clashes.includes('name')" id="clash-name" data-test="conflict-name"
                                    :saved="edits.saved('name')" :mine="form.name"
                                    @keep-mine="edits.keepMine('name')" @use-saved="edits.useSaved('name')" />
                      </div>
                      <div class="space-y-2 min-w-0 md:col-span-3">
                        <label for="workingDirectory" :class="LABEL">Working Directory</label>
                        <!-- A fork's folder is made by the machine on its first
                             launch, and reported back; it is not chosen here. -->
                        <template v-if="isFork">
                          <input id="workingDirectory" :value="workspace.workingDirectory || ''" type="text" readonly
                                 :class="['font-mono', READONLY_FIELD]"
                                 :placeholder="forkFolderPlaceholder" />
                          <p :class="HELP">Made by the machine for this fork. Merging leaves it where it is.</p>
                        </template>
                        <div v-else class="flex items-stretch gap-2">
                          <input id="workingDirectory" v-model="form.workingDirectory" type="text" spellcheck="false" autocapitalize="off" autocorrect="off"
                                 :class="['min-w-0 flex-1', FIELD]"
                                 :placeholder="workingDirectoryPlaceholder" />
                          <button v-if="canBrowseDirectories" type="button" @click="chooseWorkingDirectory" :disabled="isChoosingDirectory"
                                  :class="['shrink-0', SECONDARY_BUTTON]">
                            {{ isChoosingDirectory ? 'Choosing' : 'Browse' }}
                          </button>
                        </div>
                        <p v-if="!isFork" :class="HELP">Optional. Absolute path the agent should work in.<span v-if="!canBrowseDirectories"> Browse for it in the desktop app.</span></p>
                        <FieldClash v-if="clashes.includes('workingDirectory')" id="clash-workingDirectory" data-test="conflict-workingDirectory"
                                    :saved="edits.saved('workingDirectory')" :mine="form.workingDirectory"
                                    @keep-mine="edits.keepMine('workingDirectory')" @use-saved="edits.useSaved('workingDirectory')" />
                      </div>
                    </div>
                  </div>

                  <MissionStrategyFields v-model:mission="form.description" v-model:strategy="form.selfLearningLoopNote"
                                         mission-id="workspaceMission" strategy-id="selfLearningNote" :strategy-disabled="isFork">
                    <!-- What its agent gets in place of these, by an add-on,
                         such as a team workspace's. -->
                    <template #mission-help>
                      <FieldClash v-if="clashes.includes('description')" id="clash-description" data-test="conflict-description"
                                  :saved="edits.saved('description')" :mine="form.description"
                                  @keep-mine="edits.keepMine('description')" @use-saved="edits.useSaved('description')" />
                      <component :is="notice" v-for="(notice, i) in textNotices" :key="i" :workspace="workspace" field="mission" @copy="form.description = $event" />
                    </template>
                    <template #strategy-help>
                      <FieldClash v-if="clashes.includes('selfLearningLoopNote')" id="clash-selfLearningLoopNote" data-test="conflict-selfLearningLoopNote"
                                  :saved="edits.saved('selfLearningLoopNote')" :mine="form.selfLearningLoopNote"
                                  @keep-mine="edits.keepMine('selfLearningLoopNote')" @use-saved="edits.useSaved('selfLearningLoopNote')" />
                      <component :is="notice" v-for="(notice, i) in textNotices" :key="i" :workspace="workspace" field="selfLearningLoopNote" @copy="form.selfLearningLoopNote = $event" />
                    </template>
                  </MissionStrategyFields>
                </div>

                <!-- Input -->
                <div v-if="activeTab === 'input'" class="space-y-8 animate-in fade-in slide-in-from-bottom-2 duration-300">
                  <div data-test="voice-language" class="space-y-2">
                    <label for="voiceLanguage" :class="LABEL">Voice Input Language</label>
                    <select id="voiceLanguage" v-model="voiceLanguage" :class="['max-w-xs', FIELD]">
                      <option value="auto">{{ browserLanguageLabel }}</option>
                      <option v-for="(name, code) in WHISPER_LANGUAGES" :key="code" :value="code">
                        {{ name }} ({{ code }})
                      </option>
                    </select>
                    <p :class="HELP">The language you speak when using the mic.</p>
                  </div>

                  <!-- Kept on this device only, like the local copy: drawn the
                       same way so it is not mistaken for a setting that
                       follows the account. Not on a phone, where the
                       model does not run. -->
                  <div v-if="autoTitleSupported" data-test="auto-title" class="border border-dashed border-gray-300 dark:border-zinc-700 rounded-sm p-6 bg-gray-50/40 dark:bg-zinc-800/20">
                    <div class="flex items-start justify-between gap-6">
                      <div class="min-w-0">
                        <div class="flex items-center gap-2 flex-wrap">
                          <h4 class="text-sm font-bold text-gray-900 dark:text-zinc-100">Name untitled tasks</h4>
                          <span class="text-[9px] font-black uppercase tracking-widest text-gray-500 dark:text-zinc-400 border border-gray-300 dark:border-zinc-600 rounded-sm px-1.5 py-0.5">This device only</span>
                        </div>
                        <p class="text-[11px] text-gray-600 dark:text-zinc-400 mt-1.5 font-medium leading-relaxed">
                          A task you create here without a title is named from its description by the local AI model, in the background.
                        </p>
                      </div>
                      <ToggleSwitch :model-value="autoTitleOn" @update:model-value="toggleAutoTitle" aria-label="Name untitled tasks" class="mt-1" />
                    </div>
                  </div>

                  <fieldset :disabled="isFork" data-test="send-delay" class="space-y-2 pt-4 border-t border-gray-100 dark:border-zinc-800/50 disabled:opacity-60">
                    <legend :class="LABEL">Message Send Delay</legend>
                    <div class="flex flex-wrap gap-1.5 mt-1">
                      <label v-for="opt in INPUT_SEND_DELAY_OPTIONS" :key="opt.value"
                             class="flex items-center gap-1.5 px-2.5 py-1.5 rounded-sm border cursor-pointer transition-colors text-[11px] font-semibold"
                             :class="form.inputSendDelaySeconds === opt.value
                               ? 'border-gray-900 dark:border-white bg-gray-50 dark:bg-zinc-800 text-gray-900 dark:text-white'
                               : 'border-gray-200 dark:border-zinc-700 text-gray-600 dark:text-zinc-400 hover:border-gray-300 dark:hover:border-zinc-600'">
                        <input type="radio" name="inputSendDelaySeconds" :value="opt.value"
                               :checked="form.inputSendDelaySeconds === opt.value"
                               @change="form.inputSendDelaySeconds = opt.value"
                               class="sr-only" />
                        <span class="w-3 h-3 rounded-full border flex items-center justify-center shrink-0"
                              :class="form.inputSendDelaySeconds === opt.value ? 'border-gray-900 dark:border-white' : 'border-gray-300 dark:border-zinc-600'">
                          <span v-if="form.inputSendDelaySeconds === opt.value" class="w-1.5 h-1.5 rounded-full bg-gray-900 dark:bg-white"></span>
                        </span>
                        {{ opt.label }}
                      </label>
                    </div>
                    <p :class="HELP">Hold sent messages for a countdown before delivery, with a chance to cancel.</p>
                    <FieldClash v-if="clashes.includes('inputSendDelaySeconds')" id="clash-inputSendDelaySeconds" data-test="conflict-inputSendDelaySeconds"
                                :saved="delayLabel(edits.saved('inputSendDelaySeconds'))" :mine="delayLabel(form.inputSendDelaySeconds)"
                                @keep-mine="edits.keepMine('inputSendDelaySeconds')" @use-saved="edits.useSaved('inputSendDelaySeconds')" />
                  </fieldset>
                </div>

                <!-- Local Storage -->
                <div v-if="activeTab === 'storage'" class="space-y-8 animate-in fade-in slide-in-from-bottom-2 duration-300">
                  <!-- Local data.
                       Drawn apart from every other tab's settings on purpose:
                       those follow the account, and this one does not. A
                       toggle that looks like theirs would be flipped here and
                       expected to take effect on another machine. -->
                  <div data-test="local-storage" class="border border-dashed border-gray-300 dark:border-zinc-700 rounded-sm p-6 space-y-4 bg-gray-50/40 dark:bg-zinc-800/20">
                    <div class="flex items-start justify-between gap-6">
                      <div class="min-w-0">
                        <div class="flex items-center gap-2 flex-wrap">
                          <h4 class="text-sm font-bold text-gray-900 dark:text-zinc-100">Keep a copy on this device</h4>
                          <span class="text-[9px] font-black uppercase tracking-widest text-gray-500 dark:text-zinc-400 border border-gray-300 dark:border-zinc-600 rounded-sm px-1.5 py-0.5">This device only</span>
                        </div>
                        <p class="text-[11px] text-gray-600 dark:text-zinc-400 mt-1.5 font-medium leading-relaxed">
                          Tasks you open are kept locally so lists appear instantly and you can search their titles and descriptions without a connection.
                          <span class="block mt-1 text-gray-500 dark:text-zinc-500">This choice is not shared with your other devices, and the server is always what an open task shows.</span>
                        </p>
                      </div>
                      <ToggleSwitch :model-value="localCacheOn" @update:model-value="toggleLocalCache" aria-label="Keep a copy on this device" class="mt-1" />
                    </div>

                    <!-- Retention. Only meaningful while something is being
                         kept, so it follows the switch rather than sitting
                         beside it. -->
                    <div v-if="localCacheOn" class="pt-3 border-t border-gray-200 dark:border-zinc-700/60">
                      <p id="keepTasksFor" :class="['mb-2', LABEL]">Keep tasks for</p>
                      <SegmentedControl :model-value="retentionDays" :options="retentionChoices" aria-labelledby="keepTasksFor"
                                        @update:model-value="changeRetention" />
                      <p class="text-[11px] text-gray-500 dark:text-zinc-400 mt-2 font-medium">
                        Counted from the last time you opened a task, not from when it was written — so anything you keep coming back to stays.
                      </p>
                    </div>

                    <div class="flex items-center justify-between gap-4 pt-3 border-t border-gray-200 dark:border-zinc-700/60">
                      <p class="text-[11px] text-gray-500 dark:text-zinc-400 font-medium">
                        <span v-if="localUsageLabel">This browser is storing <span class="font-bold text-gray-900 dark:text-zinc-100">{{ localUsageLabel }}</span> across all workspaces.</span>
                        <span v-else>Your browser does not report how much it is storing.</span>
                      </p>
                      <button type="button" @click="clearLocalData()" :disabled="isClearingLocal"
                              :class="['shrink-0 whitespace-nowrap', SECONDARY_BUTTON]">
                        {{ isClearingLocal ? 'Clearing' : 'Clear this workspace' }}
                      </button>
                    </div>
                  </div>
                </div>

                <!-- Automations -->
                <fieldset v-if="activeTab === 'automations'" :disabled="isFork" data-test="automations" class="space-y-8 animate-in fade-in slide-in-from-bottom-2 duration-300 disabled:opacity-60">
                  <div class="space-y-4">
                    <div class="flex items-center justify-between">
                      <h3 class="text-[10px] font-bold text-gray-400 dark:text-zinc-500 uppercase tracking-widest ml-1">Auto-Allow List</h3>
                      <span class="text-[9px] font-bold text-gray-400 bg-gray-100 dark:bg-zinc-800 px-2 py-0.5 rounded border border-gray-200 dark:border-zinc-700 uppercase">{{ form.autoAllowedTools.length }} Active</span>
                    </div>
                    
                    <p class="text-[11px] text-gray-500 dark:text-zinc-400 leading-relaxed px-1 font-medium">
                      These tools will execute autonomously without requiring manual confirmation. Trusted tools speed up execution significantly.
                    </p>

                    <div v-if="form.autoAllowedTools.length > 0" class="grid grid-cols-1 gap-2 mt-4">
                      <div v-for="tool in form.autoAllowedTools" :key="tool" class="flex items-center justify-between p-4 bg-gray-50 dark:bg-zinc-800/50 rounded-sm border border-gray-100 dark:border-zinc-800 group hover:border-gray-900 dark:hover:border-white transition-all shadow-sm">
                        <div class="flex items-center gap-4">
                          <div class="p-2 bg-white dark:bg-zinc-800 rounded-sm shadow-sm border border-gray-100 dark:border-zinc-700">
                            <svg class="w-4 h-4 text-black dark:text-white" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path d="M13 10V3L4 14h7v7l9-11h-7z" /></svg>
                          </div>
                          <div class="flex flex-col gap-0.5">
                            <span class="text-[9px] font-bold text-gray-400 dark:text-zinc-500 uppercase tracking-widest">{{ getToolName(tool) }}</span>
                            <span class="text-xs font-bold text-gray-800 dark:text-zinc-200 font-mono">{{ getShellPattern(tool) }}</span>
                          </div>
                        </div>
                        <button type="button" @click="form.autoAllowedTools = form.autoAllowedTools.filter(t => t !== tool)" class="text-gray-300 hover:text-red-500 transition-colors p-2">
                          <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path d="M19 7l-.867 12.142A2 2 0 0116.138 21H7.862a2 2 0 01-1.995-1.858L5 7m5 4v6m4-6v6m1-10V4a1 1 0 00-1-1h-4a1 1 0 00-1 1v3M4 7h16" /></svg>
                        </button>
                      </div>
                    </div>
                    <div v-else class="py-16 border-2 border-dashed border-gray-100 dark:border-zinc-800 rounded-sm flex flex-col items-center justify-center text-center px-8 bg-gray-50/30 dark:bg-zinc-900/30">
                      <div class="w-12 h-12 rounded-full bg-white dark:bg-zinc-800 flex items-center justify-center mb-4 border border-gray-100 dark:border-zinc-700 shadow-sm">
                        <svg class="w-6 h-6 text-gray-200 dark:text-zinc-700" fill="none" viewBox="0 0 24 24" stroke="currentColor"><path d="M12 15v2m-6 4h12a2 2 0 002-2v-6a2 2 0 00-2-2H6a2 2 0 00-2 2v6a2 2 0 002 2zm10-10V7a4 4 0 00-8 0v4h8z" /></svg>
                      </div>
                      <p class="text-[10px] font-bold text-gray-400 dark:text-zinc-600 uppercase tracking-widest">No tools auto-approved</p>
                      <p class="text-[11px] text-gray-500 dark:text-zinc-500 mt-2 font-medium">Tools appear here when you select 'Allow All' during a task execution.</p>
                    </div>
                  </div>

                  <!-- YOLO Mode -->
                  <div class="pt-8 border-t border-gray-100 dark:border-zinc-800">
                    <label class="flex items-center justify-between p-6 bg-red-50/30 dark:bg-red-500/5 rounded-sm cursor-pointer hover:bg-red-50/50 dark:hover:bg-red-500/10 transition-all border border-red-100 dark:border-red-900/20">
                      <div class="flex items-center gap-4">
                        <div class="p-2.5 bg-white dark:bg-zinc-900 rounded-sm shadow-sm border border-red-100 dark:border-red-900/30 text-red-500">
                          <svg class="w-5 h-5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path d="M13 10V3L4 14h7v7l9-11h-7z" /></svg>
                        </div>
                        <div class="flex flex-col">
                          <span class="text-xs font-bold text-gray-900 dark:text-zinc-100">YOLO Mode (Execute All)</span>
                          <span class="text-[10px] text-red-600 dark:text-red-400 font-bold mt-0.5 uppercase tracking-tight">Warning: Agent will not ask for permission</span>
                        </div>
                      </div>
                      <ToggleSwitch v-model="form.allowAllCommands" />
                    </label>
                  </div>

                  <!-- Clear context before each task -->
                  <div class="pt-8 border-t border-gray-100 dark:border-zinc-800">
                    <label class="flex items-center justify-between p-6 bg-gray-50 dark:bg-zinc-800/50 rounded-sm cursor-pointer hover:bg-gray-100 dark:hover:bg-zinc-800 transition-all border border-gray-100 dark:border-zinc-700">
                      <div class="flex items-center gap-4">
                        <div class="p-2.5 bg-white dark:bg-zinc-900 rounded-sm shadow-sm border border-gray-100 dark:border-zinc-700 text-gray-600 dark:text-zinc-300">
                          <svg class="w-5 h-5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M8 20H20" /><path stroke-linecap="round" stroke-linejoin="round" d="M14.5 4.5l5 5a1.5 1.5 0 010 2.12l-7.4 7.4a1.5 1.5 0 01-2.12 0l-5-5a1.5 1.5 0 010-2.12l7.4-7.4a1.5 1.5 0 012.12 0z" /><path stroke-linecap="round" stroke-linejoin="round" d="M8 9l7 7" /></svg>
                        </div>
                        <div class="flex flex-col">
                          <span class="text-xs font-bold text-gray-900 dark:text-zinc-100">Clear context before each task</span>
                          <!-- Says what it does and when it does nothing. The
                               second half matters: the setting is accepted in
                               any workspace, but only acts where there is a
                               Claude Code terminal to type into. -->
                          <span class="text-[10px] text-gray-500 dark:text-zinc-400 mt-0.5 leading-relaxed">
                            New tasks start with this on. Before handing a task over, AgentRQ sends
                            <span class="font-mono text-gray-700 dark:text-zinc-200">/clear</span> to the agent's terminal, so it
                            reads the task without the previous one still in its context. Ignored when this
                            workspace has no running Claude Code session.
                          </span>
                        </div>
                      </div>
                      <ToggleSwitch v-model="form.clearContextDefault" />
                    </label>
                  </div>
                </fieldset>

                <!-- Notifications -->
                <div v-if="activeTab === 'notifications'" class="space-y-8 animate-in fade-in slide-in-from-bottom-2 duration-300">
                   <fieldset :disabled="isFork" data-test="event-triggers" class="space-y-4 disabled:opacity-60">
                      <h3 class="text-[10px] font-bold text-gray-400 dark:text-zinc-500 uppercase tracking-widest ml-1">Event Triggers</h3>
                      <div class="grid grid-cols-1 gap-2">
                        <label v-for="evt in eventTypes" :key="evt.key" class="flex items-center justify-between p-4 bg-gray-50 dark:bg-zinc-800/50 rounded-sm cursor-pointer hover:bg-gray-100 dark:hover:bg-zinc-800 transition-all border border-transparent hover:border-gray-200 dark:hover:border-zinc-700 shadow-sm">
                          <div class="flex items-center gap-4">
                            <div class="p-2 bg-white dark:bg-zinc-800 rounded-sm shadow-sm border border-gray-100 dark:border-zinc-700">
                              <svg v-html="evt.icon" class="w-4 h-4 text-black dark:text-white" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"></svg>
                            </div>
                            <span class="text-xs font-bold text-gray-700 dark:text-zinc-200">{{ evt.label }}</span>
                          </div>
                          <ToggleSwitch v-model="form.notificationSettings[evt.key]" />
                        </label>
                      </div>
                   </fieldset>

                   <div class="pt-8 border-t border-gray-100 dark:border-zinc-800">
                      <h3 class="text-[10px] font-bold text-gray-400 dark:text-zinc-500 uppercase tracking-widest ml-1 mb-4">Delivery Channels</h3>
                      <div class="flex flex-wrap gap-3">
                        <label class="flex items-center gap-3 px-4 py-2.5 rounded-sm cursor-pointer transition-all shadow-sm border"
                               :class="form.notificationSettings.channels.includes('email') ? 'bg-indigo-50 dark:bg-indigo-500/10 border-indigo-100 dark:border-indigo-500/20 hover:bg-indigo-100 dark:hover:bg-indigo-500/20' : 'bg-gray-50 dark:bg-zinc-800 border-gray-200 dark:border-zinc-700 hover:bg-gray-100 dark:hover:bg-zinc-700'">
                          <input type="checkbox" :disabled="isFork"
                                 :checked="form.notificationSettings.channels.includes('email')"
                                 @change="e => { const ch = form.notificationSettings.channels; e.target.checked ? ch.push('email') : form.notificationSettings.channels = ch.filter(c => c !== 'email') }"
                                 class="accent-indigo-600 w-4 h-4" />
                          <span class="text-[10px] font-bold uppercase tracking-widest"
                                :class="form.notificationSettings.channels.includes('email') ? 'text-indigo-700 dark:text-indigo-400' : 'text-gray-500 dark:text-zinc-400'">Email Delivery</span>
                        </label>
                        <button type="button" @click="activeTab = 'slack'"
                                class="flex items-center gap-3 px-4 py-2.5 rounded-sm transition-all group shadow-sm border text-left"
                                :class="slackConfig && slackConfig.installed ? 'bg-green-50 dark:bg-green-500/10 border-green-100 dark:border-green-500/20 hover:bg-green-100' : 'bg-gray-50 dark:bg-zinc-800 border-gray-200 dark:border-zinc-700 hover:bg-gray-100'">
                           <span class="text-[10px] font-bold uppercase tracking-widest" :class="slackConfig && slackConfig.installed ? 'text-green-700 dark:text-green-400' : 'text-gray-600 dark:text-zinc-400'">
                             {{ slackConfig && slackConfig.installed ? 'Slack Active' : 'Setup Slack' }}
                           </span>
                        </button>
                        <button v-if="isPushAvailable" type="button" @click="togglePush" :disabled="isPushLoading"
                                class="flex items-center gap-3 px-4 py-2.5 rounded-sm transition-all shadow-sm border text-left"
                                :class="isPushSubscribed ? 'bg-violet-50 dark:bg-violet-500/10 border-violet-100 dark:border-violet-500/20 hover:bg-violet-100' : 'bg-gray-50 dark:bg-zinc-800 border-gray-200 dark:border-zinc-700 hover:bg-gray-100'">
                          <svg class="w-3.5 h-3.5 shrink-0" :class="isPushSubscribed ? 'text-violet-600 dark:text-violet-400' : 'text-gray-400 dark:text-zinc-500'" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2">
                            <path stroke-linecap="round" stroke-linejoin="round" d="M15 17h5l-1.405-1.405A2.032 2.032 0 0118 14.158V11a6.002 6.002 0 00-4-5.659V5a2 2 0 10-4 0v.341C7.67 6.165 6 8.388 6 11v3.159c0 .538-.214 1.055-.595 1.436L4 17h5m6 0v1a3 3 0 11-6 0v-1m6 0H9" />
                          </svg>
                          <span class="text-[10px] font-bold uppercase tracking-widest" :class="isPushSubscribed ? 'text-violet-700 dark:text-violet-400' : 'text-gray-600 dark:text-zinc-400'">
                            {{ isPushLoading ? '...' : isPushSubscribed ? 'Push Active' : 'Enable Push' }}
                          </span>
                        </button>
                        <p v-else-if="pushNeedsHomeScreen" data-test="push-home-screen" class="text-xs text-gray-500 dark:text-zinc-400 self-center">
                          On iPhone and iPad, push needs the app on your Home Screen: tap Share, then Add to Home Screen, and open AgentRQ from there.
                        </p>
                        <!--
                          Desktop only. Web Push does not reach the desktop app, so it
                          raises native notifications from the event stream instead; this is the
                          switch for that, per workspace.
                        -->
                        <button v-if="isDesktopAlertsAvailable" type="button" @click="toggleDesktopAlerts" :disabled="isDesktopAlertsLoading"
                                class="flex items-center gap-3 px-4 py-2.5 rounded-sm transition-all shadow-sm border text-left"
                                :class="isDesktopAlertsEnabled ? 'bg-violet-50 dark:bg-violet-500/10 border-violet-100 dark:border-violet-500/20 hover:bg-violet-100' : 'bg-gray-50 dark:bg-zinc-800 border-gray-200 dark:border-zinc-700 hover:bg-gray-100'">
                          <svg class="w-3.5 h-3.5 shrink-0" :class="isDesktopAlertsEnabled ? 'text-violet-600 dark:text-violet-400' : 'text-gray-400 dark:text-zinc-500'" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2">
                            <path stroke-linecap="round" stroke-linejoin="round" d="M9.75 17L9 20l-1 1h8l-1-1-.75-3M3 13h18M5 17h14a2 2 0 002-2V5a2 2 0 00-2-2H5a2 2 0 00-2 2v10a2 2 0 002 2z" />
                          </svg>
                          <span class="text-[10px] font-bold uppercase tracking-widest" :class="isDesktopAlertsEnabled ? 'text-violet-700 dark:text-violet-400' : 'text-gray-600 dark:text-zinc-400'">
                            {{ isDesktopAlertsLoading ? '...' : isDesktopAlertsEnabled ? 'Desktop Alerts On' : 'Desktop Alerts Off' }}
                          </span>
                        </button>
                      </div>
                   </div>

                   <div class="pt-8 border-t border-gray-100 dark:border-zinc-800">
                      <ToastSilence :workspace-id="workspaceId" />
                   </div>
                </div>

                <!-- Memories: memory.md, following its links in place. -->
                <WorkspaceMemoryPage v-if="activeTab === 'memories'" :workspace-id="workspaceId" />

                <!-- Presets: messages the composer puts in place of #name. -->
                <WorkspacePresetsPanel v-if="activeTab === 'presets'" :workspace-id="workspaceId" />

                <!-- Skills: playbooks agents load, with their own panel, and one
                     skill's page in its place when the route names one. -->
                <SkillPage v-if="activeTab === 'skills' && skillName" :workspace-id="workspaceId" :name="skillName" />
                <SkillsPanel v-else-if="activeTab === 'skills'" :workspace-id="workspaceId" />

                <!-- Git Sync: skills and memory pushed to a branch of the owner's repository. -->
                <WorkspaceGitSync v-if="activeTab === 'git' && canGitSync" :workspace-id="workspaceId" />

                <!-- Slack Integration -->
                <div v-if="activeTab === 'slack'" class="space-y-8 animate-in fade-in slide-in-from-bottom-2 duration-300">
                  <div class="space-y-6">
                    <div class="flex items-center gap-4">
                      <div class="p-2.5 bg-gray-50 dark:bg-zinc-800 rounded-sm border border-gray-100 dark:border-zinc-700/50 shadow-sm flex items-center justify-center shrink-0">
                        <svg class="w-8 h-8 shrink-0" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 127 127" fill="currentColor">
                          <path d="M27.2 80c0 7.3-5.9 13.2-13.2 13.2C6.7 93.2.8 87.3.8 80c0-7.3 5.9-13.2 13.2-13.2h13.2V80zm6.6 0c0-7.3 5.9-13.2 13.2-13.2 7.3 0 13.2 5.9 13.2 13.2v33c0 7.3-5.9 13.2-13.2 13.2-7.3 0-13.2-5.9-13.2-13.2V80zM47 27.2c-7.3 0-13.2-5.9-13.2-13.2C33.8 6.7 39.7.8 47 .8c7.3 0 13.2 5.9 13.2 13.2V27.2H47zm0 6.6c7.3 0 13.2 5.9 13.2 13.2 0 7.3-5.9 13.2-13.2 13.2H14c-7.3 0-13.2-5.9-13.2-13.2 0-7.3 5.9-13.2 13.2-13.2h33zM99.8 47c0-7.3 5.9-13.2 13.2-13.2 7.3 0 13.2 5.9 13.2 13.2 0 7.3-5.9 13.2-13.2 13.2H99.8V47zm-6.6 0c0 7.3-5.9 13.2-13.2 13.2-7.3 0-13.2-5.9-13.2-13.2V14c0-7.3 5.9-13.2 13.2-13.2 7.3 0 13.2 5.9 13.2 13.2v33zM80 99.8c7.3 0 13.2 5.9 13.2 13.2 0 7.3-5.9 13.2-13.2 13.2-7.3 0-13.2-5.9-13.2-13.2V99.8H80zm0-6.6c-7.3 0-13.2-5.9-13.2-13.2 0-7.3 5.9-13.2 13.2-13.2h33c7.3 0 13.2 5.9 13.2 13.2 0 7.3-5.9 13.2-13.2 13.2H80z"/>
                        </svg>
                      </div>
                      <div>
                        <h3 class="text-base font-bold text-gray-900 dark:text-zinc-100">Slack Connection</h3>
                        <p class="text-[11px] text-gray-500 dark:text-zinc-400 font-medium">Provision or assign a dedicated channel to sync conversations with your agent.</p>
                      </div>
                    </div>

                    <!-- Connection Status Banner -->
                    <div class="p-6 border rounded-sm flex flex-wrap items-center justify-between gap-6 shadow-sm"
                         :class="slackConfig && slackConfig.installed ? 'border-green-100 bg-green-50/20 dark:border-green-900/30 dark:bg-green-950/10' : 'border-gray-200 bg-gray-50/50 dark:border-zinc-800 dark:bg-zinc-900/30'">
                      <div class="flex items-center gap-3">
                        <div class="w-2.5 h-2.5 rounded-full animate-pulse" :class="slackConfig && slackConfig.installed ? 'bg-green-500' : 'bg-gray-400'"></div>
                        <span class="text-xs font-bold uppercase tracking-wider" :class="slackConfig && slackConfig.installed ? 'text-green-800 dark:text-green-400' : 'text-gray-500 dark:text-zinc-400'">
                          {{ slackConfig && slackConfig.installed ? 'Linked to Slack' : 'Slack Not Connected' }}
                        </span>
                      </div>
                      <div v-if="slackConfig && slackConfig.installed" class="flex w-full flex-col gap-2 sm:w-auto sm:flex-row sm:items-center">
                        <!-- Connecting again keeps the channel, and allows what the app has asked for since. -->
                        <a v-if="decodeURIComponent(slackConfig.authUrl).includes('files:read')" :href="slackConfig.authUrl" data-test="slack-connect-again" @click.exact.prevent="connectSlack({ files: true })"
                           :class="['whitespace-nowrap text-center', SECONDARY_BUTTON]">
                          Add to Slack again
                        </a>
                        <button type="button" @click="handleUnlinkSlack" :disabled="linkingSlack"
                                :class="['whitespace-nowrap', QUIET_DANGER_BUTTON]">
                          {{ linkingSlack ? 'Unlinking...' : 'Disconnect Channel' }}
                        </button>
                      </div>
                    </div>

                    <!-- Details of active connection -->
                    <div v-if="slackConfig && slackConfig.installed" class="space-y-4 bg-gray-50 dark:bg-zinc-800/50 p-6 rounded-sm border border-gray-200 dark:border-zinc-800">
                      <div class="grid grid-cols-1 md:grid-cols-3 gap-6">
                        <div class="flex flex-col gap-1">
                          <span class="text-[9px] font-bold text-gray-400 dark:text-zinc-500 uppercase tracking-widest">Slack Channel</span>
                          <span class="text-xs font-bold text-gray-800 dark:text-zinc-200 font-mono">#{{ slackConfig.channelName }}</span>
                        </div>
                        <div class="flex flex-col gap-1">
                          <span class="text-[9px] font-bold text-gray-400 dark:text-zinc-500 uppercase tracking-widest">Channel ID</span>
                          <span class="text-xs font-bold text-gray-800 dark:text-zinc-200 font-mono">{{ slackConfig.channelId }}</span>
                        </div>
                        <div class="flex flex-col gap-1">
                          <span class="text-[9px] font-bold text-gray-400 dark:text-zinc-500 uppercase tracking-widest">Provision Type</span>
                          <span class="text-xs font-bold text-gray-800 dark:text-zinc-200 uppercase tracking-wide">
                            {{ slackConfig.autoCreated ? 'Auto-Created Private Channel' : 'Manually Linked Channel' }}
                          </span>
                        </div>
                      </div>
                    </div>

                    <!-- Slack Integration Disabled State -->
                    <div v-else-if="slackConfig && !slackConfig.enabled" class="bg-gray-50 dark:bg-zinc-800/30 border border-gray-100 dark:border-zinc-800 rounded-sm p-8 text-center space-y-4">
                      <div class="inline-flex p-3 bg-gray-100 dark:bg-zinc-800 rounded-full text-gray-400 dark:text-zinc-500">
                        <svg class="w-8 h-8 opacity-40" fill="currentColor" viewBox="0 0 127 127">
                          <path d="M27.2 80c0 7.3-5.9 13.2-13.2 13.2C6.7 93.2.8 87.3.8 80c0-7.3 5.9-13.2 13.2-13.2h13.2V80zm6.6 0c0-7.3 5.9-13.2 13.2-13.2 7.3 0 13.2 5.9 13.2 13.2v33c0 7.3-5.9 13.2-13.2 13.2-7.3 0-13.2-5.9-13.2-13.2V80zM47 27.2c-7.3 0-13.2-5.9-13.2-13.2C33.8 6.7 39.7.8 47 .8c7.3 0 13.2 5.9 13.2 13.2V27.2H47zm0 6.6c7.3 0 13.2 5.9 13.2 13.2 0 7.3-5.9 13.2-13.2 13.2H14c-7.3 0-13.2-5.9-13.2-13.2 0-7.3 5.9-13.2 13.2-13.2h33zM99.8 47c0-7.3 5.9-13.2 13.2-13.2 7.3 0 13.2 5.9 13.2 13.2 0 7.3-5.9 13.2-13.2 13.2H99.8V47zm-6.6 0c0 7.3-5.9 13.2-13.2 13.2-7.3 0-13.2-5.9-13.2-13.2V14c0-7.3 5.9-13.2 13.2-13.2 7.3 0 13.2 5.9 13.2 13.2v33zM80 99.8c7.3 0 13.2 5.9 13.2 13.2 0 7.3-5.9 13.2-13.2 13.2-7.3 0-13.2-5.9-13.2-13.2V99.8H80zm0-6.6c-7.3 0-13.2-5.9-13.2-13.2 0-7.3 5.9-13.2 13.2-13.2h33c7.3 0 13.2 5.9 13.2 13.2 0 7.3-5.9 13.2-13.2 13.2H80z"/>
                        </svg>
                      </div>
                      <div class="space-y-2">
                        <h4 class="text-xs font-bold text-gray-900 dark:text-zinc-100 uppercase tracking-wider">Slack Integration Disabled</h4>
                        <p class="text-xs text-gray-500 dark:text-zinc-400 font-medium max-w-md mx-auto leading-relaxed">
                          To enable Slack integration for your environment, please set the environment variable <code class="px-1.5 py-0.5 bg-gray-100 dark:bg-zinc-800 rounded-sm font-mono text-[11px] text-gray-700 dark:text-zinc-300">AGENTRQ_SLACK_ENABLED=true</code> in your backend environment configuration and restart the server.
                        </p>
                      </div>
                    </div>

                    <!-- Connect form (only visible if enabled and not installed) -->
                    <div v-else-if="slackConfig && slackConfig.enabled" class="space-y-6">
                      <!-- Premium Setup Card -->
                      <div class="bg-gray-50 dark:bg-zinc-800/30 border border-gray-100 dark:border-zinc-800 rounded-sm p-8 flex flex-col md:flex-row items-start md:items-center justify-between gap-8">
                        <div class="space-y-2 max-w-xl">
                          <h4 class="text-xs font-bold text-gray-900 dark:text-zinc-100 uppercase tracking-wider">Dynamic Workspace Authorization</h4>
                          <p class="text-xs text-gray-500 dark:text-zinc-400 font-medium leading-relaxed">
                            Authorizing AgentRQ securely connects the AI agent to your Slack workspace. It will automatically provision a secure, private discussion channel and join it to sync task logs and permission approvals.
                          </p>
                        </div>
                        
                        <div class="shrink-0">
                          <a :href="slackConfig.authUrl" data-test="slack-connect" @click.exact.prevent="connectSlack()"
                             class="inline-flex items-center gap-3 px-6 py-3 bg-[#4A154B] hover:bg-[#3B113B] text-white rounded-sm font-bold text-xs uppercase tracking-widest transition-all transform active:scale-95">
                            <svg class="w-4 h-4 shrink-0" fill="currentColor" viewBox="0 0 127 127">
                              <path d="M27.2 80c0 7.3-5.9 13.2-13.2 13.2C6.7 93.2.8 87.3.8 80c0-7.3 5.9-13.2 13.2-13.2h13.2V80zm6.6 0c0-7.3 5.9-13.2 13.2-13.2 7.3 0 13.2 5.9 13.2 13.2v33c0 7.3-5.9 13.2-13.2 13.2-7.3 0-13.2-5.9-13.2-13.2V80zM47 27.2c-7.3 0-13.2-5.9-13.2-13.2C33.8 6.7 39.7.8 47 .8c7.3 0 13.2 5.9 13.2 13.2V27.2H47zm0 6.6c7.3 0 13.2 5.9 13.2 13.2 0 7.3-5.9 13.2-13.2 13.2H14c-7.3 0-13.2-5.9-13.2-13.2 0-7.3 5.9-13.2 13.2-13.2h33zM99.8 47c0-7.3 5.9-13.2 13.2-13.2 7.3 0 13.2 5.9 13.2 13.2 0 7.3-5.9 13.2-13.2 13.2H99.8V47zm-6.6 0c0 7.3-5.9 13.2-13.2 13.2-7.3 0-13.2-5.9-13.2-13.2V14c0-7.3 5.9-13.2 13.2-13.2 7.3 0 13.2 5.9 13.2 13.2v33zM80 99.8c7.3 0 13.2 5.9 13.2 13.2 0 7.3-5.9 13.2-13.2 13.2-7.3 0-13.2-5.9-13.2-13.2V99.8H80zm0-6.6c-7.3 0-13.2-5.9-13.2-13.2 0-7.3 5.9-13.2 13.2-13.2h33c7.3 0 13.2 5.9 13.2 13.2 0 7.3-5.9 13.2-13.2 13.2H80z"/>
                            </svg>
                            Add to Slack
                          </a>
                        </div>
                      </div>

                      <!-- Collapsible Manual Fallback -->
                      <div class="border border-gray-100 dark:border-zinc-800 rounded-sm">
                        <button type="button" @click="showManualForm = !showManualForm"
                                class="w-full flex items-center justify-between px-6 py-4 bg-gray-50/50 dark:bg-zinc-800/10 hover:bg-gray-50 dark:hover:bg-zinc-800/20 transition-all text-xs font-bold text-gray-600 dark:text-zinc-400 uppercase tracking-widest text-left">
                          <span>Advanced Option: Link Slack Channel Manually</span>
                          <svg class="w-4 h-4 transition-transform duration-200" :class="{ 'rotate-180': showManualForm }" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2">
                            <path stroke-linecap="round" stroke-linejoin="round" d="M19 9l-7 7-7-7" />
                          </svg>
                        </button>
                        
                        <div v-show="showManualForm" class="p-6 border-t border-gray-100 dark:border-zinc-800 space-y-6">
                          <div class="p-4 bg-amber-50/30 dark:bg-amber-500/5 border border-amber-200/50 dark:border-amber-900/20 rounded-sm text-amber-800 dark:text-amber-400 text-[11px] font-semibold leading-relaxed">
                            ⚠️ Note: To link an existing channel manually, the Slack app must first be authorized. Please click "Add to Slack" above to install the app.
                          </div>
                          
                          <div class="grid grid-cols-1 md:grid-cols-2 gap-6">
                            <div class="space-y-2">
                              <label for="slackChannelId" :class="LABEL">Channel ID</label>
                              <input id="slackChannelId" v-model="slackForm.channelId" type="text" placeholder="e.g. C08AB7C89DE"
                                     :class="FIELD" />
                            </div>
                            <div class="space-y-2">
                              <label for="slackChannelName" :class="LABEL">Channel Name</label>
                              <input id="slackChannelName" v-model="slackForm.channelName" type="text" placeholder="e.g. agentrq-general"
                                     :class="FIELD" />
                            </div>
                          </div>

                          <div class="flex justify-end">
                            <button type="button" @click="handleLinkSlack" :disabled="linkingSlack"
                                    :class="PRIMARY_BUTTON">
                              <svg v-if="linkingSlack" class="w-3.5 h-3.5 animate-spin" viewBox="0 0 24 24" fill="none" stroke="currentColor"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="3" d="M4 12a8 8 0 018-8v8H4z" /></svg>
                              Link Slack Channel
                            </button>
                          </div>
                        </div>
                      </div>
                    </div>
                  </div>
                </div>

                <!-- Danger Zone -->
                <div v-if="activeTab === 'danger'" class="space-y-8 animate-in fade-in slide-in-from-bottom-2 duration-300">
                  <!-- A fork has no Archive and no Purge: merging it back is
                       the only way out, so its tasks are never lost with it. -->
                  <div v-if="isFork" class="space-y-4">
                    <div data-test="merge-card" class="p-6 border border-gray-200 dark:border-zinc-700 bg-gray-50/50 dark:bg-zinc-800/30 rounded-sm flex flex-col md:flex-row md:items-center justify-between gap-6 shadow-sm">
                      <div class="flex-1 min-w-0">
                        <h4 class="text-sm font-bold text-gray-900 dark:text-zinc-100 break-words">Merge into {{ forkParentName }}</h4>
                        <p class="text-[11px] text-gray-600 dark:text-zinc-400 mt-1 font-medium">Stops this fork's agent, moves every task back to {{ forkParentName }} with its whole thread, and removes the fork. Its folder is left as it is, unless you choose to delete it.</p>
                        <p v-if="mergeBlocked" data-test="merge-blocked" class="text-[11px] text-amber-700 dark:text-amber-400 mt-2 font-semibold">Not yet: {{ mergeBlocked }}.</p>
                      </div>
                      <button type="button" @click="forkActions.startMerge(forkListEntry)" :disabled="!!mergeBlocked"
                              :class="['whitespace-nowrap', PRIMARY_BUTTON]">
                        Merge Fork
                      </button>
                    </div>
                  </div>
                  <div v-else class="space-y-4">
                    <p v-if="forkCount > 0" data-test="has-forks" class="text-[11px] text-gray-600 dark:text-zinc-400 font-medium px-1">
                      This workspace has {{ forkCount === 1 ? '1 fork' : `${forkCount} forks` }}. Merge {{ forkCount === 1 ? 'it' : 'them' }} back before archiving or purging it.
                    </p>
                    <div class="p-6 border border-red-100 dark:border-red-900/30 bg-red-50/30 dark:bg-red-500/5 rounded-sm flex flex-col md:flex-row md:items-center justify-between gap-6 shadow-sm">
                      <div class="flex-1">
                        <h4 class="text-sm font-bold text-gray-900 dark:text-zinc-100">{{ workspace?.archivedAt ? 'Restore Workspace' : 'Archive Workspace' }}</h4>
                        <p class="text-[11px] text-gray-600 dark:text-zinc-400 mt-1 font-medium">{{ workspace?.archivedAt ? 'Bring this workspace back to active status.' : 'Make this workspace read-only. Connections will be paused.' }}</p>
                      </div>
                      <button type="button" @click="handleArchiveToggle" :class="['whitespace-nowrap', SECONDARY_BUTTON]">
                        {{ workspace?.archivedAt ? 'Unarchive' : 'Archive Workspace' }}
                      </button>
                    </div>

                    <div class="p-6 border border-red-200 dark:border-red-900/50 bg-red-50 dark:bg-red-900/10 rounded-sm flex flex-col md:flex-row md:items-center justify-between gap-6 shadow-sm">
                      <div class="flex-1">
                        <h4 class="text-sm font-bold text-red-600 dark:text-red-500">Purge Workspace</h4>
                        <p class="text-[11px] text-gray-600 dark:text-zinc-400 mt-1 font-medium">Permanently delete this workspace and all its history. This action is irreversible.</p>
                      </div>
                      <button type="button" @click="handleDelete" :class="['whitespace-nowrap', DANGER_BUTTON]">
                        Purge Permanent
                      </button>
                    </div>
                  </div>
                  <!-- The MCP token is bound to the workspace id and nothing
                       else, so a new id is what revokes a leaked one. -->
                  <div data-test="reset-id-card" class="p-6 border border-red-100 dark:border-red-900/30 bg-red-50/30 dark:bg-red-500/5 rounded-sm flex flex-col md:flex-row md:items-center justify-between gap-6 shadow-sm">
                    <div class="flex-1">
                      <h4 class="text-sm font-bold text-gray-900 dark:text-zinc-100">Reset Workspace ID</h4>
                      <p class="text-[11px] text-gray-600 dark:text-zinc-400 mt-1 font-medium">Only needed if this workspace's MCP token has been compromised. The workspace gets a new ID, which revokes every token issued for the old one.</p>
                      <p class="text-[11px] text-amber-700 dark:text-amber-400 mt-2 font-semibold">A running agent stops working until you start it again. Links to this workspace and its tasks change too.</p>
                    </div>
                    <button type="button" @click="showResetIdConfirm = true" :disabled="resetting.has(workspaceId)" :class="['whitespace-nowrap', SECONDARY_BUTTON]">
                      {{ resetting.has(workspaceId) ? 'Resetting…' : 'Reset ID' }}
                    </button>
                  </div>
                </div>

                <!-- An add-on's own tab, drawn by the add-on, such as Teams'
                     Sharing, once the workspace is read. -->
                <template v-for="tab in addOnTabs" :key="tab.id">
                  <component :is="tab.component" v-if="activeTab === tab.id && workspace" :workspace-id="workspaceId" :is-fork="isFork" @changed="addOnTabChanged" />
                </template>

                <!-- An extension's own tab.
                     Never a component from the extension and never its markup:
                     it returns the same node vocabulary everything else does,
                     drawn with this application's controls. It cannot look like
                     somebody else's software sitting inside this one, which is
                     the only version of "an extension cannot break the design"
                     that is a fact rather than a request. -->
                <div v-if="isExtensionTab(activeTab)" class="space-y-6 animate-in fade-in slide-in-from-bottom-2 duration-300">
                  <!-- Named, always. Once an extension can draw inputs, a tab
                       can look like AgentRQ asking you for something. -->
                  <div class="flex items-baseline justify-between gap-3 pb-4 border-b border-gray-100 dark:border-zinc-800">
                    <h2 class="text-sm font-black text-gray-900 dark:text-white truncate">
                      {{ extensionTabs.panel.value?.title || activeExtensionTab?.label }}
                    </h2>
                    <span class="shrink-0 text-[10px] font-bold uppercase tracking-wider text-gray-400 dark:text-zinc-500">
                      {{ activeExtensionTab?.owner }} extension
                    </span>
                  </div>

                  <p v-if="extensionTabs.error.value" class="text-[11px] text-amber-700 dark:text-amber-400">
                    {{ extensionTabs.error.value }}
                  </p>

                  <div v-if="extensionTabs.panel.value" class="flex flex-col gap-3">
                    <ExtensionNode v-for="(node, i) in extensionTabs.panel.value.nodes" :key="i" :node="node"
                                   :values="extensionTabs.values"
                                   @input="extensionTabs.setValue" @submit="extensionTabs.submit"
                                   @action="extensionTabs.submit" />
                  </div>
                  <p v-else-if="!extensionTabs.error.value" class="text-[11px] text-gray-400 dark:text-zinc-500">
                    Loading…
                  </p>
                </div>

              </div>

              <!-- Action Bar Footer -->
              <div v-if="showActionBar" data-test="settings-actions" :class="ACTIONS">
                <p v-if="clashes.length" data-test="clash-summary" :class="['text-xs/5 text-gray-700 dark:text-zinc-300', ACTIONS_MESSAGE]">
                  <b class="text-amber-700 dark:text-amber-400">Choose before saving:</b>
                  <template v-for="(path, i) in clashes" :key="path">{{ i ? ', ' : ' ' }}<a :href="`#clash-${path}`"
                    class="font-medium underline underline-offset-2 rounded-sm outline-none focus-visible:ring-2 focus-visible:ring-gray-900/20 dark:focus-visible:ring-white/25"
                    @click.prevent="goToClash(path)">{{ CLASH_FIELDS[path].label }}</a></template>
                </p>
                <button type="button" @click="router.back()" :class="CANCEL_BUTTON">Cancel</button>
                <button type="submit" :class="PRIMARY_BUTTON" :disabled="saving">
                  <svg v-if="saving" class="w-3.5 h-3.5 animate-spin" viewBox="0 0 24 24" fill="none" stroke="currentColor"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="3" d="M4 12a8 8 0 018-8v8H4z" /></svg>
                  {{ saving ? 'Saving…' : 'Update Workspace' }}
                </button>
              </div>
            </form>
          </div>
        </div>

      </div>
    </div>

    <!-- Confirm Modals -->
    <ArchiveModal
      :show="showArchiveConfirm"
      :workspaceName="workspace?.name || ''"
      @close="showArchiveConfirm = false"
      @confirm="doArchive"
    />
    <MergeForkModal :fork="forkActions.state.merging" :parent-name="forkParentName" :busy="forkActions.state.busy"
                    @close="forkActions.cancelMerge()" @confirm="forkActions.confirmMerge($event)" />
    <DeleteModal
      :show="showResetIdConfirm"
      title="Reset Workspace ID"
      :message="`Give '${workspace?.name}' a new ID? Do this only if its MCP token has been compromised. Every token issued for it is revoked: a running agent stops working until you start it again, and links to this workspace and its tasks change too.`"
      confirmLabel="Reset ID"
      @close="showResetIdConfirm = false"
      @confirm="doResetId(false)"
    />
    <!-- A file the storage will not hand over must not keep a leaked token
         alive, so the reset can leave it behind. -->
    <DeleteModal
      :show="skipFilesFor === workspaceId"
      title="Some Files Could Not Be Copied"
      message="Nothing was changed, so you can try again later. Resetting anyway revokes every MCP token and leaves those files out, along with any not yet tried if the storage stops answering: this workspace can no longer open them, though links copied earlier may still work."
      confirmLabel="Reset anyway"
      @close="skipFilesFor = ''"
      @confirm="doResetId(true)"
    />
    <DeleteModal
      :show="showDeleteConfirm"
      title="Purge Workspace"
      :message="`Are you sure you want to permanently delete '${workspace?.name}'? This will erase all tasks, messages, and configurations. This cannot be undone.`"
      @close="showDeleteConfirm = false"
      @confirm="doDelete"
    />
  </div>
</template>

<script setup>
import { ref, reactive, onMounted, onUnmounted, computed, watch, nextTick } from 'vue';
import ToggleSwitch from '../components/ToggleSwitch.vue';
import { ACTIONS, CANCEL_BUTTON, DANGER_BUTTON, FIELD, HELP, LABEL, PRIMARY_BUTTON, QUIET_DANGER_BUTTON, READONLY_FIELD, SECONDARY_BUTTON } from '../utils/formStyles';
import { DANGER_TAB, withAddOnTabs } from '../utils/settingsTabs';
import { useRoute, useRouter } from 'vue-router';
import { useAddOns, workspaceSettingsTabs, workspaceTextNotices } from '../addons';
import { API_BASE_URL, apiFetch, getWorkspace, updateWorkspace, archiveWorkspace, unarchiveWorkspace, deleteWorkspace, resetWorkspaceId, setWorkspaceSlackChannel, removeWorkspaceSlackChannel } from '../api';
import { useToasts } from '../composables/useToasts';
import { usePushNotifications } from '../composables/usePushNotifications';
import { needsHomeScreen } from '../utils/iosHomeScreen';
import { usePlatformStore } from '../stores/platformStore';
import {
  chooseDirectory,
  directoryPickerState,
  workingDirectoryPlaceholder as directoryPlaceholderFor,
} from '../composables/useDirectoryPicker';
import ArchiveModal from '../components/ArchiveModal.vue';
import ForkIcon from '../components/ForkIcon.vue';
import MergeForkModal from '../components/MergeForkModal.vue';
import { isFork as isForkWorkspace, mergeBlockedReason, parentName, useForkActions } from '../composables/useWorkspaceForks';
import DeleteModal from '../components/DeleteModal.vue';
import WorkspaceMemoryPage from '../components/WorkspaceMemoryPage.vue';
import WorkspacePresetsPanel from '../components/WorkspacePresetsPanel.vue';
import SegmentedControl from '../components/SegmentedControl.vue';
import SettingsTabs from '../components/SettingsTabs.vue';
import LoadingState from '../components/LoadingState.vue';
import { SERVER_AWAY, useServerWait } from '../composables/useServerWait';
import ToastSilence from '../components/ToastSilence.vue';
import SkillPage from '../components/SkillPage.vue';
import SkillsPanel from '../components/SkillsPanel.vue';
import WorkspaceGitSync from '../components/WorkspaceGitSync.vue';
import { gitHosts } from '../composables/useGitHosts';
import MissionStrategyFields from '../components/MissionStrategyFields.vue';
import { useWorkspaceStore } from '../stores/workspaceStore';
import { useFormat } from '../composables/useFormat';
import { isCacheEnabled, sharedCache } from '../composables/useCachedTasks';
import { isAutoTitleOn, setAutoTitleOn } from '../composables/useUntitledTaskTitles';
import { localTitleModelSupported } from '../composables/useAutoTitle';
import {
  clearWorkspaceData,
  estimateUsage,
  formatBytes,
  requestPersistence,
  setCacheEnabled,
} from '../composables/useCacheStorage';
import {
  RETENTION_OPTIONS,
  getRetentionDays,
  setRetentionDays,
} from '../composables/useCacheRetention';
import { broughtUp, changesMade, shouldShowSettingsActionBar, useSettingsForm, workspaceUpdatePayload } from '../composables/useWorkspaceSettings';
import { useStreamReconnect } from '../composables/useStreamReconnect';
import FieldClash from '../components/FieldClash.vue';
import { useEventBus } from '../useEventBus';
import { ACTIONS_MESSAGE } from '../utils/adminRegions';
import { goToField } from '../utils/forms';
import {
  entryForTab,
  isExtensionTab,
  useExtensionSettingsTabs,
} from '../composables/useExtensionSettingsTabs';
import ExtensionNode from '../components/ExtensionNode.vue';
import { WHISPER_LANGUAGES } from '../utils/whisperLanguages';
import { browserLanguageName } from '../composables/useNativeDictation';

const { toKebabCase, liveKebabCase } = useFormat();


const route = useRoute();
const router = useRouter();
const { notifySuccess, notifyError, notifyInfo } = useToasts();
const workspaceId = computed(() => route.params.id);

const workspace = ref(null);

const loading = ref(true);
const saving = ref(false);
const workspaceStore = useWorkspaceStore();
const activeTab = ref('general');

// A fork's inherited settings are shown and not edited. The list's copy of the
// workspace is the one that carries the parent's name and the unfinished count.
const isFork = computed(() => isForkWorkspace(workspace.value));
const forkListEntry = computed(() => workspaceStore.getWorkspace(workspaceId.value) ?? workspace.value);
const forkParentName = computed(() => parentName(forkListEntry.value, workspaceStore.workspaces));
const forkParent = computed(() => workspaceStore.getWorkspace(workspace.value?.forkOfId));
const forkFolderPlaceholder = computed(() =>
  forkParent.value?.workingDirectory
    ? `Made on the first launch, from ${forkParent.value.workingDirectory}`
    : 'Made on the first launch'
);
const mergeBlocked = computed(() => mergeBlockedReason(forkListEntry.value));
const forkCount = computed(() => workspaceStore.forksOf(workspaceId.value).length);
const forkActions = useForkActions({ router, store: workspaceStore, toasts: useToasts() });
// The skill whose page is open, on /settings/skills/<name>. It belongs to the
// Skills tab, so any tab picked from it, Skills included, leaves the page.
const skillName = computed(() => route.params.name || '');
function selectTab(id) {
  if (skillName.value) router.push({ path: `/workspaces/${workspaceId.value}/settings`, query: { tab: id } });
  activeTab.value = id;
}
watch(skillName, (name) => {
  if (name) activeTab.value = 'skills';
}, { immediate: true });
const showActionBar = computed(() =>
  shouldShowSettingsActionBar(activeTab.value, workspace.value)
);

watch(activeTab, (tab) => {
  // Drawn when the tab is opened, and again every time it is reopened. An
  // extension's settings are its own state and can change underneath this
  // screen — another window, its own background work — so a cached panel would
  // be showing something that stopped being true.
  if (isExtensionTab(tab)) extensionTabs.open(entryForTab(extensionTabs.entries.value, tab));
  else extensionTabs.dismiss();
});

/**
 * The tabs extensions contribute here, for this workspace.
 *
 * Desktop only: with no bridge the list is empty and the divider never appears,
 * so the browser build is unchanged rather than showing an empty section.
 */
const extensionTabs = useExtensionSettingsTabs();
const activeExtensionTab = computed(() =>
  extensionTabs.tabs.value.find((tab) => tab.id === activeTab.value) ?? null,
);
const fileInput = ref(null);
const iconError = ref('');
const showArchiveConfirm = ref(false);
const showDeleteConfirm = ref(false);
const showResetIdConfirm = ref(false);
// The workspace whose reset was refused over files. The page may show another
// by the time the answer arrives, which must not be the one reset.
const skipFilesFor = ref('');
// Copying the files can take a while, and a second reset would race the first.
const resetting = reactive(new Set());
const slackConfig = ref(null);

const browserLanguageLabel = `Use Browser Language (${browserLanguageName()})`;
const slackForm = ref({
  channelId: '',
  channelName: ''
});
const linkingSlack = ref(false);
const showManualForm = ref(false);
const voiceLanguage = ref('auto');
const INPUT_SEND_DELAY_OPTIONS = [
  { value: 0, label: 'Off' },
  { value: 3, label: '3s' },
  { value: 5, label: '5s' },
  { value: 10, label: '10s' },
  { value: 15, label: '15s' },
  { value: 30, label: '30s' },
  { value: 60, label: '60s' }
];

const { checkWorkspaceSubscription, subscribeWorkspace, unsubscribeWorkspace } = usePushNotifications();

// Desktop-only alerts. The browser build has Web Push for this; the desktop app
// cannot use it, so it raises native notifications from the event stream and
// this is the per-workspace switch. Availability is read from the platform
// store rather than probed from `window.agentrq`, so the browser build never
// renders the control at all.
const platformStore = usePlatformStore();
const isDesktopAlertsAvailable = ref(false);
const isDesktopAlertsEnabled = ref(false);
const isDesktopAlertsLoading = ref(false);

async function refreshDesktopAlerts() {
  if (!platformStore.isDesktop || !window.agentrq?.notifications) return;
  const state = await window.agentrq.notifications.get();
  isDesktopAlertsAvailable.value = state.supported;
  isDesktopAlertsEnabled.value = !state.mutedWorkspaces.includes(workspaceId.value);
}

async function toggleDesktopAlerts() {
  if (isDesktopAlertsLoading.value) return;
  isDesktopAlertsLoading.value = true;
  try {
    // Muted is the stored state, so enabling alerts means removing the mute.
    const { mutedWorkspaces } = await window.agentrq.notifications.setMuted(
      workspaceId.value,
      isDesktopAlertsEnabled.value,
    );
    isDesktopAlertsEnabled.value = !mutedWorkspaces.includes(workspaceId.value);
    notifySuccess(isDesktopAlertsEnabled.value ? 'Desktop alerts enabled' : 'Desktop alerts muted');
  } catch (err) {
    notifyError('Could not update desktop alerts');
  } finally {
    isDesktopAlertsLoading.value = false;
  }
}
const isPushSubscribed = ref(false);
const isPushLoading = ref(false);
const isPushAvailable = ref(false); // true when browser supports push AND server has VAPID configured
// iOS Safari has no PushManager until the app is on the Home Screen.
const pushNeedsHomeScreen = platformStore.isWeb && needsHomeScreen();

async function refreshPushStatus() {
  if (!isPushAvailable.value) return;
  isPushSubscribed.value = await checkWorkspaceSubscription(workspaceId.value);
}

async function initPushAvailability() {
  if (!('serviceWorker' in navigator) || !('PushManager' in window)) return;
  try {
    const res = await apiFetch(`${API_BASE_URL}/push/vapid-public-key`);
    if (!res.ok) return;
    const data = await res.json();
    isPushAvailable.value = !!data.publicKey;
  } catch {
    // push not available
  }
}

async function togglePush() {
  if (isPushLoading.value) return;
  isPushLoading.value = true;
  try {
    if (isPushSubscribed.value) {
      await unsubscribeWorkspace(workspaceId.value);
      isPushSubscribed.value = false;
    } else {
      const ok = await subscribeWorkspace(workspaceId.value);
      if (ok) {
        isPushSubscribed.value = true;
      } else {
        notifyError('Push notifications are blocked or unavailable in this browser.');
      }
    }
  } finally {
    isPushLoading.value = false;
  }
}

async function handleLinkSlack() {
  if (!slackForm.value.channelId || !slackForm.value.channelName) {
    notifyError("Both Channel ID and Channel Name are required");
    return;
  }
  linkingSlack.value = true;
  try {
    await setWorkspaceSlackChannel(workspaceId.value, slackForm.value.channelId, slackForm.value.channelName);
    notifySuccess("Slack channel assigned successfully");
    await slackChanged();
  } catch (err) {
    notifyError("Failed to link Slack channel: " + err.message);
  } finally {
    linkingSlack.value = false;
  }
}

// The link is good for a while from when it was read, and once: a fresh one is
// read at the click, for a page that has been open longer. Adding Slack again
// to read files goes nowhere when the fresh one does not ask for that.
async function connectSlack({ files = false } = {}) {
  try {
    const { slack } = (await getWorkspace(workspaceId.value)).workspace;
    if (slack?.authUrl) {
      if (files && !decodeURIComponent(slack.authUrl).includes('files:read')) {
        notifyError('This server cannot ask Slack to read files right now. Try again in a few minutes.');
        return;
      }
      return window.location.assign(slack.authUrl);
    }
    // Switched off since the page was read.
    await slackChanged();
    notifyError('Slack is not available on this server right now.');
  } catch (err) {
    notifyError(err.message);
  }
}

async function handleUnlinkSlack() {
  linkingSlack.value = true;
  try {
    await removeWorkspaceSlackChannel(workspaceId.value);
    notifySuccess("Slack channel unlinked successfully");
    await slackChanged();
  } catch (err) {
    notifyError("Failed to unlink Slack channel: " + err.message);
  } finally {
    linkingSlack.value = false;
  }
}
const navItems = [
  { id: 'general', label: 'General', icon: 'M10.325 4.317c.426-1.756 2.924-1.756 3.35 0a1.724 1.724 0 002.573 1.066c1.543-.94 3.31.826 2.37 2.37a1.724 1.724 0 001.065 2.572c1.756.426 1.756 2.924 0 3.35a1.724 1.724 0 00-1.066 2.573c.94 1.543-.826 3.31-2.37 2.37a1.724 1.724 0 00-2.572 1.065c-.426 1.756-2.924 1.756-3.35 0a1.724 1.724 0 00-2.573-1.066c-1.543.94-3.31-.826-2.37-2.37a1.724 1.724 0 00-1.065-2.572c-1.756-.426-1.756-2.924 0-3.35a1.724 1.724 0 001.066-2.573c-.94-1.543.826-3.31 2.37-2.37.996.608 2.296.07 2.572-1.065z M15 12a3 3 0 11-6 0 3 3 0 016 0z' },
  { id: 'automations', label: 'Automations', icon: 'M13 10V3L4 14h7v7l9-11h-7z' },
  { id: 'notifications', label: 'Notifications', icon: 'M15 17h5l-1.405-1.405A2.032 2.032 0 0118 14.158V11a6.002 6.002 0 00-4-5.659V5a2 2 0 10-4 0v.341C7.67 6.165 6 8.388 6 11v3.159c0 .538-.214 1.055-.595 1.436L4 17h5m6 0v1a3 3 0 11-6 0v-1m6 0H9' },
  { id: 'memories', label: 'Memories', icon: 'M12 6.253v13m0-13C10.832 5.477 9.246 5 7.5 5S4.168 5.477 3 6.253v13C4.168 18.477 5.754 18 7.5 18s3.332.477 4.5 1.253m0-13C13.168 5.477 14.754 5 16.5 5c1.747 0 3.332.477 4.5 1.253v13C19.832 18.477 18.247 18 16.5 18c-1.746 0-3.332.477-4.5 1.253' },
  { id: 'presets', label: 'Presets', icon: 'M7 20l4-16m2 16l4-16M6 9h14M4 15h14' },
  { id: 'skills', label: 'Skills', icon: 'M12 11.5v9M12 11.5c-2-1.3-4.5-2-7.5-2V19c3 0 5.5.7 7.5 2M12 11.5c2-1.3 4.5-2 7.5-2V19c-3 0-5.5.7-7.5 2M15.5 1.5c.3 1.6 1.4 2.7 3 3-1.6.3-2.7 1.4-3 3-.3-1.6-1.4-2.7-3-3 1.6-.3 2.7-1.4 3-3zM8 3.5c.2.9.6 1.3 1.5 1.5-.9.2-1.3.6-1.5 1.5-.2-.9-.6-1.3-1.5-1.5.9-.2 1.3-.6 1.5-1.5z' },
  { id: 'git', label: 'Git Sync', icon: 'M6 3v12M18 9a3 3 0 100-6 3 3 0 000 6zM6 21a3 3 0 100-6 3 3 0 000 6zM18 9a9 9 0 01-9 9' },
  { id: 'slack', label: 'Slack', icon: `<svg viewBox="0 0 127 127" fill="currentColor"><path d="M27.2 80c0 7.3-5.9 13.2-13.2 13.2C6.7 93.2.8 87.3.8 80c0-7.3 5.9-13.2 13.2-13.2h13.2V80zm6.6 0c0-7.3 5.9-13.2 13.2-13.2 7.3 0 13.2 5.9 13.2 13.2v33c0 7.3-5.9 13.2-13.2 13.2-7.3 0-13.2-5.9-13.2-13.2V80zM47 27.2c-7.3 0-13.2-5.9-13.2-13.2C33.8 6.7 39.7.8 47 .8c7.3 0 13.2 5.9 13.2 13.2V27.2H47zm0 6.6c7.3 0 13.2 5.9 13.2 13.2 0 7.3-5.9 13.2-13.2 13.2H14c-7.3 0-13.2-5.9-13.2-13.2 0-7.3 5.9-13.2 13.2-13.2h33zM99.8 47c0-7.3 5.9-13.2 13.2-13.2 7.3 0 13.2 5.9 13.2 13.2 0 7.3-5.9 13.2-13.2 13.2H99.8V47zm-6.6 0c0 7.3-5.9 13.2-13.2 13.2-7.3 0-13.2-5.9-13.2-13.2V14c0-7.3 5.9-13.2 13.2-13.2 7.3 0 13.2 5.9 13.2 13.2v33zM80 99.8c7.3 0 13.2 5.9 13.2 13.2 0 7.3-5.9 13.2-13.2 13.2-7.3 0-13.2-5.9-13.2-13.2V99.8H80zm0-6.6c-7.3 0-13.2-5.9-13.2-13.2 0-7.3 5.9-13.2 13.2-13.2h33c7.3 0 13.2 5.9 13.2 13.2 0 7.3-5.9 13.2-13.2 13.2H80z"/></svg>` },
  { id: 'input', label: 'Input', icon: 'M8 12h.01M12 12h.01M16 12h.01M21 12c0 4.418-4.03 8-9 8a9.863 9.863 0 01-4.255-.949L3 20l1.395-3.72C3.512 15.042 3 13.574 3 12c0-4.418 4.03-8 9-8s9 3.582 9 8z' },
  { id: 'storage', label: 'Local Storage', icon: 'M4 7v10c0 2.21 3.582 4 8 4s8-1.79 8-4V7M4 7c0 2.21 3.582 4 8 4s8-1.79 8-4M4 7c0-2.21 3.582-4 8-4s8 1.79 8 4m0 5c0 2.21-3.582 4-8 4s-8-1.79-8-4' }
];

// Extensions follow a divider, always below the built-in tabs, so nothing the
// application owns moves when something is installed.
const EXTENSION_ICON = 'M11 4a2 2 0 114 0v1a1 1 0 001 1h3a1 1 0 011 1v3a1 1 0 01-1 1h-1a2 2 0 100 4h1a1 1 0 011 1v3a1 1 0 01-1 1h-3a1 1 0 01-1-1v-1a2 2 0 10-4 0v1a1 1 0 01-1 1H7a1 1 0 01-1-1v-3a1 1 0 00-1-1H4a2 2 0 110-4h1a1 1 0 001-1V7a1 1 0 011-1h3a1 1 0 001-1V4z';
// Git Sync is offered only once an admin has set up GitHub or GitLab.
const canGitSync = ref(false);
const offerGitSync = () => gitHosts().then((h) => { canGitSync.value = h.github || h.gitlab; });
offerGitSync();
// The add-ons the server has on add their tabs after the built-in tab each
// names, or else after every built-in one.
const addOns = useAddOns();
const addOnTabs = computed(() => workspaceSettingsTabs(addOns.value));
const textNotices = computed(() => workspaceTextNotices(addOns.value));
const sidebarTabs = computed(() => [
  ...withAddOnTabs(navItems, addOnTabs.value).filter((t) => t.id !== 'git' || canGitSync.value),
  ...extensionTabs.tabs.value.map((tab, i) => ({ id: tab.id, label: tab.label, icon: EXTENSION_ICON, divider: i === 0 })),
  DANGER_TAB,
]);

const eventTypes = [
  { key: 'taskCreated', label: 'Task Created', icon: '<path d="M12 4v16m8-8H4" />' },
  { key: 'taskStatusUpdated', label: 'Status Update', icon: '<path d="M9 12l2 2 4-4m6 2a9 9 0 11-18 0 9 9 0 0118 0z" />' },
  { key: 'taskReceivedMessage', label: 'New Message', icon: '<path d="M8 10h.01M12 10h.01M16 10h.01M9 16H5a2 2 0 01-2-2V6a2 2 0 012-2h14a2 2 0 012 2v8a2 2 0 01-2 2h-5l-5 5v-5z" />' },
  // The agent waiting on a person: a tool it asks to use, or a question on
  // its terminal (the terminal's icon turning yellow).
  { key: 'agentNeedsInput', label: 'Agent Needs You', icon: '<path d="M12 8v4m0 4h.01M10.29 3.86L1.82 18a2 2 0 001.71 3h16.94a2 2 0 001.71-3L13.71 3.86a2 2 0 00-3.42 0z" />' },
];

// The page stays open while the workspace changes elsewhere, so it keeps what
// was typed apart from what the server says.
const edits = useSettingsForm();
const { form, was, clashes } = edits;

// The fields that can be changed in both places at once, and the tab of each.
const CLASH_FIELDS = {
  name: { tab: 'general', label: 'Workspace Name' },
  workingDirectory: { tab: 'general', label: 'Working Directory' },
  description: { tab: 'general', label: 'Mission Description' },
  selfLearningLoopNote: { tab: 'general', label: 'Self-Learning Strategy' },
  inputSendDelaySeconds: { tab: 'input', label: 'Message Send Delay' },
};
const delayLabel = (seconds) => INPUT_SEND_DELAY_OPTIONS.find((o) => o.value === seconds)?.label ?? `${seconds}s`;

async function goToClash(path) {
  activeTab.value = CLASH_FIELDS[path].tab;
  await nextTick();
  goToField(`clash-${path}`);
}

const isChoosingDirectory = ref(false);

// Both questions matter: only the desktop shell can produce an absolute path,
// and only a build whose bridge exposes the chooser can actually open one. A
// button offered without the second is a button that does nothing when clicked.
const canBrowseDirectories = computed(
  () => directoryPickerState({ isDesktop: platformStore.isDesktop, bridge: window.agentrq?.dialog }).available
);

const workingDirectoryPlaceholder = computed(() => directoryPlaceholderFor(window.agentrq?.platform));

async function chooseWorkingDirectory() {
  if (isChoosingDirectory.value) return;
  isChoosingDirectory.value = true;
  try {
    const chosen = await chooseDirectory({
      isDesktop: platformStore.isDesktop,
      bridge: window.agentrq?.dialog,
      currentPath: form.value.workingDirectory,
    });
    // '' means the dialog was dismissed, which must not wipe what is there.
    if (chosen) form.value.workingDirectory = chosen;
  } catch (err) {
    notifyError(err.message);
  } finally {
    isChoosingDirectory.value = false;
  }
}

// Only what is typed is made kebab-case: a name stored otherwise, and left
// alone, would be a rename.
function typeName() {
  form.value.name = liveKebabCase(form.value.name);
}
function tidyName() {
  if (form.value.name !== was.value.name) form.value.name = toKebabCase(form.value.name);
}

const { read, waiting } = useServerWait();

// The manual link form is filled from the channel, and left as typed while the
// channel is the same.
function showSlack() {
  const linked = slackConfig.value?.channelId;
  slackConfig.value = workspace.value.slack || null;
  if (slackConfig.value?.channelId === linked) return;
  slackForm.value.channelId = slackConfig.value?.channelId || '';
  slackForm.value.channelName = slackConfig.value?.channelName || '';
}

// Reads overlap: each is numbered, and an answer older than what the page
// already shows is dropped.
let asked = 0;
let taken = 0;
// Which visit to a workspace the form belongs to, and whether a change was told
// of before there was a form to take it.
let visit = 0;
let missed = false;
let gone = false;
// The visit a save is being written in. What is read meanwhile may be older or
// newer than the save's answer, so it is left, and read again after it.
let writing = 0;

async function load() {
  visit++;
  missed = false;
  const seq = ++asked;
  const id = workspaceId.value;
  loading.value = true;
  workspace.value = null;
  slackConfig.value = null;
  slackForm.value = { channelId: '', channelName: '' };
  // Kept on this device, under the workspace's id.
  localCacheOn.value = isCacheEnabled(id);
  autoTitleOn.value = isAutoTitleOn(id);
  retentionDays.value = getRetentionDays(id);
  voiceLanguage.value = localStorage.getItem(`stt_lang_${id}`) || 'auto';
  try {
    const res = await read(() => getWorkspace(id));
    if (seq !== asked) return;
    taken = seq;
    workspace.value = res.workspace;
    edits.show(res.workspace);
    showSlack();
    loading.value = false;
    if (missed) refresh({ quiet: true });
    // Asked before the server was back, it found no host. Read once and shared.
    offerGitSync();

    await initPushAvailability();
    await refreshPushStatus();
    await refreshDesktopAlerts();
  } catch (err) {
    if (seq !== asked) return;
    notifyError("Failed to load workspace settings: " + err.message);
    router.push('/');
  } finally {
    if (seq === asked) loading.value = false;
  }
}

// A fresh read of the same workspace: what was not touched here shows what it
// is now, and nothing typed is lost.
function apply(seq, fresh) {
  if (writing === visit || seq <= taken) return;
  taken = seq;
  workspace.value = fresh;
  edits.take(fresh);
  showSlack();
}

// `quiet` says nothing of a failed read: Save reads again, and says why.
async function refresh({ quiet = false } = {}) {
  if (writing === visit) return;
  if (loading.value) {
    missed = true;
    return;
  }
  const seq = ++asked;
  try {
    const res = await getWorkspace(workspaceId.value);
    apply(seq, res.workspace);
  } catch (err) {
    if (!quiet) notifyError(err.message);
  }
}

// An add-on's tab changed what the workspace's answer holds, such as which
// mission and note its agent gets in place of its own: read it again.
const addOnTabChanged = () => refresh();
const slackChanged = () => refresh();

// Said by the server of any change to a workspace, wherever it was made. A
// fork shows its parent's settings.
const { isConnected, connect, disconnect, onEvent } = useEventBus(undefined, { buffer: false });
useStreamReconnect(isConnected, () => refresh({ quiet: true }));
onEvent((event) => {
  if (event.type !== 'workspaces.changed') return;
  // Before the first read is in, a fork does not know its parent.
  if (loading.value) {
    missed = true;
    return;
  }
  const changed = event.payload?.workspaceId;
  const mine = [workspaceId.value, workspace.value?.forkOfId].filter(Boolean);
  // A tool allowed from a fork is written to its parent, and only the fork is named.
  if (mine.includes(changed) || mine.includes(workspaceStore.getWorkspace(changed)?.forkOfId)) refresh({ quiet: true });
});

async function save() {
  saving.value = true;
  const id = workspaceId.value;
  // Leaving the page must not lose what Save was pressed for.
  const began = visit;
  const stayed = () => !gone && visit === began;
  const typed = edits.snapshot();
  const startedFrom = edits.startedFrom();
  const spoken = voiceLanguage.value;
  try {
    // Read again first: a change that no event told of must not be put back.
    const seq = ++asked;
    const fresh = await getWorkspace(id);
    let edited;
    if (stayed()) {
      apply(seq, fresh.workspace);
      if (clashes.value.length) return await goToClash(clashes.value[0]);
      edited = { form: form.value, was: was.value, workspace: workspace.value };
    } else {
      edited = broughtUp(typed, startedFrom, fresh.workspace);
      if (edited.clashes.length) {
        const labels = edited.clashes.map((path) => CLASH_FIELDS[path].label).join(', ');
        return notifyError(`Settings not saved: ${labels} also changed somewhere else`);
      }
    }

    const changes = changesMade(edited.form, edited.was, edited.workspace);
    const changed = Object.keys(changes).length > 0;
    if (changed) {
      const sent = JSON.parse(JSON.stringify(edited.form));
      // A server that does not say it keeps what is left out empties it
      // instead, so it is sent everything, as it was just read.
      const body = fresh.updatesKeepOmitted ? changes : workspaceUpdatePayload(sent, edited.workspace);
      if (stayed()) writing = began;
      try {
        const res = await updateWorkspace(id, body);
        workspaceStore.updateWorkspaceMetadata(res.workspace);
        if (stayed()) {
          // An update answers the workspace's own fields only: what an add-on put
          // in the answer read, such as the texts its agent gets instead, stays.
          workspace.value = { ...workspace.value, ...res.workspace };
          // A read asked for before this answer may predate the save.
          taken = asked;
          edits.accept(sent, res.workspace);
        }
      } finally {
        writing = 0;
        // Answered or not, the write may have landed, and reads were left.
        if (stayed()) refresh({ quiet: true });
      }
    }

    // The voice preference is this device's, and never sent.
    const voice = localStorage.getItem(`stt_lang_${id}`) || 'auto';
    if (spoken === 'auto') {
      localStorage.removeItem(`stt_lang_${id}`);
    } else {
      localStorage.setItem(`stt_lang_${id}`, spoken);
    }

    if (changed || voice !== spoken) notifySuccess("Workspace settings updated");
    else notifyInfo('No changes to save');
  } catch (err) {
    notifyError("Failed to save settings: " + err.message);
  } finally {
    saving.value = false;
  }
}

async function handleIconUpload(e) {
  const file = e.target.files[0];
  if (!file) return;
  iconError.value = '';

  if (file.size > 64 * 1024) {
    iconError.value = 'Too large (Max 64KB)';
    return;
  }

  const reader = new FileReader();
  reader.onload = async (event) => {
    const base64 = event.target.result;
    const img = new Image();
    img.src = base64;
    await img.decode();
    if (img.width !== img.height) {
      iconError.value = 'Image must be square';
      return;
    }
    form.value.icon = base64;
  };
  reader.readAsDataURL(file);
}

function handleArchiveToggle() {
  if (workspace.value?.archivedAt) {
    doUnarchive();
  } else {
    showArchiveConfirm.value = true;
  }
}

async function doArchive() {
  showArchiveConfirm.value = false;
  try {
    await archiveWorkspace(workspaceId.value);
    notifySuccess("Workspace archived");
    await refresh();
  } catch (err) {
    notifyError("Archive failed: " + err.message);
  }
}

async function doUnarchive() {
  try {
    await unarchiveWorkspace(workspaceId.value);
    notifySuccess("Workspace restored");
    await refresh();
  } catch (err) {
    notifyError("Restore failed: " + err.message);
  }
}

function handleDelete() {
  showDeleteConfirm.value = true;
}

async function doDelete() {
  showDeleteConfirm.value = false;
  try {
    await deleteWorkspace(workspaceId.value);
    // Otherwise the finder keeps offering tasks that no longer exist anywhere.
    await clearWorkspaceData(sharedCache(), workspaceId.value);
    notifySuccess("Workspace purged");
    router.push('/');
  } catch (err) {
    notifyError("Delete failed: " + err.message);
  }
}

async function doResetId(skipUncopiedFiles) {
  showResetIdConfirm.value = false;
  skipFilesFor.value = '';
  const asked = workspaceId.value;
  const name = workspace.value?.name;
  resetting.add(asked);
  try {
    const { id } = await resetWorkspaceId(asked, { skipUncopiedFiles });
    // Its tasks are kept under the old id, which no longer exists.
    await clearWorkspaceData(sharedCache(), asked);
    notifySuccess("Workspace ID reset. Start its agent again.");
    if (workspaceId.value === asked) router.replace(`/workspaces/${id}`);
  } catch (err) {
    // 409 is a file that could not be copied.
    if (err.status === 409 && !skipUncopiedFiles && workspaceId.value === asked) skipFilesFor.value = asked;
    // Said beside the dialog too, which is not seen once the page has moved on.
    notifyError(`Reset of '${name}' failed: ${err.message}`);
  } finally {
    resetting.delete(asked);
  }
}

const SHELL_TOOLS = ['Bash', 'shell_execute', 'execute_command'];
function getToolName(tool) { return tool.split(':')[0]; }
function getShellPattern(tool) {
  if (!tool.includes(':')) return 'all commands';
  const pattern = tool.split(':').slice(1).join(':');
  return pattern === '*' ? 'all commands' : pattern;
}

// --- Local data -------------------------------------------------------------
// Unlike everything else on this screen, this preference never leaves the
// device. It is read straight from local storage rather than from `form`, which
// is the shape that gets sent to the server on save.

const localCacheOn = ref(true);
const retentionDays = ref(0);
const retentionChoices = RETENTION_OPTIONS.map((o) => ({ value: o.days, label: o.label, test: `retention-${o.days}` }));
const localUsage = ref(null);
const isClearingLocal = ref(false);

const localUsageLabel = computed(() =>
  localUsage.value ? formatBytes(localUsage.value.usage) : ''
);

async function refreshLocalUsage() {
  localUsage.value = await estimateUsage();
}

// Naming untitled tasks with the local model: also this device's own choice.
const autoTitleSupported = localTitleModelSupported();
const autoTitleOn = ref(false);

function toggleAutoTitle() {
  setAutoTitleOn(workspaceId.value, !autoTitleOn.value);
  autoTitleOn.value = isAutoTitleOn(workspaceId.value);
  notifySuccess(autoTitleOn.value
    ? 'Untitled tasks will be named on this device'
    : 'Untitled tasks will keep their title on this device');
}

async function toggleLocalCache() {
  const next = !localCacheOn.value;
  setCacheEnabled(workspaceId.value, next);
  localCacheOn.value = isCacheEnabled(workspaceId.value);

  // Turning it off clears immediately rather than leaving data behind that
  // nothing will ever update again.
  if (!localCacheOn.value) await clearLocalData({ quiet: true });
  else notifySuccess('This workspace will be kept on this device');
}

function changeRetention(days) {
  setRetentionDays(workspaceId.value, days);
  retentionDays.value = getRetentionDays(workspaceId.value);
  // The sweep runs at most once a day, so a shortened limit does not bite
  // immediately. Saying so beats letting someone conclude it did nothing.
  notifySuccess(
    retentionDays.value === 0
      ? 'This workspace will be kept until you clear it'
      : `Tasks you stop opening will be dropped after ${retentionDays.value} days`
  );
}

async function clearLocalData({ quiet = false } = {}) {
  if (isClearingLocal.value) return;
  isClearingLocal.value = true;
  try {
    const { cleared, reclaimed } = await clearWorkspaceData(sharedCache(), workspaceId.value);
    await refreshLocalUsage();
    if (quiet) return;
    if (!cleared) notifyInfo('There was nothing stored on this device');
    else notifySuccess(
      reclaimed === null
        ? 'Local copy cleared'
        : `Local copy cleared, freeing ${formatBytes(reclaimed)}`
    );
  } finally {
    isClearingLocal.value = false;
  }
}

// The page is kept when the route moves to another workspace's settings, as a
// fork's link to its parent's does.
watch(workspaceId, async (id) => {
  if (!id) return;
  load();
  // An extension's tab was drawn for the workspace just left: it is drawn again
  // for this one, or left where this one has no such tab.
  extensionTabs.dismiss();
  await extensionTabs.load(id);
  if (workspaceId.value !== id || !isExtensionTab(activeTab.value)) return;
  const entry = entryForTab(extensionTabs.entries.value, activeTab.value);
  if (entry) extensionTabs.open(entry);
  else activeTab.value = 'general';
});

onUnmounted(() => {
  gone = true;
  disconnect();
});

onMounted(() => {
  connect();
  load();
  // After `load`, which is what resolves the workspace this screen is for.
  extensionTabs.load(workspaceId.value);
  refreshLocalUsage();
  // Asked once, and the answer does not change what the app does — a cache that
  // gets evicted behaves exactly like one that was never written.
  requestPersistence();
  // Setup was a tab once: agents start on the workspace's own page now.
  if (route.query.tab === 'setup') {
    router.replace(`/workspaces/${workspaceId.value}`);
  } else if (route.query.tab) {
    activeTab.value = route.query.tab;
  }
});
</script>

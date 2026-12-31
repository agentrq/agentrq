<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <div id="app"
       @click="onMarkdownLinkActivate"
       @keydown="onMarkdownLinkActivate"
       :class="[
         'flex flex-col md:flex-row h-[100dvh] bg-white md:bg-zinc-100 dark:bg-zinc-950 font-inter overflow-hidden',
         isMacDesktop ? 'pt-10' : ''
       ]">

    <!-- The window's drag handle, and the space the traffic lights sit in.
         macOS desktop only: the shell hides the title bar there, so without
         this the window cannot be moved and the close, minimise and zoom
         buttons are drawn on top of the sidebar. -->
    <DesktopTitleBar v-if="isMacDesktop"
                     :title="windowTitle" :user="isLoginPage ? null : user"
                     :profiles="profiles" :disabled="switchingProfile"
                     :path="route.fullPath" :version="appVersion" :copy-text="copyText"
                     :side-panel-open="sidePanel.state.open"
                     :tabs="isLoginPage ? [] : titleBarTabs" :overview="taskOverview" :inset="isCollapsed ? 64 : 256"
                     :forkable="!modeReadOnly"
                     @open-workspace="openWorkspaceTab"
                     @fork-workspace="titleBarForks.startFork($event)"
                     @switch="switchToProfile" @remove="removeProfile" @add="addProfile"
                     @toggle-side-panel="sidePanel.toggle()" />
    <!-- The title bar's +: the sidebar's fork dialog, landing on the new fork's tab. -->
    <ForkNameModal v-if="isMacDesktop" :show="!!titleBarForks.state.forking" :parent-name="titleBarForks.state.forking?.name ?? ''"
                   v-model="titleBarForks.state.forkName" :busy="titleBarForks.state.busy"
                   @close="titleBarForks.cancelFork()" @confirm="titleBarForks.confirmFork($event)" />

    <!-- PWA Update Banner. It is the progress bar while a new version
         downloads, and stays up once "Update now" is clicked until it lands. -->
    <Transition name="slide-down">
      <div v-if="updateProgress || (needRefresh && !isUpdating)"
           :class="[
             'fixed inset-x-0 z-[200] flex items-center justify-between gap-3 px-4 py-2.5 bg-black text-white text-xs font-medium shadow-lg overflow-hidden',
             isMacDesktop ? 'top-10' : 'top-0'
           ]">
        <div class="flex items-center gap-2 min-w-0">
          <svg :class="['w-3.5 h-3.5 shrink-0 text-green-400', updateProgress && updateProgress.phase !== 'installed' ? 'animate-spin' : '']" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2">
            <path stroke-linecap="round" stroke-linejoin="round" d="M4 4v5h.582m15.356 2A8.001 8.001 0 004.582 9m0 0H9m11 11v-5h-.581m0 0a8.003 8.003 0 01-15.357-2m15.357 2H15" />
          </svg>
          <span class="truncate">{{ updateProgress ? progressLabel(updateProgress) : 'A new version of AgentRQ is available.' }}</span>
        </div>
        <div v-if="updateProgress" class="flex items-center gap-2 shrink-0 min-h-6">
          <span v-if="updateProgress.percent !== null && updateProgress.phase === 'downloading'"
                class="tabular-nums text-gray-300">{{ Math.floor(updateProgress.percent) }}%</span>
          <button v-if="updateProgress.phase === 'installed'" @click="dismissUpdateProgress()" class="text-gray-400 hover:text-white transition-colors p-0.5" title="Dismiss">
            <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5">
              <path stroke-linecap="round" stroke-linejoin="round" d="M6 18L18 6M6 6l12 12" />
            </svg>
          </button>
        </div>
        <div v-else class="flex items-center gap-2 shrink-0">
          <button @click="handleUpdateNow()"
                  class="px-3 py-1 bg-white text-black text-[10px] font-black uppercase tracking-widest rounded-lg hover:bg-gray-100 active:scale-95 transition-all">
            Update now
          </button>
          <button @click="needRefresh = false" class="text-gray-400 hover:text-white transition-colors p-0.5" title="Dismiss">
            <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5">
              <path stroke-linecap="round" stroke-linejoin="round" d="M6 18L18 6M6 6l12 12" />
            </svg>
          </button>
        </div>
        <!-- The bar itself: filled to the download percentage, or sweeping
             while there is no number to show. -->
        <div v-if="updateProgress && updateProgress.phase !== 'installed'"
             class="absolute inset-x-0 bottom-0 h-0.5 bg-white/15"
             role="progressbar" aria-valuemin="0" aria-valuemax="100"
             :aria-valuenow="updateProgress.percent ?? undefined"
             :aria-label="progressLabel(updateProgress)">
          <div v-if="updateProgress.percent !== null"
               class="h-full bg-green-400 transition-[width] duration-300 ease-out"
               :style="{ width: `${updateProgress.percent}%` }"></div>
          <div v-else class="update-progress-sweep h-full w-1/3 bg-green-400"></div>
        </div>
      </div>
    </Transition>
    
    <!-- Global Mobile Menu Toggle (Bottom Floating Action) -->
    <button v-if="!isLoginPage" 
            @click.stop="isMobileMenuOpen = true"
            class="md:hidden fixed bottom-3 left-1/2 -translate-x-1/2 px-4 py-1.5 bg-black/80 dark:bg-white/80 backdrop-blur-md text-white dark:text-black text-[10px] font-semibold rounded-full shadow-lg z-[60] border border-white/10 dark:border-black/10 transition-all active:scale-95 flex items-center justify-center gap-2">
      <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2">
        <path stroke-linecap="round" stroke-linejoin="round" d="M4 6h16M4 12h16m-7 6h7" />
      </svg>
      Menu
      <template v-if="organizationName">
        <span class="h-3 w-px bg-white/25 dark:bg-black/20" aria-hidden="true"></span>
        <span data-test="menu-organization" class="max-w-40 truncate font-normal text-white/70 dark:text-black/60" :title="organizationName">{{ organizationName }}</span>
      </template>
    </button>

    <!-- Overlay for mobile menu -->
    <div v-if="isMobileMenuOpen" @click="isMobileMenuOpen = false" class="md:hidden fixed inset-0 bg-black/70 backdrop-blur-sm z-[90]"></div>

    <!-- Sidebar -->
    <nav v-if="!isLoginPage"
         :class="[
           isMobileMenuOpen ? 'flex' : 'hidden', 'md:flex fixed inset-y-0 left-0 z-[100] transform bg-white md:bg-zinc-100 dark:bg-zinc-950 md:relative md:translate-x-0',
           'text-gray-900 dark:text-zinc-100 shrink-0 flex-col h-full transition-all duration-300 ease-in-out',
           // The open phone drawer is fixed to the screen, so it keeps clear of the notch and the home indicator itself.
           'max-md:pt-[env(safe-area-inset-top)] max-md:pb-[env(safe-area-inset-bottom)] max-md:pl-[env(safe-area-inset-left)]',
           isCollapsed && !isMobileMenuOpen ? 'w-16' : 'w-64',
           isMobileMenuOpen ? 'w-[280px] shadow-2xl' : ''
         ]">
      <div :class="[isCollapsed ? 'px-2 py-4' : 'p-4 md:px-2']" class="flex flex-col min-h-0 grow">
        <!-- Sidebar Header -->
        <div :class="[
          'relative border-b border-transparent pb-1 flex transition-all duration-300',
          isCollapsed ? 'flex-col items-center gap-2' : 'flex-row items-center gap-1'
        ]">
          <div :class="[
            'flex items-center p-1 transition-all duration-300',
            isCollapsed ? 'justify-center w-full' : 'grow min-w-0'
          ]">
            <div class="flex items-center gap-2.5 min-w-0">
              <div class="w-8 h-8 flex items-center justify-center shrink-0">
                <svg viewBox="0 0 24 24" class="w-6 h-6 text-gray-700 dark:text-zinc-100" fill="none" xmlns="http://www.w3.org/2000/svg">
                  <path d="M21 16V8a2 2 0 0 0-1-1.73l-7-4a2 2 0 0 0-2 0l-7 4A2 2 0 0 0 3 8v8a2 2 0 0 0 1 1.73l7 4a2 2 0 0 0 2 0l7-4A2 2 0 0 0 21 16z" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/>
                  <path d="M12 7l-3.5 8" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/>
                  <path d="M12 7l3.5 8" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/>
                  <path d="M9.5 12h5" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/>
                </svg>
              </div>
              <span v-if="!isCollapsed || isMobileMenuOpen" class="text-sm font-bold truncate text-gray-800 dark:text-zinc-200">AgentRQ</span>
            </div>
          </div>

          <!-- Collapse Toggle -->
          <button @click="isCollapsed = !isCollapsed"
                  class="hidden md:inline-flex items-center justify-center text-gray-500 hover:text-gray-900 dark:hover:text-white size-8 transition-all duration-200 shrink-0 rounded-sm hover:bg-gray-100 dark:hover:bg-zinc-800"
                  :title="isCollapsed ? 'Expand sidebar' : 'Collapse sidebar'">
            <svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"
                 :class="['transition-transform duration-300', isCollapsed ? 'rotate-180' : '']">
              <path d="m15 18-6-6 6-6" />
            </svg>
          </button>
        </div>

        <!-- The shell parts' switches, such as Me | Team; see shellParts.js. -->
        <component :is="part.switcher" v-for="part in switchers" :key="part.name"
                   class="px-2 mt-3" :collapsed="isCollapsed && !isMobileMenuOpen" />
        <!-- On a server without teams, core's own Me | Team, its Team side a
             note on AgentRQ Pro; see proEntries.js. -->
        <ProTeamSwitch v-if="proTeams && !closedAccount" class="px-2 mt-3" :collapsed="isCollapsed && !isMobileMenuOpen" />

        <div class="space-y-0.5 overflow-y-auto custom-scrollbar flex-1 min-h-0 px-2" :class="{ 'mt-6': isCollapsed && !isMobileMenuOpen }">
          <!-- A closed account can use none of these: each would send it to
               the add-on's page. A page mode's own sidebar, such as a team's,
               takes yours' place. -->
          <template v-if="closedAccount" />
          <component :is="modeParts.sidebar" v-else-if="modeParts.sidebar" :expanded="!isCollapsed || isMobileMenuOpen" :show-tooltip="showTooltip" :hide-tooltip="hideTooltip" />
          <template v-else>
          <div v-if="!isCollapsed || isMobileMenuOpen" class="p-2 border-gray-200/50 dark:border-zinc-600/50">
            <span class="text-[11px] font-medium text-gray-500 dark:text-zinc-400">Overview</span>
          </div>
          <!-- Folded, there is no room for the workspaces: this unfolds them. -->
          <button v-if="isCollapsed && !isMobileMenuOpen" type="button" data-test="sidebar-unfold-workspaces" aria-label="Workspaces"
              @click="hideTooltip(); isCollapsed = false" @mouseenter="showTooltip($event, 'Workspaces')" @mouseleave="hideTooltip"
              class="w-full flex items-center justify-center px-2 py-1.5 text-xs transition-all duration-150 rounded-md text-gray-500 dark:text-zinc-400 hover:bg-gray-200 dark:hover:bg-zinc-700 hover:text-gray-900 dark:hover:text-zinc-50">
            <svg class="w-4 h-4 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5">
              <path stroke-linecap="round" stroke-linejoin="round" :d="WORKSPACE_ICON" />
            </svg>
          </button>

          <router-link to="/pano"
              @mouseenter="showTooltip($event, 'Pano')" @mouseleave="hideTooltip"
              class="flex items-center gap-2.5 px-2 py-1.5 text-xs transition-all duration-150 rounded-md"
              :class="[
                (isCollapsed && !isMobileMenuOpen) ? 'justify-center' : '',
                $route.path.startsWith('/pano') ? 'bg-gray-200 dark:bg-zinc-800 text-black dark:text-white' : 'text-gray-500 dark:text-zinc-400 hover:bg-gray-200 dark:hover:bg-zinc-700 hover:text-gray-900 dark:hover:text-zinc-50'
              ]">
            <svg class="w-4 h-4 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5">
              <path transform="rotate(-5 12 12)" stroke-linecap="round" stroke-linejoin="round" d="M5 4h14a1 1 0 0 1 1 1v10l-5 5H5a1 1 0 0 1-1-1V5a1 1 0 0 1 1-1zM20 15h-4a1 1 0 0 0-1 1v4" />
            </svg>
            <span v-if="!isCollapsed || isMobileMenuOpen">Pano</span>
          </router-link>

          <!-- On a server without projects, a row that opens a note on AgentRQ Pro. -->
          <ProProjectsRow v-if="proProjects" :expanded="!isCollapsed || isMobileMenuOpen" :show-tooltip="showTooltip" :hide-tooltip="hideTooltip" />

          <!-- The task lists and the board, as a team's Tasks: the board when it
               was the last pick, on a screen large enough for it. -->
          <router-link :to="tasksPage" data-test="sidebar-tasks"
              @mouseenter="showTooltip($event, 'Tasks')" @mouseleave="hideTooltip"
              class="flex items-center gap-2.5 px-2 py-1.5 text-xs transition-all duration-150 rounded-md"
              :class="[
                (isCollapsed && !isMobileMenuOpen) ? 'justify-center' : '',
                ($route.path.startsWith('/kanban') || $route.path === '/tasks/active') ? 'bg-gray-200 dark:bg-zinc-800 text-black dark:text-white' : 'text-gray-500 dark:text-zinc-400 hover:bg-gray-200 dark:hover:bg-zinc-700 hover:text-gray-900 dark:hover:text-zinc-50'
              ]">
            <svg class="w-4 h-4 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5">
              <path stroke-linecap="round" stroke-linejoin="round" d="M4 5a1 1 0 011-1h3a1 1 0 011 1v14a1 1 0 01-1 1H5a1 1 0 01-1-1V5zM15 5a1 1 0 011-1h3a1 1 0 011 1v9a1 1 0 01-1 1h-3a1 1 0 01-1-1V5z" />
            </svg>
            <span v-if="!isCollapsed || isMobileMenuOpen">Tasks</span>
          </router-link>

          <router-link to="/analytics"
              @mouseenter="showTooltip($event, 'Analytics')" @mouseleave="hideTooltip"
              class="flex items-center gap-2.5 px-2 py-1.5 text-xs transition-all duration-150 rounded-md"
              :class="[
                (isCollapsed && !isMobileMenuOpen) ? 'justify-center' : '',
                $route.path.startsWith('/analytics') ? 'bg-gray-200 dark:bg-zinc-800 text-black dark:text-white' : 'text-gray-500 dark:text-zinc-400 hover:bg-gray-200 dark:hover:bg-zinc-700 hover:text-gray-900 dark:hover:text-zinc-50'
              ]">
            <svg class="w-4 h-4 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5">
              <path stroke-linecap="round" stroke-linejoin="round" :d="TOOLBAR_ICONS.analytics" />
            </svg>
            <span v-if="!isCollapsed || isMobileMenuOpen">Analytics</span>
          </router-link>

          <template v-if="!isCollapsed || isMobileMenuOpen">
            <div class="flex items-center justify-between py-2 pl-2 pr-[5px]">
              <span class="text-[11px] font-medium text-gray-500 dark:text-zinc-400">Workspaces</span>
              <router-link to="/workspaces/new" data-test="sidebar-new-workspace" title="New workspace" aria-label="New workspace"
                  class="size-5 -my-1 flex items-center justify-center rounded text-gray-500 dark:text-zinc-400 hover:bg-gray-200 dark:hover:bg-zinc-700 hover:text-gray-900 dark:hover:text-zinc-50">
                <svg class="size-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M12 5v14M5 12h14" /></svg>
              </router-link>
            </div>

            <SidebarWorkspaces :workspaces="workspaces" :overview="taskOverview" :show-tooltip="showTooltip" :hide-tooltip="hideTooltip" />
          </template>

          <!-- The task lists by status, as icons while the sidebar is folded; opened,
               the sidebar leaves them to the Tasks page's own switcher. -->
          <template v-if="isCollapsed && !isMobileMenuOpen">
            <router-link to="/tasks/scheduled"
                @mouseenter="showTooltip($event, 'Scheduled')" @mouseleave="hideTooltip"
                class="flex items-center justify-center gap-2.5 px-2 py-1.5 text-xs transition-all duration-150 rounded-md"
                :class="$route.path === '/tasks/scheduled' ? 'bg-gray-200 dark:bg-zinc-800 text-black dark:text-white' : 'text-gray-500 dark:text-zinc-400 hover:bg-gray-200 dark:hover:bg-zinc-700 hover:text-gray-900 dark:hover:text-zinc-50'">
              <svg class="w-4 h-4 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5">
                 <path stroke-linecap="round" stroke-linejoin="round" d="M12 8v4l3 3m6-3a9 9 0 11-18 0 9 9 0 0118 0z" />
              </svg>
            </router-link>

            <router-link to="/tasks/pending"
                @mouseenter="showTooltip($event, 'Pending on Me')" @mouseleave="hideTooltip"
                class="flex items-center justify-center gap-2.5 px-2 py-1.5 text-xs transition-all duration-150 rounded-md"
                :class="$route.path === '/tasks/pending' ? 'bg-gray-200 dark:bg-zinc-800 text-black dark:text-white' : 'text-gray-500 dark:text-zinc-400 hover:bg-gray-200 dark:hover:bg-zinc-700 hover:text-gray-900 dark:hover:text-zinc-50'">
              <svg class="w-4 h-4 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5">
                 <path stroke-linecap="round" stroke-linejoin="round" d="M10 9v6m4-6v6m7-3a9 9 0 11-18 0 9 9 0 0118 0z" />
              </svg>
            </router-link>

            <router-link to="/tasks/notstarted"
                @mouseenter="showTooltip($event, 'Not Started')" @mouseleave="hideTooltip"
                class="flex items-center justify-center gap-2.5 px-2 py-1.5 text-xs transition-all duration-150 rounded-md"
                :class="$route.path === '/tasks/notstarted' ? 'bg-gray-200 dark:bg-zinc-800 text-black dark:text-white' : 'text-gray-500 dark:text-zinc-400 hover:bg-gray-200 dark:hover:bg-zinc-700 hover:text-gray-900 dark:hover:text-zinc-50'">
              <svg class="w-4 h-4 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5">
                 <path stroke-linecap="round" stroke-linejoin="round" d="M9 5H7a2 2 0 00-2 2v12a2 2 0 002 2h10a2 2 0 002-2V7a2 2 0 00-2-2h-2M9 5a2 2 0 002 2h2a2 2 0 002-2M9 5a2 2 0 012-2h2a2 2 0 012 2" />
              </svg>
            </router-link>

            <router-link to="/tasks/ongoing"
                @mouseenter="showTooltip($event, 'Ongoing')" @mouseleave="hideTooltip"
                class="flex items-center justify-center gap-2.5 px-2 py-1.5 text-xs transition-all duration-150 rounded-md"
                :class="$route.path === '/tasks/ongoing' ? 'bg-gray-200 dark:bg-zinc-800 text-black dark:text-white' : 'text-gray-500 dark:text-zinc-400 hover:bg-gray-200 dark:hover:bg-zinc-700 hover:text-gray-900 dark:hover:text-zinc-50'">
              <svg class="w-4 h-4 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5">
                 <path stroke-linecap="round" stroke-linejoin="round" d="M13 10V3L4 14h7v7l9-11h-7z" />
              </svg>
            </router-link>

            <router-link to="/tasks/completed"
                @mouseenter="showTooltip($event, 'Completed')" @mouseleave="hideTooltip"
                class="flex items-center justify-center gap-2.5 px-2 py-1.5 text-xs transition-all duration-150 rounded-md"
                :class="$route.path === '/tasks/completed' ? 'bg-gray-200 dark:bg-zinc-800 text-black dark:text-white' : 'text-gray-500 dark:text-zinc-400 hover:bg-gray-200 dark:hover:bg-zinc-700 hover:text-gray-900 dark:hover:text-zinc-50'">
              <svg class="w-4 h-4 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5">
                 <path stroke-linecap="round" stroke-linejoin="round" d="M9 12l2 2 4-4m6 2a9 9 0 11-18 0 9 9 0 0118 0z" />
              </svg>
            </router-link>
          </template>

          <div v-if="!isCollapsed || isMobileMenuOpen" class="p-2 border-gray-200/50 dark:border-zinc-600/50">
            <span class="text-[11px] font-medium text-gray-500 dark:text-zinc-400">Advanced</span>
          </div>
          <div v-else class="mt-4 pt-4 border-t border-gray-200/50 dark:border-zinc-600/50"></div>

          <router-link to="/events"
              @mouseenter="showTooltip($event, 'Events')" @mouseleave="hideTooltip"
              class="flex items-center gap-2.5 px-2 py-1.5 text-xs transition-all duration-150 rounded-md"
              :class="[
                (isCollapsed && !isMobileMenuOpen) ? 'justify-center' : '',
                $route.path.startsWith('/events') ? 'bg-gray-200 dark:bg-zinc-800 text-black dark:text-white' : 'text-gray-500 dark:text-zinc-400 hover:bg-gray-200 dark:hover:bg-zinc-700 hover:text-gray-900 dark:hover:text-zinc-50'
              ]">
            <svg class="w-4 h-4 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5">
              <path stroke-linecap="round" stroke-linejoin="round" d="M9.348 14.651a3.75 3.75 0 010-5.303m5.304-.002a3.75 3.75 0 010 5.304m-7.425 2.122a6.75 6.75 0 010-9.546m9.546.001a6.75 6.75 0 010 9.545m-11.667 2.121a9.75 9.75 0 010-13.788m13.788.001a9.75 9.75 0 010 13.787M12 12h.008v.008H12V12z" />
            </svg>
            <span v-if="!isCollapsed || isMobileMenuOpen">Events</span>
          </router-link>

          <router-link to="/workflows"
              @mouseenter="showTooltip($event, 'Workflows')" @mouseleave="hideTooltip"
              class="flex items-center gap-2.5 px-2 py-1.5 text-xs transition-all duration-150 rounded-md"
              :class="[
                (isCollapsed && !isMobileMenuOpen) ? 'justify-center' : '',
                $route.path.startsWith('/workflows') ? 'bg-gray-200 dark:bg-zinc-800 text-black dark:text-white' : 'text-gray-500 dark:text-zinc-400 hover:bg-gray-200 dark:hover:bg-zinc-700 hover:text-gray-900 dark:hover:text-zinc-50'
              ]">
            <svg class="w-4 h-4 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5">
              <path stroke-linecap="round" stroke-linejoin="round" d="M7.217 10.907a2.25 2.25 0 100 2.186m0-2.186c.18.324.283.696.283 1.093s-.103.769-.283 1.093m0-2.186l9.566-5.314m-9.566 7.5l9.566 5.314m0 0a2.25 2.25 0 103.935 2.186 2.25 2.25 0 00-3.935-2.186zm0-12.814a2.25 2.25 0 103.933-2.185 2.25 2.25 0 00-3.933 2.185z" />
            </svg>
            <span v-if="!isCollapsed || isMobileMenuOpen">Workflows</span>
          </router-link>

          <!-- Desktop only: extensions run in the app, so the browser has
               nothing to show. Absent rather than disabled, and branched on the
               platform store rather than by sniffing for the bridge. -->
          <router-link v-if="platformStore.isDesktop" to="/extensions"
              @mouseenter="showTooltip($event, 'Extensions')" @mouseleave="hideTooltip"
              class="flex items-center gap-2.5 px-2 py-1.5 text-xs transition-all duration-150 rounded-md"
              :class="[
                (isCollapsed && !isMobileMenuOpen) ? 'justify-center' : '',
                $route.path.startsWith('/extensions') ? 'bg-gray-200 dark:bg-zinc-800 text-black dark:text-white' : 'text-gray-500 dark:text-zinc-400 hover:bg-gray-200 dark:hover:bg-zinc-700 hover:text-gray-900 dark:hover:text-zinc-50'
              ]">
            <svg class="w-4 h-4 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5">
              <path stroke-linecap="round" stroke-linejoin="round" d="M14.25 6.087c0-.355.186-.676.401-.959.221-.29.349-.634.349-1.003 0-1.036-1.007-1.875-2.25-1.875s-2.25.84-2.25 1.875c0 .369.128.713.349 1.003.215.283.401.604.401.959v0a.64.64 0 01-.657.643 48.39 48.39 0 01-4.163-.3c.186 1.613.293 3.25.315 4.907a.656.656 0 01-.658.663v0c-.355 0-.676-.186-.959-.401a1.647 1.647 0 00-1.003-.349c-1.036 0-1.875 1.007-1.875 2.25s.84 2.25 1.875 2.25c.369 0 .713-.128 1.003-.349.283-.215.604-.401.959-.401v0c.31 0 .555.26.532.57a48.039 48.039 0 01-.642 5.056c1.518.19 3.058.309 4.616.354a.64.64 0 00.657-.643v0c0-.355-.186-.676-.401-.959a1.647 1.647 0 01-.349-1.003c0-1.035 1.007-1.875 2.25-1.875s2.25.84 2.25 1.875c0 .369-.128.713-.349 1.003-.215.283-.4.604-.4.959v0c0 .333.277.599.61.58a48.1 48.1 0 005.427-.63 48.05 48.05 0 00.582-4.717.532.532 0 00-.533-.57v0c-.355 0-.676.186-.959.401-.29.221-.634.349-1.003.349-1.035 0-1.875-1.007-1.875-2.25s.84-2.25 1.875-2.25c.37 0 .713.128 1.003.349.283.215.604.401.96.401v0a.656.656 0 00.658-.663 48.422 48.422 0 00-.37-5.36c-1.886.342-3.81.542-5.766.59a.658.658 0 01-.663-.658v0z" />
            </svg>
            <span v-if="!isCollapsed || isMobileMenuOpen">Extensions</span>
          </router-link>

          <!-- What extensions contributed, under the screen that manages them.
               Indented rather than mixed in with our own items, so it stays
               visible which rows came from where. -->
          <router-link v-for="page in extensionPages" :key="page.to" :to="page.to"
              @mouseenter="showTooltip($event, `${page.label} — ${page.owner}`)" @mouseleave="hideTooltip"
              class="flex items-center gap-2.5 py-1.5 text-xs transition-all duration-150 rounded-md"
              :class="[
                (isCollapsed && !isMobileMenuOpen) ? 'justify-center px-2' : 'pl-7 pr-2',
                $route.path === page.to ? 'bg-gray-200 dark:bg-zinc-800 text-black dark:text-white' : 'text-gray-500 dark:text-zinc-400 hover:bg-gray-200 dark:hover:bg-zinc-700 hover:text-gray-900 dark:hover:text-zinc-50'
              ]">
            <span class="w-1.5 h-1.5 rounded-full bg-current shrink-0 opacity-50"></span>
            <span v-if="!isCollapsed || isMobileMenuOpen" class="truncate">{{ page.label }}</span>
          </router-link>

          <router-link to="/machines"
              @mouseenter="showTooltip($event, 'Machines')" @mouseleave="hideTooltip"
              class="flex items-center gap-2.5 px-2 py-1.5 text-xs transition-all duration-150 rounded-md"
              :class="[
                (isCollapsed && !isMobileMenuOpen) ? 'justify-center' : '',
                $route.path.startsWith('/machines') ? 'bg-gray-200 dark:bg-zinc-800 text-black dark:text-white' : 'text-gray-500 dark:text-zinc-400 hover:bg-gray-200 dark:hover:bg-zinc-700 hover:text-gray-900 dark:hover:text-zinc-50'
              ]">
            <svg class="w-4 h-4 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5">
              <path stroke-linecap="round" stroke-linejoin="round" :d="MACHINE_ICON" />
            </svg>
            <span v-if="!isCollapsed || isMobileMenuOpen">Machines</span>
          </router-link>
          </template>
        </div>

        <!-- Sidebar Footer -->
        <div class="mt-auto px-2 pt-4 space-y-0.5">

          <!-- Report an issue: a dialog that fills GitHub's new-issue form -->
          <button type="button" data-test="report-issue" @click="openOverlay('report-issue')"
             @mouseenter="(isCollapsed && !isMobileMenuOpen) && showTooltip($event, 'Report an issue')" @mouseleave="hideTooltip"
             class="w-full flex items-center gap-2.5 px-2 py-1.5 text-xs rounded-md text-gray-400 dark:text-zinc-600 hover:bg-gray-200 dark:hover:bg-zinc-800 hover:text-gray-900 dark:hover:text-white transition-colors"
             :class="(isCollapsed && !isMobileMenuOpen) ? 'justify-center' : ''">
            <svg class="w-4 h-4 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5">
              <path stroke-linecap="round" stroke-linejoin="round" d="M21 12a9 9 0 11-18 0 9 9 0 0118 0zM13.5 12a1.5 1.5 0 11-3 0 1.5 1.5 0 013 0z" />
            </svg>
            <span v-if="!isCollapsed || isMobileMenuOpen" class="flex-1 text-left leading-4">Report an issue</span>
          </button>

          <!-- Guidelines, a row like the nav's own, with the version beside it -->
          <a href="https://agentrq.com/guidelines/" target="_blank" rel="noopener noreferrer"
             @mouseenter="(isCollapsed && !isMobileMenuOpen) && showTooltip($event, 'Guidelines')" @mouseleave="hideTooltip"
             class="flex items-center gap-2.5 px-2 py-1.5 text-xs rounded-md text-gray-400 dark:text-zinc-600 hover:bg-gray-200 dark:hover:bg-zinc-800 hover:text-gray-900 dark:hover:text-white transition-colors"
             :class="(isCollapsed && !isMobileMenuOpen) ? 'justify-center' : ''">
            <svg class="w-4 h-4 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5">
              <path stroke-linecap="round" stroke-linejoin="round" d="M12 6.042A8.967 8.967 0 006 3.75c-1.052 0-2.062.18-3 .512v14.25A8.987 8.987 0 016 18c2.305 0 4.408.867 6 2.292m0-14.25a8.966 8.966 0 016-2.292c1.052 0 2.062.18 3 .512v14.25A8.987 8.987 0 0018 18a8.967 8.967 0 00-6 2.292m0-14.25v14.25" />
            </svg>
            <template v-if="!isCollapsed || isMobileMenuOpen">
              <span class="flex-1 leading-4">Guidelines</span>
              <span class="text-[10px] leading-4 text-gray-400 dark:text-zinc-600 font-mono">v{{ appVersion }}</span>
            </template>
          </a>

          <!-- User Profile -->
          <div ref="userMenuRef" class="relative overflow-visible"
               :class="(!isCollapsed || isMobileMenuOpen) ? 'mt-2 pt-2 border-t border-gray-300/50 dark:border-zinc-600/50' : ''">
            <!-- User Menu Popover -->
            <Transition enter-active-class="transition duration-150 ease-out" enter-from-class="opacity-0 scale-95 translate-y-1"
                        leave-active-class="transition duration-100 ease-in" leave-to-class="opacity-0 scale-95 translate-y-1">
            <div v-if="isUserMenuOpen" role="menu"
                 :class="[
                   'absolute bg-white dark:bg-zinc-900 border border-gray-200/80 dark:border-zinc-700/70 rounded-xl shadow-[0_12px_32px_-8px_rgba(0,0,0,0.18)] dark:shadow-[0_12px_32px_-8px_rgba(0,0,0,0.6)] p-1 z-[110]',
                   (isCollapsed && !isMobileMenuOpen) ? 'left-full bottom-0 ml-2 w-64 origin-bottom-left' : 'bottom-full left-0 right-0 mb-2 origin-bottom'
                 ]">
              <div class="flex items-center gap-2.5 px-[3px] pt-1.5 pb-2.5">
                <div class="w-8 h-8 shrink-0 rounded-full bg-gray-100 dark:bg-zinc-800 flex items-center justify-center text-xs font-semibold text-gray-600 dark:text-zinc-300 overflow-hidden">
                  <img v-if="user?.picture" :src="user.picture" class="w-full h-full object-cover" alt="" />
                  <span v-else>{{ user?.name?.charAt(0) || user?.email?.charAt(0) || '?' }}</span>
                </div>
                <div class="min-w-0 flex-1">
                  <p class="text-[13px] font-medium text-gray-900 dark:text-zinc-100 truncate" :title="user?.email">{{ user?.name || user?.email || 'Loading…' }}</p>
                  <p v-if="user?.name && user?.email" class="text-xs text-gray-500 dark:text-zinc-400 truncate" :title="user.email">{{ user.email }}</p>
                  <p v-if="activeProfile" class="text-[11px] text-gray-400 dark:text-zinc-500 truncate" :title="activeProfile.serverUrl">{{ activeProfile.label }}<template v-if="activeProfile.serverUrl"> · {{ activeProfile.serverUrl }}</template></p>
                  <!-- The profile you have just signed in on is the one that
                       turns out to be the duplicate, so this belongs here as
                       well as in the list below. -->
                  <p v-if="activeProfile && profileDuplicate(activeProfile)" class="text-[11px] font-medium text-amber-600 dark:text-amber-500 truncate">{{ profileDuplicate(activeProfile) }}</p>
                </div>
              </div>

              <!-- The accounts an add-on lets this person work on. -->
              <template v-if="showAccounts">
                <div class="h-px bg-gray-100 dark:bg-zinc-800 mx-1 my-1"></div>
                <AccountList :accounts="accounts" :current="currentAccount" :disabled="switchingAccount" :failed="listFailed"
                             @choose="chooseAccount" @retry="readAccountList(user)" />
              </template>

              <!-- Other profiles. Desktop only: each is a separate session, which
                   a browser tab cannot give us. Not on macOS, where the title
                   bar's profile card switches them instead. -->
              <template v-if="showProfiles">
                <div class="h-px bg-gray-100 dark:bg-zinc-800 mx-1 my-1"></div>
                <ProfileList class="py-1.5"
                             :profiles="profiles" :disabled="switchingProfile"
                             @switch="switchToProfile" @remove="removeProfile" @add="addProfile" />
              </template>

              <div class="h-px bg-gray-100 dark:bg-zinc-800 mx-1 my-1"></div>

              <div class="flex items-center gap-2.5 pl-[3px] pr-1 py-1.5">
                <svg class="w-4 h-4 shrink-0 text-gray-400 dark:text-zinc-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.75"><path stroke-linecap="round" stroke-linejoin="round" d="M4.098 19.902a3.75 3.75 0 005.304 0l6.401-6.402M6.75 21A3.75 3.75 0 013 17.25V4.125C3 3.504 3.504 3 4.125 3h5.25c.621 0 1.125.504 1.125 1.125v4.072M6.75 21a3.75 3.75 0 003.75-3.75V8.197M6.75 21h13.125c.621 0 1.125-.504 1.125-1.125v-5.25c0-.621-.504-1.125-1.125-1.125h-4.072M10.5 8.197l2.88-2.88c.438-.439 1.15-.439 1.59 0l3.712 3.713c.44.44.44 1.152 0 1.59l-2.879 2.88M6.75 17.25h.008v.008H6.75v-.008z" /></svg>
                <span class="flex-1 text-[13px] text-gray-700 dark:text-zinc-200">Theme</span>
                <div class="flex items-center gap-0.5 bg-gray-100 dark:bg-zinc-800 p-0.5 rounded-lg">
                  <button @click="themeStore.setTheme('light')"
                          :class="['flex justify-center p-1 rounded-md transition-colors', themeStore.theme === 'light' ? 'bg-white dark:bg-zinc-600 shadow-sm text-gray-900 dark:text-white' : 'text-gray-400 hover:text-gray-700 dark:hover:text-zinc-200']"
                          title="Light Mode">
                    <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 3v1m0 16v1m9-9h-1M4 12H3m15.364 6.364l-.707-.707M6.343 6.343l-.707-.707m12.728 0l-.707.707M6.343 17.657l-.707.707M16 12a4 4 0 11-8 0 4 4 0 018 0z" /></svg>
                  </button>
                  <button @click="themeStore.setTheme('dark')"
                          :class="['flex justify-center p-1 rounded-md transition-colors', themeStore.theme === 'dark' ? 'bg-white dark:bg-zinc-600 shadow-sm text-gray-900 dark:text-white' : 'text-gray-400 hover:text-gray-700 dark:hover:text-zinc-200']"
                          title="Dark Mode">
                    <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M20.354 15.354A9 9 0 018.646 3.646 9.003 9.003 0 0012 21a9.003 9.003 0 008.354-5.646z" /></svg>
                  </button>
                  <button @click="themeStore.setTheme('system')"
                          :class="['flex justify-center p-1 rounded-md transition-colors', themeStore.theme === 'system' ? 'bg-white dark:bg-zinc-600 shadow-sm text-gray-900 dark:text-white' : 'text-gray-400 hover:text-gray-700 dark:hover:text-zinc-200']"
                          title="System Default">
                    <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M9.75 17L9 20l-1 1h8l-1-1-.75-3M3 13h18M5 17h14a2 2 0 002-2V5a2 2 0 00-2-2H5a2 2 0 00-2 2v10a2 2 0 002 2z" /></svg>
                  </button>
                </div>
              </div>

              <div class="h-px bg-gray-100 dark:bg-zinc-800 mx-1 my-1"></div>

              <!-- The account's own settings, which hold in every workspace. -->
              <router-link to="/settings" role="menuitem" data-test="account-settings-link" @click="isUserMenuOpen = false"
                           class="group/settings w-full flex items-center gap-2.5 px-[3px] py-1.5 rounded-lg text-[13px] text-gray-700 dark:text-zinc-200 hover:bg-gray-100 dark:hover:bg-zinc-800 transition-colors">
                <svg class="w-4 h-4 shrink-0 text-gray-400 dark:text-zinc-500 group-hover/settings:text-gray-600 dark:group-hover/settings:text-zinc-300" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.75">
                  <path stroke-linecap="round" stroke-linejoin="round" d="M10.343 3.94c.09-.542.56-.94 1.11-.94h1.093c.55 0 1.02.398 1.11.94l.149.894c.07.424.384.764.78.93.398.164.855.142 1.205-.108l.737-.527a1.125 1.125 0 011.45.12l.773.774c.39.389.44 1.002.12 1.45l-.527.737c-.25.35-.272.806-.107 1.204.165.397.505.71.93.78l.893.15c.543.09.94.559.94 1.109v1.094c0 .55-.397 1.02-.94 1.11l-.894.149c-.424.07-.764.383-.929.78-.165.398-.143.854.107 1.204l.527.738c.32.447.269 1.06-.12 1.45l-.774.773a1.125 1.125 0 01-1.449.12l-.738-.527c-.35-.25-.806-.272-1.203-.107-.398.165-.71.505-.781.929l-.149.894c-.09.542-.56.94-1.11.94h-1.094c-.55 0-1.019-.398-1.11-.94l-.148-.894c-.071-.424-.384-.764-.781-.93-.398-.164-.854-.142-1.204.108l-.738.527c-.447.32-1.06.269-1.45-.12l-.773-.774a1.125 1.125 0 01-.12-1.45l.527-.737c.25-.35.272-.806.108-1.204-.165-.397-.506-.71-.93-.78l-.894-.15c-.542-.09-.94-.56-.94-1.109v-1.094c0-.55.398-1.02.94-1.11l.894-.149c.424-.07.765-.383.93-.78.165-.398.143-.854-.108-1.204l-.526-.738a1.125 1.125 0 01.12-1.45l.773-.773a1.125 1.125 0 011.45-.12l.737.527c.35.25.807.272 1.204.107.397-.165.71-.505.78-.929l.15-.894z" />
                  <path stroke-linecap="round" stroke-linejoin="round" d="M15 12a3 3 0 11-6 0 3 3 0 016 0z" />
                </svg>
                Settings
              </router-link>

              <button v-if="platformStore.isWeb && canInstall" @click="installApp" role="menuitem" class="group/install w-full flex items-center gap-2.5 px-[3px] py-1.5 rounded-lg text-[13px] text-gray-700 dark:text-zinc-200 hover:bg-gray-100 dark:hover:bg-zinc-800 transition-colors">
                <svg class="w-4 h-4 shrink-0 text-gray-400 dark:text-zinc-500 group-hover/install:text-gray-600 dark:group-hover/install:text-zinc-300" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.75">
                  <path stroke-linecap="round" stroke-linejoin="round" d="M3 16.5v2.25A2.25 2.25 0 005.25 21h13.5A2.25 2.25 0 0021 18.75V16.5M16.5 12L12 16.5m0 0L7.5 12m4.5 4.5V3" />
                </svg>
                Install app
              </button>

              <button @click="askLogout" role="menuitem" class="group/logout w-full flex items-center gap-2.5 px-[3px] py-1.5 rounded-lg text-[13px] text-gray-700 dark:text-zinc-200 hover:bg-gray-100 dark:hover:bg-zinc-800 transition-colors">
                <svg class="w-4 h-4 shrink-0 text-gray-400 dark:text-zinc-500 group-hover/logout:text-gray-600 dark:group-hover/logout:text-zinc-300" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.75">
                  <path stroke-linecap="round" stroke-linejoin="round" d="M15.75 9V5.25A2.25 2.25 0 0013.5 3h-6a2.25 2.25 0 00-2.25 2.25v13.5A2.25 2.25 0 007.5 21h6a2.25 2.25 0 002.25-2.25V15m3 0l3-3m0 0l-3-3m3 3H9" />
                </svg>
                Log out
              </button>
            </div>
            </Transition>

            <!-- User Profile Button -->
            <button @click="isUserMenuOpen = !isUserMenuOpen" :aria-expanded="isUserMenuOpen" data-test="user-menu"
                    class="flex items-center gap-2.5 w-full px-2 py-1.5 rounded-md text-left transition-colors group outline-none focus-visible:ring-2 focus-visible:ring-gray-300 dark:focus-visible:ring-zinc-600"
                    :class="[
                      (isCollapsed && !isMobileMenuOpen) ? 'justify-center' : '',
                      isUserMenuOpen ? 'bg-gray-200 dark:bg-zinc-800' : 'hover:bg-gray-200 dark:hover:bg-zinc-700'
                    ]">
              <div class="w-4 h-4 shrink-0 text-[8px] rounded-full bg-white dark:bg-zinc-900 shadow-sm border border-gray-200 dark:border-zinc-700 flex items-center justify-center text-gray-700 dark:text-zinc-200 font-bold overflow-hidden">
                <img v-if="user?.picture" :src="user.picture" class="w-full h-full object-cover" alt="Profile" />
                <span v-else class="leading-4">{{ user?.name?.charAt(0) || user?.email?.charAt(0) || '?' }}</span>
              </div>
              <template v-if="!isCollapsed || isMobileMenuOpen">
                <span class="flex-1 min-w-0 text-xs leading-4 font-medium text-gray-700 dark:text-zinc-200 truncate group-hover:text-gray-900 dark:group-hover:text-zinc-50">
                  {{ user?.name || user?.email || 'User' }}
                </span>
                <svg class="w-3.5 h-3.5 shrink-0 text-gray-400 dark:text-zinc-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M8.25 15L12 18.75 15.75 15m-7.5-6L12 5.25 15.75 9" /></svg>
              </template>
            </button>
          </div>
        </div>

      </div>
    </nav>

    <!-- A chat opened from the Pano, in a card of its own left of the page.
         Here, not beside the page's <main>: that one is the v-else of this. -->
    <PanoChatColumn v-if="!isLoginPage && panoChatOpen" :flush-top="titleBarTabs.length > 0" />

    <!-- Login View -->
    <main v-if="isLoginPage" class="grow h-full bg-white dark:bg-zinc-950 flex flex-col overflow-hidden">
      <!-- Where somebody refused their account lands when they could not be
           moved to their own: above the sign-in page, which covers the window. -->
      <PageAccountBanner class="relative z-[60]" />
      <router-view class="grow flex flex-col" />
    </main>

    <!-- App Content View -->
    <!-- Hidden, not unmounted, while the side panel takes the whole window:
         the page is still there, scrolled where it was, when it collapses. -->
    <!-- Under the title bar's workspace tabs the page starts at the bar's
         edge, so the open tab joins it; the Pano chat and the side panel
         follow, so their tops stay level with the page's. -->
    <main v-else :class="['grow min-w-0 p-0 md:pb-4 md:pr-4 h-full min-h-0', titleBarTabs.length ? '' : 'md:pt-4', 'flex-col relative bg-white md:bg-zinc-100 dark:bg-zinc-950', showSidePanel && sidePanel.state.full ? 'hidden' : panoChatOpen ? 'hidden lg:flex' : 'flex']">
      <div class="h-full overflow-y-auto min-w-0 md:rounded-sm scroll-smooth page-surface md:border border-gray-200 dark:border-zinc-800 no-scrollbar flex flex-col">
        <PageAccountBanner />
        <LicenseGraceBanner />
        <ClosedAccountBanner />
        <!-- Never unmounted by a route change — router-view is swapped inside
             it — so its size is also the size a page navigated to next is
             about to get. useLaunchTerminalSize.js reads it before a launch
             navigates to the terminal that has not been created yet. -->
        <div data-terminal-launch-area class="px-2 pt-4 pb-6 md:px-0 md:pt-2 md:pb-4 flex-1 min-h-0 flex flex-col">
          <router-view v-slot="{ Component, route: page }">
            <component :is="Component" :key="pageKey(page)" class="grow flex flex-col min-h-0 min-w-0" />
          </router-view>
        </div>
        <component :is="modeParts.bar" v-if="modeParts.bar" />
      </div>
    </main>

    <!-- The desktop side panel: a page beside the app, resized from its left edge. -->
    <SidePanel v-if="showSidePanel" :flush-top="titleBarTabs.length > 0" />

    <!-- Global Tooltip -->
    <!-- whitespace-pre, not nowrap: a tooltip may carry more than one line
         (the context gauge shows tokens and cost on separate lines), and
         neither should wrap. The interpolation sits tight against the tags so
         the preserved whitespace is only what the text itself holds. -->
    <div v-if="tooltipStore.visible"
      class="fixed z-[100] px-3 py-1.5 text-xs font-semibold text-black dark:text-white bg-white dark:bg-zinc-800 border border-gray-200 dark:border-zinc-700 rounded-sm shadow-lg pointer-events-none whitespace-pre"
      :style="tooltipStore.style">{{ tooltipStore.text }}</div>

    <!-- Global Toasts -->
    <Toast />

    <!-- Keyboard-driven overlays. Both are shell-level: the finder crosses
         workspaces, and the help sheet describes shortcuts a view may own. -->
    <!-- Gone with the person: each keeps what it last read or was typed. -->
    <template v-if="!isLoginPage">
    <CommandPalette :show="overlay === 'palette'" :shortcut-label="findTaskLabel" @close="closeOverlay()" />
    <WorkspaceSwitcher :show="overlay === 'switcher'" :current-workspace-id="currentWorkspaceId ?? ''" :overview="taskOverview" @close="closeOverlay()" />
    <WorkspaceSwitcher :show="overlay === 'new-task'" for-new-task :overview="taskOverview" @close="closeOverlay()" />
    <MachineSwitcher :show="overlay === 'machines'" :current-machine-id="currentMachineId(route)" @close="closeOverlay()" />
    <ShortcutsHelp :show="overlay === 'help'" :mac="isMacKeyboard" @close="closeOverlay()" />
    <ReportIssueModal :show="overlay === 'report-issue'" :version="appVersion" :platform="platformStore.platform"
                      @sent="recordUiAction(TELEMETRY_UI_ISSUE_REPORT, route)" @close="closeOverlay()" />
    </template>

    <!-- What a shortcut drew. It is here rather than in a view because `x` then
         a key works wherever you are, so what it opens has to as well. -->
    <ExtensionViewPanel v-if="extensionPanel" :view="extensionPanel" :values="extensionSurfaces.values"
                        @action="onExtensionPanelAction" @input="extensionSurfaces.setValue"
                        @submit="extensionSurfaces.submit" @close="extensionSurfaces.dismiss" />

    <!-- Removing a profile throws away its session, so it names the account it
         is about to sign out before it does. -->
    <DeleteModal :show="unsentToLose > 0" title="Log out" confirm-label="Log out"
                 :message="`Logging out deletes ${unsentToLose} unsent ${unsentToLose === 1 ? 'message' : 'messages'} still queued for an agent.`"
                 @close="unsentToLose = 0" @confirm="confirmLogout" />

    <DeleteModal :show="!!profileToRemove"
                 title="Remove profile"
                 :taskTitle="profileToRemove ? profileTitle(profileToRemove) : ''"
                 message="This signs that account out on this computer and forgets its session. Nothing on the server is deleted."
                 @close="profileToRemove = null" @confirm="confirmRemoveProfile" />

    <!-- Over the page, which keeps what was typed in it. -->
    <MaintenancePage v-if="maintenance && !onAdminPage(router)" />
  </div>
</template>

<script setup>
import { ref, computed, onMounted, onUnmounted, provide, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useRegisterSW } from 'virtual:pwa-register/vue'
import { progressLabel } from './desktop/useDesktopUpdates'
import { withUpdateProgress } from './composables/usePwaUpdateProgress'
import { loadTimeFormat } from './composables/useTimeFormat'
import { fetchUser, fetchWorkspaces, API_BASE_URL, TELEMETRY_UI_COPY_CODE, TELEMETRY_UI_COPY_LINK, TELEMETRY_UI_SHORTCUT_USE, TELEMETRY_UI_SIDE_PANEL_OPEN, TELEMETRY_UI_SIDE_PANEL_LINK, TELEMETRY_UI_ISSUE_REPORT, forgetUser } from './api'
// The whole module, because the WebMCP catalogue mirrors it function for
// function — naming each one here would be a second list to keep in step.
import * as api from './api'
import { addOnApi, addOnsOn, textLinks } from './addons'
import { onAdminPage } from './utils/adminPages'
import MaintenancePage from './components/MaintenancePage.vue'
import { MAINTENANCE_EVENT, askMaintenance, maintenance } from './utils/maintenance'
import { apiBreaker } from './utils/circuitBreaker'
import { ownOrigins } from './utils/regions'
import { setTextLinks } from './utils/textLinks'
import { useToasts } from './composables/useToasts'
import { reopenStreams, useEventBus } from './useEventBus'
import { duplicateNotice, profileDisplay } from './composables/useProfileDisplay'
import { useWindowTitle } from './composables/useWindowTitle'
import { connectWebMCP } from './composables/useWebMCP'
import { onWebMCPChange } from './composables/useWebMCPChanges'
import { recordUiAction } from './composables/useUiTelemetry'
import { startAcpRegistry } from './composables/useAcpRegistry'
import { usePlatformStore } from './stores/platformStore'
import {
  COPY_SELECTOR,
  copyLinkTarget,
  copyTargetFromEvent,
  isCodeCopyEvent,
  fileLinkFromEvent,
  panelLinkFromEvent,
  serverLinkFromEvent,
  rehomeServerLink,
  appLinkFromEvent,
  followFileLink,
  showCopied,
  writeClipboard,
} from './composables/useMarkdownLinks'
import { useThemeStore } from './stores/themeStore'
import { useTooltipStore } from './stores/tooltipStore'
import { useWorkspaceStore } from './stores/workspaceStore'
import { useFormat } from './composables/useFormat'
import { usePushNotifications } from './composables/usePushNotifications'
import { offerHomeScreen } from './utils/iosHomeScreen'
import { canInstall, promptInstall } from './utils/installPrompt'
import { followLaunchShortcut } from './utils/launchShortcut'
import { toastFor, createPresenceToasts } from './composables/useStreamToasts'
import { isToastSilenced } from './composables/useToastSilence'
import { createHiddenTabNotifier, pageUnattended, showSystemNotification } from './composables/useHiddenTabNotifications'
import Toast from './components/Toast.vue'
import DeleteModal from './components/DeleteModal.vue'
import SidebarWorkspaces from './components/SidebarWorkspaces.vue'
import ProProjectsRow from './components/ProProjectsRow.vue'
import ProTeamSwitch from './components/ProTeamSwitch.vue'
import { PROJECTS_ENTRY, TEAMS_ENTRY, proEntryShown } from './proEntries'
import { usePageMode } from './composables/usePageMode'
import { stripMode } from './pageModes'
import { shellPartsOn, shellSignInPaths } from './shellParts'
import { MACHINE_ICON, WORKSPACE_ICON } from './utils/icons'
import { TOOLBAR_ICONS } from './utils/toolbarIcons'
import { useTasksPage } from './composables/useTaskView'
import { coalesce, currentTask, indexOverview } from './composables/useWorkspaceOverview'
import { setBadge, waitingOnYou } from './composables/useAppBadge'
import { expiries } from './composables/useWaiting'
import DesktopTitleBar from './components/DesktopTitleBar.vue'
import ForkNameModal from './components/ForkNameModal.vue'
import { useForkActions, workspaceTabs } from './composables/useWorkspaceForks'
import SidePanel from './components/SidePanel.vue'
import PanoChatColumn from './components/PanoChatColumn.vue'
import { isPanoChatRoute } from './composables/usePano'
import { useSidePanel } from './composables/useSidePanel'
import { watchOverlays } from './composables/useOverlayOpen'
import ProfileList from './components/ProfileList.vue'
import { cacheTaskEvent, cacheToolCallEvent, connectCache, sharedCache } from './composables/useCachedTasks'
import { forgetCachedTask } from './composables/useCacheStorage'
import { countUnsent, forgetPerson, signedInHere, signedInLately } from './composables/useForgetPerson'
import { forgetPersonState, onForgetPerson, personEpoch } from './utils/personState'
import { cacheUser } from './composables/useLocalCache'
import { SWEEP_INTERVAL_MS, sweepIfDue, whenIdle } from './composables/useCacheRetention'
import CommandPalette from './components/CommandPalette.vue'
import ShortcutsHelp from './components/ShortcutsHelp.vue'
import ReportIssueModal from './components/ReportIssueModal.vue'
import WorkspaceSwitcher from './components/WorkspaceSwitcher.vue'
import MachineSwitcher from './components/MachineSwitcher.vue'
import { currentMachineId } from './composables/useMachineSwitcher'
import {
  SHORTCUTS,
  formatShortcut,
  newTaskRoute,
  routeWorkspaceId,
  useShortcuts,
  usesCommandKey,
} from './composables/useKeyboardShortcuts'
import { pageKey } from './pageKey'
import { useExtensionPages } from './composables/useExtensionPages'
import { useExtensionShortcuts } from './composables/useExtensionShortcuts'
import ExtensionViewPanel from './components/ExtensionViewPanel.vue'
import LicenseGraceBanner from './components/LicenseGraceBanner.vue'
import PageAccountBanner from './components/PageAccountBanner.vue'
import AccountList from './components/AccountList.vue'
import { useOrganizationName } from './composables/useOrganizationName'
import { useAccountList } from './composables/useAccountList'
import { switchAccount } from './composables/useAccountSwitch'
import { accountShown, refusal as accountRefusal } from './utils/pageAccount'
import ClosedAccountBanner from './components/ClosedAccountBanner.vue'
import { closedAccount } from './utils/closedAccount'
import { noAccount, noteNoAccount, openWithNoAccount } from './utils/noAccount'

const appVersion = __APP_VERSION__
// Desktop progress comes from the app's updater, the web's from the service worker.
const registeredSW = withUpdateProgress(useRegisterSW())
const { needRefresh, updateServiceWorker } = registeredSW
const updateProgress = registeredSW.progress ?? ref(null)
const dismissUpdateProgress = () => registeredSW.dismissProgress?.()

const isUpdating = ref(false)

const handleUpdateNow = async () => {
  isUpdating.value = true
  needRefresh.value = false
  try {
    await updateServiceWorker(true)
  } finally {
    // On the web the page has reloaded by now. On desktop a failed install
    // puts the offer back, and the banner has to be free to show it.
    isUpdating.value = false
  }
}

const { toKebabCase } = useFormat()

const route = useRoute()
const router = useRouter()
const { addToast, notifySuccess, notifyInfo, notifyError, notifyEvent } = useToasts()
// Public pages — the login, and the operator's admin pages — are drawn without
// the app around them: there is no signed-in user to build it for, and nothing
// of theirs is asked for. So are the pages of somebody with no account, once
// on one: the page they are moved off would load again if drawn anew.
// A page is known by its address, before it has loaded: until the first
// navigation ends the router has no route.
const isPublicRoute = () => (route.matched.length ? route : router.resolve(router.options.history.location)).meta.public === true
const onNoAccountPage = () => !!noAccount.value && openWithNoAccount(route.path, noAccount.value.pages)
const isLoginPage = computed(() => isPublicRoute() || onAdminPage(router) || onNoAccountPage())
const user = ref(null)
const panoChatOpen = computed(() => isPanoChatRoute(route, user.value))
const isUserMenuOpen = ref(false)

const platformStore = usePlatformStore()

// The desktop app's side panel. The menu's Cmd/Ctrl+\ reaches it through the
// shell; the title bar and the sidebar call it directly.
const sidePanel = useSidePanel({ onOpen: () => recordUiAction(TELEMETRY_UI_SIDE_PANEL_OPEN, route) })
const showSidePanel = computed(() => platformStore.isDesktop && !isLoginPage.value && sidePanel.state.open)
const stopSidePanelToggle = window.agentrq?.sidePanel?.onToggle?.(() => sidePanel.toggle())
// An Extension's `ctx.panel.open`: one of its pages, or a web page.
const stopSidePanelOpen = window.agentrq?.sidePanel?.onOpen?.((url) => sidePanel.open(url))

// The server's address, which the desktop app's page origin is not: a full
// link to one of its pages is told apart by it.
const desktopServerOrigin = ref('')
if (platformStore.isDesktop) {
  api.serverOrigin().then((origin) => { desktopServerOrigin.value = origin }).catch(() => {})
}
// Every origin of the server's app, its region's and the one with no region,
// once the user is read: a full link at any of them is one of its pages.
const serverOrigins = computed(() => ownOrigins(desktopServerOrigin.value || window.location.origin, user.value))

/** The clipboard, through the shell where there is one. */
const copyText = (text) =>
  writeClipboard(text, { bridge: window.agentrq?.clipboard, clipboard: navigator.clipboard })

/**
 * Acting on a link in rendered markdown: copying where it points, or — for a
 * `file:///…` link — following it.
 *
 * Delegated from the app root, so one wiring serves every view that injects a
 * message body as HTML. Enter and space are bound as well as click because a
 * file link is an anchor with no href — see `useMarkdownLinks` for why — and
 * something standing in for a link owes that to a person not using a mouse.
 */
async function onMarkdownLinkActivate(event) {
  const copyTarget = copyTargetFromEvent(event)
  if (copyTarget) {
    event.preventDefault()
    const code = isCodeCopyEvent(event)
    const button = event.target.closest(COPY_SELECTOR)
    const copied = await copyLinkTarget(copyTarget, { copyText, code })
    if (copied.tone === 'error') {
      notifyError(copied.message, copied.title)
      return
    }
    // The button says so itself; a toast would only be noise.
    showCopied(button)
    // Only a copy that worked: a refused clipboard is a failure to count, not
    // a use of the feature.
    recordUiAction(code ? TELEMETRY_UI_COPY_CODE : TELEMETRY_UI_COPY_LINK, route)
    return
  }

  // Bare text an add-on linked (an issue key) is a page of the app.
  const appLink = appLinkFromEvent(event)
  if (appLink) {
    event.preventDefault()
    router.push(appLink)
    return
  }

  // On the web, a link at the server's other origin goes to this one, where
  // the session is; it then opens as any link to the app does.
  if (!platformStore.isDesktop && rehomeServerLink(event, serverOrigins.value)) return

  // A full link to a page of this server opens in the app: the side panel and
  // the browser have no session, and show the sign-in page.
  const appPath = platformStore.isDesktop ? serverLinkFromEvent(event, serverOrigins.value, router) : ''
  if (appPath) {
    event.preventDefault()
    router.push(appPath)
    return
  }

  // A web link in a task or message opens beside it, in the desktop side
  // panel. Cmd/Ctrl-click and the rest are not this, and still reach the
  // system browser through the shell.
  const panelUrl = platformStore.isDesktop ? panelLinkFromEvent(event) : ''
  if (panelUrl) {
    event.preventDefault()
    sidePanel.open(panelUrl)
    recordUiAction(TELEMETRY_UI_SIDE_PANEL_LINK, route)
    return
  }

  const fileUrl = fileLinkFromEvent(event)
  if (!fileUrl) return
  event.preventDefault()

  const { tone, message } = await followFileLink(fileUrl, {
    isDesktop: platformStore.isDesktop,
    bridge: window.agentrq?.files,
    copyText,
  })

  // A file that simply opened says so by opening; a toast would only be noise.
  if (!message) return
  if (tone === 'error') notifyError(message, 'Could not open file')
  else notifyInfo(message)
}

// Signed-in profiles. Each is its own session in the desktop shell, so the
// browser build has nothing to show and the section stays hidden there.
const profiles = ref([])
// The profile a removal is being confirmed for. Removing one throws away its
// session, so it is never a single click.
const profileToRemove = ref(null)
const switchingProfile = ref(false)
const showProfiles = computed(() => platformStore.isDesktop && !platformStore.isMacDesktop && profiles.value.length > 0)

/** Whether this build has to draw its own window chrome. See style.css. */
const isMacDesktop = computed(() => platformStore.isMacDesktop)
// What that chrome says: the page's title, as a browser's title bar would.
const { title: windowTitle } = useWindowTitle()
const activeProfile = computed(() => profiles.value.find((p) => p.active) ?? null)

const profileTitle = (p) => profileDisplay(p).title
// Two profiles on one account are two windows onto the same thing. Nothing can
// refuse it at the moment a profile is added — it has no account yet — so it
// is said here, next to the one thing that fixes it.
const profileDuplicate = (p) => duplicateNotice(p, profiles.value)

async function loadProfiles() {
  if (!platformStore.isDesktop || !window.agentrq?.profiles) return
  try {
    const state = await window.agentrq.profiles.get()
    profiles.value = state?.profiles ?? []
  } catch {
    // Not being able to list profiles is not a reason to break the sidebar.
    profiles.value = []
  }
}

/**
 * Switching replaces the window from the shell side, so there is nothing to do
 * here afterwards — this renderer is about to be replaced along with it.
 */
async function switchToProfile(id) {
  if (switchingProfile.value) return
  switchingProfile.value = true
  try {
    await window.agentrq.profiles.switch(id)
  } catch (err) {
    switchingProfile.value = false
    notifyError('Could not switch profile: ' + err.message)
  }
}

/**
 * Forget a profile and its session.
 *
 * Offered in the switcher because until now there was nowhere to do it: a
 * profile added by accident, or a second one signed into an account another
 * already holds, could be created and never removed.
 */
async function removeProfile(id) {
  if (switchingProfile.value) return
  const p = profiles.value.find((x) => x.id === id)
  if (!p) return
  profileToRemove.value = p
}

async function confirmRemoveProfile() {
  const p = profileToRemove.value
  profileToRemove.value = null
  if (!p) return
  switchingProfile.value = true
  try {
    const state = await window.agentrq.profiles.remove(p.id)
    profiles.value = state?.profiles ?? []
    switchingProfile.value = false
  } catch (err) {
    switchingProfile.value = false
    notifyError('Could not remove that profile: ' + err.message)
  }
}

/** A new profile has never signed in, so its window opens on the login screen. */
async function addProfile() {
  if (switchingProfile.value) return
  switchingProfile.value = true
  try {
    await window.agentrq.profiles.add('')
  } catch (err) {
    switchingProfile.value = false
    notifyError('Could not add a profile: ' + err.message)
  }
}
const isWorkspaceDropdownOpen = ref(false)
// Open where there is room beside a page: it is the list of the workspaces.
const isCollapsed = ref(window.innerWidth < 1024);
const isMobileMenuOpen = ref(false);
const workspaceDropdownRef = ref(null)
const userMenuRef = ref(null)

// The accounts to work on, where an add-on lists any.
const { accounts, failed: accountsFailed, known: accountsKnown, read: readAccounts } = useAccountList()
const currentAccount = computed(() => user.value?.accountId || user.value?.id || '')
// Named on screen only for who can work on more than one.
const organizationName = useOrganizationName(accounts, accountsKnown, currentAccount)
// A tab left on another account is refused the read, so there is none to retry.
const listFailed = computed(() => accountsFailed.value && !accountRefusal.value)
// With no other to go to there is nothing to choose.
const showAccounts = computed(() => listFailed.value || accounts.value.some((a) => a.id !== currentAccount.value))
const switchingAccount = ref(false)
// Once switched, a page that stays shows the account left behind.
let switched = false
function readAccountList(of) {
  if (!accountRefusal.value) readAccounts(addOnsOn(of))
}
watch(isUserMenuOpen, (open) => { if (open) readAccountList(user.value) })

async function chooseAccount({ id, to }) {
  if (to) {
    isUserMenuOpen.value = false
    router.push(to)
    return
  }
  // Left behind by another tab's switch, the one ticked is not the session's.
  if (id === currentAccount.value && !switched && !accountRefusal.value) {
    isUserMenuOpen.value = false
    return
  }
  if (switchingAccount.value) return
  switchingAccount.value = true
  try {
    await switchAccount(id)
    switched = true
  } catch {
    notifyError('Could not switch account. Please try again.')
    // Refused, it may be listed no longer.
    readAccountList(user.value)
  } finally {
    // The page loads again, unless they chose to stay for a save still going.
    switchingAccount.value = false
  }
}
const themeStore = useThemeStore()
const tooltipStore = useTooltipStore()
const workspaceStore = useWorkspaceStore()
const workspaces = computed(() => workspaceStore.workspaces)

// Each workspace's task counts, for the sidebar's activity marks. Fetched again
// on any task change from the stream below; a burst costs two fetches.
const taskOverview = ref(new Map())
const loadTaskOverview = coalesce(async () => {
  const epoch = personEpoch()
  const overview = indexOverview(await api.fetchTaskOverview())
  // Read for somebody signed out meanwhile, it is not the next one's.
  if (epoch === personEpoch()) taskOverview.value = overview
})
// The workspace page's header dot reads the same counts, so it agrees with the sidebar.
provide('taskOverview', taskOverview)
// The settings page ends the session here too, once the account is deleted.
provide('signOut', logout)
const OVERVIEW_EVENTS = new Set(['task.created', 'task.updated', 'task.deleted', 'status.updated', 'respond.ack', 'reply.received'])
// The installed web app's icon shows how many wait on the person. The desktop
// shell has its own icon to manage.
watch(taskOverview, (overview) => {
  if (platformStore.isWeb) setBadge(navigator, waitingOnYou(overview.values()))
})
// No event says a question's deadline passed; its task stops counting then.
watch(expiries, () => loadTaskOverview())
// By the ids, not the count: a profile switch can bring as many workspaces.
watch(() => workspaces.value.map((w) => w.id).join(), (ids) => { if (ids) loadTaskOverview() }, { immediate: true })

const currentWorkspaceId = computed(() => routeWorkspaceId(route))
// A fork has no list of its own, so its tab opens its current task.
function openWorkspaceTab(id) {
  const task = workspaceStore.getWorkspace(id)?.forkOfId && currentTask(taskOverview.value.get(id)?.tasks)
  router.push(modeLink(`/workspaces/${id}${task ? `/tasks/${task.id}` : ''}`))
}
const titleBarForks = useForkActions({ router, store: workspaceStore, toasts: useToasts() })
// In a page mode, its copy of the workspace and its forks, such as a team's
// shared ones: a team workspace page then joins its tab as a Me one does, and
// starts at the same height.
const titleBarTabs = computed(() => {
  if (!isMacDesktop.value) return []
  const list = inMode.value ? modeWorkspaces() : workspaces.value
  return workspaceTabs(list, currentWorkspaceId.value)
})

/**
 * Enforce each workspace's retention limit, at most once a day.
 *
 * Started once the cache is open and repeated on a timer, because a desktop app
 * or a pinned tab can stay open for weeks and would otherwise sweep only at
 * launch. The daily guard lives in the database, so the interval firing more
 * often than that costs one cheap check.
 *
 * Deliberately not a background job: browsers do not reliably offer one, and
 * the only cost of sweeping while the app is open is holding data slightly
 * longer than asked.
 */
let sweepTimer = null
function startRetentionSweep(db) {
  // The last sign-in's database is closed by now; only this one's is swept.
  clearInterval(sweepTimer)
  if (!db) return
  const run = () => whenIdle(() => sweepIfDue(db))
  run()
  sweepTimer = setInterval(run, SWEEP_INTERVAL_MS)
}

// --- Keyboard shortcuts -----------------------------------------------------
// The shell owns the ones that work anywhere. A view registers its own on top
// of these; see TaskDetailView for the chat/trajectory pair.

/**
 * Which full-screen overlay is up, if any: 'palette', 'switcher', 'new-task'
 * (the switcher, picking where a new task goes), 'machines', 'help' or
 * 'report-issue'.
 *
 * One value rather than a flag each, because they are mutually exclusive and
 * every opener would otherwise have to remember to close the other two — a
 * rule that held for two overlays and would not survive a fourth.
 */
const overlay = ref(null)
const openOverlay = (name) => { overlay.value = name }
const closeOverlay = () => { overlay.value = null }

/** Command on a Mac keyboard, Control everywhere else. */
const isMacKeyboard = computed(() => usesCommandKey(platformStore.$state))
const findTaskLabel = computed(() =>
  formatShortcut(SHORTCUTS.find((s) => s.id === 'find-task'), { mac: isMacKeyboard.value })
)

// N, and the New Task button on the pages that span every workspace: the
// workspace's form when there is no doubt which, else the switcher asks.
const startNewTask = () => {
  const to = newTaskRoute(currentWorkspaceId.value, workspaces.value)
  if (to) router.push(to)
  else openOverlay('new-task')
}

useShortcuts(
  {
    'find-task': () => openOverlay('palette'),
    'new-task': startNewTask,
    'switch-workspace': () => openOverlay('switcher'),
    'switch-machine': () => openOverlay('machines'),
    'open-pano': () => router.push('/pano'),
    'show-help': () => openOverlay('help'),
  },
  { mac: () => isMacKeyboard.value, onUse: recordShortcutUse }
)

// A long-press on the installed app's icon. New task waits for the workspace
// list, which decides between the form and the switcher.
watch(
  () => route.query.shortcut,
  () => followLaunchShortcut(router, route, {
    'new-task': async () => { await workspaceStore.fetchWorkspaces(); startNewTask() },
    'find-task': () => openOverlay('palette'),
  }).then((ran) => { if (ran) recordShortcutUse() }),
  { immediate: true }
)

/**
 * Count a shortcut that actually ran.
 *
 * Both registrations report through the same function so the metric does not
 * depend on each place remembering to; the id is not sent, only that a
 * shortcut was used, because the telemetry route records an action and nothing
 * else about it.
 */
function recordShortcutUse() {
  recordUiAction(TELEMETRY_UI_SHORTCUT_USE, route)
}

/**
 * What extensions contribute, and the keys they claimed.
 *
 * Loaded once and refreshed when the Extensions screen says something changed —
 * a sidebar is redrawn on every navigation, and a bridge call per render would
 * be a call per keystroke in the address bar.
 */
const { pages: extensionPages, load: loadExtensionPages, surfaces: extensionSurfaces } = useExtensionPages()
const extensionPanel = extensionSurfaces.panel

const extensionKeys = ref([])

/** Undoes the main process subscription, so a remount does not stack two. */
let stopExtensionWatch = null
/** Stops the ACP registry's hourly reload. */
let stopAcpRegistry = null

/**
 * `x` then a letter, which is the whole extension keyboard scheme.
 *
 * Registered here rather than beside our own shortcuts because it is a
 * *sequence*: `useShortcuts` dispatches single keys, and the prefix has to hold
 * state between two of them. `handle` answers whether it consumed the key, so
 * the application's own bare letters keep working when it did not.
 */
/**
 * The workspace a shortcut fired in.
 *
 * `x` then a key works wherever you are, and wherever you are is usually a
 * workspace. An extension drawing something about it has no other way to learn
 * which one — the broker refuses a call that names none — so the context that
 * goes out carries it rather than being empty.
 */
const extensionContext = () => ({ workspaceId: currentWorkspaceId.value ?? '' })

/** Whether the key just handled actually ran something, rather than arming. */
let extensionKeyDispatched = false

const extensionShortcuts = useExtensionShortcuts({
  entries: () => extensionKeys.value,
  onInvoke: (binding) => {
    extensionKeyDispatched = true
    recordShortcutUse()
    extensionSurfaces.invoke({ owner: binding.owner, id: binding.id, surface: 'shortcut' }, extensionContext())
  },
})

/**
 * The second key of a sequence belongs to the extension and to nothing else.
 *
 * `x` then `n` is a sequence an extension may legitimately claim — a second key
 * being a namespace of its own is the whole point of the prefix — but `n` is
 * also *our* "new task", and both listeners are offered the same keydown.
 * Without suppressing it the sequence would open the extension's panel and
 * navigate away from it in the same breath.
 *
 * Suppressed only for the key that actually dispatched. Arming on `x`, or
 * abandoning with Escape, has to leave the rest of the application alone —
 * Escape still has an overlay to close.
 *
 * Capture, because `useShortcuts` registered its window listener first and a
 * bubble-phase handler would no longer be able to stop it.
 */
function onExtensionKey(event) {
  extensionKeyDispatched = false
  if (!extensionShortcuts.handle(event) || !extensionKeyDispatched) return
  event.preventDefault()
  event.stopImmediatePropagation()
}

/**
 * A button inside the panel a shortcut drew, handed back to whatever drew it.
 *
 * The panel carries the owner and id of the entry that produced it, so the
 * action goes to the same one. It is never interpreted here — it is a string
 * the extension chose, passed back verbatim as `normaliseNode` documents.
 */
function onExtensionPanelAction(action) {
  const panel = extensionPanel.value
  if (!panel) return
  extensionSurfaces.invoke(
    { owner: panel.owner, id: panel.id, surface: 'shortcut' },
    { ...extensionContext(), action },
  )
}

// A shortcut that was refused — a narrowed grant, a `run` that threw — draws no
// panel, and a key that does nothing is indistinguishable from one nobody bound.
// The workspace header says the same thing about its own buttons.
watch(extensionSurfaces.error, (reason) => {
  if (reason) notifyError(reason)
})

/** Read what is installed now: the sidebar's pages, and the keys they hold. */
async function refreshExtensions() {
  if (!extensionSurfaces.available) return
  await loadExtensionPages()
  extensionKeys.value = await extensionSurfaces.entriesFor('shortcut', {})
}

// Escape closes an overlay wherever focus happens to be. The palette handles it
// on its own input too — this is for the help sheet, which has nothing focused.

const openCommandPaletteHandler = () => openOverlay('palette')

// A native side panel guest has to know when something is drawn over it; only
// the desktop build has one.
let stopWatchingOverlays = null

onMounted(() => {
  window.addEventListener('open-command-palette', openCommandPaletteHandler)
  window.addEventListener('open-new-task', startNewTask)
  if (platformStore.isDesktop) stopWatchingOverlays = watchOverlays()
})

onUnmounted(() => {
  window.removeEventListener('open-command-palette', openCommandPaletteHandler)
  window.removeEventListener('open-new-task', startNewTask)
  stopWatchingOverlays?.()
})

// Capture, and the default prevented, so a page closing something of its own on
// Escape (see `useEscapeKey`) leaves it alone while an overlay is still open.
const closeOverlaysOnEscape = (e) => {
  if (e.key !== 'Escape' || !overlay.value) return
  e.preventDefault()
  closeOverlay()
}

// Setup Global Event Bus (Global stream receives events for all workspaces)
//
// The shell owns this one subscription for the whole app: it is what keeps the
// workspace store — and with it every agent-connection indicator on screen —
// current, so a view never has to open a stream of its own just to learn that
// an agent came online.
//
// Handled per event rather than by watching the buffer. Reacting to a
// transition means seeing every event, and a watcher only ever showed the
// handler the last one in the flush.
//
// Until the first route has loaded its page it has no meta: a signed-out
// stream then leaves the login to the auth guard, or a reloaded admin page
// would be taken to the users' login.
const { connect, disconnect, isConnected, onEvent } = useEventBus(undefined, { buffer: false, isPublicPage: () => isLoginPage.value || !route.matched.length })

// A stream toast names the workspace it happened in, as the card's eyebrow.
// Held back while this device has silenced its kind, for the account or the workspace.
const showStreamToast = (toast) => {
  if (isToastSilenced(toast)) return
  notifyEvent(toast, workspaceStore.getWorkspace(toast.workspaceId)?.name ?? '')
}

// The same news as a system notification while nobody is looking at the tab,
// where a toast goes unseen. Not when Web Push already brings it.
const notifyWhileHidden = createHiddenTabNotifier({
  isHidden: () => pageUnattended(),
  permission: () => ('Notification' in window ? Notification.permission : 'denied'),
  isPushActive: usePushNotifications().checkWorkspaceSubscription,
  show: (notification) => showSystemNotification(notification, { basePath: window.__AGENTRQ_BASE_PATH__ }),
  workspaceName: (id) => workspaceStore.getWorkspace(id)?.name ?? '',
  basePath: window.__AGENTRQ_BASE_PATH__,
})

const presenceToast = createPresenceToasts({
  notify: showStreamToast,
  // Read before the store takes the event, so it is the state being left.
  wasConnected: (workspaceId) => workspaceStore.getWorkspace(workspaceId)?.agentConnected,
})

// Maintenance over: a page opened in it has read nothing, and opens afresh;
// any other goes on where it was.
watch(maintenance, (now) => {
  if (now) return
  if (!user.value) return window.location.reload()
  apiBreaker.over()
  reopenStreams()
})

onEvent((event) => {
  // Began, or ended: then every page hears it at one moment, and waits a little.
  if (event.type === MAINTENANCE_EVENT) {
    if (maintenance.value) setTimeout(() => askMaintenance(api.fetchMaintenance), Math.random() * 5000)
    else askMaintenance(api.fetchMaintenance)
  }
  // Handle agent connection status updates globally
  if (event.type === 'agent.connected') {
    const { connected, workspaceId } = event.payload
    presenceToast(event.payload)
    workspaceStore.updateAgentStatus(workspaceId, connected)
  }

  // The agent's slash commands, which arrive once its session is up rather
  // than with the page. Same reasoning as the status above: reacting to the
  // event is what keeps every surface current.
  if (event.type === 'agent.commands') {
    const { commands, workspaceId } = event.payload
    workspaceStore.updateAgentCommands(workspaceId, commands)
  }

  // The agent's models, which arrive when its session comes up and again on
  // every switch. Same reasoning as the commands above: without this the model
  // named on the Overview card is whatever the last page load fetched, and a
  // switch never shows.
  if (event.type === 'agent.models') {
    const { configId, currentModel, canSet, models, workspaceId } = event.payload
    workspaceStore.updateAgentModels(workspaceId, { configId, currentModel, canSet, models })
  }

  // The agent's reasoning levels, which change with the model it runs.
  if (event.type === 'agent.effort') {
    const { configId, currentEffort, canSet, efforts, workspaceId } = event.payload
    workspaceStore.updateAgentEffort(workspaceId, { configId, currentEffort, canSet, efforts })
  }

  // Every attached agent with what each offers: on its own when an agent
  // arrives, leaves or names itself, and with every report above.
  if (['agent.agents', 'agent.models', 'agent.effort', 'agent.mode', 'agent.commands'].includes(event.type) && Array.isArray(event.payload.agents)) {
    workspaceStore.updateAgents(event.payload.workspaceId, event.payload.agents)
  }

  // Whether Stop works and how a turn ends, which an agent arriving or leaving
  // changes: the composer decides from them whether to hold a message.
  if (event.type === 'agent.agents') {
    workspaceStore.updateAgentTurns(event.payload.workspaceId, event.payload)
  }

  // A task's agent session being taken up again, and ready: the task says
  // "Resuming session…" meanwhile, from this signal and nothing else.
  if (event.type === 'agent.session') {
    workspaceStore.updateAgentSession(event.payload.taskId, event.payload.state)
  }

  if (event.type === 'agent.asking') {
    workspaceStore.updateAgentAsking(event.payload.workspaceId, event.payload.asking)
  }
  if (event.type === 'agent.noAnswer') {
    workspaceStore.updateNoAnswer(event.payload.workspaceId, event.payload.noAnswerSince, event.payload.noAnswerSessionId, event.payload.noAnswerTaskIds)
  }

  // Handle workspace metadata updates
  if (event.type === 'workspace.updated') {
    workspaceStore.updateWorkspaceMetadata(event.payload)
  }

  // A workspace was added or removed somewhere else — by the supervisor's MCP,
  // another tab or another device — and the list is the only place it shows.
  if (event.type === 'workspaces.changed') {
    workspaceStore.fetchWorkspaces()
  }

  // Keep the local copy current. Merged against what the cache already holds
  // rather than written straight through: a payload built without its relations
  // is indistinguishable from one whose relations are genuinely empty, and this
  // stream carries tasks nobody has open to merge against. See useCachedTasks.
  if (event.type === 'task.created' || event.type === 'task.updated') {
    cacheTaskEvent(sharedCache(), event.payload)
  }
  if (event.type === 'toolCall.updated') {
    cacheToolCallEvent(sharedCache(), event.payload)
  }

  // A deleted task must not outlive itself on this device. Driven by the event
  // rather than by the button, so it also covers a task deleted from another
  // device or by an agent.
  if (event.type === 'task.deleted') {
    forgetCachedTask(sharedCache(), event.payload?.id, { workspaceId: event.payload?.workspaceId })
  }
  // A permission request arrives as a reply, and its answer as respond.ack.
  if (OVERVIEW_EVENTS.has(event.type)) loadTaskOverview()

  // The rules live in useStreamToasts, tested on their own — this only shows
  // what they decided. See that file for why the sender decides and not the
  // event type.
  const toast = toastFor(event, {
    platform: platformStore.isDesktop ? 'desktop' : 'web',
    openTaskId: route.params.taskId ?? '',
  })
  if (toast) showStreamToast(toast)
  // The desktop shell raises its own system notifications.
  if (!platformStore.isDesktop) notifyWhileHidden(event).catch(() => {})
})

// Nothing replays the events missed while the stream was down, and a dropped
// `agent.connected` is invisible — the dot simply keeps showing the state from
// before the drop, forever. Re-reading the list on every reconnect is what
// bounds how long the indicator can be wrong to the length of the outage.
// A dropped `agent.session` "ready" would leave a task "Resuming session…"
// for good, and no list holds it to re-read: better to lose the word for a
// resume still running than to keep it on one long done.
watch(isConnected, (now, before) => {
  if (now && before === false) {
    workspaceStore.clearAgentSessions()
    workspaceStore.fetchWorkspaces()
    loadTaskOverview()
  }
})

// The Extensions screen is the only place an install or an uninstall happens,
// so leaving it is exactly when what they contribute can have changed.
watch(
  () => route.path.startsWith('/extensions'),
  (onScreen, wasOnScreen) => {
    if (wasOnScreen && !onScreen) refreshExtensions()
  }
)

onMounted(() => {
  themeStore.init()
  loadProfiles()
  // Nothing on a public page. Leaving it for the app loads (below). Somebody
  // read as signed in here lately still is: their load does not wait to be
  // told who they are.
  // On another account than their own it waits for the read, which names it.
  const beside = !isLoginPage.value && signedInLately() && !accountShown()
  if (beside) loadShell()
  loadUser({ beside })
  // A session that ran out with no tab open is seen only by asking, and what
  // this browser kept of theirs goes with it.
  if (isPublicRoute() && !onAdminPage(router) && signedInHere()) fetchUser().catch(() => {})
  refreshExtensions()
  // The host disables an extension after three failures, with no navigation
  // involved — so its row and its key would otherwise stay on screen until the
  // user next left the Extensions screen, which may be never in a session.
  stopExtensionWatch = window.agentrq?.extensions?.onChanged?.((detail) => {
    refreshExtensions()
    if (detail?.name) notifyError(`${detail.name} was disabled: ${detail.reason ?? 'it kept failing.'}`)
  })
  document.addEventListener('click', handleClickOutside)
  window.addEventListener('keydown', closeOverlaysOnEscape, true)
  window.addEventListener('keydown', onExtensionKey, true)
})

const showTooltip = (event, text) => {
  if (!isCollapsed.value || window.innerWidth < 1024) return;
  tooltipStore.show(event, text);
}

const hideTooltip = () => {
  tooltipStore.hide();
}

/** The registration handle, so the tools can be withdrawn on sign-out. */
let webmcp = null
/** Whose registration is under way, by `personEpoch`. */
let offeringFor = null

function installApp() {
  isUserMenuOpen.value = false
  promptInstall()
}

// With `accountGone` there is nobody left to be signed in, whatever the answer.
async function logout({ accountGone = false } = {}) {
  // Before anything else: these tools act as the signed-in user, and the page
  // is not reloaded on sign-out, so leaving them registered would leave an
  // agent holding the last person's session.
  webmcp?.unregister()
  webmcp = null
  const userId = user.value?.cacheKey ?? user.value?.id
  const forget = () => forgetPerson({ signedOut: true, userId })
  // Before the request: the push DELETE needs the cookie.
  await unsubscribePush()
  // The header no other site's page can send, as on the login page.
  const res = await fetch(`${API_BASE_URL}/auth/logout`, { method: 'POST', headers: { 'X-Requested-With': 'fetch' } })
    .catch(() => null)
  if (!res?.ok && !accountGone) {
    // Saying otherwise would leave them signed in behind a sign-in page.
    // Nothing is deleted: it is all still theirs, unsent messages and all.
    notifyError('The server could not be reached, so you are still signed in. Try logging out again.')
    // Their session may have ended meanwhile: then there is nobody to offer them to.
    if (user.value?.id) offerWebMCPTools()
    return
  }
  stopShell()
  // The server has confirmed: now what the browser keeps of theirs goes.
  await forget()
  try {
    await router.push('/login')
  } finally {
    // Every stream still carries this person's session. Not before the pages
    // have left: a stream of theirs would be opened again for nobody.
    reopenStreams()
    // What their pages held, and what was answered to them meanwhile.
    forgetPersonState({ gone: true })
    await forget()
  }
}

// Logging out deletes the messages still queued, so it asks first when any are.
const unsentToLose = ref(0)
function askLogout() {
  unsentToLose.value = countUnsent()
  if (!unsentToLose.value) logout()
}
function confirmLogout() {
  unsentToLose.value = 0
  logout()
}

// What the shell itself holds for the person, forgotten with the rest.
const stopForgetting = onForgetPerson(() => {
  stopShell()
  webmcp?.unregister()
  webmcp = null
  user.value = null
  // Clears the icon's badge too: the next person's count is not this one's.
  taskOverview.value = new Map()
  overlay.value = null
  unsentToLose.value = 0
  extensionSurfaces.dismiss?.()
  titleBarForks.cancelFork()
  if (sweepTimer) clearInterval(sweepTimer)
  sweepTimer = null
})

// A closed account is refused what the shell keeps loaded, and what an agent in
// this browser would be offered. Open again, both are read anew.
watch(closedAccount, (closed, was) => {
  if (closed) {
    stopShell()
    webmcp?.unregister()
    webmcp = null
  } else if (was && user.value && !noAccount.value) {
    // Loaded at once: it was just read as open, and the next read may fail.
    user.value = { ...user.value, closed: undefined }
    loadShell()
    // Whoever noted it, the user remembered here may still say closed.
    forgetUser()
    loadUser({ beside: true })
  }
})

// Somebody found to have no account: nothing the shell asks for is theirs.
watch(noAccount, (none, was) => {
  if (!none) {
    // Theirs again before a page of theirs was reached; leaving one loads it.
    if (user.value && !openWithNoAccount(route.path, was.pages)) {
      forgetUser()
      loadUser()
    }
    return
  }
  stopShell()
  webmcp?.unregister()
  webmcp = null
})

const loadWorkspaces = () => workspaceStore.fetchWorkspaces()

/** What the shell keeps loaded for its user, on every page of theirs. */
function loadShell() {
  loadWorkspaces()
  // The launch forms list these; loaded up front so opening one never waits.
  stopAcpRegistry ??= startAcpRegistry()
  connect() // Connect to global event stream
}

/** Ends what loadShell keeps going: there is nobody to load for. */
function stopShell() {
  disconnect()
  stopAcpRegistry?.()
  stopAcpRegistry = null
}

// The page mode on screen (pageModes.js), such as a team's, and the shell
// parts (shellParts.js) of the add-ons that are on and of core's own code.
const { mode: pageMode, inMode, readOnly: modeReadOnly, link: modeLink, workspaces: modeWorkspaces } = usePageMode()
const partsOn = computed(() => shellPartsOn((user.value?.addons) || []))
// The mode's own parts, while its add-on is on: off, its pages show the
// not-found page, as an unknown path does, and the shell stays your own.
const modeParts = computed(() => {
  const mode = pageMode.value
  return mode && (!mode.addOn || (user.value?.addons || []).includes(mode.addOn)) ? (mode.parts || {}) : {}
})
// None for a closed account: what they switch to is refused it.
const switchers = computed(() => (closedAccount.value ? [] : partsOn.value.filter((p) => p.switcher)))
// The Pro entries, on a server that has no such add-on, on or off.
const proTeams = computed(() => proEntryShown(user.value, TEAMS_ENTRY))
const proProjects = computed(() => proEntryShown(user.value, PROJECTS_ENTRY))
const { tasksPage } = useTasksPage()
// A browser agent's change, such as a team's (createTeam, manageTeam),
// re-reads what the parts read at sign-in.
onWebMCPChange(() => partsOn.value.forEach((p) => p.signedIn?.()))
// The sidebar and every view read this one list, so a browser agent creating,
// renaming or archiving a workspace shows up everywhere once it is re-read.
onWebMCPChange(loadWorkspaces)

const { unsubscribe: unsubscribePush } = usePushNotifications()

const loadUser = async ({ beside = false } = {}) => {
  if (isLoginPage.value) return;
  const epoch = personEpoch()
  try {
    const read = await fetchUser()
    // Signed out while it was read.
    if (epoch !== personEpoch()) return
    user.value = read
    // A locked server refuses everything that follows.
    if (read?.license?.locked) return stopShell()
    // Refused everything too, but the add-on's pages, which load their own.
    noteNoAccount(read?.noAccount)
    if (read?.noAccount) return stopShell()
    // Before the account is found closed: another is the way out of it.
    readAccountList(read)
    // So is a closed account, all but its settings, its clock among them.
    if (read?.closed) {
      stopShell()
      return loadTimeFormat()
    }
    // The database is named for the signed-in user, so it cannot be opened
    // before we know who that is. Failing to open one is not an error worth
    // showing: the app reads from the network either way.
    if (user.value?.id) {
      // Only now that somebody is known to be signed in, and side by side.
      if (!beside) loadShell()
      partsOn.value.forEach((p) => p.signedIn?.())
      loadTimeFormat()
      // Bare text the add-ons that are on recognise, such as an issue key, links to its page.
      setTextLinks(textLinks(addOnsOn(user.value)))
      const db = await connectCache(cacheUser(user.value))
      if (epoch !== personEpoch()) return
      startRetentionSweep(db)
      offerWebMCPTools()
      if (platformStore.isWeb) offerHomeScreen((message) => addToast(message, 'info', null, 0))
    }
  } catch (err) {
    // Loaded beside a read that failed: they are sent to the login page.
    if (!user.value) stopShell()
    console.error('Failed to fetch user:', err)
  }
}

/**
 * Hand the interface's own capabilities to an agent running in this browser.
 *
 * Only once signed in: the tools act as this user, with their cookie and their
 * permissions, so there is nothing to offer before we know who that is. The
 * browser is usually one without WebMCP at all, which is not a failure — the
 * catalogue is simply not registered and nothing else changes.
 */
async function offerWebMCPTools() {
  const epoch = personEpoch()
  // Registered, or being registered for this person: a second would replace the
  // first one's handle and leave its tools behind.
  if (webmcp || offeringFor === epoch || closedAccount.value || noAccount.value) return
  offeringFor = epoch
  try {
    // The add-ons' calls and tools too, of those that are on.
    const addOns = addOnsOn(user.value)
    const offered = await connectWebMCP({ api: { ...api, ...addOnApi(addOns) }, router, addOns })
    // Signed out, or closed, while they were registered.
    if (epoch !== personEpoch() || closedAccount.value || noAccount.value) return offered.unregister()
    webmcp = offered
  } catch (err) {
    // An agent-facing extra must never cost the person their interface.
    console.error('Failed to register WebMCP tools:', err)
  } finally {
    if (offeringFor === epoch) offeringFor = null
  }
}

const handleClickOutside = (e) => {
  if (workspaceDropdownRef.value && !workspaceDropdownRef.value.contains(e.target)) {
    isWorkspaceDropdownOpen.value = false
  }
  if (userMenuRef.value && !userMenuRef.value.contains(e.target)) {
    isUserMenuOpen.value = false
  }
}


onUnmounted(() => {
  stopSidePanelToggle?.()
  stopSidePanelOpen?.()
  document.removeEventListener('click', handleClickOutside)
  window.removeEventListener('keydown', closeOverlaysOnEscape, true)
  window.removeEventListener('keydown', onExtensionKey, true)
  stopExtensionWatch?.()
  stopAcpRegistry?.()
  if (sweepTimer) clearInterval(sweepTimer)
  stopForgetting()
})

watch(() => route.fullPath, (fullPath) => {
  isWorkspaceDropdownOpen.value = false
  isMobileMenuOpen.value = false
  isUserMenuOpen.value = false
  hideTooltip()
  
  const path = stripMode(route.path);
  if (path === '/login') document.title = 'Login | AgentRQ';
  else if (path === '/signup') document.title = 'Sign up | AgentRQ';
  else if (path === '/admin/login') document.title = 'Admin | AgentRQ';
  else if (path === '/admin/hooks') document.title = 'Admin hooks | AgentRQ';
  else if (path === '/admin/admins') document.title = 'Admins | AgentRQ';
  else if (path.startsWith('/kanban')) document.title = 'Kanban | AgentRQ';
  else if (path.startsWith('/events')) document.title = 'Events | AgentRQ';
  else if (path.startsWith('/workflows')) document.title = 'Workflows | AgentRQ';
  else if (path === '/analytics') document.title = 'Analytics | AgentRQ';
  else if (path.startsWith('/machines')) document.title = 'Machines | AgentRQ';
  else if (path.startsWith('/pano')) document.title = 'Pano | AgentRQ';
  else if (path.startsWith('/skills')) document.title = 'Skills | AgentRQ';
  else if (path.startsWith('/sessions/')) document.title = 'Terminal | AgentRQ';
  else if (path === '/settings') document.title = 'Settings | AgentRQ';
  else if (path.startsWith('/tasks/')) {
    const filter = route.params.filter || '';
    const title = filter ? filter.charAt(0).toUpperCase() + filter.slice(1) : 'All';
    document.title = `${title} Tasks | AgentRQ`;
  }
})

// The pages a sign-in happens on; the other public ones, such as the admin's,
// sign nobody in.
// A shell part's, such as the invitation link, too.
const SIGN_IN_PATHS = new Set(['/login', '/signup', '/admin/login', ...shellSignInPaths()])

watch(() => [isLoginPage.value, route.path], ([val], [wasPublic, from]) => {
  if (val || !wasPublic) return
  loadUser()
  // Signed in without a reload: the streams opened before carry no session,
  // or the last person's. Every tab's are reopened, so only on a sign-in.
  if (SIGN_IN_PATHS.has(from)) reopenStreams()
})
</script>

<style scoped>
.update-progress-sweep {
  animation: update-progress-sweep 1.4s ease-in-out infinite;
}
@keyframes update-progress-sweep {
  from { transform: translateX(-100%); }
  to { transform: translateX(300%); }
}
.slide-down-enter-active,
.slide-down-leave-active {
  transition: transform 0.25s ease, opacity 0.25s ease;
}
.slide-down-enter-from,
.slide-down-leave-to {
  transform: translateY(-100%);
  opacity: 0;
}
</style>

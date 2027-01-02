<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <!-- The app's own shell — sidebar, then the page on its surface — for the
       operator's pages, which have no signed-in user to build App.vue's for.
       md:flex-row because App.vue's router-view adds flex-col to this root. -->
  <div class="flex md:flex-row h-full min-h-0 bg-white md:bg-zinc-100 dark:bg-zinc-950 text-gray-900 dark:text-zinc-100">
    <!-- On a phone, the app's own floating Menu button and drawer. -->
    <button data-test="admin-menu" type="button" @click.stop="menuOpen = true"
      class="md:hidden fixed bottom-3 left-1/2 -translate-x-1/2 px-4 py-1.5 bg-black/80 dark:bg-white/80 backdrop-blur-md text-white dark:text-black text-[10px] font-semibold rounded-full shadow-lg z-[60] border border-white/10 dark:border-black/10 transition-all active:scale-95 flex items-center justify-center gap-2">
      <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true">
        <path stroke-linecap="round" stroke-linejoin="round" d="M4 6h16M4 12h16m-7 6h7" />
      </svg>
      Menu
    </button>
    <div v-if="menuOpen" data-test="admin-menu-overlay" @click="menuOpen = false" class="md:hidden fixed inset-0 bg-black/70 backdrop-blur-sm z-[90]"></div>

    <nav data-test="admin-nav" :class="[
        menuOpen ? 'flex w-[280px] shadow-2xl' : 'hidden',
        narrow ? 'md:w-16 px-2 py-4' : 'md:w-64 p-4',
        'md:flex md:shadow-none fixed inset-y-0 left-0 z-[100] md:relative bg-white md:bg-zinc-100 dark:bg-zinc-950 shrink-0 flex-col h-full transition-all duration-300 ease-in-out max-md:pt-[calc(1rem+env(safe-area-inset-top))] max-md:pb-[calc(1rem+env(safe-area-inset-bottom))]',
      ]">
      <div :class="['flex p-1 pb-1', narrow ? 'flex-col items-center gap-2' : 'items-center gap-2.5']">
        <div class="w-8 h-8 flex items-center justify-center shrink-0">
          <svg viewBox="0 0 24 24" class="w-6 h-6 text-gray-700 dark:text-zinc-100" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path d="M21 16V8a2 2 0 0 0-1-1.73l-7-4a2 2 0 0 0-2 0l-7 4A2 2 0 0 0 3 8v8a2 2 0 0 0 1 1.73l7 4a2 2 0 0 0 2 0l7-4A2 2 0 0 0 21 16z" />
            <path d="M12 7l-3.5 8" />
            <path d="M12 7l3.5 8" />
            <path d="M9.5 12h5" />
          </svg>
        </div>
        <span v-if="!narrow" class="grow text-sm font-bold text-gray-800 dark:text-zinc-200">AgentRQ</span>
        <!-- Collapsed at first, as the app's own sidebar is. -->
        <button data-test="admin-collapse" type="button" @click="collapsed = !collapsed"
          class="hidden md:inline-flex items-center justify-center text-gray-500 hover:text-gray-900 dark:hover:text-white size-8 transition-all duration-200 shrink-0 rounded-sm hover:bg-gray-100 dark:hover:bg-zinc-800"
          :title="collapsed ? 'Expand sidebar' : 'Collapse sidebar'" :aria-label="collapsed ? 'Expand sidebar' : 'Collapse sidebar'">
          <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"
            :class="['transition-transform duration-300', collapsed ? 'rotate-180' : '']" aria-hidden="true">
            <path d="m15 18-6-6 6-6" />
          </svg>
        </button>
      </div>

      <div :class="['flex-1 min-h-0 overflow-y-auto mt-5 space-y-0.5', narrow ? '' : 'px-2']">
        <div v-if="!narrow" class="p-2">
          <span class="text-[11px] font-medium text-gray-500 dark:text-zinc-400">Admin</span>
        </div>
        <router-link v-for="item in pages" :key="item.to" :to="item.to" @click="menuOpen = false"
          :title="narrow ? item.label : undefined" :aria-label="item.label"
          class="flex items-center gap-2.5 py-1.5 text-xs transition-all duration-150 rounded-md"
          :class="[narrow ? 'justify-center px-2' : 'px-2', route.path === item.to
            ? 'bg-gray-200 dark:bg-zinc-800 text-black dark:text-white'
            : 'text-gray-500 dark:text-zinc-400 hover:bg-gray-200 dark:hover:bg-zinc-700 hover:text-gray-900 dark:hover:text-zinc-50']">
          <svg class="w-4 h-4 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5" aria-hidden="true">
            <path stroke-linecap="round" stroke-linejoin="round" :d="item.icon" />
          </svg>
          <span v-if="!narrow">{{ item.label }}</span>
        </router-link>
      </div>

      <button data-test="admin-logout" type="button" @click="signOut" :title="narrow ? 'Sign out' : undefined" aria-label="Sign out"
        :class="narrow ? 'justify-center' : 'mx-2'"
        class="flex items-center gap-2.5 px-2 py-1.5 text-xs rounded-md text-gray-500 dark:text-zinc-400 hover:bg-gray-200 dark:hover:bg-zinc-700 hover:text-gray-900 dark:hover:text-zinc-50 transition-all duration-150">
        <svg class="w-4 h-4 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5" aria-hidden="true">
          <path stroke-linecap="round" stroke-linejoin="round" d="M15.75 9V5.25A2.25 2.25 0 0013.5 3h-6a2.25 2.25 0 00-2.25 2.25v13.5A2.25 2.25 0 007.5 21h6a2.25 2.25 0 002.25-2.25V15M12 9l-3 3m0 0l3 3m-3-3h12.75" />
        </svg>
        <span v-if="!narrow">Sign out</span>
      </button>
    </nav>

    <!-- The tops are App.vue's, so a page's title is on the line of the
         sidebar's arrow here too. -->
    <main class="grow min-w-0 min-h-0 flex flex-col md:pt-[9px] md:pb-4 md:pr-4">
      <!-- The page scrolls inside its surface, as the app's own pages do; a
           fill page scrolls its own parts, keeping its header and actions put. -->
      <div data-test="admin-surface" :class="['h-full min-w-0 min-h-0 md:rounded-sm page-surface md:border border-gray-200 dark:border-zinc-800 no-scrollbar', fill ? 'overflow-hidden' : 'overflow-y-auto']">
        <!-- Phones keep clear of the floating Menu button at the bottom. -->
        <div :class="['px-2 pt-4 md:px-4 md:pt-[2.5px] md:pb-4 h-full min-h-0 flex flex-col', fill ? 'pb-14' : 'pb-6']">
          <!-- A licensed edition whose key does not hold, or with more accounts
               than it allows, on every admin page. -->
          <div v-if="!licenseShown && (licenseProblem || overLicense(license))" data-test="admin-license-banner" class="px-4 mb-4 shrink-0">
            <router-link to="/admin/config"><LicenseStatusNote :status="license" /></router-link>
          </div>
          <slot />
        </div>
      </div>
    </main>
  </div>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import LicenseStatusNote from './LicenseStatusNote.vue'
import { overLicense } from '../utils/license'
import { adminPagesOn, bundledAdminPages, readAdminSession } from '../addOnRegistry'
import { adminLogout, fetchAdminLicense } from '../api'

/** The operator's pages, in sidebar order. Linked from nowhere else. */
const ADMIN_PAGES = [
  { to: '/admin/hooks', label: 'Hooks', icon: 'M13.19 8.688a4.5 4.5 0 011.242 7.244l-4.5 4.5a4.5 4.5 0 01-6.364-6.364l1.757-1.757m13.35-.622l1.757-1.757a4.5 4.5 0 00-6.364-6.364l-4.5 4.5a4.5 4.5 0 001.242 7.244' },
  { to: '/admin/config', label: 'Config', icon: 'M10.5 6h9.75M10.5 6a1.5 1.5 0 11-3 0m3 0a1.5 1.5 0 10-3 0M3.75 6H7.5m3 12h9.75m-9.75 0a1.5 1.5 0 01-3 0m3 0a1.5 1.5 0 00-3 0m-3.75 0H7.5m9-6h3.75m-3.75 0a1.5 1.5 0 01-3 0m3 0a1.5 1.5 0 00-3 0m-9.75 0h9.75' },
  { to: '/admin/maintenance', label: 'Maintenance', icon: 'M11.42 15.17L17.25 21A2.652 2.652 0 0021 17.25l-5.877-5.877M11.42 15.17l2.496-3.03c.317-.384.74-.626 1.208-.766M11.42 15.17l-4.655 5.653a2.548 2.548 0 11-3.586-3.586l6.837-5.63m5.108-.233c.55-.164 1.163-.188 1.743-.14a4.5 4.5 0 004.486-6.336l-3.276 3.277a3.004 3.004 0 01-2.25-2.25l3.276-3.276a4.5 4.5 0 00-6.336 4.486c.091 1.076-.071 2.264-.904 2.95l-.102.085' },
  { to: '/admin/admins', label: 'Admins', icon: 'M9 12.75L11.25 15 15 9.75m-3-7.036A11.959 11.959 0 013.598 6 11.99 11.99 0 003 9.749c0 5.592 3.824 10.29 9 11.623 5.176-1.332 9-6.03 9-11.622 0-1.31-.21-2.571-.598-3.751h-.152c-3.196 0-6.1-1.248-8.25-3.285z' },
]

defineProps({
  /** The page fills the surface and scrolls its own parts. */
  fill: { type: Boolean, default: false },
  /** The page says how the license stands itself: never said twice. */
  licenseShown: { type: Boolean, default: false },
})

// The add-ons' come last, so none of the others moves once they are read.
const pages = computed(() => [...ADMIN_PAGES, ...adminPagesOn()])

const route = useRoute()
const menuOpen = ref(false)
const collapsed = ref(true)
// The open phone drawer always shows the labels.
const narrow = computed(() => collapsed.value && !menuOpen.value)
const router = useRouter()

const emit = defineEmits(['sign-out'])

const SETUP = '/admin/setup'
const license = ref(null)
const licenseProblem = computed(() => ['missing', 'invalid', 'expired', 'otherServer'].includes(license.value?.status))

// The reads of the license, counted: the last asked for, and the one shown.
let asked = 0
let shown = 0

// Until an admin has chosen the license, setup comes before every other page.
async function loadLicense() {
  const ask = ++asked
  try {
    const now = await fetchAdminLicense()
    if (!now) return // the session has ended, which the page says too
    if (ask < shown) return // one asked for later has answered already
    shown = ask
    license.value = now
  } catch {
    return // the page says what went wrong with its own calls
  }
  if (license.value.setupRequired && route.path !== SETUP) router.replace(SETUP)
}
onMounted(loadLicense)
// Not read, the menu stays as it is.
onMounted(() => { if (bundledAdminPages().length) readAdminSession().catch(() => {}) })
// For a page that changed the license, which takes effect at once, or shows by it.
defineExpose({ loadLicense, license })

async function signOut() {
  emit('sign-out')
  await adminLogout()
  router.replace('/admin/login')
}
</script>

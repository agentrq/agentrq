<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- The Events page's Hooks tab: the account's registrations, each a URL an
     outside service calls, one flat row each, On first, then Off; its hook,
     its routes and its last request in slots of fixed width at the row's
     end. When the server allows it, the account's own hooks follow.
     Keys: / search, C new registration, ↑ ↓ rows, Enter opens, Esc leaves. -->
<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { deleteHook, fetchAvailableHooks, fetchHookRegistrations, uploadHook } from '../api'
import { useToasts } from '../composables/useToasts'
import { onWebMCPChange } from '../composables/useWebMCPChanges'
import { useShortcuts } from '../composables/useKeyboardShortcuts'
import { focusFirstRow, onListKeydown } from '../composables/useListKeys'
import { shortAgo } from '../composables/useCardTiming'
import { withClock } from '../composables/useTimeFormat'
import { CHAT_DANGER_BUTTON, CHAT_SECONDARY_BUTTON } from '../utils/formStyles'
import { plural } from '../utils/hooks'
import CountChip from '../components/CountChip.vue'
import DeleteModal from '../components/DeleteModal.vue'
import EventsTabs from '../components/EventsTabs.vue'
import HookIcon from '../components/HookIcon.vue'
import ListGroup from '../components/ListGroup.vue'
import ListSearch from '../components/ListSearch.vue'
import LoadingState from '../components/LoadingState.vue'
import PageActionButton from '../components/PageActionButton.vue'

const router = useRouter()
const { notifyError, notifySuccess } = useToasts()

const registrations = ref([])
const ownHooks = ref([])
// Each available hook's icon, by id; a registration whose hook is gone has none.
const icons = ref({})
const allowUserHooks = ref(false)
const loading = ref(true)
const failed = ref('')
const q = ref('')
const busy = ref(false)
const deleting = ref(null)
const fileInput = ref(null)
// Which groups are folded, by key.
const folded = reactive({})
const search = ref(null)
const rows = ref(null)
// The hook the next picked file upgrades; '' adds a new one.
let upgrading = ''

async function load({ quiet = false } = {}) {
  if (!quiet) loading.value = true
  try {
    const [regs, available] = await Promise.all([fetchHookRegistrations(), fetchAvailableHooks()])
    registrations.value = regs.registrations ?? []
    allowUserHooks.value = !!available.allowUserHooks
    const hooks = available.hooks ?? []
    ownHooks.value = hooks.filter((h) => !h.builtIn)
    icons.value = Object.fromEntries(hooks.map((h) => [h.id, h.icon ?? '']))
    failed.value = ''
  } catch (e) {
    // A list on screen stays; a first read that failed says so, with Try again.
    if (quiet && !failed.value) notifyError(e.message)
    else failed.value = e.message
  } finally {
    loading.value = false
  }
}

const needle = computed(() => q.value.trim().toLowerCase())
const matches = (...texts) => !needle.value || texts.some((t) => t.toLowerCase().includes(needle.value))
const byName = (a, b) => a.name.localeCompare(b.name)
const shown = computed(() => registrations.value.filter((r) => matches(r.name, r.hookName)).sort(byName))
const groups = computed(() => [
  { key: 'on', label: 'On', rows: shown.value.filter((r) => r.enabled) },
  { key: 'off', label: 'Off', hint: 'Requests to their URL are refused', rows: shown.value.filter((r) => !r.enabled) },
].filter((g) => g.rows.length))
const shownHooks = computed(() => ownHooks.value.filter((h) => matches(h.name)).sort(byName))

const routeCount = (reg) => Object.keys(reg.routes).length

// A request's outcome, as the registration's log names it, and its mark.
const OUTCOMES = {
  published: { label: 'Published', dot: 'bg-emerald-500' },
  failed: { label: 'Failed', dot: 'bg-red-500' },
  rejected: { label: 'Rejected', dot: 'bg-amber-500' },
}
const outcome = (status) => OUTCOMES[status] ?? { label: status.charAt(0).toUpperCase() + status.slice(1), dot: 'bg-gray-400 dark:bg-zinc-500' }
const at = (iso) => new Date(iso).toLocaleString(undefined, withClock({ month: 'short', day: 'numeric', year: 'numeric', hour: 'numeric', minute: '2-digit' }))
const lastTip = (d) => `Last request ${at(d.receivedAt)}: ${d.status}`

function openNew() {
  router.push('/events/hooks/new')
}

function pick(id) {
  upgrading = id
  fileInput.value.value = ''
  fileInput.value.click()
}

async function upload(e) {
  const file = e.target.files[0]
  if (!file) return
  const id = upgrading
  busy.value = true
  try {
    const hook = await uploadHook(file, id)
    notifySuccess(id ? `Upgraded ${hook.name} to ${hook.version}.` : `Added ${hook.name} ${hook.version}.`)
    await load({ quiet: true })
  } catch (err) {
    notifyError(err.message)
  } finally {
    busy.value = false
  }
}

async function remove() {
  const hook = deleting.value
  deleting.value = null
  try {
    await deleteHook(hook.id)
    ownHooks.value = ownHooks.value.filter((h) => h.id !== hook.id)
    notifySuccess(`Deleted ${hook.name}.`)
  } catch (err) {
    notifyError(err.message)
  }
}

useShortcuts({
  'search-list': () => search.value.focus(),
  'new-in-list': openNew,
})

onMounted(load)
onWebMCPChange(() => load({ quiet: true }))

// Narrow, the hooks' buttons are their icons alone, square; wide, their words.
const ICON_ONLY = '@max-[40rem]:w-[25px] @max-[40rem]:px-0'
const NARROW_ICON = 'hidden @max-[40rem]:block w-3.5 h-3.5'

// Shown on hover or focus where there is a mouse, always on a touch screen.
const ROW_ACTIONS = 'relative z-10 flex items-center gap-1.5 shrink-0 transition-opacity pointer-fine:opacity-0 pointer-fine:group-hover:opacity-100 pointer-fine:group-focus-within:opacity-100'
</script>

<template>
  <div class="@container flex flex-col h-full w-full overflow-y-auto custom-scrollbar">
    <div class="w-full px-4 py-2 mb-4 shrink-0 flex flex-row items-start justify-between gap-4">
      <div class="flex flex-col min-w-0 flex-1">
        <h1 class="text-lg md:text-2xl font-black text-gray-800 dark:text-zinc-200 truncate leading-tight">Events</h1>
        <p class="text-xs text-gray-500 dark:text-zinc-400 mt-0.5 truncate">Outside services call a hook's URL; the hook turns the request into events.</p>
      </div>
      <PageActionButton data-test="reg-new" aria-label="New registration" aria-keyshortcuts="c" title="New registration (C)"
        class="@max-[40rem]:w-8 @max-[40rem]:px-0 @max-[40rem]:justify-center" @click="openNew">
        <span class="@max-[40rem]:hidden">New registration</span>
      </PageActionButton>
    </div>

    <div class="px-4 mb-4 flex items-center gap-2 min-w-0">
      <EventsTabs active="hooks" />
      <ListSearch ref="search" v-model="q" label="Search hooks" class="ml-auto w-36 @min-[48rem]:w-56" @down="focusFirstRow(rows)" />
    </div>

    <LoadingState v-if="loading" class="py-16" />

    <div v-else-if="failed" class="px-4 py-16 flex flex-col items-center text-center" data-test="hooks-failed">
      <p class="text-sm font-semibold text-gray-800 dark:text-zinc-200">The hooks didn't load</p>
      <p class="mt-1 text-xs text-gray-500 dark:text-zinc-400">{{ failed }}</p>
      <button type="button" class="mt-4 text-xs font-semibold text-gray-900 dark:text-zinc-100 underline underline-offset-2" data-test="hooks-retry" @click="load()">Try again</button>
    </div>

    <div v-else ref="rows" class="px-2 pb-10 space-y-4" @keydown="onListKeydown">
      <!-- No registration at all: what one is, and the way to the first. -->
      <div v-if="!registrations.length" class="px-2 py-12 flex flex-col items-center text-center" data-test="reg-empty">
        <p class="text-sm font-semibold text-gray-800 dark:text-zinc-200">No hooks registered</p>
        <p class="mt-1 max-w-md text-xs leading-5 text-gray-500 dark:text-zinc-400">
          A registration gives a hook a URL of its own. Point GitHub, your CI or any service at it, and each request it sends fires the events you route it to.
        </p>
        <PageActionButton class="mt-5" data-test="reg-empty-new" @click="openNew">New registration</PageActionButton>
      </div>

      <template v-else>
        <!-- What the slots at a row's end hold, said once. -->
        <div class="hidden @min-[48rem]:flex items-center gap-3 h-6 px-2 text-[11px] text-gray-400 dark:text-zinc-500" aria-hidden="true">
          <span class="flex-1 pl-[26px]">Name</span>
          <span class="w-32">Hook</span>
          <span class="w-16 text-right">Routes</span>
          <span class="w-36 pl-3">Last request</span>
        </div>

        <ListGroup v-for="g in groups" :key="g.key" v-model:folded="folded[g.key]" :label="g.label" :count="g.rows.length" :hint="g.hint" :data-test="`regs-group-${g.key}`">
          <div v-for="reg in g.rows" :key="reg.id" data-test="reg-row"
            class="group relative flex items-center gap-3 h-10 px-2 rounded-md text-[13px] min-w-0 transition-colors hover:bg-gray-100 dark:hover:bg-zinc-800/60 has-[a:focus-visible]:bg-gray-100 dark:has-[a:focus-visible]:bg-zinc-800/60">
            <span class="flex items-center gap-2.5 min-w-0 flex-1">
              <HookIcon small :name="reg.hookName" :icon="icons[reg.hookId]" />
              <RouterLink :to="`/events/hooks/${reg.id}`" data-row data-test="reg-link"
                class="shrink min-w-0 truncate font-medium outline-none after:absolute after:inset-0 after:rounded-md [text-box:trim-both_cap_alphabetic] py-1 -my-1"
                :class="reg.enabled ? 'text-gray-900 dark:text-zinc-100' : 'text-gray-500 dark:text-zinc-500'">{{ reg.name }}</RouterLink>
              <!-- Kept when empty, so a mark arriving moves nothing. -->
              <span class="w-3.5 shrink-0 flex justify-center">
                <svg v-if="reg.allowAllCommandsEvents.length" data-test="reg-risky" class="w-3.5 h-3.5 text-amber-600 dark:text-amber-400" viewBox="0 0 20 20" fill="currentColor"
                  role="img" aria-label="Runs all commands"><title>Routes to an event with a trigger that runs every command</title><path fill-rule="evenodd" d="M8.485 2.495c.673-1.167 2.357-1.167 3.03 0l6.28 10.875c.673 1.167-.17 2.625-1.516 2.625H3.72c-1.347 0-2.189-1.458-1.515-2.625L8.485 2.495ZM10 5a.75.75 0 0 1 .75.75v3.5a.75.75 0 0 1-1.5 0v-3.5A.75.75 0 0 1 10 5Zm0 9a1 1 0 1 0 0-2 1 1 0 0 0 0 2Z" clip-rule="evenodd" /></svg>
              </span>
            </span>
            <span class="hidden @min-[48rem]:block w-32 shrink-0 truncate text-[12px] [text-box:trim-both_cap_alphabetic] py-1 -my-1" data-test="reg-hook"
              :class="reg.hookAvailable ? 'font-mono text-gray-500 dark:text-zinc-400' : 'text-red-600 dark:text-red-400'"
              :title="reg.hookAvailable ? reg.hookName : `${reg.hookName}: the hook is unavailable, so requests are refused`">
              {{ reg.hookAvailable ? reg.hookName : 'Hook unavailable' }}
            </span>
            <CountChip v-if="routeCount(reg)" class="@min-[48rem]:hidden shrink-0" :count="routeCount(reg)" kind="route" data-test="reg-routes-chip" />
            <span class="hidden @min-[48rem]:block w-16 shrink-0 text-right text-[12px] tabular-nums text-gray-500 dark:text-zinc-400 [text-box:trim-both_cap_alphabetic]" data-test="reg-routes"
              :title="routeCount(reg) ? plural(routeCount(reg), 'route') : 'No routes: its requests fire nothing'">{{ routeCount(reg) || '' }}</span>
            <span class="w-24 @min-[48rem]:w-36 shrink-0 flex items-center gap-1.5 @min-[48rem]:pl-3 text-[12px] min-w-0" data-test="reg-last"
              :title="reg.lastDelivery ? lastTip(reg.lastDelivery) : 'No request yet'">
              <template v-if="reg.lastDelivery">
                <span class="w-1.5 h-1.5 shrink-0 rounded-full" :class="outcome(reg.lastDelivery.status).dot" aria-hidden="true"></span>
                <span class="hidden @min-[48rem]:block truncate text-gray-600 dark:text-zinc-300 [text-box:trim-both_cap_alphabetic]">{{ outcome(reg.lastDelivery.status).label }}</span>
                <span class="ml-auto @min-[48rem]:ml-0 shrink-0 tabular-nums text-[11px] text-gray-400 dark:text-zinc-500 [text-box:trim-both_cap_alphabetic]">{{ shortAgo(reg.lastDelivery.receivedAt) }}</span>
              </template>
              <span v-else class="ml-auto @min-[48rem]:ml-0 text-[11px] text-gray-400 dark:text-zinc-500 [text-box:trim-both_cap_alphabetic]">No request yet</span>
            </span>
          </div>
        </ListGroup>

        <p v-if="!groups.length" class="px-2 py-6 text-[12px] text-gray-500 dark:text-zinc-400" data-test="regs-no-match">No registration matches “{{ q.trim() }}”.</p>
      </template>

      <ListGroup v-if="allowUserHooks" v-model:folded="folded.own" label="Your hooks" :count="shownHooks.length" hint="WebAssembly modules you added; each must check a required secret" data-test="own-hooks">
        <template #end>
          <button data-test="hook-upload" type="button" :disabled="busy" :class="[CHAT_SECONDARY_BUTTON, ICON_ONLY]" :aria-label="busy ? 'Uploading…' : 'Upload hook'" title="Upload hook" @click="pick('')">
            <svg :class="NARROW_ICON" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M3 16.5v2.25A2.25 2.25 0 005.25 21h13.5A2.25 2.25 0 0021 18.75V16.5m-13.5-9L12 3m0 0l4.5 4.5M12 3v13.5" /></svg>
            <span class="@max-[40rem]:hidden">{{ busy ? 'Uploading…' : 'Upload hook' }}</span>
          </button>
          <input ref="fileInput" data-test="hook-file" type="file" accept=".wasm,application/wasm" class="hidden" @change="upload" />
        </template>
        <div v-for="h in shownHooks" :key="h.id" data-test="own-hook"
          class="group relative flex items-center gap-3 h-10 px-2 rounded-md text-[13px] min-w-0 transition-colors hover:bg-gray-100 dark:hover:bg-zinc-800/60 focus-within:bg-gray-100 dark:focus-within:bg-zinc-800/60">
          <span class="flex items-center gap-2.5 min-w-0 flex-1">
            <HookIcon small :name="h.name" :icon="h.icon" />
            <span class="truncate font-mono font-medium text-gray-900 dark:text-zinc-100 [text-box:trim-both_cap_alphabetic] py-1 -my-1">{{ h.name }}</span>
            <span class="shrink-0 text-xs text-gray-500 dark:text-zinc-400 [text-box:trim-both_cap_alphabetic]">{{ h.version }}</span>
          </span>
          <span class="hidden @min-[48rem]:block shrink-0 text-[12px] text-gray-500 dark:text-zinc-400 [text-box:trim-both_cap_alphabetic]">{{ plural(h.events.length, 'event') }} · {{ plural(h.inputs.length, 'input') }}</span>
          <span :class="ROW_ACTIONS">
            <button data-test="own-hook-upgrade" type="button" :aria-label="`Upgrade ${h.name}`" title="Upgrade" :disabled="busy" @click="pick(h.id)" :class="[CHAT_SECONDARY_BUTTON, ICON_ONLY]">
              <svg :class="NARROW_ICON" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M15 11.25l-3-3m0 0l-3 3m3-3v7.5M21 12a9 9 0 11-18 0 9 9 0 0118 0z" /></svg>
              <span class="@max-[40rem]:hidden">Upgrade</span>
            </button>
            <button data-test="own-hook-delete" type="button" :aria-label="`Delete ${h.name}`" title="Delete" :disabled="busy" @click="deleting = h" :class="[CHAT_DANGER_BUTTON, ICON_ONLY]">
              <svg :class="NARROW_ICON" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M19 7l-.867 12.142A2 2 0 0116.138 21H7.862a2 2 0 01-1.995-1.858L5 7m5 4v6m4-6v6m1-10V4a1 1 0 00-1-1h-4a1 1 0 00-1 1v3M4 7h16" /></svg>
              <span class="@max-[40rem]:hidden">Delete</span>
            </button>
          </span>
        </div>
        <p v-if="!ownHooks.length" class="px-2 py-3 text-[12px] text-gray-500 dark:text-zinc-400" data-test="own-hooks-none">None yet: upload a hook's .wasm file to register it like a built-in one.</p>
      </ListGroup>
    </div>

    <DeleteModal :show="!!deleting" title="Delete hook"
      :message="deleting ? `Delete the hook ${deleting.name}? This is refused while a registration uses it.` : ''"
      @close="deleting = null" @confirm="remove" />
  </div>
</template>

<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * A new registration, in two steps: pick a hook from the catalog and the
 * server's own (?hook= names the one picked), then fill in its inputs and
 * routes. A catalog hook not yet on the server is installed on the way, and
 * the registration opens with its URL and token.
 */
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { createHookRegistration, fetchAvailableHooks, fetchEvents, fetchHookCatalog, installCatalogHook } from '../api'
import { useToasts } from '../composables/useToasts'
import { onWebMCPChange } from '../composables/useWebMCPChanges'
import HookCatalog from '../components/HookCatalog.vue'
import HookIcon from '../components/HookIcon.vue'
import HookRegistrationForm from '../components/HookRegistrationForm.vue'
import LoadingState from '../components/LoadingState.vue'
import { rememberTokenUrl } from '../utils/hooks'
import { pickable } from '../utils/hookCatalog'

const route = useRoute()
const router = useRouter()
const { notifyError, notifySuccess } = useToasts()
const available = ref({ hooks: [], allowUserHooks: false })
// The catalog, or null when it could not be read.
const catalog = ref(null)
const events = ref([])
const loading = ref(true)
const busy = ref(false)
// The catalog entry being installed or upgraded, by key.
const installing = ref('')
const pickedId = ref(route.query.hook || '')

watch(() => route.query.hook, (id) => { pickedId.value = id || '' })

const hooks = computed(() => available.value.hooks.filter((h) => h.enabled))
const entries = computed(() => pickable(available.value, catalog.value))
const picked = computed(() => hooks.value.find((h) => h.id === pickedId.value) || null)
// An operator who turned the catalog off is no news; one that fails to read is.
const catalogMissing = computed(() => !catalog.value || (catalog.value.enabled && !catalog.value.reachable))

async function readCatalog() {
  try {
    catalog.value = await fetchHookCatalog()
  } catch {
    catalog.value = null
  }
}

async function load() {
  try {
    const [a, list] = await Promise.all([fetchAvailableHooks(), fetchEvents(), readCatalog()])
    available.value = { hooks: a.hooks ?? [], allowUserHooks: !!a.allowUserHooks }
    events.value = list.events ?? []
  } catch (e) {
    notifyError(e.message)
  } finally {
    loading.value = false
  }
}

function choose(id) {
  pickedId.value = id
  router.push({ path: '/events/hooks/new', query: id ? { hook: id } : {} })
}

/** Installs or upgrades a catalog hook; the hook, or null when refused. */
async function install(entry) {
  installing.value = entry.key
  try {
    const hook = await installCatalogHook(entry.name)
    await load()
    return hook
  } catch (e) {
    notifyError(e.message)
    return null
  } finally {
    installing.value = ''
  }
}

async function pick(entry) {
  if (entry.hook) return choose(entry.hook.id)
  const hook = await install(entry)
  if (!hook) return
  notifySuccess(`Installed ${hook.name} ${hook.version}.`)
  choose(hook.id)
}

async function upgrade(entry) {
  const hook = await install(entry)
  if (hook) notifySuccess(`Upgraded ${hook.name} to ${hook.version}.`)
}

async function create(fields) {
  busy.value = true
  try {
    const reg = await createHookRegistration(fields)
    rememberTokenUrl(reg.id, reg.urlWithToken)
    notifySuccess(`Registered ${reg.name}.`)
    router.push(`/events/hooks/${reg.id}`)
  } catch (e) {
    notifyError(e.message)
  } finally {
    busy.value = false
  }
}

onMounted(load)
onWebMCPChange(load)
</script>

<template>
  <div class="flex flex-col h-full w-full overflow-y-auto custom-scrollbar">
    <div class="w-full px-4 py-2 mb-4 shrink-0">
      <p class="text-[11px] text-gray-400 dark:text-zinc-500">
        <RouterLink to="/events" class="hover:underline">Events</RouterLink> /
        <RouterLink to="/events/hooks" class="hover:underline">Hooks</RouterLink>
      </p>
      <h1 class="text-lg md:text-2xl font-black text-gray-800 dark:text-zinc-200 leading-tight">New registration</h1>
      <p class="text-xs text-gray-500 dark:text-zinc-400 mt-0.5">
        {{ picked ? 'Fill in its inputs, and map its events to yours.' : 'Pick the service to hear from.' }}
      </p>
    </div>
    <div class="px-4 pb-10">
      <LoadingState v-if="loading" label="Loading hooks…" />
      <template v-else-if="picked">
        <div class="flex items-center gap-3 mb-4" data-test="reg-picked">
          <HookIcon :name="picked.name" :icon="picked.icon" />
          <p class="min-w-0 text-sm">
            <span class="font-bold font-mono text-gray-900 dark:text-zinc-50">{{ picked.name }}</span>
            <span class="ml-1.5 text-xs text-gray-500 dark:text-zinc-400">{{ picked.version }}</span>
          </p>
          <button type="button" data-test="reg-change-hook" class="text-[11px] font-bold text-gray-500 dark:text-zinc-400 underline underline-offset-2 hover:text-gray-800 dark:hover:text-zinc-200"
            @click="choose('')">Change</button>
        </div>
        <HookRegistrationForm :key="picked.id" :hooks="hooks" :hook-id="picked.id" :events="events" :busy="busy"
          @submit="create" @cancel="router.push('/events/hooks')" />
      </template>
      <template v-else>
        <p v-if="catalogMissing" data-test="catalog-unreachable"
          class="mb-4 px-3 py-2 rounded-lg bg-gray-50 dark:bg-zinc-800/60 text-xs text-gray-600 dark:text-zinc-300">
          The hooks catalog could not be read, so these are only the hooks on this server.
        </p>
        <HookCatalog :entries="entries" :busy="installing" @pick="pick" @upgrade="upgrade" />
      </template>
    </div>
  </div>
</template>

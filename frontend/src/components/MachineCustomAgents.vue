<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->
<script setup>
// A machine's custom ACP agents: ones the registry does not list, which the
// machine keeps with the command that starts each. The machine checks every
// save, its program's existence included, and says why it refused; launching
// one is then the same as launching a registry agent, by its id.
import { ref, computed, onMounted, watch, nextTick } from 'vue'
import { fetchMachineCustomAgents, saveMachineCustomAgent, removeMachineCustomAgent } from '../api'
import { useToasts } from '../composables/useToasts'
import { FIELD, LABEL, HELP, ERROR, PRIMARY_BUTTON, CANCEL_BUTTON, SECONDARY_BUTTON } from '../utils/formStyles'
import LoadingState from './LoadingState.vue'
import DeleteModal from './DeleteModal.vue'

const props = defineProps({
  machineId: { type: String, required: true },
  // Whether the machine is connected: when it comes back, the list is asked
  // for again, quietly.
  online: { type: Boolean, default: false },
})

const { notifyError } = useToasts()

// An id the gateway and agentrqd accept: a letter or digit, then letters,
// digits, dots, underscores and dashes.
const ID_PATTERN = /^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$/

const UNAVAILABLE = {
  offline: 'This machine is not connected. Its custom agents show here once it is.',
  outdated: 'Update agentrqd on this machine to add custom agents from here.',
}

// Row actions show on hover or focus where there is a mouse, and always on a
// touch screen, keeping their space either way.
const ROW_ACTIONS =
  'flex items-center gap-0.5 shrink-0 transition-opacity pointer-fine:opacity-0 pointer-fine:group-hover:opacity-100 pointer-fine:group-focus-within:opacity-100'
const ICON_BUTTON =
  'inline-flex items-center justify-center p-2 pointer-coarse:min-h-11 pointer-coarse:min-w-11 rounded-lg text-gray-400 dark:text-zinc-500 transition-colors outline-none focus-visible:ring-2 focus-visible:ring-gray-900/20 dark:focus-visible:ring-white/20'

const agents = ref([])
const unavailable = ref('')
// Why some of the machine's agents were left out, such as a hand edit it
// cannot run; the next change clears them.
const listError = ref('')
const loading = ref(true)
const loadError = ref('')
const saving = ref(false)
const saveError = ref('')
// The agent being edited, by id; blank while adding one.
const editing = ref('')
const form = ref({ id: '', name: '', command: '' })
const removing = ref(null)
const commandInput = ref(null)

// Words are split on spaces; quotes keep a word's spaces, for a path such as
// "C:\Program Files\agent.exe". There are no escapes, so a Windows path's
// backslashes stay as typed.
function words(command) {
  return [...command.matchAll(/"([^"]*)"|'([^']*)'|(\S+)/g)].map((m) => m[1] ?? m[2] ?? m[3]).filter(Boolean)
}
// The command as words reads it back: a word with a space is quoted.
const commandLine = (command) =>
  command.map((w) => (/\s/.test(w) ? (w.includes('"') ? `'${w}'` : `"${w}"`) : w)).join(' ')
const idInvalid = computed(() => form.value.id !== '' && !ID_PATTERN.test(form.value.id))
const canSave = computed(() => !saving.value && ID_PATTERN.test(form.value.id) && words(form.value.command).length > 0)

// The first load shows the loading state; a reload keeps what is on screen.
async function load() {
  try {
    const data = await fetchMachineCustomAgents(props.machineId)
    agents.value = data.agents ?? []
    unavailable.value = data.unavailable ?? ''
    listError.value = data.error ?? ''
    loadError.value = ''
  } catch (e) {
    loadError.value = e.message
  } finally {
    loading.value = false
  }
}

function retry() {
  loading.value = true
  loadError.value = ''
  load()
}

function resetForm() {
  editing.value = ''
  form.value = { id: '', name: '', command: '' }
  saveError.value = ''
}

async function edit(agent) {
  editing.value = agent.id
  form.value = { id: agent.id, name: agent.name ?? '', command: commandLine(agent.command) }
  saveError.value = ''
  await nextTick()
  commandInput.value?.focus()
}

async function save() {
  if (!canSave.value) return
  saving.value = true
  saveError.value = ''
  try {
    const data = await saveMachineCustomAgent(props.machineId, form.value.id, {
      name: form.value.name.trim(),
      command: words(form.value.command),
    })
    agents.value = data.agents ?? []
    listError.value = ''
    resetForm()
  } catch (e) {
    saveError.value = e.message
  } finally {
    saving.value = false
  }
}

async function confirmRemove() {
  const agent = removing.value
  removing.value = null
  try {
    const data = await removeMachineCustomAgent(props.machineId, agent.id)
    agents.value = data.agents ?? []
    listError.value = ''
    if (editing.value === agent.id) resetForm()
  } catch (e) {
    notifyError(e.message)
  }
}

onMounted(load)
// Not over a form somebody is typing in: the form is outside what reloads.
watch(() => props.online, (online) => { if (online) load() })
</script>

<template>
  <div class="space-y-6">
    <div>
      <h2 class="text-sm font-bold text-gray-800 dark:text-zinc-200">Custom agents</h2>
      <p :class="[HELP, 'mt-1']">
        ACP agents the registry does not list, started on this machine from a command you give. agentrqd keeps them
        on the machine, and New Session lists each by its id.
      </p>
    </div>

    <LoadingState v-if="loading" label="Loading…" />
    <div v-else-if="loadError" class="flex items-center justify-between gap-4">
      <p :class="ERROR" data-test="custom-agents-error">{{ loadError }}</p>
      <button type="button" :class="SECONDARY_BUTTON" @click="retry">Retry</button>
    </div>
    <p v-else-if="unavailable" :class="HELP" data-test="custom-agents-unavailable">
      {{ UNAVAILABLE[unavailable] ?? UNAVAILABLE.offline }}
    </p>
    <template v-else>
      <p v-if="agents.length === 0" class="text-xs text-gray-400 dark:text-zinc-500">
        No custom agents yet. Add one below to start it from New Session.
      </p>
      <ul v-else class="-mx-2" data-test="custom-agents-list">
        <li
          v-for="a in agents"
          :key="a.id"
          class="group flex items-center gap-3 px-2 py-2 rounded-lg transition-colors hover:bg-gray-50 dark:hover:bg-zinc-800/50 focus-within:bg-gray-50 dark:focus-within:bg-zinc-800/50"
        >
          <div class="min-w-0 flex-1">
            <p class="flex items-baseline gap-1.5 min-w-0">
              <span class="text-sm font-bold text-gray-900 dark:text-zinc-100 truncate">{{ a.name || a.id }}</span>
              <span v-if="a.name" class="text-[10px] font-mono text-gray-500 dark:text-zinc-400 truncate">{{ a.id }}</span>
            </p>
            <p class="text-[11px] font-mono text-gray-500 dark:text-zinc-400 mt-0.5 truncate" :title="commandLine(a.command)">
              {{ commandLine(a.command) }}
            </p>
          </div>
          <div :class="ROW_ACTIONS">
            <button
              type="button"
              :aria-label="`Edit ${a.id}`"
              title="Edit"
              :class="[ICON_BUTTON, 'hover:text-gray-700 dark:hover:text-zinc-300 hover:bg-gray-100 dark:hover:bg-zinc-800']"
              @click="edit(a)"
            >
              <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true">
                <path stroke-linecap="round" stroke-linejoin="round" d="M15.232 5.232l3.536 3.536m-2.036-5.036a2.5 2.5 0 113.536 3.536L6.5 21.036H3v-3.572L16.732 3.732z" />
              </svg>
            </button>
            <button
              type="button"
              :aria-label="`Remove ${a.id}`"
              title="Remove"
              :class="[ICON_BUTTON, 'hover:text-red-500 dark:hover:text-red-400 hover:bg-red-50 dark:hover:bg-red-500/10']"
              @click="removing = a"
            >
              <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true">
                <path stroke-linecap="round" stroke-linejoin="round" d="M19 7l-.867 12.142A2 2 0 0116.138 21H7.862a2 2 0 01-1.995-1.858L5 7m5 4v6m4-6v6m1-10V4a1 1 0 00-1-1h-4a1 1 0 00-1 1v3M4 7h16" />
              </svg>
            </button>
          </div>
        </li>
      </ul>
      <p v-if="listError" :class="ERROR" data-test="custom-agents-left-out">{{ listError }}</p>

      <form class="space-y-4" data-test="custom-agent-form" @submit.prevent="save">
        <p class="block text-[10px] font-black uppercase tracking-widest text-gray-400 dark:text-zinc-500">
          {{ editing ? `Edit ${editing}` : 'Add a custom agent' }}
        </p>
        <div class="grid gap-4 sm:grid-cols-2">
          <div class="space-y-1.5">
            <label for="custom-agent-id" :class="LABEL">ID</label>
            <input
              id="custom-agent-id"
              v-model.trim="form.id"
              :disabled="!!editing"
              :class="FIELD"
              placeholder="bub"
              autocomplete="off"
              spellcheck="false"
            />
            <p v-if="idInvalid" :class="ERROR">Letters, digits, dots, dashes and underscores, starting with a letter or digit.</p>
          </div>
          <div class="space-y-1.5">
            <label for="custom-agent-name" :class="LABEL">Name <span class="font-medium text-gray-400 dark:text-zinc-500">(optional)</span></label>
            <input id="custom-agent-name" v-model="form.name" :class="FIELD" placeholder="Bub" autocomplete="off" />
          </div>
        </div>
        <div class="space-y-1.5">
          <label for="custom-agent-command" :class="LABEL">Command</label>
          <input
            id="custom-agent-command"
            ref="commandInput"
            v-model="form.command"
            :class="[FIELD, 'font-mono']"
            placeholder="/usr/local/bin/bub-acp-server"
            autocomplete="off"
            spellcheck="false"
          />
          <p :class="HELP">
            The full path of the program that speaks ACP on stdin and stdout, then its arguments, separated by
            spaces. Put quotes around a path or argument with a space in it. The machine checks the program is there
            before saving.
          </p>
        </div>
        <p v-if="saveError" :class="ERROR" data-test="custom-agent-save-error">{{ saveError }}</p>
        <div class="flex items-center justify-end gap-2">
          <button v-if="editing" type="button" :class="CANCEL_BUTTON" @click="resetForm">Cancel</button>
          <button type="submit" :disabled="!canSave" :class="PRIMARY_BUTTON">{{ saving ? 'Saving…' : 'Save agent' }}</button>
        </div>
      </form>
    </template>

    <DeleteModal
      :show="!!removing"
      title="Remove custom agent"
      :message="removing ? `Remove ${removing.id} from this machine? Sessions running it now keep running until they end.` : ''"
      confirm-label="Remove"
      @close="removing = null"
      @confirm="confirmRemove"
    />
  </div>
</template>

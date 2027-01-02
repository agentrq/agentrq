<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
import { ref, computed, nextTick, onMounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { getEvent, updateEvent, deleteEvent, fetchEvents, fetchEventTriggers, createEventTrigger, updateEventTrigger, deleteEventTrigger, fetchEventTasks } from '../api'
import { useToasts } from '../composables/useToasts'
import { onWebMCPChange } from '../composables/useWebMCPChanges'
import { useWorkspaceStore } from '../stores/workspaceStore'
import { isFork } from '../composables/useWorkspaceForks'
import { workspaceLabel } from '../composables/useWorkflowLabels'
import { usesCommandKey } from '../composables/useKeyboardShortcuts'
import { onAddOns, triggerTargets } from '../addons'
import { article, capital, loadTriggerSources } from '../utils/triggerTargets'
import { triggerDeleteMessage, triggerGroups, triggerPlace } from '../utils/triggerRows'
import { ACTIONS, CANCEL_BUTTON, FORM_CARD, PRIMARY_BUTTON, fieldClass } from '../utils/formStyles'
import { formKeyAction, submitHint } from '../utils/forms'
import DeleteModal from '../components/DeleteModal.vue'
import DetailActions from '../components/DetailActions.vue'
import EventTriggerForm from '../components/EventTriggerForm.vue'
import FormField from '../components/FormField.vue'
import PageActionButton from '../components/PageActionButton.vue'
import RunRows from '../components/RunRows.vue'
import TriggerRows from '../components/TriggerRows.vue'
import { TASK_RUN_STATUSES, madeStatuses, taskRunRow } from '../utils/runRows'
import SegmentedControl from '../components/SegmentedControl.vue'

const route = useRoute()
const router = useRouter()
const { notifyError, notifySuccess, notifyInfo } = useToasts()
const workspaceStore = useWorkspaceStore()
const saveKeys = submitHint(usesCommandKey())

const eventId = route.params.id

// The page's tabs: what the event asks of a publisher, what it starts, and
// the tasks it has started.
const TABS = [
  { value: 'configure', label: 'Configure', test: 'event-tab-configure' },
  { value: 'triggers', label: 'Triggers', test: 'event-tab-triggers' },
  { value: 'runs', label: 'Runs', test: 'event-tab-runs' },
]
const tab = ref('configure')

// ── event ──────────────────────────────────────────────────────────────────────

const event = ref(null)
const loadingEvent = ref(false)

async function loadEvent({ quiet = false } = {}) {
  if (!quiet) loadingEvent.value = true
  try {
    const data = await getEvent(eventId)
    event.value = data.event
  } catch (e) {
    notifyError(e.message)
  } finally {
    loadingEvent.value = false
  }
}

// payload guidelines, edited in place
const editingGuidelines = ref(false)
const guidelinesInput = ref('')
const savingGuidelines = ref(false)
const guidelinesEl = ref(null)

// The header's pencil opens the form from any tab, and keeps what is typed
// in one already open.
async function startEditGuidelines() {
  tab.value = 'configure'
  if (!editingGuidelines.value) guidelinesInput.value = event.value?.payloadGuidelines ?? ''
  editingGuidelines.value = true
  await nextTick()
  guidelinesEl.value?.focus()
}

async function saveGuidelines() {
  if (savingGuidelines.value) return
  savingGuidelines.value = true
  try {
    const data = await updateEvent(eventId, guidelinesInput.value.trim())
    event.value = data.event
    editingGuidelines.value = false
    notifySuccess('Payload guidelines saved')
  } catch (e) {
    notifyError(e.message)
  } finally {
    savingGuidelines.value = false
  }
}

function onGuidelinesKeydown(e) {
  const action = formKeyAction(e)
  if (!action) return
  e.preventDefault()
  if (action === 'submit') saveGuidelines()
  else editingGuidelines.value = false
}

// ── triggers ───────────────────────────────────────────────────────────────────

const triggers = ref([])
const loadingTriggers = ref(false)
const triggersFailed = ref('')

async function loadTriggers({ quiet = false } = {}) {
  if (!quiet) loadingTriggers.value = true
  try {
    const data = await fetchEventTriggers(eventId)
    // A trigger into an add-on's target only while that add-on is on: else it is not listed.
    kinds.value = await targetKinds
    triggers.value = (data.eventTriggers ?? []).filter((t) => !t.targetKind || kinds.value.some((k) => k.kind === t.targetKind))
    triggersFailed.value = ''
  } catch (e) {
    // A list on screen stays; a first read that failed says so, with Try again.
    if (quiet && !triggersFailed.value) notifyError(e.message)
    else triggersFailed.value = e.message
  } finally {
    loadingTriggers.value = false
  }
}

// The form opens in a dialog, for a new trigger or the one being edited.
const showNewTrigger = ref(false)
const editingTriggerId = ref(null)
const editingTrigger = computed(() => triggers.value.find((t) => t.id === editingTriggerId.value) ?? null)
const submittingTrigger = ref(false)

// Every event, by id, to name what a trigger fires: this one too, which a
// trigger may fire again. Null until read, so a name not loaded yet is never
// taken for a deleted event.
const everyEvent = ref(null)
async function loadAllEvents() {
  try {
    const data = await fetchEvents()
    everyEvent.value = data.events ?? []
  } catch (_) {}
}
const eventsById = computed(() => everyEvent.value && Object.fromEntries(everyEvent.value.map(e => [e.id, e])))
// The events a trigger's task may fire once completed: every other event.
const allEvents = computed(() => (everyEvent.value ?? []).filter(e => e.id !== eventId))

function openNewTrigger() {
  editingTriggerId.value = null
  showNewTrigger.value = true
}

function startEditTrigger(t) {
  showNewTrigger.value = false
  editingTriggerId.value = t.id
}

function closeTriggerForm() {
  showNewTrigger.value = false
  editingTriggerId.value = null
}

// The trigger being edited as it is saved now, so the form sends only what was
// changed in it.
async function readTrigger() {
  const data = await fetchEventTriggers(eventId)
  const trigger = (data.eventTriggers ?? []).find((t) => t.id === editingTriggerId.value) ?? null
  return { trigger, keeps: !!data.updatesKeepOmitted }
}

// Nothing to write: the list still takes what changed elsewhere.
function triggerUnchanged() {
  closeTriggerForm()
  notifyInfo('No changes to save')
  loadTriggers({ quiet: true })
}

function triggerGone() {
  closeTriggerForm()
  notifyError('This trigger was deleted somewhere else')
  loadTriggers({ quiet: true })
}

async function handleSubmitTrigger(payload) {
  submittingTrigger.value = true
  try {
    if (editingTriggerId.value) {
      const id = editingTriggerId.value
      const data = await updateEventTrigger(eventId, id, payload)
      triggers.value = triggers.value.map(t => (t.id === id ? data.eventTrigger : t))
      notifySuccess('Trigger saved')
    } else {
      const data = await createEventTrigger(eventId, payload)
      triggers.value.unshift(data.eventTrigger)
      notifySuccess('Trigger created')
    }
    closeTriggerForm()
  } catch (e) {
    notifyError(e.message)
  } finally {
    submittingTrigger.value = false
  }
}

// delete event
const showDeleteEventModal = ref(false)

async function handleDeleteEvent() {
  try {
    await deleteEvent(eventId)
    notifySuccess('Event deleted')
    router.push('/events')
  } catch (e) {
    notifyError(e.message)
  } finally {
    showDeleteEventModal.value = false
  }
}

// delete trigger: the row asked about, and what its delete stops
const deletingTrigger = ref(null)
const deleteTriggerMessage = computed(() => {
  const row = deletingTrigger.value
  return row ? triggerDeleteMessage(row, triggerPlace(row.trigger, placeContext.value), event.value?.name ?? 'this event') : ''
})

async function handleDeleteTrigger() {
  const id = deletingTrigger.value.key
  deletingTrigger.value = null
  try {
    await deleteEventTrigger(eventId, id)
    triggers.value = triggers.value.filter(t => t.id !== id)
    notifySuccess('Trigger deleted')
  } catch (e) {
    notifyError(e.message)
  }
}

// Keyed once rather than scanned per row: a busy event lists a trigger for
// every workspace that reacts to it.
const workspacesById = computed(() => {
  const map = {}
  for (const ws of workspaceStore.workspaces) map[ws.id] = ws
  return map
})

// A trigger's workspace: never a fork, which the server refuses.
const triggerWorkspaces = computed(() => workspaceStore.workspaces.filter((ws) => !isFork(ws)))

function workspaceName(wsId) {
  return workspaceLabel(workspacesById.value, wsId)
}

// The add-ons' kinds of target that are on, and each with its groups read:
// where else a trigger may create its work.
const targetKinds = onAddOns().then(triggerTargets)
const kinds = ref([])
const sources = ref([])

async function loadSources() {
  sources.value = await loadTriggerSources(await targetKinds)
}

// ", or a card in a board," after "a task in a workspace".
const sourcesIntro = computed(() => sources.value.map((s) => `, or ${article(s.makes)} ${s.makes} in ${article(s.label)} ${s.label},`).join(''))

// The Triggers tab's groups: a group per place the triggers make their work.
const placeContext = computed(() => ({ workspacesById: workspacesById.value, sources: sources.value, kinds: kinds.value }))
const triggerList = computed(() => triggerGroups(triggers.value, { ...placeContext.value, eventsById: eventsById.value }))

// ── runs ──────────────────────────────────────────────────────────────────────

const tasks = ref([])
// What the event created in the add-ons' targets, by kind, each newest first.
const made = ref([])
const loadingTasks = ref(false)
const tasksFailed = ref('')

async function loadTasks({ quiet = false } = {}) {
  if (!quiet) loadingTasks.value = true
  try {
    const data = await fetchEventTasks(eventId)
    tasks.value = data.tasks ?? []
    made.value = (await targetKinds).map((source) => ({ source, items: data.made?.[source.key] ?? [] })).filter((m) => m.items.length)
    tasksFailed.value = ''
  } catch (e) {
    // A list on screen stays; a first read that failed says so, with Try again.
    if (quiet && !tasksFailed.value) notifyError(e.message)
    else tasksFailed.value = e.message
  } finally {
    loadingTasks.value = false
  }
}

// The Runs tab's rows: the tasks, and what each add-on's target got.
const taskRows = computed(() => tasks.value.map((t) => taskRunRow(t, workspaceName(t.workspaceId))))
const madeRuns = computed(() => made.value.map(({ source, items }) => ({
  source,
  statuses: madeStatuses(source, items),
  rows: items.map((i) => ({ key: i.id, status: i.status, ref: source.itemRef(i), title: i.title, place: source.itemPlace(i), at: i.createdAt })),
})))

// The task list shows while it loads, failed, has rows, or nothing else does.
const showTaskRows = computed(() => loadingTasks.value || !!tasksFailed.value || taskRows.value.length > 0 || madeRuns.value.length === 0)

function addFirstTrigger() {
  tab.value = 'triggers'
  openNewTrigger()
}

// ── init ──────────────────────────────────────────────────────────────────────

onMounted(async () => {
  if (!workspaceStore.workspaces.length) await workspaceStore.fetchWorkspaces()
  await Promise.all([loadEvent(), loadTriggers(), loadTasks(), loadAllEvents(), loadSources()])
})

// Quietly, so a browser agent's change does not blank the page; an open form
// keeps its own copy of what is being edited.
onWebMCPChange(() => Promise.all([
  loadEvent({ quiet: true }),
  loadTriggers({ quiet: true }),
  loadTasks({ quiet: true }),
  loadAllEvents(),
  loadSources(),
]))

const SECTION_TITLE = 'text-sm font-bold text-gray-900 dark:text-zinc-50'
const SECTION_HELP = 'text-xs text-gray-500 dark:text-zinc-400 mt-0.5'
</script>

<template>
  <div class="flex flex-col h-full w-full overflow-y-auto custom-scrollbar">

    <!-- Header: the name, the tabs, then the event's own actions. Under
         1024px, where they leave the name no room, the tabs take a row of their
         own under it. -->
    <!-- The tabs are 39px tall, so with them the row starts 3.5px higher to be centred
         where other pages' 32px row is. -->
    <div class="w-full px-4 py-2 lg:pt-[4.5px] mb-6 shrink-0 flex flex-wrap items-center gap-x-4 gap-y-3">
      <div v-if="loadingEvent" class="flex-1 basis-0 min-w-0"><div class="h-8 w-64 max-w-full bg-gray-100 dark:bg-zinc-800 animate-pulse rounded-lg"></div></div>
      <h1 v-else class="min-w-0 flex-1 basis-0 text-lg md:text-2xl font-black text-gray-800 dark:text-zinc-200 tracking-tight leading-tight truncate">
        <RouterLink to="/events" class="opacity-50 hover:opacity-100 transition-opacity">Events</RouterLink>
        <span class="mx-1.5 text-gray-300 dark:text-zinc-700 font-medium" aria-hidden="true">/</span>
        <span class="font-mono md:leading-none" data-test="event-name">{{ event?.name }}</span>
      </h1>
      <div class="order-last basis-full lg:order-none lg:basis-auto">
        <SegmentedControl uppercase aria-label="View" :options="TABS" v-model="tab" />
      </div>
      <DetailActions v-if="!loadingEvent && event" class="-my-1" edit-label="Edit payload guidelines" edit-test="event-guidelines-edit"
        delete-label="Delete event" delete-test="event-delete" @edit="startEditGuidelines" @delete="showDeleteEventModal = true" />
    </div>

    <div class="px-4 pb-10">

      <!-- Payload guidelines -->
      <section v-if="tab === 'configure'" aria-labelledby="event-guidelines-title" data-test="event-guidelines">
        <div class="mb-3">
          <h2 id="event-guidelines-title" :class="SECTION_TITLE">Payload guidelines</h2>
          <p :class="SECTION_HELP">What an agent includes in the payload when it publishes this event.</p>
        </div>

        <form v-if="editingGuidelines" novalidate :class="FORM_CARD" @submit.prevent="saveGuidelines" @keydown="onGuidelinesKeydown">
          <div class="p-4 sm:p-5">
            <FormField v-slot="f" label="Guidelines" description="Agents read this before they publish. Name the fields the triggered tasks need.">
              <textarea :id="f.id" ref="guidelinesEl" v-model="guidelinesInput" data-test="event-guidelines-input" rows="4"
                :aria-describedby="f.describedBy"
                placeholder="The commit SHA, the failing job's name and a link to its log."
                :class="[fieldClass(), 'leading-relaxed resize-y custom-scrollbar']"></textarea>
            </FormField>
          </div>
          <div :class="ACTIONS">
            <span class="hidden sm:inline text-[10px] font-medium text-gray-400 dark:text-zinc-500 mr-auto">{{ saveKeys }} to save · Esc to cancel</span>
            <button type="button" :class="CANCEL_BUTTON" @click="editingGuidelines = false">Cancel</button>
            <button type="submit" data-test="event-guidelines-save" :disabled="savingGuidelines" :class="PRIMARY_BUTTON">
              {{ savingGuidelines ? 'Saving…' : 'Save guidelines' }}
            </button>
          </div>
        </form>
        <div v-else-if="loadingEvent" class="h-16 bg-gray-50 dark:bg-zinc-900 animate-pulse rounded-xl"></div>
        <p v-else-if="event?.payloadGuidelines" data-test="event-guidelines-text"
          class="px-4 py-3 bg-white dark:bg-zinc-900 border border-gray-100 dark:border-zinc-800 rounded-xl text-sm text-gray-700 dark:text-zinc-300 whitespace-pre-wrap break-words">{{ event.payloadGuidelines }}</p>
        <div v-else-if="event" data-test="event-guidelines-empty"
          class="px-4 py-3 border border-dashed border-gray-200 dark:border-zinc-800 rounded-xl text-xs text-gray-500 dark:text-zinc-400">
          None yet, so agents choose what to send.
          <button type="button" class="font-bold text-gray-800 dark:text-zinc-200 underline underline-offset-2 hover:opacity-80" @click="startEditGuidelines">Add guidelines</button>
        </div>
      </section>

      <!-- Triggers: what the event makes each time it fires, by where. A new
           trigger, or the one being edited, opens in a dialog over the list. -->
      <template v-else-if="tab === 'triggers'">
        <TriggerRows :groups="triggerList" :loading="loadingTriggers" :failed="triggersFailed"
          :help="`Each one creates a task in a workspace${sourcesIntro} when this event fires.`"
          @add="openNewTrigger" @edit="startEditTrigger" @delete="deletingTrigger = $event" @retry="loadTriggers()">
          <template #empty>
            <p class="text-sm font-semibold text-gray-800 dark:text-zinc-200">No triggers yet</p>
            <p class="mt-1 max-w-md text-xs leading-5 text-gray-500 dark:text-zinc-400">
              Firing this event does nothing until a trigger turns it into work. An agent adds one with <span class="font-mono">events createTrigger</span>.
            </p>
            <PageActionButton class="mt-5" data-test="triggers-empty-add" @click="openNewTrigger">Add trigger</PageActionButton>
          </template>
        </TriggerRows>
        <EventTriggerForm v-if="showNewTrigger || editingTrigger" :key="editingTriggerId ?? 'new'" :trigger="editingTrigger"
          :workspaces="triggerWorkspaces" :sources="sources" :events="allEvents"
          :busy="submittingTrigger" :read="readTrigger" @submit="handleSubmitTrigger" @cancel="closeTriggerForm"
          @unchanged="triggerUnchanged" @gone="triggerGone" />
      </template>

      <!-- Runs: what the event made each time it fired -->
      <div v-else class="space-y-8">
        <div v-for="m in loadingTasks || tasksFailed ? [] : madeRuns" :key="m.source.kind" data-test="event-made">
          <RunRows :title="m.source.madeLabel" :rows="m.rows" :statuses="m.statuses" :icon="m.source.StatusIcon"
            :noun="`${m.source.makes}s`" :name-label="capital(m.source.makes)" :place-label="capital(m.source.label)" />
        </div>
        <RunRows v-if="showTaskRows" :title="madeRuns.length ? 'Tasks' : 'Runs'" help="What this event's triggers made each time it fired, newest first."
          :rows="taskRows" :statuses="TASK_RUN_STATUSES" :loading="loadingTasks" :failed="tasksFailed" place-label="Workspace" @retry="loadTasks()">
          <template #empty>
            <p class="text-sm font-semibold text-gray-800 dark:text-zinc-200">No runs yet</p>
            <p class="mt-1 max-w-md text-xs leading-5 text-gray-500 dark:text-zinc-400">
              Each time this event fires, what its triggers make is listed here. A hook fires it when its service calls; an agent fires it with <span class="font-mono">workspace publishEvent</span>.
            </p>
            <PageActionButton v-if="!triggers.length" class="mt-5" data-test="runs-add-trigger" @click="addFirstTrigger">Add trigger</PageActionButton>
          </template>
        </RunRows>
      </div>
    </div>

    <!-- Delete Event Modal -->
    <DeleteModal
      :show="showDeleteEventModal"
      title="Delete Event"
      :taskTitle="event?.name ?? ''"
      @close="showDeleteEventModal = false"
      @confirm="handleDeleteEvent"
    />

    <DeleteModal :show="!!deletingTrigger" title="Delete trigger" :message="deleteTriggerMessage"
      @close="deletingTrigger = null" @confirm="handleDeleteTrigger" />
  </div>
</template>

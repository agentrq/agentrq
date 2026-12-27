<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * A trigger: the task this event creates in a workspace, or what it creates
 * in an add-on's target (src/addons.js `triggerTargets`), picked in one
 * list. Its instructions can carry what the event was sent with, through
 * {{EVENT_PAYLOAD}} and {{EVENT_FAQ}}; its title only the event's one-line
 * subject, through {{EVENT_SUBJECT}}, which a hook sets, such as
 * "Jira issue ABC-1234". A target's work has no assignee, YOLO mode or event
 * to fire, so a target hides them.
 *
 * A trigger left open may have changed since: with `read`, a save reads it
 * again and sends only what was changed here.
 */
import { computed, nextTick, onMounted, reactive, ref, useId } from 'vue'
import { insertAtCursor } from '../utils/insertAtCursor'
import { CANCEL_BUTTON, HELP, LABEL, PRIMARY_BUTTON, fieldClass } from '../utils/formStyles'
import { focusFirstInvalid, formKeyAction, submitHint } from '../utils/forms'
import { usesCommandKey } from '../composables/useKeyboardShortcuts'
import FormField from './FormField.vue'
import ModalShell from './ModalShell.vue'
import SegmentedControl from './SegmentedControl.vue'
import TriggerTargetPicker from './TriggerTargetPicker.vue'
import FieldClash from './FieldClash.vue'
import { useChangedElsewhere } from '../composables/useChangedElsewhere'
import { useToasts } from '../composables/useToasts'
import { whileSaving } from '../utils/whileSaving'
import { article, capital, parseTarget, targetValue } from '../utils/triggerTargets'

const props = defineProps({
  workspaces: { type: Array, default: () => [] },
  // The add-ons' kinds of target, each with its groups read (loadTriggerSources).
  sources: { type: Array, default: () => [] },
  // The events the task may fire once completed: every other event.
  events: { type: Array, default: () => [] },
  trigger: { type: Object, default: null },
  // The trigger as saved now: resolves `{ trigger, keeps }`, the trigger null
  // once deleted, keeps true of a server that keeps what an update leaves out.
  read: { type: Function, default: null },
  busy: Boolean,
})
const emit = defineEmits(['submit', 'cancel', 'unchanged', 'gone'])

const PAYLOAD = '{{EVENT_PAYLOAD}}'
const FAQ = '{{EVENT_FAQ}}'
const SUBJECT = '{{EVENT_SUBJECT}}'
const VARIABLES = [
  { token: PAYLOAD, label: 'Event payload', test: 'insert-payload', hint: 'What the publisher sent with the event' },
  { token: FAQ, label: 'Event FAQ', test: 'insert-faq', hint: 'The questions and answers sent with the event' },
]
const ASSIGNEES = [
  { value: 'agent', label: 'Agent', description: "The workspace's agent picks the task up and works on it.", test: 'trigger-assignee-agent' },
  { value: 'human', label: 'Human', description: 'The task waits for you. No agent works on it.', test: 'trigger-assignee-human' },
]
const YOLO = [
  { value: true, label: 'On', test: 'trigger-yolo-on' },
  { value: false, label: 'Off', test: 'trigger-yolo-off' },
]

const editing = computed(() => !!props.trigger)
const fieldsOf = (trigger) => ({
  target: targetValue(trigger),
  title: trigger?.title ?? '',
  body: trigger?.body ?? '',
  // A target's trigger stores no assignee: switched to a workspace, it is an agent's.
  assignee: trigger?.assignee || 'agent',
  allowAllCommands: !!trigger?.allowAllCommands,
  emitEventId: trigger?.emitEventId ?? '',
})
const form = reactive(fieldsOf(props.trigger))
const { clashes, opened, changes, keepMine, useSaved } = useChangedElsewhere(form)
const { notifyError } = useToasts()
const reading = ref(false)
const sending = computed(() => props.busy || reading.value)
const errors = reactive({ target: '', title: '' })
const formEl = ref(null)
const bodyEl = ref(null)
const titleEl = ref(null)
const idBase = `trigger-form-${useId()}`
const yoloId = `${idBase}-yolo`

const keys = submitHint(usesCommandKey())
const assigneeHelp = computed(() => ASSIGNEES.find((a) => a.value === form.assignee).description)
const usesPayload = computed(() => form.body.includes(PAYLOAD))
// The add-on's kind of target picked, null for a workspace or none yet.
const source = computed(() => {
  const { kind } = parseTarget(form.target)
  return (kind && props.sources.find((s) => s.kind === kind)) || null
})
const noun = computed(() => source.value?.makes ?? 'task')
// The other places, after "workspace": " or the board".
const others = computed(() => props.sources.map((s) => ` or the ${s.label}`).join(''))
const intro = computed(() => props.sources.map((s) => `, or ${article(s.makes)} ${s.makes} in the ${s.label}`).join(''))
const targetHelp = computed(() => {
  if (source.value) return source.value.help
  if (!props.sources.length) return 'It gets a task each time.'
  return `A workspace gets a task${props.sources.map((s) => `, ${article(s.label)} ${s.label} ${article(s.makes)} ${s.makes}`).join('')}.`
})

async function insert(token) {
  const { value, caret } = insertAtCursor(form.body, token, bodyEl.value)
  form.body = value
  await nextTick()
  bodyEl.value.focus()
  bodyEl.value.setSelectionRange(caret, caret)
}

async function insertSubject() {
  const { value, caret } = insertAtCursor(form.title, SUBJECT, titleEl.value)
  form.title = value
  errors.title = ''
  await nextTick()
  titleEl.value.focus()
  titleEl.value.setSelectionRange(caret, caret)
}

function validate() {
  errors.target = form.target ? '' : `Pick the workspace${others.value} that gets it.`
  errors.title = form.title.trim() ? '' : `Give the ${noun.value} a title.`
  return !errors.target && !errors.title
}

// Everything the form says, as a new trigger, or a server that keeps nothing,
// takes it.
function whole(cronSchedule) {
  const { kind, id } = parseTarget(form.target)
  if (kind) return { targetKind: kind, targetId: id, title: form.title.trim(), body: form.body }
  return {
    workspaceId: id,
    title: form.title.trim(),
    body: form.body,
    assignee: form.assignee,
    // Only an agent runs commands.
    allowAllCommands: form.assignee === 'agent' && form.allowAllCommands,
    // Kept as it was: this form does not schedule.
    cronSchedule,
    emitEventId: form.emitEventId,
  }
}

// Only the fields changed here. How it runs goes with a move.
function part(changed) {
  const all = whole()
  const has = (key) => changed.includes(key)
  const payload = { keepOmitted: true }
  if (has('title')) payload.title = all.title
  if (has('body')) payload.body = all.body
  if (all.targetKind) {
    if (has('target')) Object.assign(payload, { targetKind: all.targetKind, targetId: all.targetId })
    return payload
  }
  if (has('target')) payload.workspaceId = all.workspaceId
  if (has('target') || has('assignee')) payload.assignee = all.assignee
  if (has('target') || has('assignee') || has('allowAllCommands')) payload.allowAllCommands = all.allowAllCommands
  if (has('emitEventId')) payload.emitEventId = all.emitEventId
  // Turned on, it is for the workspace shown here.
  if (payload.allowAllCommands) payload.workspaceId = all.workspaceId
  return payload
}

async function sendChanges() {
  reading.value = true
  try {
    const { trigger, keeps } = await whileSaving(props.read())
    if (!trigger) return emit('gone')
    // Allow-all is asked about together with where it applies and who works
    // there: one changed here never takes the other's change along unseen.
    const held = []
    if (form.allowAllCommands && !opened.allowAllCommands) held.push('target', 'assignee')
    if (form.target !== opened.target || form.assignee !== opened.assignee) held.push('allowAllCommands')
    // A target takes none of how a task runs: what was changed of it here is
    // not dropped without saying where the trigger now is.
    const runs = ['assignee', 'allowAllCommands', 'emitEventId'].some((key) => form[key] !== opened[key])
    if (runs && parseTarget(targetValue(trigger)).kind) held.push('target')
    const changed = changes(fieldsOf(trigger), held)
    if (!changed) {
      await nextTick()
      formEl.value.querySelector('[role="status"][tabindex="-1"]').focus()
    } else if (!changed.length) emit('unchanged')
    else emit('submit', keeps ? part(changed) : whole(trigger.cronSchedule ?? ''))
  } catch (e) {
    notifyError(e.message)
  } finally {
    reading.value = false
  }
}

async function submit() {
  if (sending.value) return
  if (!validate()) {
    await nextTick()
    focusFirstInvalid(formEl.value)
    return
  }
  if (props.trigger && props.read) return sendChanges()
  emit('submit', whole(props.trigger?.cronSchedule ?? ''))
}

// A place or an event by its name, for the two sides of a clash.
function placeName(value) {
  const { kind, id } = parseTarget(value)
  if (!kind) return props.workspaces.find((ws) => ws.id === id)?.name ?? 'Another workspace'
  const found = props.sources.find((s) => s.kind === kind)
  const target = found?.groups?.flatMap((g) => g.targets).find((t) => t.id === id)
  return target?.name ?? found?.label ?? kind
}
const eventName = (id) => (id ? props.events.find((ev) => ev.id === id)?.name ?? 'Another event' : 'No event')
const onOff = (on) => (on ? 'On' : 'Off')
const assigneeName = (value) => ASSIGNEES.find((a) => a.value === value).label

// Esc is the dialog's own, and closes it.
function onKeydown(event) {
  if (formKeyAction(event) !== 'submit') return
  event.preventDefault()
  submit()
}

onMounted(() => formEl.value.querySelector(editing.value ? 'input' : '[data-test="trigger-target"]').focus())
</script>

<template>
  <ModalShell show large anchored as="form" data-test="trigger-form" :title="editing ? 'Edit trigger' : 'New trigger'"
    @close="emit('cancel')" @submit="submit" @keydown="onKeydown">
    <div ref="formEl" class="space-y-6 text-gray-800 dark:text-zinc-200">
      <p :class="HELP">Each time this event fires, a task is created in the workspace you pick{{ intro }}.</p>

      <div class="grid gap-6 lg:grid-cols-2">
        <FormField v-slot="f" label="Create in" required :error="errors.target"
          :description="targetHelp">
          <TriggerTargetPicker v-model="form.target" :id="f.id" :described-by="f.describedBy" :invalid="f.invalid"
            :workspaces="workspaces" :sources="sources" @update:model-value="errors.target = ''" />
          <div v-if="'target' in clashes" data-test="conflict-target">
            <FieldClash :saved="placeName(clashes.target)" :mine="placeName(form.target)" @keep-mine="keepMine('target')" @use-saved="useSaved('target')" />
          </div>
        </FormField>

        <FormField :label="`${capital(noun)} title`" required :error="errors.title">
          <template #aside>
            <button type="button" data-test="insert-subject" :title="`The event's one-line subject, such as Jira issue ABC-1234: inserts ${SUBJECT}`"
              class="inline-flex items-center gap-1 h-6 px-2 -my-1 rounded-md border border-gray-200 dark:border-zinc-700 bg-gray-50 dark:bg-zinc-900 text-[11px] font-semibold text-gray-700 dark:text-zinc-200 hover:bg-gray-100 dark:hover:bg-zinc-800 hover:border-gray-300 dark:hover:border-zinc-600 transition-colors"
              @click="insertSubject">
              <svg class="w-3.5 h-3.5 text-gray-400 dark:text-zinc-500" viewBox="0 0 20 20" fill="currentColor" aria-hidden="true"><path d="M10.75 4.75a.75.75 0 0 0-1.5 0v4.5h-4.5a.75.75 0 0 0 0 1.5h4.5v4.5a.75.75 0 0 0 1.5 0v-4.5h4.5a.75.75 0 0 0 0-1.5h-4.5v-4.5Z" /></svg>
              Event subject
            </button>
          </template>
          <template #description>
            <code class="font-mono text-gray-700 dark:text-zinc-300">{{ SUBJECT }}</code> becomes the event's one-line subject, such as
            <span class="whitespace-nowrap">Jira issue ABC-1234</span>; the rest is used word for word.
          </template>
          <template #default="f">
            <input :id="f.id" ref="titleEl" v-model="form.title" data-test="trigger-title" type="text" aria-required="true" maxlength="255"
              autocomplete="off" placeholder="Review the latest deploy"
              :aria-describedby="f.describedBy" :aria-invalid="f.invalid" :class="fieldClass(f.invalid)"
              @input="errors.title = ''" />
            <div v-if="'title' in clashes" data-test="conflict-title">
              <FieldClash :saved="clashes.title" :mine="form.title" @keep-mine="keepMine('title')" @use-saved="useSaved('title')" />
            </div>
          </template>
        </FormField>
      </div>

      <FormField v-slot="f" :label="source ? 'Description' : 'Instructions'" optional>
        <div class="rounded-lg border border-gray-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 transition-shadow focus-within:border-gray-900 dark:focus-within:border-zinc-300 focus-within:ring-2 focus-within:ring-gray-900/10 dark:focus-within:ring-white/10">
          <div role="toolbar" :aria-controls="f.id" aria-label="Insert a variable"
            class="flex flex-wrap items-center gap-1.5 px-2 py-1.5 border-b border-gray-200 dark:border-zinc-800">
            <span class="px-1 text-[11px] font-bold text-gray-500 dark:text-zinc-400">Insert</span>
            <button v-for="v in VARIABLES" :key="v.token" type="button" :data-test="v.test" :title="`${v.hint}: inserts ${v.token}`"
              class="inline-flex items-center gap-1 h-7 px-2 rounded-md border border-gray-200 dark:border-zinc-700 bg-gray-50 dark:bg-zinc-900 text-xs font-semibold text-gray-700 dark:text-zinc-200 hover:bg-gray-100 dark:hover:bg-zinc-800 hover:border-gray-300 dark:hover:border-zinc-600 transition-colors"
              @click="insert(v.token)">
              <svg class="w-3.5 h-3.5 text-gray-400 dark:text-zinc-500" viewBox="0 0 20 20" fill="currentColor" aria-hidden="true"><path d="M10.75 4.75a.75.75 0 0 0-1.5 0v4.5h-4.5a.75.75 0 0 0 0 1.5h4.5v4.5a.75.75 0 0 0 1.5 0v-4.5h4.5a.75.75 0 0 0 0-1.5h-4.5v-4.5Z" /></svg>
              {{ v.label }}
            </button>
          </div>
          <textarea :id="f.id" ref="bodyEl" v-model="form.body" data-test="trigger-body" rows="6"
            :aria-describedby="`${f.id}-variables`"
            placeholder="Look into the failed deploy below and open a fix.&#10;&#10;{{EVENT_PAYLOAD}}"
            class="block w-full px-3 py-2.5 bg-transparent text-sm leading-relaxed text-gray-900 dark:text-zinc-100 placeholder:text-gray-400 dark:placeholder:text-zinc-600 outline-none resize-y min-h-[8rem] rounded-b-lg custom-scrollbar"></textarea>
        </div>
        <div v-if="'body' in clashes" data-test="conflict-body">
          <FieldClash :saved="clashes.body" :mine="form.body" @keep-mine="keepMine('body')" @use-saved="useSaved('body')" />
        </div>
        <p :id="`${f.id}-variables`" :class="HELP" class="mt-1.5">
          <code class="font-mono text-gray-700 dark:text-zinc-300">{{ PAYLOAD }}</code> becomes what the publisher sent with the event,
          <code class="font-mono text-gray-700 dark:text-zinc-300">{{ FAQ }}</code> the questions and answers that came with it.
        </p>
        <p v-if="!usesPayload" data-test="trigger-payload-hint" role="status"
          class="mt-2 flex flex-wrap items-center gap-x-2 gap-y-1 px-3 py-2 rounded-lg bg-sky-50 dark:bg-sky-500/10 border border-sky-200 dark:border-sky-500/30 text-xs text-sky-800 dark:text-sky-200">
          <svg class="w-4 h-4 shrink-0" viewBox="0 0 20 20" fill="currentColor" aria-hidden="true"><path fill-rule="evenodd" d="M18 10a8 8 0 1 1-16 0 8 8 0 0 1 16 0Zm-7-4a1 1 0 1 1-2 0 1 1 0 0 1 2 0ZM9 9a.75.75 0 0 0 0 1.5h.253a.25.25 0 0 1 .244.304l-.459 2.066A1.75 1.75 0 0 0 10.747 15H11a.75.75 0 0 0 0-1.5h-.253a.25.25 0 0 1-.244-.304l.459-2.066A1.75 1.75 0 0 0 9.253 9H9Z" clip-rule="evenodd" /></svg>
          <span class="flex-1 min-w-[12rem]">This {{ noun }} won't include what the event carried.</span>
          <button type="button" data-test="trigger-payload-insert" class="font-bold underline underline-offset-2 hover:opacity-80" @click="insert(PAYLOAD)">
            Insert the payload
          </button>
        </p>
      </FormField>

      <div v-if="!source" class="space-y-3">
        <div class="flex flex-wrap gap-x-10 gap-y-6">
          <fieldset :aria-describedby="`${idBase}-assignee`">
            <legend :class="LABEL" class="mb-1.5">Who works on it</legend>
            <SegmentedControl v-model="form.assignee" :options="ASSIGNEES" />
            <p :id="`${idBase}-assignee`" :class="HELP" class="mt-1.5 max-w-xs">{{ assigneeHelp }}</p>
          </fieldset>
          <fieldset v-if="form.assignee === 'agent'" :aria-describedby="`${yoloId}-description`">
            <legend :class="LABEL" class="mb-1.5">YOLO mode</legend>
            <SegmentedControl v-model="form.allowAllCommands" uppercase :options="YOLO" />
            <p :id="`${yoloId}-description`" :class="HELP" class="mt-1.5 max-w-xs">The agent runs every command without asking you first.</p>
          </fieldset>
          <FormField v-if="events.length" v-slot="f" class="flex-1 min-w-[16rem]" label="When the task is completed, fire"
            description="Its agent publishes this event before completing the task, so another workspace can pick up from there.">
            <select :id="f.id" v-model="form.emitEventId" data-test="trigger-emit" :aria-describedby="f.describedBy" :class="fieldClass()">
              <option value="">No event</option>
              <option v-for="ev in events" :key="ev.id" :value="ev.id">{{ ev.name }}</option>
            </select>
          </FormField>
        </div>
        <p v-if="form.assignee === 'agent' && form.allowAllCommands" data-test="trigger-yolo-warning"
          class="flex items-start gap-2 px-3 py-2 rounded-lg bg-amber-50 dark:bg-amber-500/10 border border-amber-200 dark:border-amber-500/30 text-xs text-amber-800 dark:text-amber-200">
          <svg class="w-4 h-4 shrink-0" viewBox="0 0 20 20" fill="currentColor" aria-hidden="true"><path fill-rule="evenodd" d="M8.485 2.495c.673-1.167 2.357-1.167 3.03 0l6.28 10.875c.673 1.167-.17 2.625-1.516 2.625H3.72c-1.347 0-2.189-1.458-1.515-2.625L8.485 2.495ZM10 5a.75.75 0 0 1 .75.75v3.5a.75.75 0 0 1-1.5 0v-3.5A.75.75 0 0 1 10 5Zm0 9a1 1 0 1 0 0-2 1 1 0 0 0 0 2Z" clip-rule="evenodd" /></svg>
          <span>These tasks can carry text from whoever fired the event, an outside service through a hook included. Turn this on only if you trust them all.</span>
        </p>
      </div>

      <!-- Below what a person or a target hides, so a clash is always shown. -->
      <div v-if="'assignee' in clashes" data-test="conflict-assignee">
        <FieldClash name="Who works on it" :saved="assigneeName(clashes.assignee)" :mine="assigneeName(form.assignee)" @keep-mine="keepMine('assignee')" @use-saved="useSaved('assignee')" />
      </div>
      <div v-if="'allowAllCommands' in clashes" data-test="conflict-allowAllCommands">
        <FieldClash name="YOLO mode" :saved="onOff(clashes.allowAllCommands)" :mine="onOff(form.allowAllCommands)" @keep-mine="keepMine('allowAllCommands')" @use-saved="useSaved('allowAllCommands')" />
      </div>
      <div v-if="'emitEventId' in clashes" data-test="conflict-emitEventId">
        <FieldClash name="Event on completion" :saved="eventName(clashes.emitEventId)" :mine="eventName(form.emitEventId)" @keep-mine="keepMine('emitEventId')" @use-saved="useSaved('emitEventId')" />
      </div>

    </div>

    <template #footer>
      <span class="hidden sm:inline text-[10px] font-medium text-gray-400 dark:text-zinc-500 mr-auto">{{ keys }} to save · Esc to cancel</span>
      <button type="button" data-test="trigger-cancel" :class="CANCEL_BUTTON" @click="emit('cancel')">Cancel</button>
      <button type="submit" data-test="trigger-submit" :disabled="sending" :class="PRIMARY_BUTTON">
        <svg v-if="sending" class="w-4 h-4 animate-spin" viewBox="0 0 24 24" fill="none" stroke="currentColor" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 12a8 8 0 018-8v8H4z" /></svg>
        {{ editing ? (sending ? 'Saving…' : 'Save trigger') : (sending ? 'Creating…' : 'Create trigger') }}
      </button>
    </template>
  </ModalShell>
</template>

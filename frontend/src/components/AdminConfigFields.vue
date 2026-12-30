<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <div>
    <!-- The URLs this block's app is registered with, at the provider. -->
    <div v-if="urls.length" data-test="config-urls" class="py-2.5">
      <div v-for="u in urls" :key="u.label + u.url" data-test="config-callback-url" class="py-2.5">
        <p class="text-sm/6 font-medium text-ink">{{ u.label }}</p>
        <p class="text-xs/5 text-quiet text-pretty">{{ u.hint }}</p>
        <!-- As wide as a row's name and field, so the buttons end where the fields do. -->
        <div class="mt-1 flex items-center gap-3 max-w-[48.5rem]">
          <code class="min-w-0 flex-1 break-all font-mono text-xs/5 text-ink">{{ u.url }}</code>
          <!-- A <field> in it is one the entry has yet to fill in. -->
          <button type="button" data-test="config-callback-copy" :disabled="u.url.includes('<')" @click="copy(u)" :class="SECONDARY_BUTTON" class="shrink-0 min-w-27">
            <CopiedIcon v-if="copied === u.url" class="w-3.5 h-3.5" />
            <span aria-live="polite">{{ copied === u.url ? 'Copied' : 'Copy' }}</span>
          </button>
        </div>
      </div>
    </div>
    <template v-for="key in orderedKeys" :key="key">
      <SettingsCategory v-if="isGroup(fields[key])" class="mt-4 first:mt-0" data-test="config-group" :title="label(key)" :name="`${path}.${key}`" :note="note(key)" :help="words(key).help" :more="words(key).more">
        <AdminConfigFields :fields="fields[key]" :original="original[key] ?? {}" :path="`${path}.${key}`" :renamed="renamed" @failed="emit('failed')" />
      </SettingsCategory>

      <SettingsCategory v-else-if="isList(key, fields[key])" :id="inputId(key)" tabindex="-1" class="mt-4 first:mt-0 outline-none" data-test="config-list" :untitled="orderedKeys.length === 1 && !path.includes('.')" :title="list(key).label || label(key)" :name="`${path}.${key}`" :note="note(key)" :help="words(key).help" :more="words(key).more">
        <!-- Keyed by the entry, not its place: what is revealed or uploading stays with it. -->
        <SettingsEntry v-for="(item, i) in fields[key]" :key="entryKey(item, i)" data-test="config-list-item" :name="entryName(key, item) || `New ${list(key).noun}`"
          :note="item.id === entryName(key, item) ? '' : item.id" :open="opened.get(entryKey(item, i))" @update:open="opened.set(entryKey(item, i), $event)">
          <AdminConfigFields :fields="item" :original="storedEntry(original[key], item)" :path="`${path}.${key}.${i}`"
            :renamed="renamed || isRenamed(item)" :order="Object.keys(list(key).fields ?? {})" @failed="opened.set(entryKey(item, i), true)" />
          <button type="button" data-test="config-list-remove" @click="remove(key, i, $event)"
            :aria-label="`Remove ${list(key).noun} ${entryName(key, item) ?? ''}`.trim()" :class="QUIET_DANGER_BUTTON" class="mt-3">
            Remove {{ list(key).noun }}
          </button>
        </SettingsEntry>
        <button type="button" data-test="config-list-add" @click="add(key, $event)" :class="SECONDARY_BUTTON" class="mt-2">
          Add {{ list(key).noun }}
        </button>
      </SettingsCategory>

      <SettingRow v-else :id="inputId(key)" :label="label(key)" :name="`${path}.${key}`" :note="note(key)" :help="words(key).help" :more="words(key).more" :error="refused(key)" :beside="typeof fields[key] === 'boolean'">
        <template #default="f">
          <div v-if="typeof fields[key] === 'boolean'" class="self-start min-h-[42px] pointer-coarse:min-h-11 flex items-center">
            <ToggleSwitch v-if="!byEnv(key)" :id="f.id" :data-test="`config-${path}.${key}`" v-model="fields[key]" :aria-describedby="f.describedBy" :aria-invalid="f.invalid || undefined" />
            <ToggleSwitch v-else :id="f.id" :data-test="`config-${path}.${key}`" :model-value="true" disabled :aria-describedby="[f.describedBy, `${f.id}-env`].filter(Boolean).join(' ')" />
          </div>

          <div v-else class="flex flex-wrap items-center gap-2">
            <div class="relative" :class="isNumber(fields, key) || words(key).short ? 'w-28' : ['min-w-0 flex-1 max-w-md', canRemove(key) ? 'basis-72' : 'basis-60']">
              <input :id="f.id" :aria-describedby="[f.describedBy, words(key).unit && `${f.id}-unit`].filter(Boolean).join(' ') || undefined" :aria-invalid="f.invalid || undefined" :data-test="`config-${path}.${key}`" :type="inputType(key, fields[key])" :value="fields[key] === SECRET_MASK ? '' : shown(key)"
                :placeholder="placeholder(key)" v-bind="noAutofill(inputType(key, fields[key]) === 'password')"
                :inputmode="isNumber(fields, key) && isWhole(words(key)) ? 'numeric' : undefined" @input="type(key, $event.target.value)" @change="mistakes.leave(fields, key)" @blur="typing = null" spellcheck="false"
                :class="[fieldClass(f.invalid), isSecret(key, fields[key]) && 'pr-10']" class="placeholder:text-quiet!" />
              <SecretRevealButton v-if="isTyped(key)" :data-test="`config-reveal-${path}.${key}`" class="inset-y-0"
                :revealed="isRevealed(key)" :label="settingWords(key)" @toggle="toggle(key)" />
            </div>
            <span v-if="words(key).unit" :id="`${f.id}-unit`" data-test="config-unit" class="pl-1 text-sm text-quiet">{{ words(key).unit }}</span>
            <button v-if="canGenerate(key, fields[key])" type="button" :data-test="`config-generate-${path}.${key}`"
              :aria-label="`Generate ${settingWords(key)}`" @click="generate(key)" :class="SECONDARY_BUTTON" class="shrink-0">
              Generate
            </button>
            <!-- One width for its two words, so the field stays as wide. -->
            <button v-if="canRemove(key)" type="button" :data-test="`config-remove-${path}.${key}`"
              :aria-label="`${isRemoved(key) ? 'Keep' : 'Remove'} ${settingWords(key)}`" @click="isRemoved(key) ? keep(key) : askToRemove(key, $event)"
              :class="isRemoved(key) ? SECONDARY_BUTTON : QUIET_DANGER_BUTTON" class="shrink-0 min-w-27">
              {{ isRemoved(key) ? 'Keep' : 'Remove' }}
            </button>
            <template v-if="isIcon(key, fields[key])">
              <img v-if="fields[key]" :src="fields[key]" alt="" data-test="config-icon-preview" width="20" height="20" class="size-9 shrink-0 object-contain p-2" />
              <label :data-test="`config-upload-${path}.${key}`" :class="SECONDARY_BUTTON"
                class="shrink-0 cursor-pointer has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-gray-900/20 dark:has-[:focus-visible]:ring-white/25">
                {{ uploading.has(key) ? 'Uploading…' : 'Upload' }}
                <input type="file" class="sr-only" accept="image/png,image/jpeg,image/gif,image/webp" :disabled="uploading.has(key)"
                  :aria-label="`Upload ${settingWords(key)}`" @change="upload(key, $event)" />
              </label>
            </template>
          </div>
        </template>
        <template v-if="byEnv(key) || uploadErrors[key]" #after>
          <p v-if="byEnv(key)" :id="`${inputId(key)}-env`" data-test="config-by-env" class="text-xs/5 text-quiet">Set by <code class="font-mono break-all">{{ enabledEnv }}</code></p>
          <FieldError v-else role="alert" data-test="config-upload-error" :message="uploadErrors[key]" />
        </template>
      </SettingRow>
    </template>

    <p v-if="off" data-test="config-sections-off" class="py-3 text-xs/5 text-quiet">{{ off }}</p>
    <!-- Settings that read best together, under a heading of their own; a block's switch stays above them. -->
    <SettingsCategory v-for="s in sections" :key="s.title" data-test="config-section" class="mt-4 first:mt-0" :title="s.title" :help="s.help" :more="s.more" :class="off && 'opacity-60'">
      <AdminConfigFields :fields="fields" :original="original" :path="path" :only="s.keys" :without="without" :enabled-env="enabledEnv" />
    </SettingsCategory>

    <!-- Out of the form: its container, and a section that is off, would confine and fade it. -->
    <DeleteModal ref="question" teleport :show="asking" :title="`Remove ${settingWords(removing)}`" confirm-label="Remove"
      message="It is removed when you save. Until then you can keep it."
      @close="closeRemove" @confirm="removeSecret" />
  </div>
</template>

<script>
import { adminConfig } from '../addons'
import { isBlock } from '../utils/configEntries'
import { isSecretSetting } from '../utils/secretFields'

const hasSecret = (fields) => Object.entries(fields).some(([k, v]) => (isBlock(v) ? hasSecret(v) : isSecretSetting(k)))

// The lists and callback addresses add-ons describe for their own blocks, less
// what the page cannot read: it says so, and a broken description never takes
// the page down with it.
const OWN_LISTS = {}
for (const [path, own] of Object.entries(adminConfig().lists)) {
  const say = (what) => console.error(`adminConfig.lists['${path}']: ${what}`)
  if (!isBlock(own)) {
    say('is not a description')
    continue
  }
  const fields = isBlock(own.fields) ? own.fields : {}
  const secrets = Array.isArray(own.secrets) ? own.secrets : []
  if (fields !== own.fields) say('names no fields')
  if (secrets !== own.secrets && own.secrets !== undefined) say('secrets is not a list')
  for (const key of secrets.filter((k) => !isSecretSetting(k))) say(`the server masks a secret by its name, and sends ${key} as it is`)
  if (!('id' in fields) && (secrets.length || hasSecret(fields))) say("the server keeps a secret by its entry's id, which the fields do not name")
  OWN_LISTS[path] = { ...own, fields, secrets }
}

const CALLBACKS = {}
for (const [path, own] of Object.entries(adminConfig().callbacks)) {
  const addresses = Array.isArray(own) ? own.filter((c) => typeof c?.path === 'string') : null
  if (addresses) CALLBACKS[path] = addresses
  if (addresses?.length !== own?.length || !addresses) console.error(`adminConfig.callbacks['${path}']: not a list of addresses, each with a path`)
}
</script>

<script setup>
/**
 * The settings of one config block, as a form built from its JSON: a switch
 * for a boolean, a number field for a number, a field for anything else, and
 * a group for a nested block, each with its words from CONFIG_HELP
 * under its name; built from the shared parts of a settings page. A setting added to the server appears here as
 * it is, with no change to the page. Edits are made in place on `fields`.
 */
import { computed, inject, nextTick, reactive, ref, shallowRef, toRaw, watch } from 'vue'
import CopiedIcon from './CopiedIcon.vue'
import DeleteModal from './DeleteModal.vue'
import ToggleSwitch from './ToggleSwitch.vue'
import FieldError from './FieldError.vue'
import SecretRevealButton from './SecretRevealButton.vue'
import SettingRow from './SettingRow.vue'
import SettingsCategory from './SettingsCategory.vue'
import SettingsEntry from './SettingsEntry.vue'
import { noAutofill, REQUIRED_SECRETS, SECRET_MASK } from '../utils/secretFields'
import { settingLabel as label, settingWords } from '../utils/settingName'
import { entryKey, isBlock as isGroup, isRenamed, storedEntry } from '../utils/configEntries'
import { fieldClass, QUIET_DANGER_BUTTON, SECONDARY_BUTTON } from '../utils/formStyles'
import { configWords } from '../utils/adminConfigHelp'
import { isNumber, isWhole, typedNumber } from '../utils/configMistakes'
import { uploadAdminLoginIcon } from '../api'
import { useToasts } from '../composables/useToasts'
import { COPIED_MS } from '../composables/useMarkdownLinks'

defineOptions({ name: 'AdminConfigFields' })

const props = defineProps({
  fields: { type: Object, required: true },
  // The block as stored, the same shape as fields: it tells a secret that is
  // set from one being typed.
  original: { type: Object, required: true },
  path: { type: String, required: true },
  // Only these settings, in this order: one section of the block.
  only: { type: Array, default: null },
  // A setting of the block that is not shown; it is still saved as it is.
  without: { type: String, default: '' },
  // The env var that turned the block's add-on on when the server started: its
  // switch is shown on and can't be changed, whatever is stored.
  enabledEnv: { type: String, default: '' },
  // In a list entry whose id is another than it had, whose set secrets the
  // server would not find: they show as unset, and are not sent as kept.
  renamed: { type: Boolean, default: false },
  // The settings in the order to show them, as a list's description gives an
  // entry's; one it does not name comes after them. Empty for the server's.
  order: { type: Array, default: () => [] },
})
// An upload in these settings failed: the list entry they are in opens to show it.
const emit = defineEmits(['failed'])

// The setting the last save was refused for, { holder, field, message }.
const refusal = inject('configRefusal', { value: null })
// What is typed wrong, as the page can tell itself: useConfigMistakes.
const mistakes = inject('configMistakes', { of: () => '', leave() {}, edit() {} })
function refused(key) {
  if (refusal.value?.holder !== props.fields || refusal.value.field !== key) return mistakes.of(props.fields, key)
  const { message } = refusal.value
  return message.charAt(0).toUpperCase() + message.slice(1)
}

// The settings saved that the server does not use until it restarts, by path.
const waiting = inject('configWaiting', { value: new Set() })
const note = (key) => (waiting.value.has(`${props.path}.${key}`) ? 'Saved, waits for a restart' : '')

/** The block's own switch, while an env var holds it on. */
const byEnv = (key) => key === 'enabled' && !!props.enabledEnv

// The secret fields shown in the clear, by path, so a tab's are its own.
const revealed = reactive(new Set())
const isRevealed = (key) => revealed.has(`${props.path}.${key}`)

function toggle(key) {
  const field = `${props.path}.${key}`
  if (revealed.has(field)) revealed.delete(field)
  else revealed.add(field)
}

/** Whether a secret's field holds what was typed there: the only one there is to show. */
const isTyped = (key) => isSecret(key, props.fields[key]) && !!props.fields[key] && props.fields[key] !== SECRET_MASK

// Saved, cancelled or emptied, a secret is no longer shown: the next one typed
// starts hidden.
watch(() => Object.keys(props.fields).filter((k) => isRevealed(k) && !isTyped(k)), (gone) => {
  for (const k of gone) revealed.delete(`${props.path}.${k}`)
})

/** A secret that is set and that the server can do without. */
const canRemove = (key) => props.original[key] === SECRET_MASK && !props.renamed && !REQUIRED_SECRETS.has(settingPath(key))
/** One to be removed with the next save: emptying its field keeps it instead. */
const isRemoved = (key) => props.fields[key] === ''
// The one asked about, and whether it is: the dialog keeps its name as it closes.
const removing = ref('')
const asking = ref(false)
const question = ref(null)
let asker = null

async function askToRemove(key, { currentTarget }) {
  removing.value = key
  asker = currentTarget
  asking.value = true
  await nextTick()
  question.value.focus()
}

/** Closes the question, and goes back to the button that asked it. */
function closeRemove() {
  asking.value = false
  asker.focus()
}

function removeSecret() {
  props.fields[removing.value] = ''
  closeRemove()
}

function keep(key) {
  props.fields[key] = SECRET_MASK
}

// The secrets the server only checks against itself, so any random value
// does, by setting path, and how many random bytes each takes.
const GENERATED = {
  'auth.apiJwtSecret': 48,
  'auth.mcpJwtSecret': 48,
  'prometheus.token': 24, // 32 characters, the only length the server takes
}

/** A secret the server only needs to be random, offered a Generate button. */
const canGenerate = (key, value) => isSecret(key, value) && settingPath(key) in GENERATED

/** Fills the field with random bytes, base64url, shown so it can be copied. */
function generate(key) {
  const bytes = crypto.getRandomValues(new Uint8Array(GENERATED[settingPath(key)]))
  props.fields[key] = btoa(String.fromCharCode(...bytes)).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
  revealed.add(`${props.path}.${key}`)
}

/** A setting an add-on's list names as a secret, by its setting path. */
const LISTED_SECRETS = new Set(Object.entries(OWN_LISTS).flatMap(([path, l]) => l.secrets.map((k) => `${path}.${k}`)))

/** A text setting that is a secret, by its name or its list: hidden until revealed. */
const isSecret = (key, value) => typeof value !== 'number' && !isNumber(props.fields, key) && (isSecretSetting(key) || LISTED_SECRETS.has(settingPath(key)))

/**
 * A setting's path with no list positions, as CONFIG_HELP and LISTS name it:
 * regions.list.0.id is regions.list.id.
 */
const settingPath = (key) => `${props.path}.${key}`.replace(/\.\d+(?=\.|$)/g, '')

/** What is said of a setting, a group or a list. */
const words = (key) => configWords(settingPath(key))

/**
 * Settings shown right after another, rather than where the server's JSON,
 * sorted by name, puts them: the setting, and the one it follows. A block's
 * enabled switch always comes first.
 */
const AFTER = { 'auth.mcpJwtSecret': 'apiJwtSecret', 'account.signUpUrl': 'signUpsOff' }

/**
 * Blocks whose settings read best in sections, by block: each section's
 * heading, its line of help and its settings, in order. A setting no section
 * names is shown above them, after the block's switch, so one a later release
 * adds is never left out. off is said while the block's switch is off.
 */
const SECTIONS = adminConfig().sections

/** The order an add-on shows a block's settings in, by block; the server's, by name, without one. */
const ORDER = adminConfig().order

const isShown = (key) => key in props.fields && key !== props.without

const sectioned = computed(() => (props.only ? null : SECTIONS[props.path]))
const sections = computed(() => sectioned.value?.sections.filter((s) => s.keys.some(isShown)) ?? [])
const off = computed(() => (sections.value.length && props.fields.enabled === false && !props.enabledEnv ? sectioned.value.off : ''))

// A group or a list has a heading, so what stands under it seems to belong to
// it: they come after the settings that have none.
const isCategory = (key) => isGroup(props.fields[key]) || isList(key, props.fields[key])

const orderedKeys = computed(() => {
  if (props.only) return props.only.filter(isShown)
  const inSections = new Set(sections.value.flatMap((s) => s.keys))
  const order = props.order.length ? props.order : ORDER[props.path.replace(/\.\d+(?=\.|$)/g, '')] ?? []
  const place = (k) => (order.includes(k) ? order.indexOf(k) : order.length)
  const keys = Object.keys(props.fields).filter((k) => k !== props.without && !inSections.has(k))
    .sort((a, b) => (b === 'enabled') - (a === 'enabled') || isCategory(a) - isCategory(b) || place(a) - place(b))
  for (const key of [...keys]) {
    const anchor = AFTER[settingPath(key)]
    if (!anchor || !keys.includes(anchor)) continue
    keys.splice(keys.indexOf(key), 1)
    keys.splice(keys.indexOf(anchor) + 1, 0, key)
  }
  return keys
})

/**
 * The lists of blocks the page edits, such as regions: what one is
 * called, a new one's settings given those there are, and the list's own name
 * where its key does not read as one. A list not named here is edited comma
 * separated, like any other.
 */
// The web app's address with the config as stored, which a callback URL starts with.
const baseUrl = inject('configBaseUrl', { value: '' })

// The addresses a sign-in finishes at, the web app's first; none before they load.
const signInUrls = inject('configSignInUrls', { value: [] })

// The address app.baseUrl left empty stands for, in a region: the region's
// own, as the server works it out. None without regions.
const defaultBaseUrl = inject('configDefaultBaseUrl', { value: '' })

/**
 * What an empty field says: that a secret is set or to be removed, what leaving it empty
 * means, or, for app.baseUrl in a region, the address it stands for.
 */
function placeholder(key) {
  if (props.fields[key] === SECRET_MASK) return props.renamed ? '' : 'Set. Type a new value to replace it'
  if (canRemove(key) && isRemoved(key)) return 'Removed when you save'
  if (settingPath(key) === 'app.baseUrl' && defaultBaseUrl.value) return `${defaultBaseUrl.value} (this region's address)`
  return words(key).empty ?? ''
}

// The server's own region, which its list of regions must include.
const ownRegion = inject('configOwnRegion', { value: '' })

const LISTS = {
  'regions.list': {
    noun: 'region',
    label: 'Regions',
    item: (regions) => ({ id: regions.some((r) => r.id === ownRegion.value) ? '' : ownRegion.value, name: '' }),
  },
}

/** path at the web app's address base. */
const join = (base, path) => `${base.replace(/\/+$/, '')}${path}`

/** The web app's address, as the provider reaches it. */
const appBase = () => baseUrl.value || window.location.origin

/** A path on this server, as the provider reaches it. */
const at = (path) => join(appBase(), path)

/**
 * A sign-in provider's callback URL at each address a sign-in finishes at: in
 * the home region a second one, where desktop apps and extensions sign in.
 */
const signInCallbacks = (path, hint) => {
  const [first, ...more] = signInUrls.value.length ? signInUrls.value : [appBase()]
  return [
    { label: 'Callback URL', hint, url: join(first, path) },
    ...more.map((base) => ({
      label: `Callback URL at ${new URL(base).host}`,
      hint: 'Add this one too: this region also signs people in at this address, where desktop apps and browser extensions start.',
      url: join(base, path),
    })),
  ]
}

/**
 * The URLs a block's app must be registered with at its provider, shown at
 * the top of the block, by setting path: what each is called there, and where.
 */
const URLS = {
  githubApp: () => [
    { label: 'Callback URL', hint: 'Set this as the GitHub App\'s callback URL, and turn on "Request user authorization (OAuth) during installation". Give the app read-only Contents permission.', url: at('/github/callback') },
  ],
  gitlabApp: () => [
    { label: 'Callback URL', hint: 'Set this as the GitLab OAuth application\'s Redirect URI, confidential, with the read_api scope only.', url: at('/gitlab/callback') },
  ],
  slack: () => [
    { label: 'Redirect URL', hint: 'Add this under OAuth & Permissions, Redirect URLs, in the Slack app.', url: at('/slack/oauth/callback') },
    { label: 'Events request URL', hint: 'The Request URL under Event Subscriptions.', url: at('/slack/events') },
    { label: 'Interactivity request URL', hint: 'The Request URL under Interactivity & Shortcuts.', url: at('/slack/interactions') },
    { label: 'Slash command request URL', hint: 'The Request URL of each slash command.', url: at('/slack/commands') },
  ],
}

/**
 * A callback address an add-on describes, each {field} of its path filled from
 * fields; signIn for one a sign-in finishes at. A secret is never filled in.
 */
function ownCallback({ path, label = 'Callback URL', hint, signIn }, fields) {
  // By name alone: a secret written as a number is one too.
  const hidden = (k) => isSecretSetting(k) || LISTED_SECRETS.has(settingPath(k)) || (fields[k] ?? '') === ''
  const filled = path.replace(/\{(\w+)\}/g, (_, k) => (hidden(k) ? `<${k}>` : fields[k]))
  return signIn ? signInCallbacks(filled, hint) : [{ label, hint, url: at(filled) }]
}

const urls = computed(() => {
  if (props.only) return []
  const path = props.path.replace(/\.\d+(?=\.|$)/g, '')
  return CALLBACKS[path]?.flatMap((c) => ownCallback(c, props.fields)) ?? URLS[path]?.() ?? []
})

/** The editor of a list: an add-on's own description of it, or else core's. */
function list(key) {
  const path = settingPath(key)
  const own = OWN_LISTS[path]
  return own ? { ...own, item: () => JSON.parse(JSON.stringify(own.fields)) } : LISTS[path]
}
const isList = (key, value) => Array.isArray(value) && !!list(key)

// Which entries are open, by entryKey: one just added, to be filled in, one
// opened by hand and one a save was refused for.
const opened = reactive(new Map())

const within = (value, holder) => value !== null && typeof value === 'object' && (toRaw(value) === toRaw(holder) || Object.values(value).some((v) => within(v, holder)))

// The entry with the setting a save was refused for opens, to show it.
// Also when its block is shown again: one instance shows every tab's block.
watch([refusal, () => props.fields], ([now]) => {
  if (!now) return
  for (const [key, value] of Object.entries(props.fields)) {
    if (isList(key, value)) value.forEach((item, i) => { if (within(item, now.holder)) opened.set(entryKey(item, i), true) })
  }
}, { immediate: true })

/** Adds an entry to a list, and goes to its first field. */
async function add(key, { currentTarget }) {
  props.fields[key].push(list(key).item(props.fields[key]))
  // It stays open when it is saved.
  opened.set(entryKey(props.fields[key].at(-1), props.fields[key].length - 1), true)
  await nextTick()
  currentTarget.previousElementSibling.querySelector('input, [role=switch]')?.focus()
}

/** Takes entry i out of a list. */
async function remove(key, i, { currentTarget }) {
  const entries = currentTarget.closest('[data-test="config-list-item"]').parentElement
  props.fields[key].splice(i, 1)
  await nextTick()
  // The button went with its entry: focus goes to what is now in its place.
  const next = entries.children[i]
  ;(next.querySelector('[data-test="settings-entry-toggle"]') ?? next).focus()
}

/** What an entry is called in its heading: by its name, or by its id without one. */
const entryName = (key, item) => item[list(key).title ?? 'name'] || item.id

const { addToast } = useToasts()

const copied = ref('')

async function copy({ url }) {
  try {
    await navigator.clipboard.writeText(url)
    copied.value = url
    setTimeout(() => { if (copied.value === url) copied.value = '' }, COPIED_MS)
  } catch {
    addToast('Could not copy. Select the URL and copy it.', 'error')
  }
}

// An icon a sign-in button shows: the server resizes an upload and keeps it.
const isIcon = (key, value) => key === 'iconUrl' && typeof value === 'string'
const uploading = reactive(new Set())
const uploadErrors = reactive({})

async function upload(key, event) {
  const file = event.target.files?.[0]
  event.target.value = ''
  if (!file) return
  uploading.add(key)
  uploadErrors[key] = ''
  try {
    const url = await uploadAdminLoginIcon(file)
    if (url === null) uploadErrors[key] = 'The admin session has ended. Sign in again to upload.'
    else props.fields[key] = url
  } catch (err) {
    uploadErrors[key] = err.message
  } finally {
    uploading.delete(key)
    if (uploadErrors[key]) emit('failed')
  }
}
const inputId = (key) => `config-input-${props.path}.${key}`

function inputType(key, value) {
  return isSecret(key, value) && !isRevealed(key) ? 'password' : 'text'
}

/** A list is edited comma separated; unset as empty, and so a 0 that stands for something else. */
function shown(key) {
  const value = props.fields[key]
  if (typing.value?.key === key && typing.value.fields === toRaw(props.fields) && typing.value.value === toRaw(value)) return typing.value.text
  if (value === 0 && words(key).empty) return ''
  if (Array.isArray(value)) return value.join(', ')
  return value ?? ''
}

// The text in the field being typed in, for as long as its value is the one
// read from it: a 0 on the way from 10 to 20, or the comma before a list's next.
const typing = shallowRef(null)
// A number is typed as text: a number field drops what is none, and changes under the wheel.
function type(key, text) {
  mistakes.edit(props.fields, key)
  props.fields[key] = isNumber(props.fields, key) ? typedNumber(props.fields, key, text, words(key)) : parse(text, props.fields[key], props.original[key])
  typing.value = { fields: toRaw(props.fields), key, text, value: toRaw(props.fields[key]) }
}

/** Reads a field back as the type it had. */
function parse(text, was, stored) {
  // Emptied, a secret that is set stays as it is.
  if (text === '' && stored === SECRET_MASK) return SECRET_MASK
  if (Array.isArray(was)) return text.split(',').map((s) => s.trim()).filter(Boolean)
  if (was === null && text === '') return null
  return text
}
</script>

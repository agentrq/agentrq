<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <!-- A container, so a row stacks wherever it is narrow: on a phone, or in a group's card. -->
  <div class="@container">
    <!-- Rows sit inside the container, which a container query cannot size itself. -->
    <div :class="sideBySide ? 'grid gap-4 @xl:grid-cols-2' : 'divide-y divide-gray-100 dark:divide-zinc-800'"
      :data-test="sideBySide ? 'config-side-by-side' : undefined">
      <!-- The URLs this block's app is registered with, at the provider. -->
      <div v-if="urls.length" data-test="config-urls" class="flex flex-col gap-3 py-5 first:pt-0 last:pb-0">
        <div v-for="u in urls" :key="u.label + u.url" data-test="config-callback-url"
          class="rounded-md border border-gray-200 dark:border-white/10 bg-white dark:bg-white/5 px-3 py-2.5">
          <p class="text-xs/5 font-semibold text-gray-900 dark:text-white">{{ u.label }}</p>
          <p class="text-xs/5 text-gray-500 dark:text-zinc-400">{{ u.hint }}</p>
          <div class="mt-1.5 flex items-center gap-2">
            <code class="min-w-0 flex-1 break-all font-mono text-xs/5 text-gray-900 dark:text-zinc-100">{{ u.url }}</code>
            <!-- A <field> in it is one the entry has yet to fill in. -->
            <button type="button" data-test="config-callback-copy" :disabled="u.url.includes('<')" @click="copy(u)"
              class="shrink-0 rounded-lg border border-gray-200 dark:border-white/10 inline-flex items-center justify-center gap-1.5 min-w-[6.5rem] px-3 py-1.5 text-[11px] font-black uppercase tracking-widest text-gray-900 dark:text-white hover:bg-gray-50 dark:hover:bg-white/10 disabled:opacity-50">
              <CopiedIcon v-if="copied === u.url" class="w-3.5 h-3.5 text-gray-900 dark:text-white" />
              <span aria-live="polite">{{ copied === u.url ? 'Copied' : 'Copy' }}</span>
            </button>
          </div>
        </div>
      </div>
      <template v-for="key in orderedKeys" :key="key">
        <div v-if="key === signInMovesAbove" class="py-5 first:pt-0">
          <div data-test="config-sign-in-moves" role="note"
            class="flex items-start gap-2 p-3 rounded-lg bg-amber-50 dark:bg-amber-500/10 border border-amber-200 dark:border-amber-500/30 text-xs/5 text-amber-800 dark:text-amber-200">
            <svg class="mt-0.5 w-4 h-4 shrink-0" viewBox="0 0 20 20" fill="currentColor" aria-hidden="true"><path fill-rule="evenodd" d="M8.485 2.495c.673-1.167 2.357-1.167 3.03 0l6.28 10.875c.673 1.167-.17 2.625-1.516 2.625H3.72c-1.347 0-2.189-1.458-1.515-2.625L8.485 2.495ZM10 5a.75.75 0 0 1 .75.75v3.5a.75.75 0 0 1-1.5 0v-3.5A.75.75 0 0 1 10 5Zm0 9a1 1 0 1 0 0-2 1 1 0 0 0 0 2Z" clip-rule="evenodd" /></svg>
            <div class="min-w-0">
              <p class="font-bold">{{ SIGN_IN_MOVES.title }}</p>
              <p class="mt-1">{{ SIGN_IN_MOVES.text }}</p>
              <p class="mt-1">{{ SIGN_IN_MOVES.unaffected }}</p>
              <p class="mt-1">To get AgentRQ Pro, email <a :href="proMailto(SIGN_IN_ASK)" data-test="config-sign-in-moves-ask" class="font-bold underline underline-offset-2">{{ PRO_EMAIL }}</a>.</p>
            </div>
          </div>
        </div>
        <fieldset v-if="isGroup(fields[key])" data-test="config-group" class="py-6 first:pt-0 last:pb-0">
          <legend class="float-left w-full">
            <span class="text-sm/6 font-semibold text-gray-900 dark:text-white">{{ label(key) }}</span>
            <span class="ml-2 text-[10px] font-mono text-gray-400 dark:text-zinc-500">{{ path }}.{{ key }}</span>
          </legend>
          <p v-if="help(key)" data-test="config-help" class="clear-both text-xs/5 text-gray-500 dark:text-zinc-400">{{ help(key) }}</p>
          <div class="clear-both mt-4 rounded-lg border border-gray-200 dark:border-zinc-800 bg-gray-50/50 dark:bg-white/[0.02] px-4 py-5 sm:px-6">
            <AdminConfigFields :fields="fields[key]" :original="original[key] ?? {}" :path="`${path}.${key}`" :renamed="renamed" />
          </div>
        </fieldset>

        <fieldset v-else-if="isList(key, fields[key])" data-test="config-list" class="min-w-0 py-6 first:pt-0 last:pb-0">
          <legend class="float-left w-full">
            <span class="text-sm/6 font-semibold text-gray-900 dark:text-white">{{ list(key).label || label(key) }}</span>
            <span class="ml-2 text-[10px] font-mono text-gray-400 dark:text-zinc-500">{{ path }}.{{ key }}</span>
          </legend>
          <p v-if="help(key)" data-test="config-help" class="clear-both text-xs/5 text-gray-500 dark:text-zinc-400">{{ help(key) }}</p>
          <div class="clear-both mt-4 flex flex-col gap-4">
            <!-- Keyed by the entry, not its place: what is revealed or uploading stays with it. -->
            <div v-for="(item, i) in fields[key]" :key="entryKey(item, i)" data-test="config-list-item"
              class="rounded-lg border border-gray-200 dark:border-zinc-800 bg-gray-50/50 dark:bg-white/[0.02] px-4 py-5 sm:px-6">
              <div class="mb-5 flex items-center justify-between gap-4">
                <span class="min-w-0 truncate text-sm/6 font-semibold text-gray-900 dark:text-white">{{ entryName(key, item) || `New ${list(key).noun}` }}</span>
                <button type="button" data-test="config-list-remove" @click="remove(key, i, $event)"
                  :aria-label="`Remove ${entryName(key, item) || `new ${list(key).noun}`}`" :class="['shrink-0 pointer-coarse:min-h-11', CHAT_DANGER_BUTTON]">
                  Remove
                </button>
              </div>
              <AdminConfigFields :fields="item" :original="storedEntry(original[key], item)" :path="`${path}.${key}.${i}`"
                :renamed="renamed || isRenamed(item)" />
            </div>
            <button type="button" data-test="config-list-add" @click="fields[key].push(list(key).item(fields[key]))"
              class="self-start pointer-coarse:min-h-11 rounded-lg border border-dashed border-gray-300 dark:border-white/15 px-3 py-2 text-[11px] font-black uppercase tracking-widest text-gray-900 dark:text-white hover:bg-gray-50 dark:hover:bg-white/5">
              Add {{ list(key).noun }}
            </button>
          </div>
        </fieldset>

        <div v-else :class="sideBySide ? TILE : ROW">
          <div class="min-w-0">
            <label :for="inputId(key)" class="block text-sm/6 font-semibold text-gray-900 dark:text-white">{{ label(key) }}</label>
            <p class="text-[10px] font-mono text-gray-400 dark:text-zinc-500 break-all">{{ path }}.{{ key }}</p>
            <p v-if="help(key)" :id="helpId(key)" data-test="config-help" class="mt-1 text-xs/5 text-gray-500 dark:text-zinc-400">{{ help(key) }}</p>
          </div>

          <div v-if="typeof fields[key] === 'boolean'" class="@xl:pt-0.5">
            <ToggleSwitch v-if="!byEnv(key)" :id="inputId(key)" :data-test="`config-${path}.${key}`" v-model="fields[key]" :aria-describedby="help(key) ? helpId(key) : undefined" />
            <template v-else>
              <ToggleSwitch :id="inputId(key)" :data-test="`config-${path}.${key}`" :model-value="true" disabled :aria-describedby="[help(key) && helpId(key), `${helpId(key)}-env`].filter(Boolean).join(' ')" />
              <p :id="`${helpId(key)}-env`" data-test="config-by-env" class="mt-1.5 text-xs/5 text-gray-500 dark:text-zinc-400">Set by <code class="font-mono break-all">{{ enabledEnv }}</code></p>
            </template>
          </div>

          <div v-else class="flex min-w-0 gap-2 self-start">
            <div class="relative min-w-0 flex-1">
              <input :id="inputId(key)" :aria-describedby="help(key) ? helpId(key) : undefined" :data-test="`config-${path}.${key}`" :type="inputType(key, fields[key])" :value="fields[key] === SECRET_MASK ? '' : shown(fields[key])"
                :placeholder="placeholder(key)" v-bind="noAutofill(inputType(key, fields[key]) === 'password')"
                @input="fields[key] = parse($event.target.value, fields[key], original[key])" spellcheck="false"
                class="block w-full rounded-md bg-white dark:bg-white/5 px-3 py-1.5 font-mono text-base/6 sm:text-sm/6 text-gray-900 dark:text-white outline-1 -outline-offset-1 outline-gray-300 dark:outline-white/10 placeholder:font-sans placeholder:text-gray-400 dark:placeholder:text-zinc-500 focus:outline-2 focus:-outline-offset-2 focus:outline-gray-900 dark:focus:outline-white"
                :class="isSecret(key, fields[key]) && 'pr-10'" />
              <SecretRevealButton v-if="isSecret(key, fields[key])" :data-test="`config-reveal-${path}.${key}`" class="inset-y-0"
                :revealed="isRevealed(key)" :label="label(key).toLowerCase()" @toggle="toggle(key)" />
            </div>
            <button v-if="canGenerate(key, fields[key])" type="button" :data-test="`config-generate-${path}.${key}`"
              :aria-label="`Generate ${label(key).toLowerCase()}`" @click="generate(key)"
              class="shrink-0 rounded-lg border border-gray-200 dark:border-white/10 bg-white dark:bg-white/5 px-3 text-[11px] font-black uppercase tracking-widest text-gray-900 dark:text-white hover:bg-gray-50 dark:hover:bg-white/10">
              Generate
            </button>
            <template v-if="isIcon(key, fields[key])">
              <img v-if="fields[key]" :src="fields[key]" alt="" data-test="config-icon-preview" width="20" height="20"
                class="size-9 shrink-0 rounded-md border border-gray-200 dark:border-white/10 bg-white dark:bg-white/5 object-contain p-2" />
              <label :data-test="`config-upload-${path}.${key}`"
                class="shrink-0 cursor-pointer rounded-lg border border-gray-200 dark:border-white/10 bg-white dark:bg-white/5 px-3 flex items-center text-[11px] font-black uppercase tracking-widest text-gray-900 dark:text-white hover:bg-gray-50 dark:hover:bg-white/10 has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-gray-900 dark:has-[:focus-visible]:outline-white">
                {{ uploading.has(key) ? 'Uploading…' : 'Upload' }}
                <input type="file" class="sr-only" accept="image/png,image/jpeg,image/gif,image/webp" :disabled="uploading.has(key)"
                  :aria-label="`Upload ${label(key).toLowerCase()}`" @change="upload(key, $event)" />
              </label>
            </template>
          </div>
          <p v-if="uploadErrors[key]" role="alert" data-test="config-upload-error" class="text-xs/5 text-red-600 dark:text-red-400 @xl:col-start-2">{{ uploadErrors[key] }}</p>
        </div>
      </template>

      <p v-if="off" data-test="config-sections-off" class="py-3 text-xs/5 text-gray-500 dark:text-zinc-400">{{ off }}</p>
      <!-- Settings that read best together, under a heading of their own; a block's switch stays above them. -->
      <fieldset v-for="s in sections" :key="s.title" data-test="config-section" class="py-6 first:pt-0 last:pb-0">
        <legend class="float-left w-full text-sm/6 font-semibold text-gray-900 dark:text-white">{{ s.title }}</legend>
        <p class="clear-both text-xs/5 text-gray-500 dark:text-zinc-400">{{ s.help }}</p>
        <div class="clear-both mt-4 rounded-lg border border-gray-200 dark:border-zinc-800 bg-gray-50/50 dark:bg-white/[0.02] px-4 py-5 sm:px-6"
          :class="off && 'opacity-60'">
          <AdminConfigFields :fields="fields" :original="original" :path="path" :only="s.keys" :taken-over="takenOver" :enabled-env="enabledEnv" />
        </div>
      </fieldset>
    </div>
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
 * a group for a nested block, each with its line of help from CONFIG_HELP
 * under its name. A setting added to the server appears here as
 * it is, with no change to the page. Edits are made in place on `fields`.
 */
import { computed, inject, nextTick, reactive, ref } from 'vue'
import CopiedIcon from './CopiedIcon.vue'
import ToggleSwitch from './ToggleSwitch.vue'
import SecretRevealButton from './SecretRevealButton.vue'
import { noAutofill, SECRET_MASK } from '../utils/secretFields'
import { entryKey, isBlock as isGroup, isRenamed, storedEntry } from '../utils/configEntries'
import { CHAT_DANGER_BUTTON } from '../utils/formStyles'
import { CONFIG_HELP, SIGN_IN_ASK, SIGN_IN_MOVES } from '../utils/adminConfigHelp'
import { PRO_EMAIL, proMailto } from '../proEntries'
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
  // The block's settings an add-on that is on has taken over.
  takenOver: { type: Array, default: () => [] },
  // The env var that turned the block's add-on on when the server started: its
  // switch is shown on and can't be changed, whatever is stored.
  enabledEnv: { type: String, default: '' },
  // In a list entry whose id is another than it had, whose set secrets the
  // server would not find: they show as unset, and are not sent as kept.
  renamed: { type: Boolean, default: false },
})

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

// The secrets the server only checks against itself, so any random value
// does, by setting path, and how many random bytes each takes; a provider's
// secret is issued by the provider and cannot be made up here.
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

const { like } = adminConfig()

/** A setting an add-on's list names as a secret, by its setting path. */
const LISTED_SECRETS = new Set(Object.entries(OWN_LISTS).flatMap(([path, l]) => l.secrets.map((k) => `${path}.${k}`)))

/** A text setting that is a secret, by its name or its list: hidden until revealed. */
const isSecret = (key, value) => typeof value !== 'number' && (isSecretSetting(key) || LISTED_SECRETS.has(settingPath(key)))

/**
 * A setting's path with no list positions, as CONFIG_HELP and LISTS name it:
 * auth.oauth2Providers.0.clientId is auth.oauth2Providers.clientId.
 */
const settingPath = (key) => `${props.path}.${key}`.replace(/\.\d+(?=\.|$)/g, '')

/** The path of the server's own setting an add-on's is edited like, or path. */
const LIKE = Object.entries(like)
function likePath(path) {
  const [own, like] = LIKE.find(([p]) => `${path}.`.startsWith(`${p}.`)) ?? ['', '']
  return like + path.slice(own.length)
}

/** The setting's one line of help, if it has one. */
const help = (key) => CONFIG_HELP[settingPath(key)] ?? CONFIG_HELP[likePath(settingPath(key))]

/**
 * Settings shown right after another, rather than where the server's JSON,
 * sorted by name, puts them: the setting, and the one it follows. A block's
 * enabled switch always comes first.
 */
const AFTER = { 'auth.mcpJwtSecret': 'apiJwtSecret' }

/**
 * Blocks whose settings read best in sections, by block: each section's
 * heading, its line of help and its settings, in order. A setting no section
 * names is shown above them, after the block's switch, so one a later release
 * adds is never left out. off is said while the block's switch is off.
 */
const SECTIONS = adminConfig().sections

const sectioned = computed(() => (props.only ? null : SECTIONS[props.path]))
const sections = computed(() => sectioned.value?.sections.filter((s) => s.keys.some((k) => k in props.fields)) ?? [])
const off = computed(() => (sections.value.length && props.fields.enabled === false && !props.enabledEnv ? sectioned.value.off : ''))

const orderedKeys = computed(() => {
  if (props.only) return props.only.filter((k) => k in props.fields)
  const inSections = new Set(sections.value.flatMap((s) => s.keys))
  const keys = Object.keys(props.fields).filter((k) => !inSections.has(k)).sort((a, b) => (b === 'enabled') - (a === 'enabled'))
  for (const key of [...keys]) {
    const anchor = AFTER[settingPath(key)]
    if (!anchor || !keys.includes(anchor)) continue
    keys.splice(keys.indexOf(key), 1)
    keys.splice(keys.indexOf(anchor) + 1, 0, key)
  }
  return keys
})

/**
 * The first sign-in provider setting, which the notice that they move to
 * AgentRQ Pro goes above while the stored block has a provider set that no
 * add-on has taken over.
 */
const signInMovesAbove = computed(() => {
  if (props.path !== 'auth') return ''
  const { google, github, oauth2Providers } = props.original
  const taken = (path) => props.takenOver.some((p) => `${path}.`.startsWith(`${p}.`))
  const left = (google?.clientId && !taken('google.clientId')) || (github?.clientId && !taken('github.clientId')) ||
    (oauth2Providers?.length && !taken('oauth2Providers'))
  if (!left) return ''
  return orderedKeys.value.find((k) => ['google', 'github', 'oauth2Providers'].includes(k))
})

/**
 * The lists of blocks the page edits, such as sign-in providers: what one is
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
 * What an empty field says: that a secret is set, or, for app.baseUrl in a
 * region, the address it stands for.
 */
function placeholder(key) {
  if (props.fields[key] === SECRET_MASK) return props.renamed ? '' : 'Set. Type a new value to replace it'
  if (settingPath(key) === 'app.baseUrl' && defaultBaseUrl.value) return `${defaultBaseUrl.value} (this region's address)`
  return ''
}

// The server's own region, which its list of regions must include.
const ownRegion = inject('configOwnRegion', { value: '' })

const LISTS = {
  'regions.list': {
    noun: 'region',
    label: 'Regions',
    item: (regions) => ({ id: regions.some((r) => r.id === ownRegion.value) ? '' : ownRegion.value, name: '' }),
  },
  'auth.oauth2Providers': {
    noun: 'provider',
    item: () => ({
      id: '', name: '', clientId: '', clientSecret: '', authUrl: '', tokenUrl: '', userInfoUrl: '',
      scopes: ['openid', 'email', 'profile'], iconUrl: '',
    }),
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
  'auth.google': () => signInCallbacks('/api/v1/auth/google/callback', 'Add this as an authorized redirect URI of the OAuth client in the Google Cloud console.'),
  'auth.github': () => signInCallbacks('/api/v1/auth/github/callback', 'Add this as an authorization callback URL of the GitHub OAuth app.'),
  'auth.oauth2Providers': (item) => signInCallbacks(`/api/v1/auth/oauth2/${item.id || '<id>'}/callback`, 'Register this as the redirect (callback) URL of the OAuth app at the provider.'),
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
  return CALLBACKS[path]?.flatMap((c) => ownCallback(c, props.fields)) ?? URLS[likePath(path)]?.(props.fields) ?? []
})

/** The editor of a list: an add-on's own description of it, or else core's. */
function list(key) {
  const path = settingPath(key)
  const own = OWN_LISTS[path]
  return own ? { ...own, item: () => JSON.parse(JSON.stringify(own.fields)) } : LISTS[likePath(path)]
}
const isList = (key, value) => Array.isArray(value) && !!list(key)

/** Takes entry i out of a list. */
async function remove(key, i, { currentTarget }) {
  const entries = currentTarget.closest('[data-test="config-list-item"]').parentElement
  props.fields[key].splice(i, 1)
  await nextTick()
  // The button went with its entry: focus goes to what is now in its place.
  const next = entries.children[i]
  ;(next.querySelector('[data-test="config-list-remove"]') ?? next).focus()
}

/** What an entry is called in its heading. */
const entryName = (key, item) => item[list(key).title ?? 'name']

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
  }
}
const inputId = (key) => `config-input-${props.path}.${key}`
const helpId = (key) => `config-help-${props.path}.${key}`

// A setting's row: its name and help beside its field where there is room,
// above it where there is not.
const ROW = 'grid gap-x-8 gap-y-3 py-5 first:pt-0 last:pb-0 @xl:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]'

// A setting of a side-by-side block: a card of its own, its switch beside its name.
const TILE = 'flex items-start justify-between gap-4 rounded-lg border border-gray-200 dark:border-zinc-800 px-4 py-4'

/** Blocks of switches that read best together, each setting in a card beside the next. */
const SIDE_BY_SIDE = new Set(['telemetry'])
const sideBySide = computed(() => SIDE_BY_SIDE.has(props.path))


/** "maxRequestsPerSecond" as "Max requests per second". */
function label(key) {
  const words = key.replace(/([a-z0-9])([A-Z])/g, '$1 $2').toLowerCase()
  return words.charAt(0).toUpperCase() + words.slice(1)
}

function inputType(key, value) {
  if (typeof value === 'number') return 'number'
  return isSecret(key, value) && !isRevealed(key) ? 'password' : 'text'
}

/** A list is edited comma separated; unset as empty. */
function shown(value) {
  if (Array.isArray(value)) return value.join(', ')
  return value ?? ''
}

/** Reads a field back as the type it had. */
function parse(text, was, stored) {
  // Emptied, a secret that is set stays as it is.
  if (text === '' && stored === SECRET_MASK) return SECRET_MASK
  if (typeof was === 'number') return text === '' ? 0 : Number(text)
  if (Array.isArray(was)) return text.split(',').map((s) => s.trim()).filter(Boolean)
  if (was === null && text === '') return null
  return text
}
</script>

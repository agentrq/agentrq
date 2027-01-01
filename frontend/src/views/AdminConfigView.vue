<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <AdminLayout ref="layout" fill :license-shown="current?.key === 'license'">
    <div class="flex flex-col w-full flex-1 min-h-0">
      <div class="w-full px-4 py-2 mb-6 shrink-0 flex flex-row items-start justify-between gap-4">
        <div class="flex flex-col min-w-0 flex-1">
          <!-- Beside the title, so that a save moves nothing on the page. -->
          <div class="flex items-baseline justify-between gap-4">
            <h1 class="text-lg md:text-2xl font-black text-gray-800 dark:text-zinc-200 truncate leading-tight">Config</h1>
            <p data-test="config-waiting" role="status" :title="waitingNote || undefined" class="min-w-0 truncate text-xs text-gray-500 dark:text-zinc-400">{{ waitingNote }}</p>
          </div>
          <p class="text-xs text-gray-500 dark:text-zinc-400 mt-0.5">
            The server's settings, kept in its database. A change takes effect when the server restarts.
            The database, the node id, cluster mode, this server's own region, the root access token and the encryption key stay in env vars.
          </p>
        </div>
      </div>

      <div class="px-4 flex flex-col gap-4 flex-1 min-h-0">
        <div v-if="error" data-test="config-error" role="alert"
          class="p-3 rounded-sm bg-red-50 dark:bg-red-500/10 border border-red-200 dark:border-red-500/30 text-xs text-red-700 dark:text-red-300 break-words">
          {{ error }}
        </div>

        <!-- On every tab, as the page opens on another one than Auth. -->
        <div v-if="publishedKey" data-test="config-key" role="note"
          class="shrink-0 flex items-start gap-2 p-3 rounded-lg bg-amber-50 dark:bg-amber-500/10 border border-amber-200 dark:border-amber-500/30 text-xs/5 text-amber-800 dark:text-amber-200">
          <svg class="mt-0.5 w-4 h-4 shrink-0" viewBox="0 0 20 20" fill="currentColor" aria-hidden="true"><path fill-rule="evenodd" d="M8.485 2.495c.673-1.167 2.357-1.167 3.03 0l6.28 10.875c.673 1.167-.17 2.625-1.516 2.625H3.72c-1.347 0-2.189-1.458-1.515-2.625L8.485 2.495ZM10 5a.75.75 0 0 1 .75.75v3.5a.75.75 0 0 1-1.5 0v-3.5A.75.75 0 0 1 10 5Zm0 9a1 1 0 1 0 0-2 1 1 0 0 0 0 2Z" clip-rule="evenodd" /></svg>
          <div class="min-w-0">
            <p class="font-bold">This server has no encryption key of its own.</p>
            <p class="mt-1">
              Make one and move to it; nothing stored is lost.
              <a data-test="config-key-guide" :href="CHANGE_KEY_GUIDE" target="_blank" rel="noopener noreferrer" class="font-bold underline underline-offset-2">How to change the key</a>
            </p>
          </div>
        </div>
        <div v-if="renewed.length" data-test="config-secrets" role="note"
          class="shrink-0 flex items-start gap-2 p-3 rounded-lg bg-amber-50 dark:bg-amber-500/10 border border-amber-200 dark:border-amber-500/30 text-xs/5 text-amber-800 dark:text-amber-200">
          <svg class="mt-0.5 w-4 h-4 shrink-0" viewBox="0 0 20 20" fill="currentColor" aria-hidden="true"><path fill-rule="evenodd" d="M8.485 2.495c.673-1.167 2.357-1.167 3.03 0l6.28 10.875c.673 1.167-.17 2.625-1.516 2.625H3.72c-1.347 0-2.189-1.458-1.515-2.625L8.485 2.495ZM10 5a.75.75 0 0 1 .75.75v3.5a.75.75 0 0 1-1.5 0v-3.5A.75.75 0 0 1 10 5Zm0 9a1 1 0 1 0 0-2 1 1 0 0 0 0 2Z" clip-rule="evenodd" /></svg>
          <div class="min-w-0">
            <p class="font-bold">The server made a new {{ renewed.map((s) => SECRETS[s].name).join(' and ') }} at its start.</p>
            <p class="mt-1">
              A blank secret, or an example from a guide, does not count as one of your own.
              Restart every other instance that is still running.
              <template v-for="s in renewed" :key="s">{{ SECRETS[s].after }}{{ ' ' }}</template>
              <a data-test="config-secrets-guide" :href="REPLACE_SECRET_GUIDE" target="_blank" rel="noopener noreferrer" class="font-bold underline underline-offset-2">Who does what now</a>
            </p>
          </div>
        </div>

        <div v-if="unused" data-test="config-unused-accounts" role="note"
          class="shrink-0 flex items-start gap-2 p-3 rounded-lg bg-amber-50 dark:bg-amber-500/10 border border-amber-200 dark:border-amber-500/30 text-xs/5 text-amber-800 dark:text-amber-200">
          <svg class="mt-0.5 w-4 h-4 shrink-0" viewBox="0 0 20 20" fill="currentColor" aria-hidden="true"><path fill-rule="evenodd" d="M8.485 2.495c.673-1.167 2.357-1.167 3.03 0l6.28 10.875c.673 1.167-.17 2.625-1.516 2.625H3.72c-1.347 0-2.189-1.458-1.515-2.625L8.485 2.495ZM10 5a.75.75 0 0 1 .75.75v3.5a.75.75 0 0 1-1.5 0v-3.5A.75.75 0 0 1 10 5Zm0 9a1 1 0 1 0 0-2 1 1 0 0 0 0 2Z" clip-rule="evenodd" /></svg>
          <div class="min-w-0">
            <p class="font-bold">{{ unused === 1 ? '1 account other than root is' : `${unused} accounts other than root are` }} kept and not used.</p>
            <p class="mt-1">
              Only root can sign in. Nothing is deleted, and their agents and tokens go on working.
              To bring them back, run the agentrq-pro image, add a Pro license and set <code class="break-all">AGENTRQ_AUTHN_ENABLED=true</code>.
            </p>
          </div>
        </div>

        <LoadingState v-if="blocks === null" class="py-8" />

        <div v-else-if="blocks.length" class="flex flex-col md:flex-row gap-4 md:gap-8 min-w-0 flex-1 min-h-0">
          <!-- On a phone the tabs are a select, so nothing scrolls sideways. -->
          <select data-test="config-tab-select" :value="active" @change="active = $event.target.value" aria-label="Config section"
            :class="['md:hidden', FIELD]">
            <optgroup v-for="g in groups" :key="g.name" :label="g.name">
              <option v-for="b in g.blocks" :key="b.key" :value="b.key">{{ title(b.key) }}{{ dirty(b.key) ? ' •' : '' }}</option>
            </optgroup>
          </select>

          <!-- The workspace settings' sidebar, in small categories. -->
          <div class="hidden md:flex w-48 shrink-0 flex-col gap-4 min-h-0">
            <ListSearch ref="search" v-model="query" label="Find a setting" class="shrink-0" @down="focusFirstRow(results)" @keydown.enter.prevent="found?.length && jump(found[0])" />
            <!-- Relative, for what is said to a screen reader alone. -->
            <div ref="menu" class="relative flex-1 min-h-0 overflow-y-auto no-scrollbar">
              <p role="status" data-test="config-found" :class="found && !found.length ? 'px-2 text-xs/5 text-quiet wrap-anywhere' : 'sr-only'">{{ foundWords }}</p>
              <ul v-if="found" ref="results" aria-label="Settings found" @keydown="onListKeydown" @keydown.esc="leaveFinds">
                <li v-for="i in found" :key="i.path">
                  <button type="button" data-row data-test="config-result" @click="jump(i)"
                    class="w-full px-2 py-1.5 pointer-coarse:min-h-11 rounded-md text-left outline-none hover:bg-gray-50 dark:hover:bg-white/5 focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-gray-900/20 dark:focus-visible:ring-white/25">
                    <span class="block text-xs/5 font-medium text-ink">{{ i.label }}</span>
                    <span class="block text-[11px]/4 text-quiet">{{ i.where }}</span>
                    <span class="block font-mono text-[10px]/4 text-quiet break-all">{{ i.path }}</span>
                  </button>
                </li>
              </ul>
              <!-- Hidden, not gone: the open tab names the panel. -->
              <SettingsTabs v-show="!found" v-model="active" :tabs="navTabs" label="Config sections" id-prefix="config-tab" />
            </div>
          </div>

          <!-- The license, the cluster and the versions bring what they need: only a block of settings has the panel's own Cancel and Save. -->
          <SettingsPanel v-if="current" ref="panel" tabindex="-1" role="tabpanel" :aria-labelledby="`config-tab-${current.key}`" data-test="config-panel"
            :title="title(current.key)" :name="[HISTORY, CLUSTER].includes(current.key) ? '' : current.key" :help="configWords(current.key).help" :more="configWords(current.key).more" @focusin="moved" @submit="submit">
            <template #intro>
              <!-- An add-on under a license of its own says so before an admin turns it on, and quietly once it is; not to a server with a commercial license. -->
              <p v-if="ownLicense && (current.value.enabled || current.addon.enabledEnv)" data-test="config-addon-license" class="mt-1 text-xs/5 text-quiet">
                Licensed under the
                <a v-if="current.addon.licenseUrl" data-test="config-addon-license-link" :href="current.addon.licenseUrl" target="_blank" rel="noopener noreferrer"
                  class="underline underline-offset-2">{{ current.addon.license }}</a><template v-else>{{ current.addon.license }}</template>.
                <template v-if="current.addon.licenseEmail">For a commercial license, email
                  <a data-test="config-addon-license-contact" :href="licenseMail(current.addon)" class="underline underline-offset-2">{{ current.addon.licenseEmail }}</a>.</template>
              </p>
              <div v-else-if="ownLicense" data-test="config-addon-license" role="note"
                class="mt-4 flex items-start gap-2 p-3 rounded-lg bg-amber-50 dark:bg-amber-500/10 border border-amber-200 dark:border-amber-500/30 text-xs text-amber-800 dark:text-amber-200">
                <svg class="w-4 h-4 shrink-0" viewBox="0 0 20 20" fill="currentColor" aria-hidden="true"><path fill-rule="evenodd" d="M8.485 2.495c.673-1.167 2.357-1.167 3.03 0l6.28 10.875c.673 1.167-.17 2.625-1.516 2.625H3.72c-1.347 0-2.189-1.458-1.515-2.625L8.485 2.495ZM10 5a.75.75 0 0 1 .75.75v3.5a.75.75 0 0 1-1.5 0v-3.5A.75.75 0 0 1 10 5Zm0 9a1 1 0 1 0 0-2 1 1 0 0 0 0 2Z" clip-rule="evenodd" /></svg>
                <span>
                  This add-on is under the
                  <a v-if="current.addon.licenseUrl" data-test="config-addon-license-link" :href="current.addon.licenseUrl" target="_blank" rel="noopener noreferrer"
                    class="font-bold underline underline-offset-2">{{ current.addon.license }}</a><span v-else class="font-bold">{{ current.addon.license }}</span>,
                  not AgentRQ's license. Check that its terms allow your use before you turn it on.
                  <template v-if="current.addon.licenseEmail">For a commercial license, email
                    <a data-test="config-addon-license-contact" :href="licenseMail(current.addon)"
                      class="font-bold underline underline-offset-2">{{ current.addon.licenseEmail }}</a>.</template>
                </span>
              </div>
              <p v-if="coveredKey" data-test="config-addon-covered" class="mt-1 text-xs/5 text-quiet">
                The server's license covers this add-on: it needs no license key of its own.
              </p>
              <!-- Turned on, and yet the server runs without it. -->
              <div v-if="current.addon?.offReason" data-test="config-addon-off" role="note"
                class="mt-4 flex items-start gap-2 p-3 rounded-lg bg-amber-50 dark:bg-amber-500/10 border border-amber-200 dark:border-amber-500/30 text-xs/5 text-amber-800 dark:text-amber-200">
                <svg class="mt-0.5 w-4 h-4 shrink-0" viewBox="0 0 20 20" fill="currentColor" aria-hidden="true"><path fill-rule="evenodd" d="M8.485 2.495c.673-1.167 2.357-1.167 3.03 0l6.28 10.875c.673 1.167-.17 2.625-1.516 2.625H3.72c-1.347 0-2.189-1.458-1.515-2.625L8.485 2.495ZM10 5a.75.75 0 0 1 .75.75v3.5a.75.75 0 0 1-1.5 0v-3.5A.75.75 0 0 1 10 5Zm0 9a1 1 0 1 0 0-2 1 1 0 0 0 0 2Z" clip-rule="evenodd" /></svg>
                <div class="min-w-0">
                  <p class="font-bold">This add-on is not running.</p>
                  <p class="mt-1 break-words">It was turned on when the server started, but could not run: {{ current.addon.offReason }}. The server tries it again when it restarts.</p>
                </div>
              </div>
              <!-- An env var holds the add-on on: its switch below says so too. -->
              <p v-if="current.addon?.enabledEnv" data-test="config-addon-env" role="note"
                class="mt-2 text-xs/5 text-quiet">
                Turned on by <code class="font-mono font-semibold break-all text-gray-900 dark:text-white">{{ current.addon.enabledEnv }}</code> in the server's environment, read at every start, so it can't be turned off here.
                Without the variable it is {{ current.value.enabled ? 'on' : 'off' }}, as saved here, from the next restart.
              </p>
            </template>
            <!-- The license is chosen from its editions, and takes effect at once. -->
            <AdminLicensePanel v-if="current.key === 'license'" class="pt-6" :block="current.value" @saved="licenseSaved" @refused="licenseRefused" />
            <!-- Cluster mode is set in env vars on each instance: shown, never edited. -->
            <AdminClusterPanel v-else-if="current.key === CLUSTER" class="pt-6" :status="cluster" :error="clusterError" @retry="loadCluster" />
            <AdminConfigHistory v-else-if="current.key === HISTORY" class="pt-2" :unsaved="unsaved" @rolled-back="rolledBack" @signed-out="router.replace('/admin/login')" />
            <template v-else>
              <AdminRegionFields v-if="current.key === REGIONS" :fields="drafts.regions" :original="current.value" :env="current.env" />
              <!-- The MCP servers' host is set in env vars, as the proxy in front is: shown, never edited. -->
              <p v-if="current.key === MCP && current.env" data-test="mcp-host-env" role="note"
                class="py-4 text-xs/5 text-quiet">
                The MCP servers are at <code class="font-mono font-semibold text-gray-900 dark:text-white">{{ current.env.host || 'mcp.<domain>' }}</code>.
                That is set by <code class="font-mono">AGENTRQ_MCP_HOST</code> in the server's environment, read at every start, not here.
              </p>
              <AdminMailStatus v-if="current.key === 'smtp'" @signed-out="router.replace('/admin/login')" />
              <AdminConfigFields v-if="current.key !== REGIONS" :fields="drafts[current.key]" :original="current.value" :path="current.key" :without="hiddenField(current)" :enabled-env="current.addon?.enabledEnv" />
              <AdminMailingPanel v-if="current.key === 'smtp'" :draft="mailingDraft" @signed-out="router.replace('/admin/login')" />
            </template>
            <template v-if="editable" #actions>
              <!-- What is wrong has a line of its own, above the reason. -->
              <WrongFields :fields="wrongFields" class="sm:basis-full" />
              <div v-if="conflict === current.key" class="w-full flex flex-wrap items-center justify-end gap-2">
                <p role="alert" data-test="config-conflict" :class="[ERROR, ACTIONS_MESSAGE]">Changed meanwhile, by someone else or a restart. Reload shows it, and drops what you changed here.</p>
                <button type="button" data-test="config-reload" :disabled="busy" @click="reload(current.key)" :class="SECONDARY_BUTTON">Reload</button>
              </div>
              <p v-if="missingRegion" data-test="region-missing" role="status" :class="[ERROR, ACTIONS_MESSAGE]" class="sm:basis-full">{{ missingRegion }}</p>
              <ConfigReasonField v-if="dirty(current.key)" v-model="reasons[current.key]" />
              <button type="button" data-test="config-reset" :disabled="busy || !dirty(current.key)" @click="reset(current.key)"
                :class="CANCEL_BUTTON">
                Cancel
              </button>
              <button type="submit" data-test="config-save" :disabled="!savable" :class="PRIMARY_BUTTON">
                Save
              </button>
            </template>
          </SettingsPanel>
        </div>
      </div>
    </div>
  </AdminLayout>
</template>

<script setup>
/**
 * The operator's config: one vertical tab per block of the server's config,
 * each a form built from the block as the database holds it.
 */
import { computed, nextTick, onMounted, provide, reactive, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import AdminLayout from '../components/AdminLayout.vue'
import ListSearch from '../components/ListSearch.vue'
import LoadingState from '../components/LoadingState.vue'
import AdminConfigFields from '../components/AdminConfigFields.vue'
import SettingsPanel from '../components/SettingsPanel.vue'
import WrongFields from '../components/WrongFields.vue'
import { goToField } from '../utils/forms'
import AdminLicensePanel from '../components/AdminLicensePanel.vue'
import AdminRegionFields from '../components/AdminRegionFields.vue'
import AdminClusterPanel from '../components/AdminClusterPanel.vue'
import AdminMailStatus from '../components/AdminMailStatus.vue'
import AdminMailingPanel from '../components/AdminMailingPanel.vue'
import AdminConfigHistory from '../components/AdminConfigHistory.vue'
import ConfigReasonField from '../components/ConfigReasonField.vue'
import SettingsTabs from '../components/SettingsTabs.vue'
import { CANCEL_BUTTON, ERROR, FIELD, PRIMARY_BUTTON, SECONDARY_BUTTON } from '../utils/formStyles'
import { configWords } from '../utils/adminConfigHelp'
import { configIndex, searchConfig } from '../utils/configIndex'
import { ACTIONS_MESSAGE, missingOwnRegion } from '../utils/adminRegions'
import { onNextField } from '../utils/focus'
import { adminConfig } from '../addons'
import { asSent, keepEntries } from '../utils/configEntries'
import { commercialInForce } from '../utils/license'
import { refusedSetting, settingLabel, settingPlace } from '../utils/settingName'
import { useConfigMistakes } from '../composables/useConfigMistakes'
import { LISTS, useConfigRefusal } from '../composables/useConfigRefusal'
import { useLookAgain } from '../composables/useLookAgain'
import { useServerWait } from '../composables/useServerWait'
import { useToasts } from '../composables/useToasts'
import { useShortcuts } from '../composables/useKeyboardShortcuts'
import { focusFirstRow, onListKeydown } from '../composables/useListKeys'
import { fetchAdminCluster, fetchAdminConfigurations, updateAdminConfiguration } from '../api'

const router = useRouter()
const layout = ref(null)
const { addToast } = useToasts()
const blocks = ref(null)
const drafts = reactive({})
// What is written for every account, kept while another tab is open.
const mailingDraft = reactive({ kind: '', subject: '', body: '' })
const active = ref('')
const error = ref('')
const busy = ref(false)
// Why each block changes, if the admin says: kept with its unsaved edits, and
// through a save that is refused.
const reasons = reactive({})
// A tab's error is about its block, and goes with it.
watch(active, () => {
  error.value = ''
  dropReasons()
})

/**
 * Cluster mode's tab, shown only when the server answers for it: off, its
 * route is absent and the tab is not there. Never a stored block.
 */
const CLUSTER = 'cluster'
const cluster = ref(null)
const clusterError = ref('')
const clusterShown = ref(false)

/** The config's versions: a tab of its own, never a stored block. */
const HISTORY = 'history'

/** The regions block, whose tab also says which region this server is in. */
const REGIONS = 'regions'

/** The MCP block, whose tab also says which host the MCP servers are at. */
const MCP = 'mcp'

/** The block with the secrets the server signs with. */
const AUTH = 'auth'

const CHANGE_KEY_GUIDE = 'https://github.com/agentrq/agentrq/blob/main/docs/ENCRYPTION_KEY.md'

const REPLACE_SECRET_GUIDE = 'https://github.com/agentrq/agentrq/blob/main/docs/SETUP_PRODUCTION.md#replace-a-secret'

/** What each of them is called on its field, and what a new one asks of people. */
const SECRETS = {
  apiJwtSecret: { name: 'API JWT secret', after: 'Everybody signs in again.' },
  mcpJwtSecret: { name: 'MCP JWT secret', after: 'The agents of a machine start again by themselves once it connects. Start any other agent again, and connect every MCP client again.' },
}

// How the server begins to say that a save lost to another one.
const CHANGED_MEANWHILE = 'the config was changed meanwhile'

/** The names a block is known by, where its key does not read as one. */
const TITLES = {
  cluster: 'Cluster mode', ddos: 'DDoS', mcp: 'MCP', pubsub: 'Pub/Sub', ratelimit: 'Rate limit',
  prometheus: 'Prometheus', s3: 'S3', sentry: 'Sentry', sentryFrontend: 'Sentry (frontend)', smtp: 'SMTP', ssl: 'SSL', webPush: 'Web push', githubApp: 'GitHub App', gitlabApp: 'GitLab app',
  ...adminConfig().titles,
}

// licenseMail is the mail link that asks an add-on's licensor for another
// license, with the subject it asked for. The server takes only a bare
// address and a one-line subject.
function licenseMail(addon) {
  const subject = addon.licenseSubject ? `?subject=${encodeURIComponent(addon.licenseSubject)}` : ''
  return `mailto:${addon.licenseEmail}${subject}`
}

const title = (key) => TITLES[key] ?? settingLabel(key)

/**
 * The sidebar's categories, in order. The add-ons' blocks are listed under
 * Add-ons. A block no category names, such as one a later release adds, is
 * listed under Other, so it is never left out.
 */
const CATEGORIES = [
  ['License', ['license']],
  ['General', ['app', REGIONS, CLUSTER]],
  ['Security', ['auth', 'network', 'ssl', 'ddos', 'ratelimit']],
  ['Messaging', ['smtp', 'slack', 'webPush']],
  ['Storage', ['storage', 's3', 'artifacts']],
  ['Features', ['skills', 'githubApp', 'gitlabApp', 'memory', 'pano', 'hooks', 'machines', 'account', ...adminConfig().features]],
  ['Protocols', ['mcp', 'pubsub']],
  ['Monitoring', ['sentry', 'sentryFrontend', 'prometheus', 'telemetry']],
]

const groups = computed(() => {
  if (!blocks.value) return []
  const byKey = new Map(blocks.value.map((b) => [b.key, b]))
  if (clusterShown.value) byKey.set(CLUSTER, { key: CLUSTER })
  if (blocks.value.length) byKey.set(HISTORY, { key: HISTORY })
  const named = new Set(CATEGORIES.flatMap(([, keys]) => keys))
  const out = CATEGORIES.map(([name, keys]) => ({ name, blocks: keys.filter((k) => byKey.has(k)).map((k) => byKey.get(k)) }))
  out.push({ name: 'Add-ons', blocks: blocks.value.filter((b) => b.addon && !named.has(b.key)) })
  out.push({ name: 'Other', blocks: blocks.value.filter((b) => !b.addon && !named.has(b.key)) })
  out.push({ name: 'Versions', blocks: byKey.has(HISTORY) ? [byKey.get(HISTORY)] : [] })
  return out.filter((g) => g.blocks.length)
})

const navTabs = computed(() =>
  groups.value.flatMap((g) => g.blocks.map((b) => ({ id: b.key, label: title(b.key), group: g.name, dirty: dirty(b.key) }))),
)

/** The accounts the server keeps and cannot sign in. */
const unused = computed(() => blocks.value?.find((b) => b.key === AUTH)?.unusedAccounts ?? 0)

/** Whether the server encrypts with a key anybody can read. */
const publishedKey = computed(() => blocks.value?.find((b) => b.key === AUTH)?.publishedEncryptionKey === true)

/** Those this instance made anew at its start. */
const renewed = computed(() => (blocks.value?.find((b) => b.key === AUTH)?.secretsRenewed ?? []).filter((s) => s in SECRETS))

/**
 * What is saved and not used until a restart, by the server that answered:
 * the settings' paths, for the mark beside each, and their tabs, for the title.
 * With cluster mode on, the next answer may be another instance's.
 */
const waiting = computed(() => new Set(blocks.value.flatMap((b) => (b.waitsForRestart ?? []).map((s) => `${b.key}.${s}`))))
provide('configWaiting', waiting)
const waitingNote = computed(() => {
  const tabs = groups.value.flatMap((g) => g.blocks).filter((b) => b.waitsForRestart?.length).map((b) => title(b.key))
  if (!tabs.length) return ''
  return `${clusterShown.value ? 'This instance waits' : 'Waiting'} for a restart: ${tabs.join(', ')}`
})

// A reason goes with the edits it is for: saved, cancelled, or put back by hand
// and left so. A password emptied to type it again is as stored for a moment.
function dropReasons() {
  for (const t of navTabs.value) if (!t.dirty) delete reasons[t.id]
}
const moved = onNextField(dropReasons)

const unsaved = computed(() => navTabs.value.some((t) => t.dirty))

const current = computed(() => {
  if (active.value === HISTORY || (active.value === CLUSTER && clusterShown.value)) return { key: active.value }
  return blocks.value?.find((b) => b.key === active.value)
})

/** Whether the open block's add-on is under a license of its own that this server is told of. */
const ownLicense = computed(() => Boolean(current.value.addon?.license) && !commercialInForce(layout.value?.license))

// The add-ons' blocks whose own license key a refused save may be about: it is
// shown until a save passes.
const doubted = ref(new Set())
/**
 * The setting of a block that is not shown: its add-on's own license key, while
 * the server's license covers the add-on, none is saved there and nothing is
 * typed. It stays in the draft, and is saved as it was. A saved one is shown,
 * to be changed or removed.
 */
function hiddenField({ key, value, addon }) {
  const field = addon?.serverLicensed && addon.licenseField
  return field && !value[field] && !doubted.value.has(key) && drafts[key][field] === value[field] ? field : ''
}

/** Whether the open block has a saved key of its own that the server's license makes needless. */
const coveredKey = computed(() => {
  const { value, addon } = current.value
  return Boolean(addon?.serverLicensed && addon.licenseField && value[addon.licenseField])
})

/** Shows the hidden setting a refused save names, or each of them when it names none. */
function showDoubted(message) {
  const named = refusedSetting(message)?.path
  const about = blocks.value.filter((b) => hiddenField(b) && (!named || named === `${b.key}.${hiddenField(b)}`))
  doubted.value = new Set([...doubted.value, ...about.map((b) => b.key)])
}

/** A refused license is about an add-on's own key only when it names it. */
function licenseRefused(message) {
  if (refusedSetting(message)) showDoubted(message)
}

// A list without the server's own region would be refused.
const missingRegion = computed(() => (current.value.key === REGIONS ? missingOwnRegion(drafts.regions.list, current.value.env?.current) : ''))

// Whether a tab is a block edited here; a server with no region of its own can't edit the list of them.
const isEdited = (tab) => ![HISTORY, CLUSTER, 'license'].includes(tab.key) && (tab.key !== REGIONS || Boolean(tab.env?.current))
const editable = computed(() => isEdited(current.value))
const savable = computed(() => !busy.value && dirty(current.value.key) && !missingRegion.value)

/** Save, or Enter in a field. */
function submit() {
  if (!savable.value) return
  if (!mistakes.check()) return save(current.value.key)
  goToField(wrongFields.value[0].id)
}

// The web app's address with the config as stored, for the callback URLs
// providers need; the page's own origin until the config has loaded.
// The server works it out, as in a region app.baseUrl has another default, and
// sends it with each block that decides it.
const appUrl = ref('')
provide('configBaseUrl', appUrl)
// The addresses a sign-in finishes at, appUrl's first: the home region has two.
const signInUrls = ref([])
provide('configSignInUrls', signInUrls)
// In a region, the address app.baseUrl left empty stands for, which the
// server sends with the app block, as stored: the field's placeholder.
provide('configDefaultBaseUrl', computed(() => blocks.value?.find((b) => b.key === 'app')?.defaultBaseUrl ?? ''))
const stored = (key) => blocks.value.find((b) => b.key === key).value
const dirty = (key) => key !== CLUSTER && key !== HISTORY && JSON.stringify(drafts[key]) !== JSON.stringify(stored(key))
const copy = (v) => JSON.parse(JSON.stringify(v))

const refusal = useConfigRefusal((key) => drafts[key])
const mistakes = useConfigMistakes(() => ({ draft: drafts[current.value.key], stored: stored(current.value.key), key: current.value.key }))

/** The fields to check, for the links in the bar. */
const wrongFields = computed(() => {
  const { key } = current.value
  const paths = [...mistakes.said.value.map((m) => m.path), refusal.path(key)].filter(Boolean)
  return [...new Set(paths)].map((path) => ({ id: `config-input-${path}`, label: settingPlace(path, drafts[key], LISTS) }))
})

// The search above the menu, whose finds take the menu's place.
const query = ref('')
const search = ref(null)
const results = ref(null)
const menu = ref(null)
const index = computed(() => {
  const edited = new Map(blocks.value.filter(isEdited).map((b) => [b.key, hiddenField(b)]))
  return configIndex(navTabs.value, (id) => (edited.has(id) ? Object.fromEntries(Object.entries(drafts[id]).filter(([k]) => k !== edited.get(id))) : {}))
})
const found = computed(() => (query.value.trim() ? searchConfig(index.value, query.value) : null))
const foundWords = computed(() => {
  const n = found.value?.length
  if (n === undefined) return ''
  return n ? `${n} ${n === 1 ? 'setting' : 'settings'} found` : `No setting matches “${query.value.trim()}”.`
})
useShortcuts({ 'search-list': () => search.value?.focus() })

/** Opens the tab a find is in, and goes to its field. */
async function jump({ block, path }) {
  query.value = ''
  active.value = block
  await nextTick()
  if (path !== block) {
    await goToField(`config-input-${path}`)
    // A switch the environment holds on takes no focus.
    if (document.getElementById(`config-input-${path}`)?.disabled) panel.value.$el.focus({ preventScroll: true })
    return
  }
  panel.value.$el.scrollTop = 0
  panel.value.$el.focus()
}

/** Esc on a find: the menu again, and the cursor in the search. */
function leaveFinds() {
  query.value = ''
  search.value.focus()
}
// The best finds are at the top, however far down the menu or the last finds were.
watch(query, async () => {
  await nextTick()
  if (found.value) menu.value.scrollTop = 0
})
// The menu, back, shows the open tab.
watch(() => Boolean(found.value), async (searching) => {
  await nextTick()
  if (!searching) document.getElementById(`config-tab-${active.value}`)?.scrollIntoView?.({ block: 'nearest' })
})

// The block a save lost to another one, until it is read again.
const conflict = ref('')
const panel = ref(null)

/** Reads the block key as it is now. What is changed in another tab stays, against what it was changed from. */
async function reload(key) {
  const list = await act(fetchAdminConfigurations)
  if (!list) return
  readAddresses(list)
  const kept = new Map(blocks.value.filter((b) => b.key !== key && dirty(b.key)).map((b) => [b.key, b]))
  // What waits for a restart, and an add-on's state, are the server's to say, also of a tab that is kept.
  blocks.value = list.map((b) => kept.has(b.key) ? { ...kept.get(b.key), addon: b.addon, waitsForRestart: b.waitsForRestart } : b)
  for (const b of list) if (!kept.has(b.key)) drafts[b.key] = copy(b.value)
  refusal.forget(key)
  conflict.value = ''
  dropReasons()
  await nextTick()
  // The button went with its message.
  panel.value.$el.focus()
}

/**
 * Says where the setting a refused save of the block key named is, and goes to
 * its field. An error that names none says its block only when another tab was
 * opened meanwhile.
 */
async function showRefusal(key) {
  const here = active.value === key
  if (error.value.startsWith(CHANGED_MEANWHILE)) {
    conflict.value = key
    if (here) error.value = ''
  }
  const said = refusal.mark(error.value, key)
  if (said) {
    // Said at its field, and in the bar. A group or a list has no field to say it at.
    const marked = refusal.path(key)
    error.value = here && marked ? '' : `${title(key)}, ${said}`
    return marked && refusal.goTo()
  }
  if (error.value && !here) error.value = `${title(key)}: ${error.value}`
}

function reset(key) {
  drafts[key] = copy(stored(key))
  dropReasons()
  error.value = ''
  if (conflict.value === key) conflict.value = ''
  refusal.forget(key)
}

/** Runs one call, saying what went wrong; false once the session has ended. */
async function act(fn) {
  busy.value = true
  error.value = ''
  try {
    const res = await fn()
    if (res === null) {
      router.replace('/admin/login')
      return false
    }
    return res
  } catch (err) {
    error.value = err.message
    return false
  } finally {
    busy.value = false
  }
}

/**
 * Reads cluster mode apart from the page's own calls: off is a 404, which
 * hides the tab and is no error; a failed read keeps the tab, saying so.
 */
async function loadCluster() {
  clusterError.value = ''
  try {
    const status = await fetchAdminCluster()
    clusterShown.value = Boolean(status)
    cluster.value = status || null
  } catch (err) {
    clusterShown.value = true
    clusterError.value = err.message
  }
}

/** The addresses the server sends with the blocks that decide them. */
function readAddresses(list) {
  appUrl.value = list.find((b) => b.appUrl)?.appUrl ?? ''
  signInUrls.value = list.find((b) => b.signInUrls)?.signInUrls ?? []
}

async function load() {
  const [list] = await Promise.all([act(fetchAdminConfigurations), loadCluster()])
  if (!list) {
    if (error.value) blocks.value = []
    return
  }
  for (const b of list) drafts[b.key] = copy(b.value)
  refusal.forget()
  doubted.value = new Set()
  blocks.value = list
  conflict.value = ''
  readAddresses(list)
  dropReasons()
  // A rollback reads the blocks again, and stays on its tab.
  active.value ||= groups.value[0]?.blocks[0].key ?? ''
}

/**
 * Reads again what waits for a restart, as the server may have had one since:
 * that and each add-on's state alone, so what is typed, and the settings and
 * the revision it was typed over, stay as they are.
 */
const { read } = useServerWait()
let rereading = false
async function rereadWaiting() {
  if (rereading || !blocks.value?.length) return
  rereading = true
  try {
    let seen, list
    do {
      seen = blocks.value
      list = await read(fetchAdminConfigurations)
    } while (seen !== blocks.value) // saved meanwhile: the answer may be older
    // An ended session is said by the next save, not while somebody types.
    const now = new Map(list?.map((b) => [b.key, b]))
    blocks.value = blocks.value.map((b) => (now.has(b.key) ? { ...b, addon: now.get(b.key).addon, waitsForRestart: now.get(b.key).waitsForRestart } : b))
  } catch {
    // The marks stay as they were until the next look.
  } finally {
    rereading = false
  }
}
useLookAgain(() => {
  rereadWaiting()
  layout.value.loadLicense()
})

async function save(key) {
  const { revision } = blocks.value.find((b) => b.key === key)
  refusal.sending(key)
  const saved = await act(() => updateAdminConfiguration(key, asSent(drafts[key]), reasons[key], revision).catch((err) => {
    if (err.status === 422 && !err.message.startsWith(CHANGED_MEANWHILE)) showDoubted(err.message)
    throw err
  }))
  if (!saved) return showRefusal(key)
  if (conflict.value === key) conflict.value = ''
  doubted.value = new Set()
  blocks.value = blocks.value.map((b) => (b.key === key ? saved : b))
  if (saved.appUrl) appUrl.value = saved.appUrl
  if (saved.signInUrls) signInUrls.value = saved.signInUrls
  const next = copy(saved.value)
  keepEntries(drafts[key], next)
  drafts[key] = next
  dropReasons()
  // Put back as the server runs with it, nothing waits; but another instance
  // may have started with something else, and an add-on left out does not run.
  const inUse = saved.waitsForRestart?.length === 0 && !clusterShown.value && !saved.addon?.offReason
  addToast(`Saved ${title(key)}. ${inUse ? 'The server uses it already.' : 'It takes effect when the server restarts.'}`, 'success')
}

// It may have put back another license.
function rolledBack() {
  load()
  layout.value.loadLicense()
}

function licenseSaved(saved) {
  layout.value.loadLicense()
  blocks.value = blocks.value.map((b) => (b.key === 'license' ? saved : b))
  drafts.license = copy(saved.value)
  // The add-ons keep the license they started with.
  addToast(`Saved the license. It takes effect now${saved.waitsForRestart?.length ? ', for the add-ons after a restart' : ''}.`, 'success')
  // Which of them it covers.
  rereadWaiting()
}

onMounted(load)
</script>

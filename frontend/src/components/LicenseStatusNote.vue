<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <div v-if="status" data-test="license-status" :data-status="status.status" role="note"
    class="flex items-start gap-2 p-3 rounded-lg border text-xs"
    :class="problem || overLicense(status)
      ? 'bg-amber-50 dark:bg-amber-500/10 border-amber-200 dark:border-amber-500/30 text-amber-800 dark:text-amber-200'
      : 'bg-gray-50 dark:bg-zinc-800/50 border-gray-200 dark:border-zinc-700 text-gray-700 dark:text-zinc-300'">
    <span>{{ text }}</span>
  </div>
</template>

<script setup>
/** How the server's license stands, in a sentence, for the admin. */
import { computed } from 'vue'
import { overLicense } from '../utils/license'

const props = defineProps({
  /** The server's answer from fetchAdminLicense, or null while it loads. */
  status: { type: Object, default: null },
})

/** A licensed edition whose key does not hold. */
const PROBLEMS = ['missing', 'invalid', 'expired', 'otherServer']
const problem = computed(() => PROBLEMS.includes(props.status.status))

const limit = (n, what) => (n ? `${n} ${what}` : `no limit on ${what}`)

const text = computed(() => {
  const s = props.status
  if (s.status === 'unset') return 'No license chosen yet. The server runs under the GNU AGPLv3 until an admin chooses one.'
  if (s.status === 'notNeeded') return 'The server runs under the GNU AGPLv3: no key, and no limit on accounts or agents.'
  if (s.locked) return `The server is locked: ${s.reason}. Users and agents are refused until a key that holds is saved here.`
  if (s.locksAt) return `The license key does not hold: ${s.reason}. The server locks on ${new Date(s.locksAt).toLocaleDateString()} unless a new key is saved.`
  if (problem.value) return `The license key does not hold: ${s.reason}.`
  const k = s.key
  // A key that does not hold comes first: one note says one thing.
  if (overLicense(s)) return `${s.accounts} people have an account, and the license allows ${k.maxUsers}. Get a license for more people, or remove accounts. Until then nobody new can sign up.`
  const until = k.expiresAt ? `until ${new Date(k.expiresAt).toLocaleDateString()}` : 'with no end date'
  const to = k.subject ? ` to ${k.subject}` : ''
  return `Licensed${to} for ${k.serverName}, ${until}: ${limit(k.maxUsers, 'accounts')}, ${limit(k.maxRunningAgentsPerUser, 'running agents per account')}.`
})
</script>

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The accounts the signed-in person can work on, as the add-ons last listed
 * them: kept, so the menu that shows them is not empty while they are read
 * again.
 */
import { ref } from 'vue'
import { accountList } from '../addons'
import { onForgetPerson } from '../utils/personState'

const accounts = ref([])
const failed = ref(false)
// Only the latest read is kept, and none begun before the list was cleared.
let latest = 0

function clear() {
  latest += 1
  accounts.value = []
  failed.value = false
}

onForgetPerson(clear)

/** Reads them from the add-ons `on`; none where none of them lists any. */
async function read(on) {
  const list = accountList(on)
  if (!list) return clear()
  const mine = ++latest
  try {
    const listed = await list()
    if (mine !== latest) return
    accounts.value = listed
    failed.value = false
  } catch (err) {
    console.error('Failed to read the accounts:', err)
    if (mine === latest) failed.value = true
  }
}

export const useAccountList = () => ({ accounts, failed, read })

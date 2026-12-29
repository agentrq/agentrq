<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- The account's own settings, which hold in every workspace, laid out like a
     workspace's: the clock times are shown with, toasts silenced on this
     device for a while, the presets every workspace
     offers, the GitHub and GitLab accounts skills are imported from (a tab
     only when the admin set up either), and who the account is, with its
     region on a server with regions and the download of all its data. The
     add-ons that are on may add tabs of their own. The Danger Zone, last,
     deletes the account. The tab is the route's ?tab=, so a link opens
     one. Each change applies at once; there is no Save. -->
<template>
  <div class="flex flex-col h-full w-full min-w-0 bg-transparent overflow-y-auto custom-scrollbar" data-test="account-settings">
    <div class="w-full px-4 py-2 mb-6 shrink-0 flex flex-col min-w-0">
      <h1 class="text-lg md:text-2xl font-black text-gray-800 dark:text-zinc-200 leading-tight">Settings</h1>
      <p class="text-xs text-gray-500 dark:text-zinc-400 mt-0.5">Account settings · these hold in every workspace</p>
    </div>

    <div class="flex-1 px-4 pb-20 min-w-0">
      <div class="w-full min-w-0 flex flex-col md:flex-row gap-8">
        <div class="w-full md:w-48 shrink-0">
          <SettingsTabs :model-value="tab" :tabs="TABS" label="Account settings" @update:model-value="select" />
        </div>

        <div class="flex-1 min-w-0">
          <div role="tabpanel" :aria-labelledby="`settings-tab-${tab}`" class="bg-white dark:bg-zinc-900 border border-gray-100 dark:border-zinc-800 rounded-sm shadow-sm overflow-hidden min-h-[500px] p-4 sm:p-8">
            <div v-if="tab === 'general'" class="space-y-8 animate-in fade-in slide-in-from-bottom-2 duration-300">
              <fieldset data-test="time-format" class="space-y-2">
                <legend :class="['mb-2', LABEL]">Time Format</legend>
                <SegmentedControl v-model="picked" :options="TIME_FORMAT_OPTIONS" />
                <p :class="HELP">
                  Every time in the app is shown this way. It is now <span data-test="time-format-example" class="text-gray-900 dark:text-zinc-100">{{ example }}</span>.
                </p>
              </fieldset>
            </div>

            <div v-else-if="tab === 'notifications'" data-test="settings-notifications" class="space-y-8 animate-in fade-in slide-in-from-bottom-2 duration-300">
              <!-- A closed account is sent no news, and may not save settings. -->
              <NewsEmailSwitch v-if="!closedAccount" />
              <ToastSilence />
            </div>

            <WorkspacePresetsPanel v-else-if="tab === 'presets'" />

            <!-- Each connection hides itself when the admin has not set it up. -->
            <div v-else-if="tab === 'connections'" data-test="settings-connections" class="space-y-6 animate-in fade-in slide-in-from-bottom-2 duration-300">
              <p :class="HELP">Private repositories skills are imported from, in every workspace.</p>
              <GitHubConnection />
              <GitLabConnection />
            </div>

            <div v-else-if="tab === 'profile'" data-test="settings-profile" class="space-y-8 animate-in fade-in slide-in-from-bottom-2 duration-300">
              <div class="grid grid-cols-1 md:grid-cols-2 gap-6">
                <div class="space-y-2 min-w-0">
                  <label for="profile-name" :class="LABEL">Name</label>
                  <input id="profile-name" data-test="profile-name" :value="user?.name || ''" type="text" readonly :class="READONLY_FIELD" />
                </div>
                <div class="space-y-2 min-w-0">
                  <label for="profile-email" :class="LABEL">Email</label>
                  <input id="profile-email" data-test="profile-email" :value="user?.email || ''" type="email" readonly :class="READONLY_FIELD" />
                </div>
              </div>
              <p :class="['-mt-4', HELP]">As your sign-in provider gives them.</p>

              <div v-if="user?.region" class="grid grid-cols-1 md:grid-cols-2 gap-6">
                <div class="space-y-2 min-w-0">
                  <label for="profile-region" :class="LABEL">Region</label>
                  <input id="profile-region" data-test="profile-region" :value="user.region.name" :title="user.region.name" type="text" readonly :class="READONLY_FIELD" aria-describedby="profile-region-help" />
                  <p id="profile-region-help" :class="HELP">Your account and its data stay in this region. They can't be moved to another.</p>
                </div>
              </div>

              <section class="pt-6 border-t border-gray-100 dark:border-zinc-800/50 space-y-3">
                <h2 class="text-[10px] font-bold text-gray-400 dark:text-zinc-500 uppercase tracking-widest">Your Data</h2>
                <p class="text-xs text-gray-500 dark:text-zinc-400 max-w-prose">
                  A gzipped JSON file of your account's settings, presets, workspaces (archived ones too), memories, Pano docs, skills, events with their triggers and workflows, and every task with its conversation.
                </p>
                <p v-if="user?.organizationName" data-test="export-organization" class="text-xs text-gray-900 dark:text-zinc-100 max-w-prose break-words">
                  It is of <span class="font-bold">{{ user.organizationName }}</span>, the organization you are working in.
                </p>
                <button type="button" data-test="export-data" :disabled="exporting" @click="exportData"
                        :class="SECONDARY_BUTTON">
                  <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M4 16v2a2 2 0 002 2h12a2 2 0 002-2v-2M7 10l5 5m0 0l5-5m-5 5V4" /></svg>
                  {{ exporting ? 'Preparing…' : 'Export my data' }}
                </button>
                <ul v-if="exportNotes.length" role="status" data-test="export-notes" class="text-xs text-amber-700 dark:text-amber-400 max-w-prose space-y-1">
                  <li v-for="note in exportNotes" :key="note">{{ note }}</li>
                </ul>
                <LeftBehind />
                <!-- A closed account is refused it. -->
                <ImportData v-if="user && !closedAccount" />
              </section>
            </div>

            <div v-else-if="tab === 'danger'" data-test="settings-danger" class="space-y-8 animate-in fade-in slide-in-from-bottom-2 duration-300">
              <div class="p-6 border border-red-200 dark:border-red-900/50 bg-red-50 dark:bg-red-900/10 rounded-sm flex flex-col md:flex-row md:items-center justify-between gap-6 shadow-sm">
                <div class="flex-1 min-w-0">
                  <h2 class="text-sm font-bold text-red-600 dark:text-red-500">Delete Account</h2>
                  <p class="text-[11px] text-gray-600 dark:text-zinc-400 mt-1 font-medium">
                    Permanently delete your account and all of its data. This action is irreversible. If you want a copy, export your data from
                    <button type="button" data-test="danger-export" class="font-bold underline underline-offset-2 text-gray-900 dark:text-zinc-100" @click="select('profile')">Profile</button> first.
                    <span v-if="user?.accountId" data-test="danger-export-other">That export is of the account you are working on, not your own: switch to your own account to export that one too.</span>
                  </p>
                </div>
                <button type="button" data-test="delete-account" :disabled="!user || deleting" @click="confirmingDelete = true"
                        :class="['whitespace-nowrap', DANGER_BUTTON]">{{ deleting ? 'Deleting…' : 'Delete my account' }}</button>
              </div>
            </div>

            <component :is="addOnTab.component" v-else-if="addOnTab" />
          </div>
        </div>
      </div>
    </div>

    <DeleteModal :show="confirmingDelete" title="Delete your account?" :confirm-text="DELETE_ACCOUNT_PHRASE" confirm-label="Delete my account"
                 @close="confirmingDelete = false" @confirm="removeAccount">
      <p>{{ elsewhere ? 'Your own' : 'Your' }} workspaces, tasks, messages, files, memories, skills, Pano docs, machines and connections are deleted for good. Agents on your machines that are online stop, and you are signed out everywhere.</p>
      <p v-if="elsewhere" data-test="delete-account-elsewhere">What you wrote or made in {{ elsewhere }} stays there.</p>
      <p data-test="delete-account-kept">{{ keptText }}</p>
    </DeleteModal>
  </div>
</template>

<script setup>
import { computed, inject, onMounted, ref, shallowRef } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { accountSettingsTabs, keptAtDeletion, onAddOns } from '../addons';
import { deleteAccount, exportAccountData, fetchUser, getGitHubConnection, getGitLabConnection } from '../api';
import DeleteModal from '../components/DeleteModal.vue';
import GitHubConnection from '../components/GitHubConnection.vue';
import GitLabConnection from '../components/GitLabConnection.vue';
import ImportData from '../components/ImportData.vue';
import LeftBehind from '../components/LeftBehind.vue';
import NewsEmailSwitch from '../components/NewsEmailSwitch.vue';
import SegmentedControl from '../components/SegmentedControl.vue';
import SettingsTabs from '../components/SettingsTabs.vue';
import ToastSilence from '../components/ToastSilence.vue';
import { DANGER_BUTTON, HELP, LABEL, READONLY_FIELD, SECONDARY_BUTTON } from '../utils/formStyles';
import { closedAccount } from '../utils/closedAccount';
import { DANGER_TAB, withAddOnTabs } from '../utils/settingsTabs';
import WorkspacePresetsPanel from '../components/WorkspacePresetsPanel.vue';
import { useServerWait } from '../composables/useServerWait';
import { useToasts } from '../composables/useToasts';
import { useAccountList } from '../composables/useAccountList';
import { onWebMCPChange } from '../composables/useWebMCPChanges';
import {
  TIME_FORMAT_12H, TIME_FORMAT_24H, TIME_FORMAT_BROWSER, loadTimeFormat, saveTimeFormat, timeFormat, withClock,
} from '../composables/useTimeFormat';

const BUILT_IN_TABS = [
  { id: 'general', label: 'General', icon: 'M10.325 4.317c.426-1.756 2.924-1.756 3.35 0a1.724 1.724 0 002.573 1.066c1.543-.94 3.31.826 2.37 2.37a1.724 1.724 0 001.065 2.572c1.756.426 1.756 2.924 0 3.35a1.724 1.724 0 00-1.066 2.573c.94 1.543-.826 3.31-2.37 2.37a1.724 1.724 0 00-2.572 1.065c-.426 1.756-2.924 1.756-3.35 0a1.724 1.724 0 00-2.573-1.066c-1.543.94-3.31-.826-2.37-2.37a1.724 1.724 0 00-1.065-2.572c-1.756-.426-1.756-2.924 0-3.35a1.724 1.724 0 001.066-2.573c-.94-1.543.826-3.31 2.37-2.37.996.608 2.296.07 2.572-1.065z M15 12a3 3 0 11-6 0 3 3 0 016 0z' },
  { id: 'notifications', label: 'Notifications', icon: 'M15 17h5l-1.405-1.405A2.032 2.032 0 0118 14.158V11a6.002 6.002 0 00-4-5.659V5a2 2 0 10-4 0v.341C7.67 6.165 6 8.388 6 11v3.159c0 .538-.214 1.055-.595 1.436L4 17h5m6 0v1a3 3 0 11-6 0v-1m6 0H9' },
  { id: 'presets', label: 'Presets', icon: 'M7 20l4-16m2 16l4-16M6 9h14M4 15h14' },
  { id: 'connections', label: 'Connections', icon: 'M13.828 10.172a4 4 0 00-5.656 0l-4 4a4 4 0 105.656 5.656l1.102-1.101m-.758-4.899a4 4 0 005.656 0l4-4a4 4 0 00-5.656-5.656l-1.1 1.1' },
  { id: 'profile', label: 'Profile', icon: 'M16 7a4 4 0 11-8 0 4 4 0 018 0zM12 14a7 7 0 00-7 7h14a7 7 0 00-7-7z' },
];

// How long the saved file's address outlives the click: long enough for the
// browser to start reading it.
const REVOKE_DELAY_MS = 40_000;

// What the server asks to be typed: entity.AccountDeletionPhrase.
const DELETE_ACCOUNT_PHRASE = 'DELETE ALL MY DATA';

const TIME_FORMAT_OPTIONS = [
  { value: TIME_FORMAT_BROWSER, label: 'Browser', test: 'time-format-browser' },
  { value: TIME_FORMAT_12H, label: '12h', test: 'time-format-12h' },
  { value: TIME_FORMAT_24H, label: '24h', test: 'time-format-24h' },
];

const route = useRoute();
const router = useRouter();
const { notifyError, notifySuccess } = useToasts();
// Read by the shell, for its profile menu.
const { accounts } = useAccountList();
const inWords = new Intl.ListFormat('en', { type: 'conjunction' });

// null until both are read. A connection that fails to read counts as not
// offered, as the components themselves take it.
const connectionsOffered = ref(null);
// null until the server says which add-ons are on.
const addOnTabs = shallowRef(null);
const addOnsKeep = ref('');
onAddOns().then((on) => {
  addOnTabs.value = accountSettingsTabs(on);
  addOnsKeep.value = keptAtDeletion(on);
});
// The other accounts they work on: theirs to leave, not to delete. One with a
// page of its own (`to`) is an invitation still to be answered.
const elsewhere = computed(() => inWords.format(accounts.value.filter((a) => !a.to && a.id !== user.value?.id).map((a) => a.name)));
// Never "only the record": what they wrote in another organization stays too,
// also in one they have left, and so may what an add-on keeps.
const keptText = computed(() => ['Your name, email address and picture are erased too. An anonymous record that an account was deleted stays.',
  addOnsKeep.value].filter(Boolean).join(' '));
const TABS = computed(() => [
  // A closed account has no presets to read.
  ...withAddOnTabs(BUILT_IN_TABS, addOnTabs.value ?? []).filter((t) => (t.id !== 'connections' || connectionsOffered.value)
    && (t.id !== 'presets' || !closedAccount.value)),
  DANGER_TAB,
]);

// ?tab=connections, as GitHub's and GitLab's returns come back, is kept while
// the connections are still being read, and an add-on's tab while the add-ons
// are, so the page does not flash General.
const tab = computed(() => {
  const asked = route.query.tab;
  if (TABS.value.some((t) => t.id === asked)) return asked;
  if (asked === 'connections' && connectionsOffered.value === null) return asked;
  if (addOnTabs.value === null && String(asked).startsWith('addon-')) return asked;
  return 'general';
});
const addOnTab = computed(() => addOnTabs.value?.find((t) => t.id === tab.value));
const select = (id) => router.replace({ path: '/settings', query: { tab: id } });

// A pick is shown at once and saved; a refusal puts the last one back.
const picked = computed({
  get: () => timeFormat.value,
  set: (format) => saveTimeFormat(format).catch((e) => notifyError(e?.message || 'Failed to save account settings')),
});

// Read when drawn, so it follows the pick.
const example = computed(() => new Date().toLocaleTimeString('en-US', withClock({ hour: '2-digit', minute: '2-digit' })));

const user = ref(null);
const exporting = ref(false);
// What an import would not take of the last export.
const exportNotes = ref([]);
const { read } = useServerWait();

onMounted(async () => {
  const offered = (fetch) => read(fetch).then((c) => Boolean(c?.enabled), () => false);
  const [github, gitlab] = await Promise.all([offered(getGitHubConnection), offered(getGitLabConnection)]);
  connectionsOffered.value = github || gitlab;
});
onMounted(async () => {
  user.value = await read(() => fetchUser()).catch(() => null);
});

// When the next export is allowed, on the account's clock: a weekday too,
// since it is often tomorrow.
const retryTime = (at) => at.toLocaleString('en-US', withClock({ weekday: 'short', hour: '2-digit', minute: '2-digit' }));

async function exportData() {
  exporting.value = true;
  try {
    const { blob, filename, notes } = await exportAccountData();
    exportNotes.value = notes ?? [];
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = filename;
    document.body.appendChild(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(url), REVOKE_DELAY_MS);
    notifySuccess('Your data is downloading');
  } catch (e) {
    const message = e?.message || 'Failed to export your data';
    notifyError(e?.retryAt ? `${message}. Try again after ${retryTime(e.retryAt)}.` : message);
  } finally {
    exporting.value = false;
  }
}

const signOut = inject('signOut', () => {});
const confirmingDelete = ref(false);
const deleting = ref(false);

async function removeAccount() {
  confirmingDelete.value = false;
  deleting.value = true;
  try {
    await deleteAccount(DELETE_ACCOUNT_PHRASE);
  } catch (e) {
    notifyError(e.message);
    deleting.value = false;
    return;
  }
  try {
    await signOut({ accountGone: true });
  } catch (e) {
    // The account is gone all the same.
    console.error('Failed to sign out after deleting the account:', e);
  }
  deleting.value = false;
  // Last: signing out clears the messages on screen.
  notifySuccess('Your account is deleted');
}

// The clock is read once, at sign-in, and kept by every save; only a browser
// agent's change needs it read again.
onWebMCPChange(() => loadTimeFormat());
</script>

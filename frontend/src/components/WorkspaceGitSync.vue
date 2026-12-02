<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- Where a workspace's skills and memory are pushed: a branch of a GitHub
     repository or GitLab project, written with the account's own connection.
     Each change is one commit to the branch's .agentrq folder, so its history
     is the diff of what the agents learned. Given a teamId, a team
     workspace's skills instead: any member sets it, from the team's version,
     and it pushes with their connection. Only the hosts an admin set up are
     offered. -->
<template>
  <div class="space-y-6 animate-in fade-in slide-in-from-bottom-2 duration-300" data-test="git-sync">
    <div class="space-y-1">
      <h3 class="text-[10px] font-bold text-gray-400 dark:text-zinc-500 uppercase tracking-widest ml-1">Git Sync</h3>
      <p v-if="teamId" class="text-[11px] text-gray-500 dark:text-zinc-400 font-medium ml-1">
        Push this team workspace's skills to a branch of a repository, with your own connection. Any member can change it, and it
        stops pushing if the member who set it leaves the team. Every change to the skills is committed to its
        <code class="bg-gray-100 dark:bg-zinc-800 px-1 py-0.5 rounded text-gray-900 dark:text-white">.agentrq/</code>
        folder within seconds, with a <code class="bg-gray-100 dark:bg-zinc-800 px-1 py-0.5 rounded text-gray-900 dark:text-white">plugin.json</code>
        that skill import reads.
      </p>
      <p v-else class="text-[11px] text-gray-500 dark:text-zinc-400 font-medium ml-1">
        Push this workspace's skills and memory to a branch of your own repository. Every change is committed to its
        <code class="bg-gray-100 dark:bg-zinc-800 px-1 py-0.5 rounded text-gray-900 dark:text-white">.agentrq/</code>
        folder within seconds, with a <code class="bg-gray-100 dark:bg-zinc-800 px-1 py-0.5 rounded text-gray-900 dark:text-white">plugin.json</code>
        that skill import reads, so the history shows what changed and the branch can be imported again.
      </p>
    </div>

    <LoadingState v-if="loading" />
    <!-- Its buttons are the settings card's footer band, as Update Workspace's
         is: the card's full width, at its foot, primary on the right. -->
    <form v-else data-test="git-sync-form" @submit.prevent="save">
      <div class="space-y-5">
        <fieldset v-if="providers.length > 1" class="space-y-1.5">
          <legend :class="LABEL">Host</legend>
          <SegmentedControl v-model="form.provider" :options="providers" />
        </fieldset>

        <!-- The repository and its branch in one row, as the General tab's
             name and directory are. -->
        <div class="grid grid-cols-1 md:grid-cols-4 gap-6" data-test="git-sync-target">
          <FormField class="md:col-span-3" label="Repository" required :description="form.provider === 'github' ? 'owner/name, like acme/agent-notes. A private repository works.' : `The project's path on ${gitlab?.host || 'GitLab'}, like group/agent-notes.`">
            <template #default="{ id, describedBy }">
              <input :id="id" v-model.trim="form.repo" :aria-describedby="describedBy" data-test="git-sync-repo" :class="FIELD"
                     :placeholder="form.provider === 'github' ? 'acme/agent-notes' : 'group/agent-notes'" autocomplete="off" spellcheck="false" />
            </template>
          </FormField>

          <FormField class="md:col-span-1" label="Branch" optional description="Created from the default branch when it does not exist. Only its .agentrq folder is written.">
            <template #default="{ id, describedBy }">
              <input :id="id" v-model.trim="form.branch" :aria-describedby="describedBy" data-test="git-sync-branch" :class="FIELD"
                     placeholder="agentrq" autocomplete="off" spellcheck="false" />
            </template>
          </FormField>
        </div>

        <!-- Write access is the account's: the GitHub App on the owner, or a
             GitLab connection that may push. -->
        <div v-if="access" data-test="git-sync-access"
             class="flex flex-col sm:flex-row sm:items-center gap-2 sm:gap-3 p-3 rounded-sm border text-[11px]"
             :class="access.ok ? 'border-gray-200 dark:border-zinc-700 text-gray-600 dark:text-zinc-300' : 'border-amber-200 dark:border-amber-500/30 bg-amber-50 dark:bg-amber-500/10 text-amber-900 dark:text-amber-200'">
          <span class="flex items-center gap-2 min-w-0 flex-1">
            <svg class="w-3.5 h-3.5 shrink-0" fill="currentColor" viewBox="0 0 24 24" aria-hidden="true"><path :d="form.provider === 'github' ? GITHUB_MARK : GITLAB_MARK" /></svg>
            <span>{{ access.text }}</span>
          </span>
          <a v-if="access.href" :href="access.href" data-test="git-sync-connect" @click="rememberReturn"
             class="shrink-0 self-start sm:self-auto inline-flex items-center gap-2 px-3 py-1.5 rounded-sm border border-gray-200 dark:border-zinc-700 bg-white dark:bg-zinc-900 text-[11px] font-black uppercase tracking-widest text-gray-800 dark:text-zinc-100 hover:border-gray-400 dark:hover:border-zinc-500 transition-colors">
            {{ access.action }}
          </a>
        </div>

        <div v-if="sync?.enabled" data-test="git-sync-status" class="space-y-2 border-t border-gray-100 dark:border-zinc-800 pt-5">
          <p class="text-[11px] text-gray-500 dark:text-zinc-400">
            Pushing to <span class="font-mono font-semibold text-gray-900 dark:text-zinc-100">{{ sync.repo }}</span>
            on <span class="font-mono font-semibold text-gray-900 dark:text-zinc-100">{{ sync.branch }}</span>.
            <template v-if="sync.lastSyncedAt"> Last sync {{ when(sync.lastSyncedAt) }}.</template>
            <template v-if="sync.lastCommit">
              Last commit <a :href="sync.lastUrl" target="_blank" rel="noopener" data-test="git-sync-commit" class="font-mono font-semibold underline underline-offset-2 text-gray-900 dark:text-zinc-100">{{ sync.lastCommit.slice(0, 7) }}</a>.
            </template>
          </p>
          <p v-if="sync.lastError" role="alert" data-test="git-sync-error"
             class="text-[11px] font-medium p-3 rounded-sm border border-red-200 dark:border-red-500/30 bg-red-50 dark:bg-red-500/10 text-red-700 dark:text-red-300">
            The last push failed: {{ sync.lastError }}
          </p>
        </div>
      </div>

      <div data-test="git-sync-actions" :class="[ACTIONS, CARD_FOOT]">
        <button v-if="sync?.enabled" type="button" data-test="git-sync-stop" :class="QUIET_DANGER_BUTTON" :disabled="!!busy" @click="confirming = true">
          Stop syncing
        </button>
        <button type="submit" data-test="git-sync-save" :class="PRIMARY_BUTTON" :disabled="busy || !form.repo">
          {{ busy === 'save' ? 'Saving…' : sync?.enabled ? 'Save' : 'Start syncing' }}
        </button>
      </div>
    </form>

    <DeleteModal :show="confirming" title="Stop syncing" confirm-label="Stop"
                 :message="`Changes are no longer pushed to ${sync?.repo}. The branch keeps what it has.`"
                 @close="confirming = false" @confirm="stop" />
  </div>
</template>

<script setup>
import { computed, onMounted, ref, watch } from 'vue';
import { useRoute } from 'vue-router';

import {
  deleteGitSync, deleteTeamGitSync, getGitHubConnection, getGitLabConnection, getGitSync, getTeamGitSync, saveGitSync, saveTeamGitSync,
} from '../api';
import { useTeamStore } from '../stores/teamStore';
import { useTeamMode } from '../composables/useTeamMode';
import { useToasts } from '../composables/useToasts';
import { withClock } from '../composables/useTimeFormat';
import { ACTIONS, CARD_FOOT, FIELD, LABEL, PRIMARY_BUTTON, QUIET_DANGER_BUTTON } from '../utils/formStyles';
import { GITHUB_MARK, GITHUB_RETURN_KEY } from '../utils/githubConnect';
import { GITLAB_MARK, GITLAB_RETURN_KEY } from '../utils/gitlabConnect';
import DeleteModal from './DeleteModal.vue';
import FormField from './FormField.vue';
import LoadingState from './LoadingState.vue';
import SegmentedControl from './SegmentedControl.vue';

const props = defineProps({
  workspaceId: { type: [String, Number], default: '' },
  // A team workspace's, by its team and id, in place of a workspace.
  teamId: { type: String, default: '' },
  teamWorkspaceId: { type: String, default: '' },
});

const route = useRoute();
const { notifySuccess, notifyError } = useToasts();
const teamStore = useTeamStore();
const { changeFailed } = useTeamMode();
const HOSTS = [{ value: 'github', label: 'GitHub', test: 'git-sync-github' }, { value: 'gitlab', label: 'GitLab', test: 'git-sync-gitlab' }];

const loading = ref(true);
const busy = ref('');
const confirming = ref(false);
const sync = ref(null);
const github = ref(null);
const gitlab = ref(null);
const form = ref({ provider: 'github', repo: '', branch: '' });

// The hosts the server can push to, and the one a sync already uses.
const providers = computed(() => HOSTS.filter((h) => (h.value === 'github' ? github.value?.enabled : gitlab.value?.enabled)
  || (sync.value?.enabled && sync.value.provider === h.value)));

function fill(s) {
  sync.value = s;
  if (s?.enabled) form.value = { provider: s.provider, repo: s.repo, branch: s.branch === 'agentrq' ? '' : s.branch };
  else if (!providers.value.some((p) => p.value === form.value.provider) && providers.value.length) form.value.provider = providers.value[0].value;
}

// The sync's calls, for a workspace or a team workspace; a team's change
// sends the team's version and keeps the one it answers.
const team = () => props.teamId;
const version = () => teamStore.getTeam(props.teamId)?.version;
const read = () => (team() ? getTeamGitSync(props.teamId, props.teamWorkspaceId) : getGitSync(props.workspaceId));
async function write(f) {
  if (!team()) return saveGitSync(props.workspaceId, f);
  const res = await saveTeamGitSync(props.teamId, props.teamWorkspaceId, version(), f);
  teamStore.setVersion(props.teamId, res?.version);
  return res;
}
async function remove() {
  if (!team()) return deleteGitSync(props.workspaceId);
  const res = await deleteTeamGitSync(props.teamId, props.teamWorkspaceId, version());
  teamStore.setVersion(props.teamId, res?.version);
  return res;
}
// A team's change made over someone else's reads the sync again.
async function failed(e) {
  if (!team()) return notifyError(e.message);
  if (await changeFailed(e, props.teamId) === 'conflict') await load();
}

async function load() {
  loading.value = true;
  try {
    const [s, gh, gl] = await Promise.all([
      read(),
      getGitHubConnection().catch(() => null),
      getGitLabConnection().catch(() => null),
    ]);
    github.value = gh;
    gitlab.value = gl;
    fill(s);
  } catch (e) {
    notifyError(e.message);
  } finally {
    loading.value = false;
  }
}

// Whether the account can push to the repository named, and where to fix it
// when it cannot. GitHub is judged by the repository's owner only: whether
// the app was given that one repository shows on the first push.
const access = computed(() => {
  if (form.value.provider === 'github') {
    const gh = github.value;
    if (!gh?.enabled) return { ok: false, text: 'This server has no GitHub App, so it cannot push to GitHub.' };
    const owner = form.value.repo.split('/')[0]?.toLowerCase();
    const installed = owner && (gh.installations || []).some((i) => i.account.toLowerCase() === owner);
    if (installed) return { ok: true, text: `Pushes through the GitHub App on ${form.value.repo.split('/')[0]}. It needs permission to write contents.`, href: gh.installUrl, action: 'Manage on GitHub' };
    return { ok: false, text: 'Install the GitHub App on the repository\'s owner and give it the repository.', href: gh.installUrl, action: 'Connect GitHub' };
  }
  const gl = gitlab.value;
  if (!gl?.enabled) return { ok: false, text: 'This server cannot connect to GitLab, so it cannot push there.' };
  if (gl.canWrite) return { ok: true, text: `Pushes as ${gl.username} on ${gl.host}.` };
  return { ok: false, text: gl.username ? `${gl.username} is connected to read only. Connect again to allow pushing.` : `Connect GitLab on ${gl.host} to push.`, href: gl.writeAuthorizeUrl, action: 'Connect GitLab' };
});

// The host's return comes back here, to this tab.
function rememberReturn() {
  try {
    sessionStorage.setItem(form.value.provider === 'github' ? GITHUB_RETURN_KEY : GITLAB_RETURN_KEY, route.fullPath);
  } catch {
    // Storage off: the callback page goes home instead.
  }
}

async function save() {
  busy.value = 'save';
  try {
    fill(await write(form.value));
    notifySuccess(team() ? 'Saved. The team\'s skills are pushed within seconds.' : 'Saved. Skills and memory are pushed within seconds.');
  } catch (e) {
    await failed(e);
  } finally {
    busy.value = '';
  }
}

async function stop() {
  confirming.value = false;
  busy.value = 'stop';
  try {
    await remove();
    sync.value = { enabled: false };
    notifySuccess('Stopped syncing.');
  } catch (e) {
    await failed(e);
  } finally {
    busy.value = '';
  }
}

const when = (at) => new Date(at).toLocaleString([], withClock({ month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' }));

onMounted(load);
watch(() => [props.workspaceId, props.teamId, props.teamWorkspaceId], load);
</script>

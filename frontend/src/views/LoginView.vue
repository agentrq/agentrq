<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <div class="fixed inset-0 z-50 flex flex-col lg:flex-row bg-gray-50/80 dark:bg-zinc-950/80 backdrop-blur-sm lg:bg-white lg:dark:bg-zinc-950 lg:backdrop-blur-none" aria-modal="true" role="dialog">
    <!-- Wide screens: what AgentRQ is, beside the form. -->
    <aside class="login-art hidden lg:flex w-[54%] shrink-0 flex-col justify-between gap-8 p-12 bg-zinc-950 text-zinc-50 border-r border-zinc-800 overflow-hidden">
      <p class="flex items-center gap-2.5 text-sm font-bold">
        <span class="w-7 h-7 bg-white rounded-md flex items-center justify-center">
          <svg viewBox="0 0 24 24" class="w-5 h-5 text-black" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path d="M21 16V8a2 2 0 0 0-1-1.73l-7-4a2 2 0 0 0-2 0l-7 4A2 2 0 0 0 3 8v8a2 2 0 0 0 1 1.73l7 4a2 2 0 0 0 2 0l7-4A2 2 0 0 0 21 16z" />
            <path d="M12 7l-3.5 8" />
            <path d="M12 7l3.5 8" />
            <path d="M9.5 12h5" />
          </svg>
        </span>
        AgentRQ
      </p>
      <div>
        <p class="mb-3.5 text-[10px] font-extrabold uppercase tracking-[0.18em] text-zinc-400">Claude Code · ACP · MCP</p>
        <h2 class="mb-4 max-w-[22rem] text-[40px] font-bold leading-[1.05] tracking-tight">Task manager and orchestrator for AI&nbsp;agents.</h2>
        <p class="max-w-[27rem] text-[15px] leading-relaxed text-pretty text-zinc-400">
          Self-learning, with distributed memory, shared skills and built-in project management.
        </p>
      </div>
      <p class="font-mono text-xs text-zinc-500">you → task → agent → you</p>
    </aside>

    <div class="grow min-w-0 flex flex-col items-center justify-center-safe lg:p-4 overflow-y-auto">
      <div class="w-full max-w-md p-8 bg-white dark:bg-zinc-900 rounded-3xl shadow-2xl border border-gray-100 dark:border-zinc-800 lg:max-w-sm lg:p-0 lg:bg-transparent lg:dark:bg-transparent lg:rounded-none lg:shadow-none lg:border-0">
        <div class="mb-10 text-center lg:hidden">
          <div class="w-16 h-16 bg-black dark:bg-white rounded-2xl flex items-center justify-center mx-auto mb-6 shadow-xl transform rotate-3">
            <svg viewBox="0 0 24 24" class="w-10 h-10 text-white dark:text-black" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
              <path d="M21 16V8a2 2 0 0 0-1-1.73l-7-4a2 2 0 0 0-2 0l-7 4A2 2 0 0 0 3 8v8a2 2 0 0 0 1 1.73l7 4a2 2 0 0 0 2 0l7-4A2 2 0 0 0 21 16z" />
              <path d="M12 7l-3.5 8" />
              <path d="M12 7l3.5 8" />
              <path d="M9.5 12h5" />
            </svg>
          </div>
          <h2 class="text-3xl font-black text-gray-900 dark:text-zinc-50 tracking-tight mb-2">AgentRQ</h2>
          <p class="text-gray-500 dark:text-zinc-400 text-sm leading-relaxed">
            Task manager and orchestrator for AI agents
          </p>
        </div>
        <div class="hidden lg:block mb-8">
          <h1 class="text-[26px] font-bold leading-tight tracking-tight text-gray-900 dark:text-zinc-50 mb-2">{{ admin ? 'Admin sign in' : signUp ? signUpTitle : 'Sign in' }}</h1>
          <p v-if="!(admin && rootClosed) && !(signUp && signUpsOff)" class="text-sm text-gray-500 dark:text-zinc-400">{{ admin ? (adminOidc ? 'Continue with your admin account, or paste the root access token.' : 'Paste the root access token of this server.') : signUp ? 'Set up your workspaces and agents.' : 'Continue to your workspaces and agents.' }}</p>
        </div>

        <h1 v-if="signUp" class="mb-6 text-center text-lg font-bold text-gray-900 dark:text-zinc-50 lg:hidden">{{ signUpTitle }}</h1>

        <div ref="step" class="space-y-4">
          <div v-if="loadingConfig" class="flex flex-col items-center gap-3 py-6">
            <svg class="animate-spin h-6 w-6 text-gray-500" fill="none" viewBox="0 0 24 24">
              <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle>
              <path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"></path>
            </svg>
            <p v-if="waiting" role="status" class="text-center text-sm text-gray-500 dark:text-zinc-400">{{ SERVER_AWAY }}</p>
          </div>

          <p v-if="moveError" role="alert" data-test="move-error" class="p-4 bg-red-50 dark:bg-red-900/20 border border-red-100 dark:border-red-900/30 rounded-2xl text-sm text-red-600 dark:text-red-400 font-medium text-center">{{ moveError }}</p>

          <form v-if="!loadingConfig && choosingRegion" data-test="region-chooser" class="space-y-4" novalidate @submit.prevent="continueInRegion">
            <RegionChooser v-if="signUp" v-model="pickedRegion" :regions="regions.all" :error="regionError" />
            <RegionChooser v-else v-model="pickedRegion" :regions="regions.all" :error="regionError" legend="Choose your account's region" help="Your account is in the region you signed up in." />
            <button type="submit" :class="SUBMIT">Continue</button>
          </form>

          <template v-else-if="!loadingConfig">
            <p v-if="signUpRegion" data-test="sign-up-region" class="flex items-center justify-between gap-3 text-sm text-gray-500 dark:text-zinc-400">
              <span class="min-w-0 truncate" :title="signUpRegion.name">Region: <span class="font-bold text-gray-900 dark:text-zinc-50">{{ signUpRegion.name }}</span></span>
              <router-link :to="pageLink('/signup')" aria-label="Change region" :class="TEXT_LINK">Change</router-link>
            </p>

            <!-- The desktop app talks to one region's address, so it says which,
                 and moves to another's here: there is no address bar. -->
            <p v-else-if="signInRegion" data-test="sign-in-region" class="flex items-center justify-between gap-3 text-sm text-gray-500 dark:text-zinc-400">
              <span class="min-w-0 truncate" :title="signInRegion.name">Region: <span class="font-bold text-gray-900 dark:text-zinc-50">{{ signInRegion.name }}</span></span>
              <router-link :to="{ path: '/login', query: { ...route.query, chooseRegion: '1' } }" aria-label="Change region" :class="TEXT_LINK">Change</router-link>
            </p>

            <div v-if="noAccount || noNewAccounts" role="alert" :data-test="noAccount ? 'no-account' : 'sign-ups-off'" class="p-4 border border-gray-200 dark:border-zinc-700 rounded-2xl space-y-3 text-sm text-gray-500 dark:text-zinc-400">
              <div v-if="noAccount">
                <p class="font-bold text-gray-900 dark:text-zinc-50">No account in {{ regions.current.name }}</p>
                <p class="mt-1">{{ regions.others.length ? 'Create one here, or sign in to the region your account is in.' : 'Create one, or sign in with another account.' }}</p>
              </div>
              <div v-else>
                <p><SignUpsOff :url="signUpUrl" /></p>
                <!-- Whoever was invited still makes one, with the ways to sign in. -->
                <p v-if="signUp" data-test="invited-before" class="mt-1">If you were invited before, <router-link v-if="signUpShut" :to="regions.current ? signUpHere : pageLink('/login')" :class="TEXT_LINK">continue</router-link><template v-else>continue</template> with the address the invitation was sent to.</p>
              </div>
              <ul v-if="noAccount || regions.others.length" class="space-y-2">
                <li v-if="noAccount">
                  <router-link :to="signUpHere" :title="regions.current.name" class="flex items-center justify-between gap-3 px-3 py-2.5 pointer-coarse:min-h-11 rounded-lg border border-gray-200 dark:border-zinc-700 font-bold text-gray-900 dark:text-zinc-50 hover:bg-gray-50 dark:hover:bg-zinc-800 transition-colors">
                    <span class="min-w-0 truncate">Create an account in {{ regions.current.name }}</span>
                    <svg class="w-4 h-4 shrink-0" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3 8h10M9 4l4 4-4 4" /></svg>
                  </router-link>
                </li>
                <li v-for="r in regions.others" :key="r.id">
                  <a :href="`${r.appUrl}${otherPage(r)}`" :title="r.name" @click="openRegion($event, r, otherPage(r))" class="flex items-center justify-between gap-3 px-3 py-2.5 pointer-coarse:min-h-11 rounded-lg border border-gray-200 dark:border-zinc-700 font-bold text-gray-900 dark:text-zinc-50 hover:bg-gray-50 dark:hover:bg-zinc-800 transition-colors">
                    <span class="min-w-0 truncate">{{ signUp ? 'Sign up in' : 'Sign in to' }} {{ r.name }}</span>
                    <svg class="w-4 h-4 shrink-0" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3 8h10M9 4l4 4-4 4" /></svg>
                  </a>
                </li>
              </ul>
            </div>

            <p v-else-if="elsewhere" data-test="last-region" class="text-center text-sm text-gray-500 dark:text-zinc-400">
              You last used {{ elsewhere.name }}. <a :href="`${elsewhere.appUrl}/login`" :class="TEXT_LINK" @click="openRegion($event, elsewhere, '/login')">Sign in there</a>
            </p>
          </template>

          <template v-if="!loadingConfig && !choosingRegion && !signUpShut">
            <p v-if="signInError" role="alert" class="p-4 bg-red-50 dark:bg-red-900/20 border border-red-100 dark:border-red-900/30 rounded-2xl text-sm text-red-600 dark:text-red-400 font-medium text-center">{{ signInError }}<a v-if="unavailable" data-test="try-again" :href="redirect || `${BASE_PATH}/`" class="ml-1 underline">Try again</a></p>

            <p v-if="!admin && authConfig?.addOnSignInOff && !rootClosed" data-test="sign-in-off" class="p-4 border border-gray-200 dark:border-zinc-700 rounded-2xl text-sm text-gray-500 dark:text-zinc-400 text-center">
              Only root can sign in right now: the add-on that signs people in is on, but it isn't running. Ask this server's admin to check it.
            </p>

            <p v-else-if="noSignIn" data-test="no-sign-in" class="p-4 border border-gray-200 dark:border-zinc-700 rounded-2xl text-sm text-gray-500 dark:text-zinc-400 text-center">
              No way to sign in is set up on this server yet. Its admin sets one up on the Config page.
            </p>

            <p v-else-if="!admin && authConfig?.providerSignInUnavailable && !anyProvider" data-test="no-provider-sign-in" class="p-4 border border-gray-200 dark:border-zinc-700 rounded-2xl text-sm text-gray-500 dark:text-zinc-400 text-center">
              Signing in with a provider is not available on this server. Ask whoever runs it.
            </p>

            <a v-if="!admin && showGoogle" :href="providerLoginUrl(`${API_BASE_URL}/auth/google/login`, redirect, signUpRegion?.id)"
              class="w-full py-4 px-6 bg-white dark:bg-zinc-800 text-gray-700 dark:text-zinc-200 font-bold rounded-2xl border border-gray-200 dark:border-zinc-700 hover:bg-gray-50 dark:hover:bg-zinc-700 flex items-center justify-center gap-3 transform active:scale-[0.98] transition-all shadow-sm">
              <svg width="20" height="20" viewBox="0 0 24 24">
                <path d="M22.56 12.25c0-.78-.07-1.53-.2-2.25H12v4.26h5.92c-.26 1.37-1.04 2.53-2.21 3.31v2.77h3.57c2.08-1.92 3.28-4.74 3.28-8.09z" fill="#4285F4"/>
                <path d="M12 23c2.97 0 5.46-.98 7.28-2.66l-3.57-2.77c-.98.66-2.23 1.06-3.71 1.06-2.86 0-5.29-1.93-6.16-4.53H2.18v2.84C3.99 20.53 7.7 23 12 23z" fill="#34A853"/>
                <path d="M5.84 14.1c-.22-.66-.35-1.36-.35-2.1s.13-1.44.35-2.1V7.06H2.18C1.43 8.55 1 10.22 1 12s.43 3.45 1.18 4.94l3.66-2.84z" fill="#FBBC05"/>
                <path d="M12 5.38c1.62 0 3.06.56 4.21 1.64l3.15-3.15C17.45 2.09 14.97 1 12 1 7.7 1 3.99 3.47 2.18 7.06l3.66 2.84c.87-2.6 3.3-4.53 6.16-4.53z" fill="#EA4335"/>
              </svg>
              Continue with Google
            </a>

            <a v-if="!admin && githubLoginEnabled" :href="providerLoginUrl(`${API_BASE_URL}/auth/github/login`, redirect, signUpRegion?.id)"
              class="w-full py-4 px-6 bg-white dark:bg-zinc-800 text-gray-700 dark:text-zinc-200 font-bold rounded-2xl border border-gray-200 dark:border-zinc-700 hover:bg-gray-50 dark:hover:bg-zinc-700 flex items-center justify-center gap-3 transform active:scale-[0.98] transition-all shadow-sm">
              <svg class="h-5 w-5 text-gray-900 dark:text-zinc-100" fill="currentColor" viewBox="0 0 24 24">
                <path d="M12 2C6.477 2 2 6.484 2 12.017c0 4.425 2.865 8.18 6.839 9.504.5.092.682-.217.682-.483 0-.237-.008-.868-.013-1.703-2.782.605-3.369-1.343-3.369-1.343-.454-1.158-1.11-1.466-1.11-1.466-.908-.62.069-.608.069-.608 1.003.07 1.531 1.032 1.531 1.032.892 1.53 2.341 1.088 2.91.832.092-.647.35-1.088.636-1.338-2.22-.253-4.555-1.113-4.555-4.951 0-1.093.39-1.988 1.029-2.688-.103-.253-.446-1.272.098-2.65 0 0 .84-.27 2.75 1.026A9.564 9.564 0 0112 6.844c.85.004 1.705.115 2.504.337 1.909-1.296 2.747-1.027 2.747-1.027.546 1.379.202 2.398.1 2.651.64.7 1.028 1.595 1.028 2.688 0 3.848-2.339 4.695-4.566 4.943.359.309.678.92.678 1.855 0 1.338-.012 2.419-.012 2.747 0 .268.18.58.688.482A10.019 10.019 0 0022 12.017C22 6.484 17.522 2 12 2z"/>
              </svg>
              Continue with GitHub
            </a>

            <template v-if="!admin">
              <a v-for="p in oauth2Providers" :key="p.id" data-test="oauth2-login" :href="providerLoginUrl(`${API_BASE_URL}/auth/oauth2/${encodeURIComponent(p.id)}/login`, redirect, signUpRegion?.id)"
                class="w-full py-4 px-6 bg-white dark:bg-zinc-800 text-gray-700 dark:text-zinc-200 font-bold rounded-2xl border border-gray-200 dark:border-zinc-700 hover:bg-gray-50 dark:hover:bg-zinc-700 flex items-center justify-center gap-3 text-center transform active:scale-[0.98] transition-all shadow-sm">
                <img v-if="p.iconUrl && !brokenIcons.has(p.id)" :src="p.iconUrl" alt="" width="20" height="20" class="h-5 w-5 shrink-0 object-contain" @error="brokenIcons.add(p.id)" />
                <svg v-else class="h-5 w-5 shrink-0 text-gray-900 dark:text-zinc-100" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5" aria-hidden="true">
                  <path stroke-linecap="round" stroke-linejoin="round" d="M15.75 5.25a3 3 0 013 3m3 0a6 6 0 01-7.029 5.912c-.563-.097-1.159.026-1.563.43L10.5 17.25H8.25v2.25H6v2.25H2.25v-2.818c0-.597.237-1.17.659-1.591l6.499-6.499c.404-.404.527-1 .43-1.563A6 6 0 1121.75 8.25z" />
                </svg>
                Continue with {{ p.name }}
              </a>
            </template>

            <component :is="s.component" v-for="s in addOnSignIns" :key="s.name" :config="authConfig" :redirect="redirect" :region="signUpRegion?.id" :sign-up="signUp" />

            <TermsLine v-if="!admin && anyProvider" :config="authConfig" />
            <template v-if="mayCreate">
              <component :is="note" v-for="(note, i) in signUpNotes()" :key="i" />
            </template>

            <a v-if="admin && adminOidc" data-test="admin-oidc-login" :href="ADMIN_OIDC_LOGIN_URL"
              class="w-full py-4 px-6 bg-white dark:bg-zinc-800 text-gray-700 dark:text-zinc-200 font-bold rounded-2xl border border-gray-200 dark:border-zinc-700 hover:bg-gray-50 dark:hover:bg-zinc-700 flex items-center justify-center gap-3 transform active:scale-[0.98] transition-all shadow-sm">
              <img v-if="adminOidc.icon" :src="adminOidc.icon" alt="" width="20" height="20" class="h-5 w-5 object-contain" />
              <svg v-else class="h-5 w-5 text-gray-900 dark:text-zinc-100" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5" aria-hidden="true">
                <path stroke-linecap="round" stroke-linejoin="round" d="M15.75 5.25a3 3 0 013 3m3 0a6 6 0 01-7.029 5.912c-.563-.097-1.159.026-1.563.43L10.5 17.25H8.25v2.25H6v2.25H2.25v-2.818c0-.597.237-1.17.659-1.591l6.499-6.499c.404-.404.527-1 .43-1.563A6 6 0 1121.75 8.25z" />
              </svg>
              Continue with {{ adminOidc.name }}
            </a>

            <div v-if="admin ? adminOidc : rootLoginEnabled && anyProvider" class="relative py-4">
              <div class="absolute inset-0 flex items-center">
                <div class="w-full border-t border-gray-100 dark:border-zinc-800"></div>
              </div>
              <div class="relative flex justify-center text-xs text-gray-500">
                <span class="bg-white dark:bg-zinc-900 lg:dark:bg-zinc-950 px-2 font-bold">or use token</span>
              </div>
            </div>

            <p v-if="rootClosed" data-test="root-closed" class="p-4 border border-gray-200 dark:border-zinc-700 rounded-2xl text-sm text-gray-500 dark:text-zinc-400 text-center wrap-anywhere">
              <template v-if="admin || anyProvider">{{ admin ? 'The admin pages are' : 'Root sign-in is' }} closed until this server's operator sets AGENTRQ_AUTH_ROOT_ACCESS_TOKEN to a value of their own, such as one made with <code class="font-mono text-xs whitespace-nowrap text-gray-900 dark:text-zinc-50">openssl rand -hex 24</code>.</template>
              <template v-else>Nobody can sign in: AGENTRQ_AUTH_ROOT_ACCESS_TOKEN is not set, or is a public example. Set it to a secret (<code class="font-mono text-xs whitespace-nowrap text-gray-900 dark:text-zinc-50">openssl rand -hex 24</code>) and restart.</template>
            </p>

            <form v-else-if="admin || rootLoginEnabled" @submit.prevent="admin ? submitAdminLogin() : submitRootLogin()" class="space-y-4">
              <input
                v-model="rootToken"
                type="password"
                v-bind="noAutofill(true)"
                placeholder="Paste access token..."
                class="w-full px-4 py-4 bg-gray-50 dark:bg-zinc-800/50 text-gray-900 dark:text-zinc-50 border border-gray-100 dark:border-zinc-700/50 rounded-2xl outline-none focus:ring-4 focus:ring-black/5 dark:focus:ring-white/10 focus:border-black dark:focus:border-white transition-all text-center placeholder:text-gray-500"
                required
              />
              <div v-if="errorMsg" class="p-4 bg-red-50 dark:bg-red-900/20 border border-red-100 dark:border-red-900/30 rounded-2xl">
                <p class="text-sm text-red-600 dark:text-red-400 font-medium text-center">{{ errorMsg }}</p>
              </div>
              <button
                type="submit"
                :disabled="loggingIn"
                :class="SUBMIT"
              >
                {{ loggingIn ? 'Verifying...' : admin ? 'Sign in' : 'Access Pipeline' }}
              </button>
            </form>
          </template>

          <p v-if="!loadingConfig && (signUp || (!admin && (regions.current || signUpsOff) && anyProvider && !noAccount && (!noNewAccounts || regions.others.length)))" data-test="other-page" class="text-center text-sm text-gray-500 dark:text-zinc-400">
            <template v-if="signUp">Already have an account? <router-link :to="pageLink('/login')" :class="TEXT_LINK">Sign in</router-link></template>
            <template v-else-if="signUpsOff">New to AgentRQ? <SignUpsOff v-if="!noNewAccounts" :url="signUpUrl" /> <router-link v-if="regions.others.length" :to="pageLink('/signup')" :class="TEXT_LINK">Sign up in another region</router-link></template>
            <template v-else>New to AgentRQ? <router-link :to="pageLink('/signup')" :class="TEXT_LINK">Create an account</router-link></template>
          </p>

          <div class="mt-8 flex items-center justify-between pt-6 border-t border-gray-100 dark:border-zinc-800 text-[11px] font-bold text-gray-500 dark:text-zinc-500">
            <div class="flex gap-4">
              <a :href="footer.terms" target="_blank" rel="noopener" class="hover:text-black dark:hover:text-white transition-colors">Terms</a>
              <a v-if="footer.privacy" :href="footer.privacy" target="_blank" rel="noopener" class="hover:text-black dark:hover:text-white transition-colors">Privacy</a>
            </div>
            <span class="opacity-40">&copy; 2027 AgentRQ</span>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, reactive, computed, nextTick, onMounted, useTemplateRef, watch } from 'vue'
import { SERVER_AWAY, serverIsAway, useServerWait } from '../composables/useServerWait'
import { useRoute, useRouter } from 'vue-router'
import { watchForMaintenance } from '../utils/maintenance'
import { ADMIN_OIDC_LOGIN_URL, API_BASE_URL, BASE_PATH, adminLogin, fetchAdminSignIn } from '../api'
import { signInOffers, signUpNotes } from '../addons'
import { usePlatformStore } from '../stores/platformStore'
import RegionChooser from '../components/RegionChooser.vue'
import SignUpsOff from '../components/SignUpsOff.vue'
import TermsLine from '../components/TermsLine.vue'
import { loginRedirect, providerLoginUrl, loginErrorMessage, NO_ACCOUNT_IN_REGION, SIGN_IN_UNAVAILABLE, SIGN_UPS_OFF } from '../utils/loginRedirect'
import { readRegions, lastRegion } from '../utils/regions'
import { noAutofill } from '../utils/secretFields'
import { tooManyAttempts } from '../utils/tooManyAttempts'

// The operator's sign-in at /admin/login: the same page, with only the admins'
// OIDC provider and the root token form, opening an admin session rather than
// a user's. At /signup it
// makes an account, in a region chosen first when the server has regions.
const props = defineProps({ admin: { type: Boolean, default: false }, signUp: { type: Boolean, default: false } })

const SUBMIT = 'w-full py-4 bg-gray-900 dark:bg-zinc-800 text-white dark:text-zinc-200 font-bold rounded-2xl hover:bg-black dark:hover:bg-zinc-700 transform active:scale-[0.98] transition-all shadow-sm disabled:opacity-50 disabled:cursor-not-allowed'
const TEXT_LINK = 'inline-flex items-center pointer-coarse:min-h-11 font-bold text-gray-900 dark:text-zinc-50 underline underline-offset-2'

const router = useRouter()
// Set when an MCP client's authorize step, or a site on the server's
// allowedRedirectDomains, sent the person here to sign in.
const route = useRoute()
const rawRedirect = route.query.redirect_url
// Why the server sent a provider sign-in back here, such as no verified email.
const signInError = computed(() => (props.signUp ? '' : loginErrorMessage(route.query.error)))
// The server could not tell who is signed in: they may still be, and this page
// never asks again by itself.
const unavailable = computed(() => route.query.error === SIGN_IN_UNAVAILABLE)
const allowedRedirectDomains = ref([])
const redirect = computed(() => loginRedirect(rawRedirect, window.location.origin, allowedRedirectDomains.value))
const rootLoginEnabled = ref(false)
const githubLoginEnabled = ref(false)
// Null from a server older than the desktop app that says nothing.
const googleLoginEnabled = ref(null)
// Such a server has its Google button hidden while root login is on.
const showGoogle = computed(() => googleLoginEnabled.value ?? !rootLoginEnabled.value)
// The sign-in add-on's other providers, each { id, name, iconUrl }.
const oauth2Providers = ref([])
// Icons that failed to load, such as in the desktop app, show a key instead.
const brokenIcons = reactive(new Set())
// The server's sign-in config as it answered it, and what the add-ons offer
// by it.
const authConfig = ref(null)
const addOnSignIns = computed(() => (props.admin ? [] : signInOffers(authConfig.value)))
// Where the operator names terms, the footer has theirs and no others.
const footer = computed(() => (!props.admin && authConfig.value?.termsUrl
  ? { terms: authConfig.value.termsUrl, privacy: authConfig.value.privacyUrl }
  : { terms: 'https://agentrq.com/tos', privacy: 'https://agentrq.com/privacy' }))
// The provider admins sign in with, { name, icon }; null while it is off.
const adminOidc = ref(null)
// The server has no usable root access token, so nothing it opens can be used.
const rootClosed = ref(false)
const loadingConfig = ref(true)
const anyProvider = computed(() => showGoogle.value || githubLoginEnabled.value || oauth2Providers.value.length > 0 || addOnSignIns.value.length > 0)
// A server with no provider and no root sign-in: nothing to offer but why.
const noSignIn = computed(() => !props.admin && !rootLoginEnabled.value && !rootClosed.value && !anyProvider.value)

// The desktop app is one profile at one server's address: another region is
// reached by moving the profile there, never by leaving for the browser.
const desktop = usePlatformStore().isDesktop
// A desktop server pinned by AGENTRQ_SERVER_URL, which can't be moved.
const pinned = ref(false)
const read = ref(readRegions({}))
// The regions that can be opened from here: on a pinned desktop, its own alone.
const regions = computed(() => (pinned.value && read.value.current ? { current: read.value.current, all: [read.value.current], others: [] } : read.value))
// The region is in the address once chosen, so Back returns to the choice, and
// another region's page can send someone here with it made.
const signUpRegion = computed(() => (props.signUp && regions.value.current && route.query.region === regions.value.current.id ? regions.value.current : null))
// The desktop sign-in page offers the move with Change, as ?chooseRegion=1.
const signInRegion = computed(() => (desktop && !props.admin && !props.signUp && regions.value.others.length ? regions.value.current : null))
const choosingRegion = computed(() => (props.signUp && !signUpsOff.value && !!regions.value.current && !signUpRegion.value) || (!!signInRegion.value && route.query.chooseRegion === '1'))
// The admin takes no new accounts, and may name where to sign up instead.
const signUpsOff = computed(() => !props.admin && authConfig.value?.signUpsOff === true)
const signUpUrl = computed(() => authConfig.value?.signUpUrl)
const signUpTitle = computed(() => (signUpsOff.value ? 'Sign-ups are closed' : 'Create your account'))
// The sign-up page then offers nothing, but to who comes with a region chosen,
// as someone invited does.
const signUpShut = computed(() => props.signUp && signUpsOff.value && !signUpRegion.value)
const noNewAccounts = computed(() => (props.signUp ? signUpsOff.value : !props.admin && route.query.error === SIGN_UPS_OFF))
// Going on may make an account: on the sign-up page, and where the server has no
// regions, whose sign-in page makes one too.
const mayCreate = computed(() => !props.admin && anyProvider.value && (props.signUp || (!regions.value.current && !signUpsOff.value)))
const pickedRegion = ref('')
const regionError = ref('')
// Why the desktop app could not move to another region, as its shell says.
const moveError = ref('')
watch(pickedRegion, () => { regionError.value = '' })
const noAccount = computed(() => !props.admin && !props.signUp && !!regions.value.current && route.query.error === NO_ACCOUNT_IN_REGION)
// Another region this browser was last signed in to, offered at sign-in.
const elsewhere = computed(() => {
  if (props.admin || props.signUp) return undefined
  // Read against every region: a hint naming this one offers no other.
  const last = lastRegion(regions.value.all)
  return regions.value.others.find((r) => r.id === last)
})

// The page of another region that is this one here.
const otherPage = (region) => (props.signUp ? `/signup?region=${region.id}` : '/login')
// The other of the two pages, keeping where the person is going after it.
const pageLink = (path) => ({ path, query: redirect.value ? { redirect_url: redirect.value } : {} })
// Straight to the providers, as the region is the one the person just tried.
const signUpHere = computed(() => {
  const to = pageLink('/signup')
  return { ...to, query: { ...to.query, region: regions.value.current.id } }
})

function continueInRegion() {
  const picked = regions.value.all.find((r) => r.id === pickedRegion.value)
  if (!picked) regionError.value = 'Choose a region to continue.'
  else if (!props.signUp) {
    const { chooseRegion, ...query } = route.query
    if (picked === regions.value.current) router.push({ path: '/login', query })
    else goToRegion(picked, '/login')
  } else if (picked === regions.value.current) router.push({ path: '/signup', query: { ...route.query, region: picked.id } })
  else goToRegion(picked, `/signup?region=${picked.id}`)
}

// The page to open once the desktop app has moved to another region's
// address; the move reloads the window at its start page.
const PENDING_PAGE = 'agentrq:region-page'

// Opens another region's page: in the browser, at its address; in the desktop
// app, by moving the profile there, which the shell may refuse.
async function goToRegion(region, path) {
  if (!desktop) return window.location.assign(`${region.appUrl}${path}`)
  sessionStorage.setItem(PENDING_PAGE, path)
  let refused
  try {
    const result = await window.agentrq.connection.save(region.appUrl)
    refused = result?.ok ? '' : result?.reason || `Could not open ${region.name}.`
  } catch (err) {
    refused = String(err?.message ?? err)
  }
  if (!refused) return
  sessionStorage.removeItem(PENDING_PAGE)
  moveError.value = refused
}

// A link to another region's page, followed as goToRegion does.
function openRegion(event, region, path) {
  if (!desktop) return
  event.preventDefault()
  goToRegion(region, path)
}

// Where a move to this region was going, from the page that moved here.
function pendingPage() {
  const path = desktop ? sessionStorage.getItem(PENDING_PAGE) : null
  if (!path) return
  sessionStorage.removeItem(PENDING_PAGE)
  if (/^\/(login|signup)(\?|$)/.test(path)) router.replace(path)
}
pendingPage()

// Choosing, Change and the other page each replace the control that had the
// focus. Not on arrival, where a focused radio would look like a chosen one.
const step = useTemplateRef('step')
watch(() => route.fullPath, async () => {
  await nextTick()
  // One selector at a time: a list would take whichever comes first in the page.
  const at = (selector) => step.value?.querySelector(selector)
  ;(at('input:checked') ?? at('input') ?? at('a[href*="/auth/"]'))?.focus()
})

// A server that is restarting is asked again until it answers.
const { read: whenBack, waiting } = useServerWait()

// An admin signs in all the same.
const plainFetch = (input, init) => fetch(input, init)
const watchedFetch = props.admin ? plainFetch : watchForMaintenance(plainFetch)

async function fetchAuthConfig() {
  const res = await watchedFetch(`${API_BASE_URL}/auth/config`)
  const away = { status: res.status }
  if (serverIsAway(away)) throw Object.assign(new Error('the server is away'), away)
  // An error's body is no config: read as one, it offers a Google button.
  if (!res.ok) throw new Error(`the sign-in config answered ${res.status}`)
  return res.json()
}

const rootToken = ref('')
const loggingIn = ref(false)
const errorMsg = ref('')

onMounted(async () => {
  if (props.admin) {
    // Unread, the root access token still signs in.
    const signIn = await fetchAdminSignIn().catch(() => null)
    adminOidc.value = signIn?.oidc
    rootClosed.value = signIn?.closed === true
  }
  try {
    // The admin pages' token form needs nothing from here, so it never waits.
    const data = await (props.admin ? fetchAuthConfig() : whenBack(fetchAuthConfig))
    authConfig.value = data
    if (data && typeof data.rootLoginEnabled === 'boolean') {
      rootLoginEnabled.value = data.rootLoginEnabled
    }
    if (!props.admin) rootClosed.value = data?.rootLoginClosed === true
    if (data && typeof data.githubLoginEnabled === 'boolean') {
      githubLoginEnabled.value = data.githubLoginEnabled
    }
    if (data && typeof data.googleLoginEnabled === 'boolean') {
      googleLoginEnabled.value = data.googleLoginEnabled
    }
    if (data && Array.isArray(data.oauth2Providers)) {
      oauth2Providers.value = data.oauth2Providers
    }
    if (data && Array.isArray(data.allowedRedirectDomains)) {
      allowedRedirectDomains.value = data.allowedRedirectDomains
    }
    if (desktop) pinned.value = Boolean((await window.agentrq.connection.get().catch(() => null))?.locked)
    read.value = readRegions(data)
    const hint = [route.query.region, lastRegion(regions.value.all)].find((id) => regions.value.all.some((r) => r.id === id))
    pickedRegion.value = hint ?? ''
  } catch (err) {
    console.warn('Failed to fetch auth config:', err)
    // Unread, offer what every server takes.
    if (!props.admin) rootLoginEnabled.value = true
  } finally {
    loadingConfig.value = false
  }
})

async function submitAdminLogin() {
  loggingIn.value = true
  errorMsg.value = ''
  try {
    await adminLogin(rootToken.value.trim())
    router.push('/admin/hooks')
  } catch (err) {
    errorMsg.value = err.message
  } finally {
    loggingIn.value = false
  }
}

const submitRootLogin = async () => {
  // A pasted space would use up the one try the server gives.
  const token = rootToken.value.trim()
  if (!token) return
  loggingIn.value = true
  errorMsg.value = ''

  try {
    const res = await watchedFetch(`${API_BASE_URL}/auth/root/login`, {
      method: 'POST',
      // X-Requested-With: no other site's page can send it (fromAnotherSite in api.go).
      headers: { 'Content-Type': 'application/json', 'X-Requested-With': 'fetch' },
      body: JSON.stringify({ rootToken: token })
    })

    if (res.ok) {
      localStorage.setItem('request_fullscreen', 'true')
      if (redirect.value) window.location.assign(redirect.value)
      else router.push('/')
    } else if (res.status === 429) {
      errorMsg.value = tooManyAttempts(res)
    } else {
      const data = await res.json()
      errorMsg.value = data.error || 'Invalid Token'
    }
  } catch (err) {
    errorMsg.value = 'Connection Error'
  } finally {
    loggingIn.value = false
  }
}
</script>

<style scoped>
.login-art {
  background-image: linear-gradient(#ffffff0d 1px, transparent 1px), linear-gradient(90deg, #ffffff0d 1px, transparent 1px);
  background-size: 32px 32px;
}
</style>

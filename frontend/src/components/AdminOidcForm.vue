<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <form novalidate data-test="oidc-form" :class="FORM_CARD" @submit.prevent="save">
    <div class="p-4 sm:p-5 flex flex-col gap-5">
      <div class="flex items-start justify-between gap-4">
        <div class="min-w-0">
          <p id="oidc-enabled" :class="LABEL">Sign in with OIDC</p>
          <p :class="HELP" class="mt-1">
            Lets the admins on the Admin Users tab sign in with your identity provider. The root access token always works for the superadmin.
          </p>
        </div>
        <ToggleSwitch data-test="oidc-enabled" v-model="draft.enabled" :disabled="off" aria-labelledby="oidc-enabled" />
      </div>

      <template v-if="draft.enabled">
        <div>
          <p :class="LABEL" class="mb-1.5">Callback URL</p>
          <div class="flex flex-col gap-2">
            <CopyField v-for="url in provider.callbackUrls" :key="url" :value="url" label="Callback URL" copy-label="Copy the callback URL" input-test="oidc-callback" />
          </div>
          <p :class="HELP" class="mt-1.5">Register this address with the provider first.</p>
        </div>

        <div class="grid gap-5 lg:grid-cols-2">
          <FormField v-for="f in FIELDS" :key="f.key" :label="f.label" :description="describe(f)" :required="f.key !== 'scopes'">
            <template #default="field">
              <input :id="field.id" v-model="draft[f.key]" :data-test="`oidc-${f.key}`" :type="f.secret ? 'password' : 'text'" :disabled="off"
                :placeholder="f.secret && keepsSecret ? SECRET_MASK : f.placeholder" :aria-describedby="field.describedBy"
                v-bind="noAutofill(f.secret)" spellcheck="false" :class="FIELD" />
            </template>
          </FormField>

          <div>
            <p :class="LABEL" class="mb-1.5">Icon</p>
            <div class="flex items-center gap-2">
              <img v-if="draft.icon" :src="draft.icon" alt="" data-test="oidc-icon" width="20" height="20"
                class="size-[42px] shrink-0 rounded-lg border border-gray-200 dark:border-zinc-700 bg-white dark:bg-zinc-950 object-contain p-2.5" />
              <template v-if="!readonly">
                <label :class="[SECONDARY_BUTTON, 'cursor-pointer has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-gray-900/20 dark:has-[:focus-visible]:ring-white/25']">
                  {{ draft.icon ? 'Replace' : 'Upload' }}
                  <input type="file" data-test="oidc-icon-file" class="sr-only" accept="image/png,image/jpeg,image/gif,image/webp" aria-label="Upload the icon" :disabled="busy" @change="pickIcon" />
                </label>
                <button v-if="draft.icon" type="button" data-test="oidc-icon-remove" :disabled="busy" :class="CANCEL_BUTTON" @click="draft.icon = ''">Remove</button>
              </template>
            </div>
            <p :class="HELP" class="mt-1.5">Shown on the sign-in button. Cropped square; at most 2 MB.</p>
          </div>
        </div>
      </template>
      <FieldError v-if="error" data-test="oidc-error" :message="error" />
    </div>

    <div v-if="!readonly" :class="ACTIONS">
      <button type="button" data-test="oidc-cancel" :disabled="busy || !dirty" :class="CANCEL_BUTTON" @click="reset">Cancel</button>
      <button type="submit" data-test="oidc-save" :disabled="busy || !dirty" :class="PRIMARY_BUTTON">{{ busy ? 'Saving…' : 'Save' }}</button>
    </div>
  </form>
</template>

<script setup>
/**
 * The one OIDC provider admins sign in with. The server reads the provider's
 * endpoints from its issuer as it saves, so a wrong issuer is refused here.
 */
import { computed, ref } from 'vue'
import CopyField from './CopyField.vue'
import FieldError from './FieldError.vue'
import FormField from './FormField.vue'
import ToggleSwitch from './ToggleSwitch.vue'
import { updateAdminOidc } from '../api'
import { ACTIONS, CANCEL_BUTTON, FIELD, FORM_CARD, HELP, LABEL, PRIMARY_BUTTON, SECONDARY_BUTTON } from '../utils/formStyles'
import { noAutofill, SECRET_MASK } from '../utils/secretFields'

const props = defineProps({
  // The provider as stored, from fetchAdminOidc.
  provider: { type: Object, required: true },
  readonly: Boolean,
})
const emit = defineEmits(['saved', 'signed-out'])

const FIELDS = [
  { key: 'name', label: 'Name', placeholder: 'Okta', help: 'The button reads "Continue with" this name.' },
  { key: 'issuer', label: 'Issuer URL', placeholder: 'https://id.example.com', help: 'Must publish a discovery document, and confirm that each email is verified. Microsoft Entra ID does not confirm it, so it does not work here.' },
  { key: 'clientId', label: 'Client ID', placeholder: '' },
  { key: 'clientSecret', label: 'Client secret', placeholder: '', secret: true, help: 'Stored encrypted, and never shown again.' },
  { key: 'scopes', label: 'Scopes', placeholder: 'openid email profile', help: 'Separated by spaces. openid and email are needed.' },
]

const stored = () => ({
  enabled: props.provider.enabled, name: props.provider.name, issuer: props.provider.issuer, clientId: props.provider.clientId,
  clientSecret: '', scopes: props.provider.scopes, icon: props.provider.icon,
})
const draft = ref(stored())
const busy = ref(false)
const error = ref('')
const off = computed(() => props.readonly || busy.value)
// The stored secret is only for the provider it was entered with.
const keepsSecret = computed(() => props.provider.hasClientSecret && draft.value.issuer.trim() === props.provider.issuer && draft.value.clientId.trim() === props.provider.clientId)
const describe = (f) => {
  if (!f.secret || !props.provider.hasClientSecret) return f.help
  return keepsSecret.value ? 'Leave empty to keep the stored one.' : 'Another issuer or client ID needs its own secret.'
}
const dirty = computed(() => JSON.stringify(draft.value) !== JSON.stringify(stored()))

function reset() {
  draft.value = stored()
  error.value = ''
}

function pickIcon(e) {
  const file = e.target.files?.[0]
  if (!file) return
  const reader = new FileReader()
  reader.onload = () => { draft.value.icon = reader.result }
  reader.readAsDataURL(file)
  e.target.value = ''
}

async function save() {
  busy.value = true
  error.value = ''
  try {
    const next = await updateAdminOidc(draft.value)
    if (!next) return emit('signed-out')
    // The parent hands the saved provider back, which the draft starts from.
    emit('saved', next)
    draft.value = { ...draft.value, ...next, clientSecret: '' }
    delete draft.value.hasClientSecret
    delete draft.value.callbackUrls
  } catch (err) {
    error.value = err.message
  } finally {
    busy.value = false
  }
}
</script>

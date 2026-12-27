<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <SettingsPanel data-test="oidc-form" title="Sign-in provider" help="One OpenID Connect provider for all admins. A change takes effect at once." @submit="save">
    <SettingRow :id="fieldId('enabled')" label="Sign in with a provider" help="The admins on the People tab sign in with it. The root access token always works for the superadmin." beside>
      <template #default="f">
        <div class="self-start min-h-[42px] pointer-coarse:min-h-11 flex items-center">
          <ToggleSwitch :id="f.id" v-model="draft.enabled" data-test="oidc-enabled" :disabled="off" :aria-describedby="f.describedBy" />
        </div>
      </template>
    </SettingRow>

    <template v-if="draft.enabled">
      <SettingRow label="Callback URL" help="Register this address with the provider first.">
        <template #default="f">
          <div :id="f.id" class="flex flex-col gap-2 max-w-md">
            <CopyField v-for="url in provider.callbackUrls" :key="url" wrap :value="url" label="Callback URL" copy-label="Copy the callback URL" input-test="oidc-callback" />
          </div>
        </template>
      </SettingRow>

      <SettingRow v-for="s in FIELDS" :id="fieldId(s.key)" :key="s.key" :label="s.label" :help="s.key === 'clientSecret' ? secretHelp : s.help" :more="s.more" :error="errors[s.key]">
        <template #default="f">
          <div class="relative max-w-md">
            <input :id="f.id" v-model="draft[s.key]" :data-test="`oidc-${s.key}`" :type="s.key === 'clientSecret' && !revealed ? 'password' : 'text'" :disabled="off"
              :placeholder="s.key === 'clientSecret' && keepsSecret ? 'Set. Type a new value to replace it' : s.placeholder" :aria-describedby="f.describedBy" :aria-invalid="f.invalid || undefined"
              v-bind="noAutofill(s.key === 'clientSecret' && !revealed)" spellcheck="false" :class="[fieldClass(f.invalid), s.key === 'clientSecret' && 'pr-10']" class="placeholder:text-quiet!" @input="delete errors[s.key]" />
            <!-- Only for what is being typed: the stored one is never sent here. -->
            <SecretRevealButton v-if="s.key === 'clientSecret' && draft.clientSecret" data-test="oidc-reveal" class="inset-y-0" :revealed="revealed" label="client secret" @toggle="revealed = !revealed" />
          </div>
        </template>
      </SettingRow>

      <SettingRow :id="fieldId('icon')" label="Icon" help="Shown on the sign-in button. Cropped square; at most 2 MB." :error="errors.icon">
        <template #default="f">
          <div class="flex flex-wrap items-center gap-2 min-h-[42px]">
            <img v-if="draft.icon" :src="draft.icon" alt="" data-test="oidc-icon" width="20" height="20" class="size-9 shrink-0 object-contain p-2" />
            <template v-if="!readonly">
              <label :class="SECONDARY_BUTTON" class="cursor-pointer has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-gray-900/20 dark:has-[:focus-visible]:ring-white/25">
                {{ draft.icon ? 'Replace' : 'Upload' }}
                <input :id="f.id" type="file" data-test="oidc-icon-file" class="sr-only" accept="image/png,image/jpeg,image/gif,image/webp" aria-label="Upload the icon" :aria-describedby="f.describedBy" :disabled="busy" @change="pickIcon" />
              </label>
              <button v-if="draft.icon" type="button" data-test="oidc-icon-remove" aria-label="Remove the icon" :disabled="busy" :class="QUIET_DANGER_BUTTON" @click="setIcon('')">Remove</button>
            </template>
          </div>
        </template>
      </SettingRow>
    </template>

    <template v-if="!readonly" #actions>
      <WrongFields :fields="wrongFields" />
      <p v-if="error" role="alert" data-test="oidc-error" :class="[ERROR, ACTIONS_MESSAGE]">{{ error }}</p>
      <button type="button" data-test="oidc-cancel" :disabled="busy || !dirty" :class="CANCEL_BUTTON" @click="reset">Cancel</button>
      <button type="submit" data-test="oidc-save" :disabled="busy || !dirty" :class="PRIMARY_BUTTON">{{ busy ? 'Saving…' : 'Save' }}</button>
    </template>
  </SettingsPanel>
</template>

<script setup>
/**
 * The one OIDC provider admins sign in with. The server reads the provider's
 * endpoints from its issuer as it saves, so a wrong issuer is refused here.
 */
import { computed, nextTick, ref, watch } from 'vue'
import CopyField from './CopyField.vue'
import SecretRevealButton from './SecretRevealButton.vue'
import SettingRow from './SettingRow.vue'
import SettingsPanel from './SettingsPanel.vue'
import ToggleSwitch from './ToggleSwitch.vue'
import WrongFields from './WrongFields.vue'
import { updateAdminOidc } from '../api'
import { settingWords } from '../utils/settingName'
import { ACTIONS_MESSAGE } from '../utils/adminRegions'
import { goToField } from '../utils/forms'
import { CANCEL_BUTTON, ERROR, fieldClass, PRIMARY_BUTTON, QUIET_DANGER_BUTTON, SECONDARY_BUTTON } from '../utils/formStyles'
import { noAutofill } from '../utils/secretFields'

const props = defineProps({
  // The provider as stored, from fetchAdminOidc.
  provider: { type: Object, required: true },
  readonly: Boolean,
})
const emit = defineEmits(['saved', 'signed-out'])

const FIELDS = [
  { key: 'name', label: 'Name', placeholder: 'Okta', help: 'The button reads "Continue with" this name.' },
  { key: 'issuer', label: 'Issuer URL', placeholder: 'https://id.example.com', help: 'It must confirm that each email is verified.', more: 'It must publish a discovery document. Microsoft Entra ID does not confirm emails, so it does not work here.' },
  { key: 'clientId', label: 'Client ID', placeholder: '' },
  { key: 'clientSecret', label: 'Client secret', placeholder: '' },
  { key: 'scopes', label: 'Scopes', placeholder: 'openid email profile', help: 'Separated by spaces. openid and email are needed.' },
]

const stored = ({ enabled, name, issuer, clientId, scopes, icon } = props.provider) => ({ enabled, name, issuer, clientId, clientSecret: '', scopes, icon })
const draft = ref(stored())
const busy = ref(false)
// What is wrong, by the setting it is about; error is what is about none.
const errors = ref({})
const error = ref('')
const revealed = ref(false)
const off = computed(() => props.readonly || busy.value)
// The stored secret is only for the provider it was entered with.
const keepsSecret = computed(() => props.provider.hasClientSecret && draft.value.issuer.trim() === props.provider.issuer && draft.value.clientId.trim() === props.provider.clientId)
const secretHelp = computed(() => {
  if (!props.provider.hasClientSecret) return 'Stored encrypted, and never shown again.'
  return keepsSecret.value ? 'Belongs to the issuer and client ID above.' : 'Another issuer or client ID needs its own secret.'
})
const fieldId = (key) => `oidc-input-${key}`
// Turned off, the provider shows no fields to go to.
const wrongFields = computed(() => !draft.value.enabled ? [] : [...FIELDS, { key: 'icon', label: 'Icon' }].filter((f) => errors.value[f.key]).map((f) => ({ id: fieldId(f.key), label: f.label })))

/** The settings a provider cannot do without that are empty. */
function missing() {
  if (!draft.value.enabled) return {}
  const needed = FIELDS.filter((f) => f.key !== 'scopes' && !(f.key === 'clientSecret' && keepsSecret.value))
  return Object.fromEntries(needed.filter((f) => !draft.value[f.key].trim()).map((f) => [f.key, `Type the ${settingWords(f.key)}.`]))
}

// How the server begins a refusal, and the setting it is about.
const ABOUT = [[/^the issuer/i, 'issuer'], [/^the scopes/i, 'scopes'], [/^the icon/i, 'icon']]

/** Says a refusal at the setting it is about, or beside Save. */
function refuse(message) {
  const [, key] = ABOUT.find(([start]) => start.test(message)) ?? []
  // Turned off, the provider shows no fields to say it at.
  if (key && draft.value.enabled) errors.value = { [key]: `${message.charAt(0).toUpperCase()}${message.slice(1)}` }
  else error.value = message
}

/** Goes to the first field to check, once it can be typed in. */
async function goToFirst() {
  await nextTick()
  if (wrongFields.value.length) goToField(wrongFields.value[0].id)
}
// Typed back as stored, the provider asks for no secret any more.
watch(keepsSecret, (kept) => { if (kept) delete errors.value.clientSecret })
// The next secret typed in an emptied field is hidden again.
watch(() => draft.value.clientSecret, (secret) => { if (!secret) revealed.value = false })
const dirty = computed(() => JSON.stringify(draft.value) !== JSON.stringify(stored()))

function reset() {
  draft.value = stored()
  errors.value = {}
  error.value = ''
}

function setIcon(icon) {
  draft.value.icon = icon
  delete errors.value.icon
}

function pickIcon(e) {
  const file = e.target.files?.[0]
  if (!file) return
  const reader = new FileReader()
  reader.onload = () => setIcon(reader.result)
  reader.readAsDataURL(file)
  e.target.value = ''
}

async function save() {
  error.value = ''
  errors.value = missing()
  if (wrongFields.value.length) return goToFirst()
  busy.value = true
  try {
    const next = await updateAdminOidc(draft.value)
    if (!next) return emit('signed-out')
    // The parent hands the saved provider back, which the draft starts from.
    emit('saved', next)
    draft.value = { ...draft.value, ...next, clientSecret: '' }
    delete draft.value.hasClientSecret
    delete draft.value.callbackUrls
  } catch (err) {
    refuse(err.message)
  } finally {
    busy.value = false
  }
  return goToFirst()
}
</script>

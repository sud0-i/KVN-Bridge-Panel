<script setup>
import { onBeforeUnmount, onMounted, ref } from 'vue'
import Sheet from './Sheet.vue'
import { t } from '../i18n'
import { apiCall, fmtDateTime, nodeName, readError, users } from '../store'

const props = defineProps({ node: { type: Object, required: true } })
defineEmits(['close'])

const report = ref(null)
const busy = ref(false)
const error = ref('')
const copied = ref(false)
const egress = ref(null)
const egressBusy = ref(false)
const egressError = ref('')
const requests = new AbortController()
const profile = ref('')
const probeUser = ref('')
const probeResult = ref(null)
const probeBusy = ref(false)

async function refresh() {
  busy.value = true
  error.value = ''
  copied.value = false
  try {
    const response = await apiCall('api/nodes/' + encodeURIComponent(props.node.IP) + '/diagnostics', { signal: requests.signal })
    if (!response.ok) throw new Error(await readError(response))
    report.value = await response.json()
    const profiles = report.value.probe_profiles || []
    if (!profiles.includes(profile.value)) profile.value = profiles[0] || ''
  } catch (e) {
    if (!requests.signal.aborted) error.value = e.message
  } finally {
    busy.value = false
  }
}

function journalError(value) {
  return value === 'ssh_key' ? t('diag.noKey') : value
}

function checkResult(check) {
  const key = 'diag.' + check.result
  const label = t(key)
  return label === key ? check.result : label
}

async function checkEgress() {
  egressBusy.value = true
  egress.value = null
  egressError.value = ''
  copied.value = false
  try {
    const response = await apiCall('api/nodes/' + encodeURIComponent(props.node.IP) + '/diagnostics/egress', {
      method: 'POST', signal: requests.signal,
    })
    if (!response.ok) throw new Error(await readError(response))
    const result = await response.json()
    if (result?.error) {
      egressError.value = result.error === 'ssh_key' ? t('diag.egressNoKey') : result.error
    } else if (Array.isArray(result?.checks)) {
      egress.value = result.checks
    } else {
      egressError.value = t('invalidResponse')
    }
  } catch (e) {
    if (!requests.signal.aborted) egressError.value = e.message
  } finally {
    egressBusy.value = false
  }
}

async function checkProfile() {
  probeBusy.value = true
  probeResult.value = null
  try {
    const response = await apiCall('api/nodes/' + encodeURIComponent(props.node.IP) + '/diagnostics/profile', {
      method: 'POST', signal: requests.signal,
      body: JSON.stringify({ user_id: probeUser.value, profile: profile.value }),
    })
    if (!response.ok) throw new Error(await readError(response))
    const result = await response.json()
    probeResult.value = result?.error ? { error: checkResult({ result: result.error }) } : result
    if (!probeResult.value?.ip && !probeResult.value?.error) probeResult.value = { error: t('invalidResponse') }
  } catch (e) {
    if (!requests.signal.aborted) probeResult.value = { error: e.message }
  } finally {
    probeBusy.value = false
  }
}

async function copyReport() {
  const r = report.value
  const lines = [
    nodeName(props.node) + ' · ' + fmtDateTime(r.at),
    ...[...r.checks, ...(egress.value || [])].map(c => (c.ok ? '✓ ' : '× ') + t('diag.' + c.name) + ' · ' + checkResult(c)),
    egressError.value,
    ...[r.config_error, r.update_error, r.warp_error, r.sni_error, journalError(r.journal_error)].filter(Boolean),
    ...r.events.map(e => fmtDateTime(e.at) + ' · ' + e.service + ' · ' + e.message),
  ]
  try {
    await navigator.clipboard.writeText(lines.filter(Boolean).join('\n'))
    copied.value = true
  } catch {
    window.prompt(t('diag.copy'), lines.filter(Boolean).join('\n'))
  }
}

onMounted(refresh)
onBeforeUnmount(() => requests.abort())
</script>

<template>
  <Sheet :title="t('diag.title') + ' · ' + nodeName(node)" @close="$emit('close')">
    <p v-if="busy" role="status" class="text-sm text-mute">{{ t('loading') }}</p>
    <p v-if="error" role="alert" class="text-sm text-err">{{ error }}</p>
    <template v-if="report">
      <p class="hint">{{ t('diag.hint') }} · {{ fmtDateTime(report.at) }}</p>
      <dl class="grid gap-2 text-sm">
        <div v-for="c in report.checks" :key="c.name" class="flex flex-wrap justify-between gap-x-3 border-b border-line pb-2">
          <dt>{{ t('diag.' + c.name) }}</dt>
          <dd :class="[c.ok ? 'text-ok' : 'text-err', 'break-all']">{{ c.result }}</dd>
        </div>
      </dl>
      <form v-if="report.probe_profiles?.length" class="grid gap-2" @submit.prevent="checkProfile">
        <h3 class="label">{{ t('diag.profileTitle') }}</h3>
        <p class="hint">{{ t('diag.profileHint') }}</p>
        <label class="grid gap-1">
          <span class="hint">{{ t('diag.profile') }}</span>
          <select v-model="profile" class="input" :disabled="probeBusy" @change="probeResult = null">
            <option v-for="name in report.probe_profiles" :key="name" :value="name">{{ t('diag.profile_' + name) }}</option>
          </select>
        </label>
        <label class="grid gap-1">
          <span class="hint">{{ t('diag.probeUser') }}</span>
          <select v-model="probeUser" class="input" :disabled="probeBusy" @change="probeResult = null">
            <option disabled value="">{{ t('diag.probeSelectUser') }}</option>
            <option v-for="user in users.filter(u => u.Status === 'active')" :key="user.ID" :value="user.ID">{{ user.Name }}</option>
          </select>
        </label>
        <button type="submit" class="btn btn-secondary justify-self-start" :disabled="probeBusy || !probeUser || !profile">
          {{ t(probeBusy ? 'loading' : 'diag.profileCheck') }}
        </button>
        <p v-if="probeResult?.error" role="alert" class="text-sm text-err">{{ probeResult.error }}</p>
        <p v-else-if="probeResult?.ip" role="status" class="text-sm text-ok">{{ t('diag.profileSuccess', { ip: probeResult.ip, ms: probeResult.elapsed_ms }) }}</p>
      </form>
      <h3 class="label">{{ t('diag.egressTitle') }}</h3>
      <p class="hint">{{ t('diag.egressHint') }}</p>
      <button type="button" class="btn btn-secondary self-start" :disabled="egressBusy" @click="checkEgress">
        {{ t(egressBusy ? 'loading' : 'diag.egressCheck') }}
      </button>
      <p v-if="egressError" role="alert" class="text-sm text-err">{{ egressError }}</p>
      <dl v-if="egress" aria-live="polite" class="grid gap-2 text-sm">
        <div v-for="c in egress" :key="c.name" class="flex flex-wrap justify-between gap-x-3 border-b border-line pb-2">
          <dt>{{ t('diag.' + c.name) }}</dt>
          <dd :class="[c.ok ? 'text-ok' : 'text-err', 'break-all']">{{ checkResult(c) }}</dd>
        </div>
      </dl>
      <div v-for="field in ['config_error', 'update_error', 'warp_error', 'sni_error']" :key="field">
        <p v-if="report[field]" class="break-words text-sm text-err">{{ t('diag.' + field) }} · {{ report[field] }}</p>
      </div>
      <h3 class="label">{{ t('diag.journal') }}</h3>
      <p v-if="report.journal_error" class="hint">{{ journalError(report.journal_error) }}</p>
      <p v-else-if="!report.events.length" class="hint">{{ t('diag.empty') }}</p>
      <ol v-else class="grid gap-2">
        <li v-for="(e, i) in report.events" :key="i" class="border-b border-line pb-2">
          <div class="hint">{{ fmtDateTime(e.at) }} · {{ e.service }}</div>
          <p class="whitespace-pre-wrap break-words text-sm">{{ e.message }}</p>
        </li>
      </ol>
    </template>
    <template #footer>
      <button v-if="report" type="button" class="btn btn-secondary" @click="copyReport">{{ t(copied ? 'diag.copied' : 'diag.copy') }}</button>
      <button type="button" class="btn btn-primary" :disabled="busy" @click="refresh">{{ t('diag.refresh') }}</button>
    </template>
  </Sheet>
</template>

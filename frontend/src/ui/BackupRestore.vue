<script setup>
import { computed, onBeforeUnmount, ref } from 'vue'
import Icon from './Icon.vue'
import { t } from '../i18n'
import { downloadBackup, loadAll, nodes, previewBackup, restoreBackup } from '../store'

const file = ref(null)
const plan = ref(null)
const result = ref(null)
const busy = ref('')
const error = ref('')
let inspection

const syncStatus = computed(() => Object.entries(result.value?.nodes || {}).map(([ip, baseline]) => {
  const node = nodes.value.find(n => n.IP === ip)
  const seen = Date.parse(node?.LastSeen)
  const synced = seen > Date.parse(baseline) && seen >= Date.parse(result.value.restored_at)
  return { ip, synced, configError: synced ? node.ConfigError : '' }
}))

function chooseFile(event) {
  file.value = event.target.files[0] || null
  plan.value = null
  result.value = null
  error.value = ''
}

async function inspect() {
  if (!file.value || busy.value) return
  inspection = new AbortController()
  busy.value = 'preview'
  error.value = ''
  plan.value = null
  result.value = null
  try {
    plan.value = await previewBackup(file.value, inspection.signal)
  } catch (e) {
    if (!inspection.signal.aborted) error.value = e.message
  } finally {
    busy.value = ''
  }
}

async function apply() {
  if (!file.value || !plan.value || busy.value || !window.confirm(t('st.restoreConfirm'))) return
  busy.value = 'restore'
  error.value = ''
  try {
    result.value = await restoreBackup(file.value)
    plan.value = null
    loadAll(true)
  } catch (e) {
    error.value = e.message
  } finally {
    busy.value = ''
  }
}

onBeforeUnmount(() => inspection?.abort())
</script>

<template>
  <section class="card">
    <div class="grid gap-1">
      <h2 class="h2">{{ t('backup') }}</h2>
      <p class="text-[13px] text-mute">{{ t('backupHint') }}</p>
    </div>
    <button type="button" class="btn self-start" @click="downloadBackup"><Icon name="download" :size="16" />{{ t('st.download') }}</button>
    <form class="grid gap-3 border-t border-line pt-4" @submit.prevent="inspect">
      <label for="restore-backup" class="label">{{ t('st.restore') }}</label>
      <input id="restore-backup" class="input" type="file" accept=".sqlite,.sqlite3,.db" :disabled="!!busy" @change="chooseFile">
      <button type="submit" class="btn justify-self-start" :disabled="!!busy || !file">{{ t(busy === 'preview' ? 'loading' : 'st.restorePreview') }}</button>
      <p v-if="error" class="text-sm text-err" role="alert">{{ error }}</p>
      <template v-if="plan">
        <p class="text-sm" role="status">{{ t('st.restoreSummary', { users: plan.users, nodes: plan.nodes.length }) }}</p>
        <p v-if="!plan.has_current_bridge" class="hint">{{ t('st.restoreNoLocal') }}</p>
        <p v-if="plan.removed_local_ips.length" class="hint">{{ t('st.restoreReplaced', { ips: plan.removed_local_ips.join(', ') }) }}</p>
        <ul v-if="plan.nodes.length" class="grid gap-2 text-sm">
          <li v-for="node in plan.nodes" :key="node.ip" class="border-b border-line pb-2">
            <p class="break-words">{{ node.name || node.ip }} <span v-if="node.name" class="hint">· {{ node.ip }}</span></p>
            <p v-if="node.domain" class="hint break-all">{{ node.domain }}</p>
            <p v-if="node.previous_domain" class="hint break-all">{{ t('st.restorePreviousDomain', { domain: node.previous_domain }) }}</p>
            <p v-if="node.kept_local" class="hint">{{ t('st.restoreKeepsLocal') }}</p>
            <p v-else-if="node.local" class="hint">{{ t('st.restoreLocal') }}</p>
            <p v-if="node.rebind" class="text-warn">{{ t('st.restoreCheckBinding') }}</p>
          </li>
        </ul>
        <button type="button" class="btn btn-primary justify-self-start" :disabled="!!busy" @click="apply">
          {{ t(busy === 'restore' ? 'st.restoring' : 'st.restoreAction') }}
        </button>
      </template>
      <template v-if="result">
        <p class="text-sm text-ok" role="status">{{ t('st.restoreDone', { file: result.previous_backup }) }}</p>
        <ul v-if="syncStatus.length" class="grid gap-1 text-sm">
          <li v-for="node in syncStatus" :key="node.ip">
            {{ node.ip }} · {{ t(node.synced ? 'st.restoreSynced' : 'st.restoreWaiting') }}
            <p v-if="node.configError" class="text-err break-words">{{ node.configError }}</p>
          </li>
        </ul>
      </template>
    </form>
  </section>
</template>

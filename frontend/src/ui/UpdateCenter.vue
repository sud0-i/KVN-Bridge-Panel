<script setup>
import { ref } from 'vue'
import NodeDiagnostics from './NodeDiagnostics.vue'
import Sheet from './Sheet.vue'
import { t } from '../i18n'
import { agentSHA, fetchLatestXray, fetchNodes, latestXray, latestXrayError, nodeName, nodes, nodesError, saveNodeXrayTarget } from '../store'

defineEmits(['close'])
const selected = ref('')
const version = ref('')
const saving = ref(false)
const refreshing = ref(false)
const error = ref('')
const message = ref('')
const diagnostics = ref(null)

function choose(node) {
  selected.value = node.IP
  version.value = node.XrayTarget || latestXray.value || node.EffectiveXrayVersion || ''
  error.value = ''
  message.value = ''
}

function xrayStatus(node) {
  if (!node.IsOnline) return 'offline'
  if (/(^|; )xray: /i.test(node.UpdateError || '')) return 'failed'
  if (!node.EffectiveXrayVersion) return 'unmanaged'
  if (!node.XrayVersion) return 'pending'
  return node.XrayVersion === node.EffectiveXrayVersion ? 'confirmed' : 'pending'
}

async function setTarget(node, target) {
  if (saving.value) return
  const prompt = target ? t('updatesCenter.confirm', { node: nodeName(node), version: target }) : t('updatesCenter.confirmClear')
  if (!window.confirm(prompt)) return
  saving.value = true
  error.value = ''
  message.value = ''
  try {
    await saveNodeXrayTarget(node, target)
    message.value = t('updatesCenter.saved')
    selected.value = ''
  } catch (e) {
    error.value = e.message
  } finally {
    saving.value = false
  }
}

async function refresh() {
  refreshing.value = true
  try {
    await Promise.all([fetchNodes(), fetchLatestXray()])
  } finally {
    refreshing.value = false
  }
}
</script>

<template>
  <Sheet :title="t('updatesCenter.title')" wide @close="$emit('close')">
    <div class="flex flex-wrap items-center gap-2">
      <button type="button" class="btn" :disabled="refreshing" @click="refresh">{{ t(refreshing ? 'loading' : 'updatesCenter.refresh') }}</button>
      <span v-if="latestXray" class="hint">{{ t('updatesCenter.latest', { version: latestXray }) }}</span>
    </div>
    <p v-if="latestXrayError" class="text-sm text-err" role="alert">{{ latestXrayError }}</p>
    <p v-if="nodesError" class="text-sm text-err" role="alert">{{ nodesError }}</p>
    <p v-if="error" class="text-sm text-err" role="alert">{{ error }}</p>
    <p v-if="message" class="text-sm text-ok" role="status">{{ message }}</p>
    <p v-if="!nodes.length" class="hint">{{ t('updatesCenter.empty') }}</p>
    <ul class="grid gap-3">
      <li v-for="node in nodes" :key="node.IP" class="grid gap-2 rounded-lg border border-line p-3">
        <div class="flex flex-wrap justify-between gap-2">
          <div class="min-w-0">
            <p class="font-medium break-words">{{ nodeName(node) }}</p>
            <p class="hint">
              Xray {{ node.XrayVersion || '—' }}<template v-if="node.EffectiveXrayVersion"> → {{ node.EffectiveXrayVersion }}</template>
              · {{ t('updatesCenter.' + xrayStatus(node)) }}
            </p>
            <p class="hint">
              {{ t('updatesCenter.agent') }} {{ node.AgentVersion?.slice(0, 7) || '—' }}
              <template v-if="agentSHA && agentSHA !== node.AgentVersion"> → {{ agentSHA.slice(0, 7) }}</template>
            </p>
          </div>
          <div class="flex flex-wrap items-start gap-2">
            <button type="button" class="btn" :disabled="saving" @click="choose(node)">{{ t('updatesCenter.set') }}</button>
            <button type="button" class="btn" @click="diagnostics = node">{{ t('diag.title') }}</button>
          </div>
        </div>
        <p v-if="node.XrayTarget" class="hint">{{ t('updatesCenter.pinned') }}</p>
        <p v-if="node.UpdateError" class="text-sm text-err break-words">{{ node.UpdateError }}</p>
        <p v-if="node.ConfigError" class="text-sm text-err break-words">{{ node.ConfigError }}</p>
        <form v-if="selected === node.IP" class="flex flex-wrap items-end gap-2" @submit.prevent="setTarget(node, version)">
          <label class="grid gap-1">
            <span class="label">{{ t('xrayVersion') }}</span>
            <input v-model.trim="version" class="input w-36 font-mono" placeholder="26.3.27" maxlength="15" :disabled="saving" required>
          </label>
          <button v-if="latestXray && latestXray !== version" type="button" class="btn" :disabled="saving" @click="version = latestXray">
            {{ t('useVersion', { v: latestXray }) }}
          </button>
          <button type="submit" class="btn btn-primary" :disabled="saving || !version">{{ t('updatesCenter.apply') }}</button>
          <button v-if="node.XrayTarget" type="button" class="btn" :disabled="saving" @click="setTarget(node, '')">
            {{ t('updatesCenter.clear') }}
          </button>
        </form>
      </li>
    </ul>
  </Sheet>
  <NodeDiagnostics v-if="diagnostics" :node="diagnostics" @close="diagnostics = null" />
</template>

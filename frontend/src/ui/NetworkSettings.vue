<script setup>
import { ref } from 'vue'
import { t } from '../i18n'
import { apiCall, fetchNodes, fetchPreview, nodeName, readError } from '../store'
import Sheet from './Sheet.vue'
import Toggle from './Toggle.vue'

const { node } = defineProps({ node: { type: Object, required: true } })
const emit = defineEmits(['close'])
const secondary = !node.IP.includes(':')
const address = ref(node.IPv6 || '')
const candidates = (node.DetectedIPv6 || '').split(',').filter(Boolean)
const publish = ref(Boolean(node.PublishIPv6))
const cascade = ref(Boolean(node.CascadeIPv6))
const family = ref(node.DirectFamily || '')
const busy = ref(false)
const error = ref('')

async function save() {
  if (busy.value) return
  const body = { direct_family: family.value }
  if (secondary) {
    body.ipv6 = address.value
    body.publish_ipv6 = Boolean(address.value && publish.value)
  }
  if (node.Type === 'bridge') body.cascade_ipv6 = cascade.value
  busy.value = true
  error.value = ''
  try {
    const res = await apiCall('api/nodes/' + encodeURIComponent(node.IP), {
      method: 'PATCH', body: JSON.stringify(body),
    })
    if (!res.ok) throw new Error(await readError(res))
    await Promise.all([fetchNodes(), fetchPreview()])
    emit('close')
  } catch (e) {
    error.value = e.message
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <Sheet :title="t('network.title')" @close="!busy && emit('close')">
    <form class="grid gap-5" @submit.prevent="save">
      <p class="font-semibold break-all">{{ nodeName(node) }}</p>
      <template v-if="secondary">
        <div>
          <label for="secondary-ipv6" class="label">{{ t('network.address') }}</label>
          <input id="secondary-ipv6" v-model.trim="address" class="input font-mono text-sm" placeholder="2001:db8::1"
            spellcheck="false" autocapitalize="off" autocomplete="off" maxlength="45" />
          <div v-for="ip in candidates" :key="ip" class="mt-2 flex items-center justify-between gap-2 text-sm">
            <span class="break-all">{{ t('network.detected') }} <code>{{ ip }}</code></span>
            <button v-if="address !== ip" class="btn shrink-0" type="button" :disabled="busy"
              @click="address = ip; publish = false">{{ t('network.use') }}</button>
          </div>
          <p class="hint mt-2">{{ t('network.hint') }}</p>
          <p v-if="node.SelfStealDomain" class="hint mt-2">{{ node.SelfStealDomain }} · {{ t('network.aaaa') }}</p>
        </div>
        <div v-if="address">
          <div class="flex items-center justify-between gap-3 text-sm">
            {{ t('network.publish') }}
            <Toggle v-model="publish" :label="t('network.publish')" />
          </div>
          <p class="hint mt-1">{{ t('network.publishHint') }}</p>
        </div>
      </template>
      <div v-if="node.Type === 'bridge'" class="border-t border-line pt-4">
        <div class="flex items-center justify-between gap-3 text-sm">
          {{ t('network.cascade') }}
          <Toggle v-model="cascade" :label="t('network.cascade')" />
        </div>
        <p class="hint mt-1">{{ t('network.cascadeHint') }}</p>
      </div>
      <div>
        <label for="direct-family" class="label">{{ t('network.direct') }}</label>
        <select id="direct-family" v-model="family" class="input">
          <option value="">{{ t('network.auto') }}</option>
          <option value="ipv4">{{ t('network.prefer4') }}</option>
          <option value="ipv6">{{ t('network.prefer6') }}</option>
        </select>
        <p class="hint mt-2">{{ t('network.directHint') }}</p>
      </div>
      <p v-if="error" role="alert" class="text-err text-sm">{{ error }}</p>
      <button class="btn btn-primary" type="submit" :disabled="busy">{{ t('save') }}</button>
    </form>
  </Sheet>
</template>

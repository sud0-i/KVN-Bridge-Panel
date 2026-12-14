<script setup>
import { onMounted, ref } from 'vue'
import { apiCall, readError } from '../store'
import { t } from '../i18n'

const props = defineProps({ userId: { type: String, required: true } })
const sources = ref([])
const selected = ref([])
const busy = ref(false)
const error = ref('')
const saved = ref(false)

async function update(method = 'GET') {
  busy.value = true
  error.value = ''
  saved.value = false
  try {
    const path = 'api/users/' + encodeURIComponent(props.userId) + '/external-sources'
    const res = await apiCall(path, { method, body: method === 'PUT' ? JSON.stringify({ ids: selected.value }) : undefined })
    if (!res.ok) throw new Error(await readError(res))
    sources.value = await res.json()
    selected.value = sources.value.filter(s => s.personal).map(s => s.id)
    saved.value = method === 'PUT'
  } catch (e) {
    error.value = e.message
  } finally {
    busy.value = false
  }
}
onMounted(() => update())
</script>

<template>
  <div class="grid gap-2">
    <h3 class="label">{{ t('external.title') }}</h3>
    <p v-if="error" role="alert" class="text-sm text-err">{{ error }}</p>
    <p v-if="busy" role="status" class="hint">{{ t('loading') }}</p>
    <p v-if="!busy && !error && !sources.length" class="hint">{{ t('external.empty') }}</p>
    <label v-for="source in sources" :key="source.id" class="flex items-center gap-2 text-sm">
      <input v-model="selected" :value="source.id" type="checkbox" :disabled="busy" @change="saved = false">
      {{ source.name }} <span v-if="source.all" class="hint">{{ t('external.all') }}</span>
    </label>
    <button v-if="sources.length" type="button" class="btn btn-secondary justify-self-start" :disabled="busy" @click="update('PUT')">{{ t('external.savePersonal') }}</button>
    <button v-else-if="error" type="button" class="btn btn-secondary justify-self-start" :disabled="busy" @click="update()">{{ t('diag.refresh') }}</button>
    <p v-if="saved" class="hint" role="status">{{ t('external.personalSaved') }}</p>
  </div>
</template>

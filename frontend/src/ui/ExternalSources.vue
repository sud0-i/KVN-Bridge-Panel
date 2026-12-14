<script setup>
import { computed, onMounted, ref } from 'vue'
import Sheet from './Sheet.vue'
import { t } from '../i18n'
import { apiCall, fmtDateTime, readError } from '../store'

defineEmits(['close'])
const sources = ref([])
const draft = ref(null)
const busy = ref(false)
const error = ref('')
const base = 'api/external-sources'
const missingSelections = computed(() => {
  const value = draft.value
  if (!value) return []
  const present = new Set(value.profiles.map(p => p.id))
  return value.selected.filter(id => !present.has(id))
})

async function request(path, method = 'GET', body) {
  busy.value = true
  error.value = ''
  try {
    const res = await apiCall(path, { method, body: body === undefined ? undefined : JSON.stringify(body) })
    if (!res.ok) throw new Error(await readError(res))
    return res.status === 204 ? true : await res.json()
  } catch (e) {
    error.value = e.message
    return null
  } finally {
    busy.value = false
  }
}

function open(source) {
  error.value = ''
  draft.value = source ? {
    ...source, request: { ...source.request }, selected: [...(source.selected || [])], remove_hwid: false,
    allow_keywords: source.allow_keywords || '', deny_keywords: source.deny_keywords || '',
  } : {
    name: '', all: false, selected: [], profiles: [], remove_hwid: false, allow_keywords: '', deny_keywords: '',
    request: { url: '', user_agent: '', hwid: '', os: '', os_version: '', model: '' },
  }
}

async function load() {
  const result = await request(base)
  if (result) sources.value = result
}

async function save() {
  const value = draft.value
  if (!value) return null
  const result = await request(value.id ? base + '/' + value.id : base, value.id ? 'PUT' : 'POST',
    {
      name: value.name, all: value.all, selected: value.selected, request: value.request, remove_hwid: value.remove_hwid,
      allow_keywords: value.allow_keywords, deny_keywords: value.deny_keywords,
    })
  if (result) {
    sources.value = [...sources.value.filter(x => x.id !== result.id), result]
    open(result)
  }
  return result
}

async function refresh() {
  const saved = await save()
  if (!saved) return
  const result = await request(base + '/' + saved.id + '/refresh', 'POST')
  if (result) {
    sources.value = result
    open(result.find(x => x.id === saved.id))
  }
}

async function remove() {
  if (!window.confirm(t('external.confirmRemove'))) return
  const id = draft.value.id
  if (await request(base + '/' + id, 'DELETE')) {
    sources.value = sources.value.filter(x => x.id !== id)
    draft.value = null
  }
}

function date(value) {
  return value && !value.startsWith('0001-') ? fmtDateTime(value) : '—'
}

onMounted(load)
</script>

<template>
  <Sheet :title="t('external.title')" wide @close="$emit('close')">
    <p v-if="error" class="text-sm text-err" role="alert">{{ error }}</p>
    <p v-if="busy" class="hint" role="status">{{ t('loading') }}</p>
    <div class="flex flex-wrap gap-2">
      <button v-for="source in sources" :key="source.id" type="button" class="btn" :disabled="busy" @click="open(source)">{{ source.name }}</button>
      <button type="button" class="btn btn-secondary" :disabled="busy" @click="open()">{{ t('external.add') }}</button>
    </div>
    <form v-if="draft" class="grid gap-3" @submit.prevent="save">
      <label class="grid gap-1">
        <span class="label">{{ t('external.name') }}</span>
        <input v-model="draft.name" class="input" required maxlength="160" :disabled="busy">
      </label>
      <label class="grid gap-1">
        <span class="label">{{ t('external.url') }} <span v-if="draft.host" class="hint">· {{ draft.host }}</span></span>
        <input v-model.trim="draft.request.url" type="password" class="input" :required="!draft.id" maxlength="4096" :disabled="busy" autocomplete="off">
      </label>
      <details>
        <summary class="label cursor-pointer">{{ t('external.request') }}</summary>
        <div class="grid gap-2 pt-2">
          <label v-for="field in ['user_agent', 'hwid', 'os', 'os_version', 'model']" :key="field" class="grid gap-1">
            <span class="hint">{{ t('external.' + field) }}</span>
            <input v-model="draft.request[field]" class="input" maxlength="256" :type="field === 'hwid' ? 'password' : 'text'" :disabled="busy" autocomplete="off">
          </label>
          <label v-if="draft.has_hwid" class="flex items-center gap-2 text-sm">
            <input v-model="draft.remove_hwid" type="checkbox" :disabled="busy"> {{ t('external.removeHWID') }}
          </label>
        </div>
      </details>
      <label class="flex items-center gap-2 text-sm">
        <input v-model="draft.all" type="checkbox" :disabled="busy"> {{ t('external.all') }}
      </label>
      <div class="grid gap-2 sm:grid-cols-2">
        <label class="grid gap-1">
          <span class="label">{{ t('external.allow') }}</span>
          <textarea v-model="draft.allow_keywords" class="input" rows="2" maxlength="1024" :disabled="busy"></textarea>
        </label>
        <label class="grid gap-1">
          <span class="label">{{ t('external.deny') }}</span>
          <textarea v-model="draft.deny_keywords" class="input" rows="2" maxlength="1024" :disabled="busy"></textarea>
        </label>
      </div>
      <p class="hint">{{ t('external.filterHint') }}</p>
      <div v-if="draft.id" class="grid gap-2">
        <p class="hint">{{ t('external.fetched') }} · {{ date(draft.fetched_at) }}</p>
        <p v-if="draft.error" class="text-sm text-err" role="alert">{{ t('external.fetchError', { reason: draft.error }) }}</p>
        <p v-if="draft.profiles.length" class="label">{{ t('external.select') }}</p>
        <p v-if="!draft.selected.length" class="hint">{{ t('external.autoSelect') }}</p>
        <div v-if="missingSelections.length" class="flex flex-wrap items-center gap-2">
          <p class="hint">{{ t('external.missing', { count: missingSelections.length }) }}</p>
          <button type="button" class="btn" :disabled="busy"
            @click="draft.selected = draft.selected.filter(id => !missingSelections.includes(id))">
            {{ t('external.clearMissing') }}
          </button>
        </div>
        <label v-for="profile in draft.profiles" :key="profile.id" class="flex items-start gap-2 text-sm">
          <input v-model="draft.selected" :value="profile.id" type="checkbox" :disabled="busy || (draft.selected.length >= 16 && !draft.selected.includes(profile.id))">
          <span class="break-all">
            {{ profile.name }} <span v-if="profile.address && profile.address !== profile.name" class="hint">· {{ profile.address }}</span>
            <span class="hint">· {{ profile.healthy ? t('external.working') : t('external.waiting') }} · {{ date(profile.checked_at) }}</span>
          </span>
        </label>
      </div>
      <div class="flex flex-wrap gap-2">
        <button type="submit" class="btn btn-primary" :disabled="busy">{{ t('save') }}</button>
        <button type="button" class="btn btn-secondary" :disabled="busy || !draft.name || (!draft.id && !draft.request.url)" @click="refresh">{{ t('external.saveRefresh') }}</button>
        <button v-if="draft.id" type="button" class="btn btn-danger" :disabled="busy" @click="remove">{{ t('external.remove') }}</button>
      </div>
    </form>
  </Sheet>
</template>

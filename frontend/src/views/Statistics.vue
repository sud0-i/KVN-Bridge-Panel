<script setup>
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { apiCall, nodes, users, nodeName } from '../store'
import { t, lang } from '../i18n'
import Icon from '../ui/Icon.vue'
import Seg from '../ui/Seg.vue'
import TrafficChart from '../ui/TrafficChart.vue'
import { bytes } from '../traffic'

const period = ref('week')
const user = ref('')
const node = ref('')
const date = d => d.toISOString().slice(0, 10)
const today = ref(date(new Date()))
const from = ref(date(new Date(Date.now() - 6 * 86400000)))
const to = ref(today.value)
const custom = ref(null)
const data = ref(null)
const error = ref('')
const loading = ref(false)
const cards = ['today', 'yesterday', 'week', 'month']
const options = computed(() => [...cards, '30d', 'year', 'custom'].map(value => ({ value, label: t('stats.' + value) })))
const params = computed(() => {
  const query = new URLSearchParams({ period: period.value })
  if (user.value) query.set('user', user.value)
  if (node.value) query.set('node', node.value)
  if (period.value === 'custom') {
    query.set('from', custom.value.from)
    query.set('to', custom.value.to)
  }
  return query.toString()
})

function selectPeriod(value) {
  if (value === 'custom') custom.value = { from: from.value, to: to.value }
  period.value = value
}

let request
async function refresh() {
  today.value = date(new Date())
  request?.abort()
  const controller = new AbortController()
  request = controller
  loading.value = true
  error.value = ''
  try {
    const res = await apiCall('api/statistics?' + params.value, { signal: controller.signal })
    if (!res.ok) throw new Error(res.status === 400 ? 'range' : 'error')
    const report = await res.json()
    if (!controller.signal.aborted) data.value = report
  } catch (e) {
    if (!controller.signal.aborted) error.value = e.message === 'range' ? 'range' : 'error'
  } finally {
    if (!controller.signal.aborted) loading.value = false
  }
}
watch(params, () => {
  data.value = null
  refresh()
}, { immediate: true })
const timer = setInterval(() => {
  if (!document.hidden && !loading.value) refresh()
}, 60000)
onBeforeUnmount(() => {
  clearInterval(timer)
  request?.abort()
})

const names = computed(() => ({
  users: new Map(users.value.map(u => [u.ID, u.Name])),
  nodes: new Map(nodes.value.map(n => [n.IP, nodeName(n)])),
}))
function label(type, key) {
  return names.value[type].get(key) || (type === 'users' ? t('stats.deleted') : key)
}
const group = ref('users')
const search = ref('')
const sort = ref('sum')
const limit = ref(10)
watch([group, search, params], () => { limit.value = 10 })
const ranked = computed(() => (data.value?.[group.value] || []).map(row => ({
  ...row, name: label(group.value, row.key), sum: row.down + row.up,
})).sort((a, b) => b[sort.value] - a[sort.value]))
const total = computed(() => ranked.value.reduce((n, r) => n + r.sum, 0))
const results = computed(() => ranked.value.filter(row => row.name.toLowerCase().includes(search.value.trim().toLowerCase())))
function drill(key) {
  if (group.value === 'users') user.value = key
  else node.value = key
  search.value = ''
  window.scrollTo({ top: 0 })
}
function summary(key) {
  if (!data.value) return '—'
  const { now, since, summary } = data.value
  if (key === 'yesterday' && since >= Math.floor(now / 86400) * 86400) return '—'
  return bytes(summary[key] || 0, lang.value)
}
</script>

<template>
  <div class="flex flex-col gap-4 sm:gap-5 min-w-0" :aria-busy="loading">
    <div class="grid grid-cols-2 xl:grid-cols-4 gap-3">
      <button v-for="key in cards" :key="key" type="button" class="card text-left gap-2 hover:border-acc"
        :aria-pressed="period === key" :class="{ 'selected-card': period === key }" @click="selectPeriod(key)">
        <span class="text-sm text-mute flex justify-between items-center">{{ t('stats.' + key) }}
          <Icon v-if="key === period" name="check" class="text-acc" :size="16" />
        </span>
        <span class="text-xl sm:text-2xl font-semibold tabular-nums tracking-tight">{{ summary(key) }}</span>
      </button>
    </div>

    <section class="card min-w-0">
      <div class="flex flex-wrap gap-2 items-center">
        <select :value="period" class="input filter" :aria-label="t('stats.period')" @change="selectPeriod($event.target.value)">
          <option v-for="opt in options" :key="opt.value" :value="opt.value">{{ opt.label }}</option>
        </select>
        <select v-model="user" class="input filter" :aria-label="t('nav.users')">
          <option value="">{{ t('stats.allUsers') }}</option>
          <option v-if="user && !names.users.has(user)" :value="user">{{ t('stats.deleted') }}</option>
          <option v-for="u in users" :key="u.ID" :value="u.ID">{{ u.Name }}</option>
        </select>
        <select v-model="node" class="input filter" :aria-label="t('nav.nodes')">
          <option value="">{{ t('stats.allNodes') }}</option>
          <option v-if="node && !names.nodes.has(node)" :value="node">{{ node }}</option>
          <option v-for="n in nodes" :key="n.IP" :value="n.IP">{{ nodeName(n) }}</option>
        </select>
        <button v-if="user || node" class="btn" @click="user = ''; node = ''">{{ t('stats.reset') }}</button>
        <button class="icon-btn ml-auto" :disabled="loading" :aria-label="t('stats.refresh')" @click="refresh">
          <Icon name="refresh" :class="{ 'animate-spin': loading }" />
        </button>
      </div>
      <form v-if="period === 'custom'" class="flex flex-wrap gap-2 items-end" @submit.prevent="selectPeriod('custom')">
        <label class="text-sm text-mute">{{ t('stats.from') }}<input v-model="from" type="date" required class="input block" :max="to || today" /></label>
        <label class="text-sm text-mute">{{ t('stats.to') }}<input v-model="to" type="date" required class="input block" :min="from" :max="today" /></label>
        <button class="btn btn-primary">{{ t('stats.apply') }}</button>
      </form>
      <p v-if="error" role="alert" class="text-sm text-err">{{ t('stats.' + error) }}</p>
      <p v-if="loading && !data" class="hint">{{ t('loading') }}</p>
      <TrafficChart v-if="data" :report="data" />
    </section>

    <section v-if="data && total" class="card min-w-0">
      <div class="flex flex-wrap gap-3 items-center justify-between">
        <Seg v-model="group" :options="['users','nodes'].map(value => ({ value, label: t('nav.' + value) }))" :label="t('nav.statistics')" />
        <input v-model="search" class="input sm:max-w-64 text-sm" type="search" :aria-label="t('stats.search')" :placeholder="t('stats.search')" />
      </div>
      <div class="overflow-x-auto">
        <table class="w-full text-right tabular-nums text-sm whitespace-nowrap">
          <thead class="text-xs text-mute">
            <tr>
              <th class="text-left">{{ t('nav.' + group) }}</th>
              <th v-for="key in ['sum','down','up']" :key="key" :aria-sort="sort === key ? 'descending' : 'none'">
                <button class="py-2" :class="{ 'text-acc': sort === key }" @click="sort = key">{{ t('stats.' + key) }} {{ sort === key ? '↓' : '' }}</button>
              </th>
              <th>{{ t('stats.part') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="row in results.slice(0, limit)" :key="row.key" class="border-t border-line hover:bg-surf2">
              <td class="text-left">
                <button class="py-3 text-acc hover:underline max-w-48 truncate block" @click="drill(row.key)">{{ row.name }}</button>
              </td>
              <td class="font-semibold">{{ bytes(row.sum, lang) }}</td>
              <td>{{ bytes(row.down, lang) }}</td>
              <td>{{ bytes(row.up, lang) }}</td>
              <td class="w-1/4">
                <div class="flex items-center justify-end gap-3">
                  <div class="hidden sm:block flex-1 h-1.5 rounded-full bg-surf2"><div class="h-full rounded-full bg-acc" :style="{ width: row.sum / total * 100 + '%' }"></div></div>
                  <span class="w-14">{{ (row.sum / total).toLocaleString(lang, { style: 'percent', maximumFractionDigits: 1 }) }}</span>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <button v-if="results.length > limit" class="btn self-center" @click="limit += 20">{{ t('stats.more') }}</button>
      <p v-if="!results.length" class="hint">{{ t('stats.empty') }}</p>
    </section>
  </div>
</template>

<style scoped>
.filter { flex: 1 1 160px; min-width: 0; max-width: 100%; font-size: 14px; }
.selected-card { border-color: theme('colors.acc.DEFAULT'); background: linear-gradient(120deg, theme('colors.acc.bg'), theme('colors.surf')); }
td, th { padding-inline: 12px; }
td:first-child, th:first-child { padding-left: 0; }
td:last-child, th:last-child { padding-right: 0; }
</style>

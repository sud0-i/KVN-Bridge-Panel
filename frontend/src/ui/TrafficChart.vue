<script setup>
import { computed, ref, watch } from 'vue'
import { t, lang } from '../i18n'
import { bytes, timeline } from '../traffic'

const props = defineProps({ report: { type: Object, required: true } })
const selected = ref(null)
const direction = ref('both')
const hovered = ref(null)
const visible = key => direction.value === 'both' || direction.value === key
function toggle(key) {
  direction.value = direction.value === 'both' ? (key === 'up' ? 'down' : 'up') : 'both'
}
const points = computed(() => timeline(props.report))
const total = key => points.value.reduce((sum, p) => sum + p[key], 0)
const volume = p => (visible('down') ? p.down : 0) + (visible('up') ? p.up : 0)
const peak = computed(() => points.value.reduce((a, b) => volume(b) > volume(a) ? b : a))
const max = computed(() => volume(peak.value) || 1)
const display = computed(() => points.value[selected.value] || peak.value)
const amount = v => bytes(v, lang.value)
function date(seconds, format) {
  return new Date(seconds * 1000).toLocaleString(lang.value, { timeZone: 'UTC', ...format })
}
function tick(p) {
  if (props.report.step === 'hour') return date(p.start, { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' })
  if (props.report.step === 'month') return date(p.start, { month: 'short', year: '2-digit' })
  return date(p.start, { day: 'numeric', month: 'short' })
}
const dateStyle = { day: 'numeric', month: 'short', year: 'numeric' }
const activity = computed(() => {
  const values = new Map((props.report.activity || []).map(r => [r.key, r.up + r.down]))
  const observed = new Set()
  const first = Math.max(props.report.from, props.report.since)
  const end = Math.min(props.report.until, props.report.now + 1)
  for (let h = Math.floor(first / 3600); h * 3600 < end; h++) {
    const time = new Date(h * 3600000)
    observed.add(time.getUTCDay() + '-' + String(time.getUTCHours()).padStart(2, '0'))
  }
  const maxValue = Math.max(...values.values(), 1)
  const rows = []
  for (let d = 1; d <= 7; d++) {
    const name = date(Date.UTC(2024, 0, d) / 1000, { weekday: 'short' })
    const cells = []
    for (let hour = 0; hour < 24; hour++) {
      const time = String(hour).padStart(2, '0')
      const key = d % 7 + '-' + time
      const v = values.get(key) || 0
      const known = observed.has(key) || values.has(key)
      const label = name + ' ' + time + ':00 · ' + (known ? amount(v) : t('stats.unknown'))
      cells.push({ label, known, opacity: v ? 0.18 + 0.82 * Math.sqrt(v / maxValue) : 0 })
    }
    rows.push({ name, cells })
  }
  return rows
})
watch(() => props.report, () => {
  selected.value = null
  hovered.value = null
})
</script>

<template>
  <div class="flex flex-wrap gap-3 justify-between items-end border-t border-line pt-4">
    <div>
      <h2 class="text-sm text-mute">{{ t('stats.total') }}</h2>
      <div class="text-3xl font-semibold tracking-tight tabular-nums">{{ amount(total('up') + total('down')) }}</div>
      <p class="hint">{{ date(report.from, dateStyle) }} – {{ date(report.until - 1, dateStyle) }} · {{ t('stats.' + (report.step === 'month' ? 'monthStep' : report.step)) }}</p>
    </div>
    <div class="flex flex-wrap gap-2 sm:gap-4">
      <button v-for="key in ['down','up']" :key="key" class="inline-flex items-center gap-2 text-sm py-1" :aria-pressed="visible(key)" :class="{ 'opacity-50': !visible(key) }" @click="toggle(key)">
        <span class="w-2.5 h-2.5 rounded-sm" :class="key"></span>{{ t('stats.' + key) }}
        <strong class="tabular-nums font-semibold">{{ amount(total(key)) }}</strong>
      </button>
    </div>
  </div>
  <div v-if="!report.series?.length" class="text-sm text-mute py-10 text-center bg-surf2 rounded-lg">{{ t('stats.empty') }}</div>
  <template v-else>
    <div class="flex gap-2 text-xs text-mute tabular-nums flex-wrap" aria-live="polite">
      <span>{{ selected === null ? t('stats.peak') + ' · ' : '' }}{{ tick(display) }}</span>
      <template v-if="display.known">
        <span class="text-fg">{{ amount(volume(display)) }}</span>
        <span v-if="visible('down')" class="text-acc">↓ {{ amount(display.down) }}</span>
        <span v-if="visible('up')" class="text-ok">↑ {{ amount(display.up) }}</span>
      </template>
      <span v-else>{{ t('stats.unknown') }}</span>
    </div>
    <div class="overflow-x-auto pt-2">
      <div class="plot" :style="{ minWidth: Math.max(220, points.length * 12) + 'px' }">
        <div v-for="k in [0,1,2,3,4]" :key="k" class="gridline" :style="{ bottom: k * 25 + '%' }">
          <span>{{ amount(max * k / 4) }}</span>
        </div>
        <div class="absolute inset-0 flex" @mouseleave="selected = null">
          <button v-for="(p, index) in points" :key="p.start" class="bar" :class="{ unavailable: !p.known }"
            :aria-label="tick(p) + ' · ' + (p.known ? amount(volume(p)) : t('stats.unknown'))"
            @mouseenter="selected = index" @focus="selected = index" @click="selected = index" @blur="selected = null">
            <template v-for="key in ['up','down']" :key="key">
              <span v-if="visible(key) && p[key]" :class="key" :style="{ height: p[key] / max * 100 + '%' }"></span>
            </template>
            <small v-if="index % Math.ceil(points.length / 6) === 0" class="absolute top-full mt-2 text-dim text-[11px] whitespace-nowrap">{{ tick(p) }}</small>
          </button>
        </div>
      </div>
    </div>
  </template>
  <p v-if="report.since && report.from < report.since" class="hint">{{ t('stats.start', { date: date(report.since, { ...dateStyle, hour: '2-digit', minute: '2-digit' }) }) }}</p>

  <div v-if="report.activity?.length && report.step === 'day'" class="border-t border-line pt-4">
    <div class="flex items-center justify-between flex-wrap gap-2 mb-3">
      <h2 class="h2">{{ t('stats.activity') }}</h2>
      <span class="hint tabular-nums">{{ hovered || t('stats.activityNote') }}</span>
    </div>
    <div class="heat" @mouseleave="hovered = null">
      <span></span>
      <span v-for="h in 24" :key="h" class="text-center">{{ (h-1)%4 === 0 ? h-1 : '' }}</span>
      <template v-for="row in activity" :key="row.name">
        <span>{{ row.name }}</span>
        <button v-for="cell in row.cells" :key="cell.label" class="rounded-sm" :class="cell.known ? 'bg-surf2' : 'unavailable'" :title="cell.label" :aria-label="cell.label"
          @mouseenter="hovered = cell.label" @click="hovered = cell.label" @focus="hovered = cell.label" @blur="hovered = null">
          <span class="block h-full bg-acc rounded-sm" :style="{ opacity: cell.opacity }"></span>
        </button>
      </template>
    </div>
  </div>
</template>

<style scoped>
.down { @apply bg-acc; }
.up { @apply bg-ok; }
.plot { position: relative; height: 208px; margin: 8px 18px 34px 76px; }
.gridline { @apply absolute w-full border-t border-dashed border-line; }
.gridline span { @apply absolute right-full mr-3 text-dim whitespace-nowrap text-[11px] -translate-y-1/2; }
.bar { @apply relative flex flex-col items-center justify-end flex-1 hover:bg-acc/10 focus-visible:bg-acc/10; }
.bar span { width: 70%; max-width: 62px; min-height: 1px; }
.bar span:first-of-type { border-radius: 4px 4px 0 0; }
.unavailable { background: repeating-linear-gradient(-45deg, transparent 0 5px, #899fbe10 5px 7px); }
.heat { display: grid; grid-template-columns: 24px repeat(24,minmax(0,1fr)); gap: clamp(2px,0.3vw,5px); font-size: 11px; @apply text-mute; }
.heat button { height: 18px; }
@media (max-width: 520px) {
  .plot { margin-left: 60px; height: 166px; }
}
</style>

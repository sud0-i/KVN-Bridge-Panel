<script setup>
import { computed, ref } from 'vue'
import { t } from '../i18n'
import { bridges, exits, links, channels, channelKey, highLoss, nodeName } from '../store'
import LinkChart from './LinkChart.vue'

const selection = ref('')
const rows = computed(() => bridges.value.map(bridge => ({
  bridge,
  cells: exits.value.map(exit => {
    const key = channelKey(bridge.IP, exit.IP)
    const series = channels.value.get(key)
    const current = bridge.IsOnline && exit.IsOnline ? series?.current : null
    return { key, series, current, name: nodeName(bridge) + ' → ' + nodeName(exit) }
  })
})))
const selected = computed(() => rows.value.flatMap(row => row.cells)
  .find(cell => cell.key === selection.value && cell.series?.points?.length))
</script>

<template>
  <div class="min-w-0 flex flex-col gap-2">
    <h3 class="text-sm font-semibold">{{ t('ov.topology') }}</h3>
    <div class="overflow-x-auto">
      <table class="w-full text-sm text-left" :aria-label="t('ov.topology')">
        <thead>
          <tr>
            <th scope="col" class="p-2 text-xs text-mute">{{ t('nd.roleBridge') }} → {{ t('nd.roleExit') }}</th>
            <th v-for="exit in exits" :key="exit.IP" scope="col" class="p-2 text-center break-all">
              {{ nodeName(exit) }}
            </th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="row in rows" :key="row.bridge.IP" class="border-t border-line">
            <th scope="row" class="p-2 break-all min-w-24">{{ nodeName(row.bridge) }}</th>
            <td v-for="cell in row.cells" :key="cell.key" class="p-1">
              <button type="button" class="w-full rounded-lg border px-3 py-3 text-xs whitespace-nowrap tabular-nums enabled:hover:border-acc"
                :class="[selected?.key === cell.key ? 'border-acc bg-acc-bg' : 'border-line bg-surf2',
                  !cell.current ? 'text-mute' : highLoss(cell.current) ? 'text-err' : 'text-ok']"
                :disabled="!cell.series?.points?.length" :aria-expanded="selected?.key === cell.key"
                :title="cell.name + ' · ' + (cell.series?.points?.length ? t('ov.chart') : t('ov.noSample'))"
                @click="selection = selection === cell.key ? '' : cell.key">
                {{ cell.current ? t('ov.linkNow', { ms: cell.current.avg_ms, loss: cell.current.loss_pct }) : t('ov.noSample') }}
              </button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <template v-if="selected">
      <div class="flex items-center justify-between gap-2 text-sm">
        <span class="break-all">{{ t('ov.chart') }} · {{ selected.name }}</span>
        <button type="button" class="btn" :aria-label="t('close')" @click="selection = ''">×</button>
      </div>
      <LinkChart :key="selected.key" :points="selected.series.points" :since="links.since"
        :step-minutes="links.step_minutes" :alert-pct="links.alert_pct" />
    </template>
  </div>
</template>

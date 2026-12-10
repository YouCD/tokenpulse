<template>
  <el-card class="panel chart-panel" shadow="never">
    <template #header>
      <div class="p-head">
        <el-icon><TrendCharts /></el-icon>
        <div>
          <div class="p-kicker">Metric Trend</div>
          <div class="p-title">对比折线图</div>
        </div>
        <span class="spacer"></span>
        <el-radio-group
          :model-value="props.metric"
          size="small"
          @update:model-value="(v: any) => $emit('update:metric', v)"
        >
          <el-radio-button value="decTps">Decode 速度</el-radio-button>
          <el-radio-button value="ttft">TTFT</el-radio-button>
          <el-radio-button value="pfillTps">Prefill 速度</el-radio-button>
          <el-radio-button value="total">总耗时</el-radio-button>
        </el-radio-group>
      </div>
    </template>
    <div class="cmp-chart" ref="cmpChart"></div>
  </el-card>
</template>

<script setup lang="ts">
// 对比折线图 panel: one ECharts line per comparison entry, metric switchable
// via the header radio group. Owns the chart instance lifecycle and theme
// redraw; series data comes from the shared compareData derivations.
import { ref, onMounted, onUnmounted, nextTick, watch } from 'vue'
import { TrendCharts } from '@element-plus/icons-vue'
import { cssVar, chartTooltipStyle } from '../../../theme'
import { formatLength } from '../format'
import { METRICS, type CmpEntry } from './compareData'

const props = defineProps<{
  entries: CmpEntry[]
  metric: string
}>()

defineEmits<{
  'update:metric': [string]
}>()

const cmpChart = ref<HTMLElement>()
let cmpInst: any = null

/** Resolve a hex color into an "r,g,b" string for rgba() gradients. */
function hexToRGB(hex: string, fallback = '143,163,200'): string {
  const m = (hex || '').trim().match(/^#([0-9a-f]{6})$/i)
  if (!m) return fallback
  const h = m[1]
  return [0, 2, 4].map((i) => parseInt(h.slice(i, i + 2), 16)).join(',')
}

/** Vertical gradient area fill, matching the results-view charts. */
function mkArea(hex: string) {
  const rgb = hexToRGB(hex)
  return {
    color: {
      type: 'linear',
      x: 0,
      y: 0,
      x2: 0,
      y2: 1,
      colorStops: [
        { offset: 0, color: `rgba(${rgb},.22)` },
        { offset: 1, color: `rgba(${rgb},0)` },
      ],
    },
  }
}

async function renderCmpChart() {
  if (!cmpChart.value || !props.entries.length) return
  const echarts = await import('echarts')
  if (!cmpInst || cmpInst.isDisposed?.()) cmpInst = echarts.init(cmpChart.value)
  const entries = props.entries
  const lens = [
    ...new Set(entries.flatMap((e) => e.rows.filter((x) => x.ok).map((x) => x.len))),
  ].sort((a, b) => a - b)
  const metric = props.metric
  const isMs = metric === 'ttft' || metric === 'total'
  const unit = isMs ? 's' : 'tok/s'
  // De-dup series names: entries with identical names would collapse into a
  // single legend entry, making extra lines look missing.
  const nameCount = new Map<string, number>()
  const series = entries.map((entry) => {
    const base = entry.name
    const n = nameCount.get(base) || 0
    nameCount.set(base, n + 1)
    return {
      name: n ? `${base} · ${n + 1}` : base,
      type: 'line',
      smooth: true,
      symbol: 'circle',
      symbolSize: 7,
      connectNulls: true,
      lineStyle: { width: 2.5, color: entry.color },
      itemStyle: { color: entry.color },
      areaStyle: mkArea(entry.color),
      data: lens.map((len) => {
        const rows = entry.rows.filter((r) => r.len === len && r.ok)
        if (!rows.length) return null
        const avg = rows.reduce((acc: number, r: any) => acc + r[metric], 0) / rows.length
        return isMs ? +(avg / 1000).toFixed(3) : +avg.toFixed(1)
      }),
    }
  })
  cmpInst.setOption(
    {
      backgroundColor: 'transparent',
      grid: { left: 56, right: 20, top: 42, bottom: 30 },
      legend: {
        top: 8,
        textStyle: { color: cssVar('--dim', '#8fa3c8'), fontSize: 11 },
        itemWidth: 14,
      },
      tooltip: {
        trigger: 'axis',
        ...chartTooltipStyle(),
        formatter: (params: any) => {
          const arr = Array.isArray(params) ? params : [params]
          if (!arr.length) return ''
          const meta = (METRICS as any)[metric]
          const head = `${arr[0].axisValue} · ${meta?.label || metric}`
          const rows = arr.map((p: any) => {
            if (p.value == null) return `${p.marker}${p.seriesName}: —`
            const val = isMs ? `${p.value} s` : `${p.value} ${meta?.unit || ''}`.trim()
            return `${p.marker}${p.seriesName}: ${val}`
          })
          return `<div style="margin-bottom:4px;color:#8fa3c8">${head}</div>${rows.join('<br>')}`
        },
      },
      xAxis: {
        type: 'category',
        data: lens.map(formatLength),
        axisLabel: {
          color: cssVar('--dim', '#8fa3c8'),
          fontSize: 10,
          fontFamily: 'JetBrains Mono, monospace',
        },
        axisLine: { lineStyle: { color: cssVar('--line', '#1c2a45') } },
      },
      yAxis: {
        type: 'value',
        name: unit,
        nameTextStyle: { color: cssVar('--dim', '#8fa3c8'), fontSize: 10 },
        axisLabel: {
          color: cssVar('--dim', '#8fa3c8'),
          fontSize: 10,
          fontFamily: 'JetBrains Mono, monospace',
        },
        splitLine: { lineStyle: { color: cssVar('--soft-line', 'rgba(28,42,69,.55)') } },
      },
      series,
    },
    true,
  )
}

onMounted(() => {
  nextTick(() => renderCmpChart())
  window.addEventListener('tp-theme-change', onThemeChange)
})

onUnmounted(() => {
  window.removeEventListener('tp-theme-change', onThemeChange)
  cmpInst?.dispose?.()
  cmpInst = null
})

function onThemeChange() {
  nextTick(() => renderCmpChart())
}
watch(
  () => [props.entries, props.metric],
  () => nextTick(() => renderCmpChart()),
  { deep: true },
)
</script>

<style scoped>
:deep(.el-card__body) {
  padding: 12px 16px 16px;
}
:deep(.el-card__header) {
  padding-left: 16px;
  padding-right: 16px;
}
</style>

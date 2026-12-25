<template>
  <div class="compare-view">
    <div class="view-head">
      <div>
        <div class="view-title">对比<em>实验室</em></div>
        <div class="view-sub">多组数据同屏对比 · 指标切换 · 差异高亮 · 预设组合</div>
      </div>
      <!-- Scenario switch lives on the title row, right-aligned: it filters the
           picker's run chips and the chart/tables below (one scenario per
           column). Default 开发; no 全部 pill: a comparison is always read per
           scenario. -->
      <div v-if="multiScenarioSwitch" class="len-tabs cmp-scen-switch">
        <el-button v-for="sc in cmpScenarios" :key="sc" size="small" @click="scenarioFilter = sc">
          <div class="len-tab" :class="{ on: scenarioFilter === sc }">
            <span class="lt-l">{{ scenarioShort(sc) }}</span>
          </div>
        </el-button>
      </div>
    </div>

    <div class="compare-grid">
      <ComparePicker :runs="props.runs" :ui="props.ui" :scenario="scenarioFilter" />

      <template v-if="compareRuns.length">
        <CompareChartPanel
          :entries="filteredCmpSeries"
          :metric="props.ui.metric"
          @update:metric="$emit('update-metric', $event)"
        />
        <CompareTablesPanel
          :entries="filteredCmpSeries"
          :metric="props.ui.metric"
          :scenario="scenarioFilter"
          @export="exportComparison"
          @update-metric="$emit('update-metric', $event)"
        />
        <CompareAnnotPanel :compare-runs="compareRuns" />
      </template>

      <div v-else class="empty">
        <el-icon size="24"><Switch /></el-icon>
        请从上方选择至少一组数据进行对比
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
// 对比实验室 view: thin orchestrator. Owns the shared derivations (series
// splitting, scenario switch, multi-scenario detection) and the CSV export;
// the panels below are pure consumers.
import { ref, computed, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { Switch } from '@element-plus/icons-vue'
import { formatLength, formatTps, scenarioShort, toCsv } from '../format'
import type { Run } from '../store'
import type { BenchRow as Row } from '../api'
import { roundCount } from '../api'
import ComparePicker from './ComparePicker.vue'
import CompareChartPanel from './CompareChartPanel.vue'
import CompareTablesPanel from './CompareTablesPanel.vue'
import CompareAnnotPanel from './CompareAnnotPanel.vue'
import { buildCmpSeries, type CmpEntry } from './compareData'

const props = defineProps<{
  runs: Run[]
  compareRuns: Run[]
  ui: any
}>()

defineEmits<{
  'update-metric': [string]
  'remove-compare': [string]
}>()

const cmpSeries = computed(() => buildCmpSeries(props.compareRuns))

// ===== Scenario switch =====
// The distinct scenarios across ALL runs, not just the selected ones: the
// switch also filters the picker's chips, so deriving it from compareRuns
// would shrink the pill row every time a run was deselected (and could hide
// the pill for a scenario the user still wants to switch to).
const cmpScenarios = computed(() => {
  const set = new Set<string>()
  for (const run of props.runs) {
    for (const r of (run.rows || []) as Row[]) if (r.scenario) set.add(r.scenario)
  }
  return [...set].sort()
})
const multiScenarioSwitch = computed(() => cmpScenarios.value.length > 1)

// Default for a multi-scenario comparison is 开发 (code): consistent with the
// results view, and the common case is comparing the same model's scenarios.
// Falls back to the first scenario when a set has no code data.
function defaultScenarioFilter(): string {
  const scens = cmpScenarios.value
  if (scens.length <= 1) return ''
  return scens.includes('code') ? 'code' : scens[0]
}

const scenarioFilter = ref(defaultScenarioFilter())
watch(
  cmpScenarios,
  (scens) => {
    // Keep the user's pick while it still exists in the set (e.g. after
    // toggling one run off); otherwise fall back to the default.
    if (!scenarioFilter.value || !scens.includes(scenarioFilter.value)) {
      scenarioFilter.value = defaultScenarioFilter()
    }
  },
  { immediate: true },
)

/** Series the chart and tables actually render: entries whose rows carry the
 *  selected scenario. '' shows everything. */
const filteredCmpSeries = computed<CmpEntry[]>(() => {
  if (!scenarioFilter.value) return cmpSeries.value
  return cmpSeries.value.filter((e) => e.rows.some((r) => r.scenario === scenarioFilter.value))
})

function exportComparison() {
  if (!props.compareRuns.length) {
    ElMessage.warning('请先选择对比数据')
    return
  }

  // Export as CSV. Walks the filtered series rather than compareRuns so the
  // export matches the on-screen tables: a scenario switch narrows both.
  const series = filteredCmpSeries.value
  // The 场景 column only appears when the exported rows actually span more
  // than one scenario — a filtered export is single-scenario by definition.
  const exportScens = new Set<string>()
  series.forEach((e) => e.rows.forEach((r) => r.scenario && exportScens.add(r.scenario)))
  const multi = exportScens.size > 1

  const headers = [
    '组名',
    '模型',
    ...(multi ? ['场景'] : []),
    '上下文',
    '轮次',
    'TTFT(s)',
    'Prefill(tok/s)',
    'Decode(tok/s)',
    '输出tok',
    '总耗时(s)',
    '状态',
  ]
  const rows: string[][] = []

  series.forEach((e) => {
    e.rows.forEach((r) => {
      rows.push([
        e.name,
        e.run.modelId,
        ...(multi ? [scenarioShort(r.scenario)] : []),
        formatLength(r.len),
        roundCount(r).toString(),
        r.ok ? (r.ttft / 1000).toFixed(3) : '—',
        r.ok ? formatTps(r.pfillTps) : '—',
        r.ok ? formatTps(r.decTps) : '—',
        r.ok ? r.out.toString() : '—',
        r.ok ? (r.total / 1000).toFixed(2) : '—',
        r.ok ? '成功' : '失败',
      ])
    })
  })

  const csv = toCsv([headers, ...rows])
  const blob = new Blob([csv], { type: 'text/csv;charset=utf-8;' })
  const link = document.createElement('a')
  link.href = URL.createObjectURL(blob)
  link.download = `对比报告_${new Date().toISOString().slice(0, 19)}.csv`
  link.click()

  ElMessage.success('对比报告导出成功')
}
</script>

<style scoped>
/* Body padding is zeroed here; the picker's 已选择 strip and scrollable
   group sections carry their own padding (see tokenpulse.css). */
:deep(.picker-panel .el-card__body) {
  padding: 0;
}
:deep(.picker-panel .el-card__header) {
  padding-left: 16px;
  padding-right: 16px;
}
</style>

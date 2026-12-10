<template>
  <div class="compare-view">
    <div class="view-head">
      <div>
        <div class="view-title">对比<em>实验室</em></div>
        <div class="view-sub">多组数据同屏对比 · 指标切换 · 差异高亮 · 预设组合</div>
      </div>
    </div>

    <div class="compare-grid">
      <ComparePicker :runs="props.runs" :ui="props.ui" />

      <template v-if="compareRuns.length">
        <CompareChartPanel
          :entries="cmpSeries"
          :metric="props.ui.metric"
          @update:metric="$emit('update-metric', $event)"
        />
        <CompareTablesPanel
          :entries="cmpSeries"
          :metric="props.ui.metric"
          @export="exportComparison"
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
// splitting, multi-scenario detection) and the CSV export; the three panels
// below are pure consumers.
import { computed } from 'vue'
import { ElMessage } from 'element-plus'
import { Switch } from '@element-plus/icons-vue'
import { formatLength, formatTps, scenarioShort, toCsv } from '../format'
import type { Run } from '../store'
import ComparePicker from './ComparePicker.vue'
import CompareChartPanel from './CompareChartPanel.vue'
import CompareTablesPanel from './CompareTablesPanel.vue'
import CompareAnnotPanel from './CompareAnnotPanel.vue'
import { buildCmpSeries, isMultiScenario } from './compareData'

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
const multiScenario = computed(() => isMultiScenario(props.compareRuns))

function exportComparison() {
  if (!props.compareRuns.length) {
    ElMessage.warning('请先选择对比数据')
    return
  }

  // Export as CSV. Walks cmpSeries rather than compareRuns so the export matches
  // the on-screen table: a dual-scenario run is already split there.
  const headers = [
    '组名',
    '模型',
    ...(multiScenario.value ? ['场景'] : []),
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

  cmpSeries.value.forEach((e) => {
    e.rows.forEach((r) => {
      rows.push([
        e.name,
        e.run.modelId,
        ...(multiScenario.value ? [scenarioShort(r.scenario)] : []),
        formatLength(r.len),
        r.rep.toString(),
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
:deep(.picker-panel .el-card__body) {
  padding: 12px 16px 16px;
}
:deep(.picker-panel .el-card__header) {
  padding-left: 16px;
  padding-right: 16px;
}
</style>
